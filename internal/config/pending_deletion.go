package config

import (
	"encoding/json"
	"errors"
	"net/mail"
	"os"
	"regexp"
	"time"
)

const PendingDeletionVersion = 1
const pendingDeletionFile = "pending_deletion.json"

// PendingDeletion is private continuation state, separate from speech/login credentials.
// Callers serialize operations with AcquireLoginLock. JWTs are never public receipts.
type PendingDeletion struct {
	Version            int       `json:"version"`
	ChallengeID        string    `json:"challenge_id"`
	Email              string    `json:"email"`
	CreatedAt          time.Time `json:"created_at"`
	ExpiresAt          time.Time `json:"expires_at"`
	ClerkOrigin        string    `json:"clerk_origin"`
	Endpoint           string    `json:"endpoint"`
	SignInID           string    `json:"sign_in_id"`
	EmailAddressID     string    `json:"email_address_id"`
	NativeClientToken  string    `json:"native_client_token,omitempty"`
	SessionID          string    `json:"session_id,omitempty"`
	Proof              string    `json:"proof,omitempty"`
	ProofExpiresAt     time.Time `json:"proof_expires_at,omitempty"`
	OwnerID            string    `json:"owner_id,omitempty"`
	RequestID          string    `json:"request_id,omitempty"`
	Submitted          bool      `json:"submitted"`
	State              string    `json:"state"`
	CorrelationID      string    `json:"correlation_id,omitempty"`
	AppleAuthorization string    `json:"apple_authorization,omitempty"`
	CompletedAt        time.Time `json:"completed_at,omitempty"`
}

var deletionUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validatePendingDeletion(s PendingDeletion) error {
	invalid := errors.New("pending deletion state is invalid")
	address, err := mail.ParseAddress(s.Email)
	valid := pendingAuthIDFields.MatchString
	if s.Version != PendingDeletionVersion || !IsPendingAuthID(s.ChallengeID) ||
		err != nil || address.Address != s.Email || len(s.Email) > 254 ||
		!challengeWindow(s.CreatedAt, s.ExpiresAt, time.Now()) ||
		validateOrigin(s.ClerkOrigin) != nil || !validEndpoint(s.Endpoint, false) ||
		!valid(s.SignInID) || !valid(s.EmailAddressID) ||
		!validToken(s.NativeClientToken, 0, 8192) || !validToken(s.Proof, 0, 8192) {
		return invalid
	}
	if (s.OwnerID != "" && !valid(s.OwnerID)) || (s.SessionID != "" && !valid(s.SessionID)) ||
		(s.RequestID != "" && !deletionUUID.MatchString(s.RequestID)) ||
		(s.Submitted && (s.OwnerID == "" || s.RequestID == "")) {
		return invalid
	}

	switch s.State {
	case "verification_required", "ready", "unknown", "requested", "running", "failed", "none":
		if s.NativeClientToken == "" {
			return invalid
		}
	case "completed":
		if s.OwnerID == "" || s.CompletedAt.IsZero() || s.CorrelationID == "" || s.Proof != "" || s.NativeClientToken != "" || s.SessionID != "" {
			return invalid
		}
		switch s.AppleAuthorization {
		case "not_linked", "revoked", "already_revoked_by_apple", "manual_action_required":
		default:
			return invalid
		}
	default:
		return invalid
	}
	return nil
}

func deletionPath() (string, error) { return statePath(pendingDeletionFile) }

func LoadPendingDeletion() (*PendingDeletion, error) {
	path, err := deletionPath()
	if err != nil {
		return nil, err
	}
	return readPending(path, "deletion", validatePendingDeletion)
}

func SavePendingDeletion(s PendingDeletion) error {
	if err := validatePendingDeletion(s); err != nil {
		return err
	}
	path, err := pendingWritePath(pendingDeletionFile)
	if err != nil {
		return err
	}

	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(data) > maxPendingAuthSize {
		return errors.New("pending deletion state is too large")
	}
	return atomicWriteFile(path, append(data, '\n'), 0600)
}

func ClearPendingDeletion(id string) error {
	if !IsPendingAuthID(id) {
		return errors.New("invalid deletion challenge ID")
	}
	path, err := deletionPath()
	if err != nil {
		return err
	}
	s, err := readPending(path, "deletion", validatePendingDeletion)
	if err != nil || s == nil {
		return err
	}

	if s.ChallengeID != id {
		return errors.New("deletion challenge changed concurrently")
	}
	if s.Submitted {
		return errors.New("a submitted deletion cannot be cancelled")
	}
	return os.Remove(path)
}
