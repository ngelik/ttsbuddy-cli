package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	PendingAuthVersion = 1
	PendingAuthTTL     = 10 * time.Minute
	maxPendingAuthSize = 16 * 1024
	pendingAuthFile    = "pending_auth.json"
)

var (
	pendingAuthIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
	pendingAuthIDFields  = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,128}$`)
)

// PendingAuth stores the email challenge. Never expose NativeClientToken outside private state.
type PendingAuth struct {
	Version           int       `json:"version"`
	ChallengeID       string    `json:"challenge_id"`
	Mode              string    `json:"mode"`
	CreatedAt         time.Time `json:"created_at"`
	ExpiresAt         time.Time `json:"expires_at"`
	ClerkOrigin       string    `json:"clerk_origin"`
	APIOrigin         string    `json:"api_origin"`
	SignInID          string    `json:"sign_in_id,omitempty"`
	EmailAddressID    string    `json:"email_address_id,omitempty"`
	SignUpID          string    `json:"sign_up_id,omitempty"`
	NativeClientToken string    `json:"native_client_token"`
}

// NewPendingAuthID returns an opaque, non-secret local identifier.
func NewPendingAuthID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate pending auth id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// IsPendingAuthID checks the public continuation ID without reading private state.
func IsPendingAuthID(value string) bool { return pendingAuthIDPattern.MatchString(value) }

func pendingAuthPath() (string, error) { return statePath(pendingAuthFile) }

func validEndpoint(raw string, origin bool) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") &&
		u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (!origin || u.Path == "")
}

func validateOrigin(raw string) error {
	if !validEndpoint(strings.TrimSpace(raw), true) {
		return errors.New("pending auth origin is invalid")
	}
	return nil
}

func challengeWindow(start, end, now time.Time) bool {
	return !start.IsZero() && end.After(start) && end.Sub(start) <= PendingAuthTTL && !start.After(now.Add(time.Minute))
}

func validToken(value string, min, max int) bool {
	return len(value) >= min && len(value) <= max && strings.IndexFunc(value, func(r rune) bool { return r <= ' ' }) < 0
}

func validatePendingAuth(s PendingAuth, now time.Time) error {
	invalid := errors.New("pending auth state is invalid")
	if s.Version != PendingAuthVersion || !IsPendingAuthID(s.ChallengeID) || (s.Mode != "login" && s.Mode != "signup") ||
		s.ExpiresAt.IsZero() || !challengeWindow(s.CreatedAt, s.ExpiresAt, now) {
		return invalid
	}
	for _, origin := range []string{s.ClerkOrigin, s.APIOrigin} {
		if err := validateOrigin(origin); err != nil {
			return err
		}
	}
	if !validToken(s.NativeClientToken, 8, 2048) {
		return invalid
	}
	valid := pendingAuthIDFields.MatchString
	if s.Mode == "signup" {
		if !valid(s.SignUpID) || s.SignInID != "" || s.EmailAddressID != "" {
			return invalid
		}
	} else if !valid(s.SignInID) || !valid(s.EmailAddressID) || s.SignUpID != "" {
		return invalid
	}
	return nil
}

func checkPendingAuthFile(path string) error {
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		return nil
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return errors.New("pending auth state must not be a symlink")
	case !info.Mode().IsRegular():
		return errors.New("pending auth state is not a regular file")
	case info.Size() > maxPendingAuthSize:
		return errors.New("pending auth state is too large")
	case info.Mode().Perm() != 0600:
		return errors.New("pending auth state has unsafe permissions")
	}
	return nil
}

// ConfigDirPermissionsError reports the exact directory rejected for email auth.
type ConfigDirPermissionsError struct {
	Path       string
	ActualMode os.FileMode
}

func (e *ConfigDirPermissionsError) Error() string {
	return fmt.Sprintf("config directory %q has permissions %04o; email authentication requires 0700 (owner access only)", e.Path, e.ActualMode)
}

// Inspect with Lstat to reject symlinked directories. Missing directories are created only by writes.
func CheckConfigDirPermissions(dir string) error {
	info, err := os.Lstat(dir)
	switch {
	case os.IsNotExist(err):
		return nil
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0 || !info.IsDir():
		return errors.New("pending auth config directory is not a directory")
	case info.Mode().Perm() != 0700:
		return &ConfigDirPermissionsError{dir, info.Mode().Perm()}
	}
	return nil
}

// SavePendingAuth writes one continuation record with secure permissions.
func SavePendingAuth(state PendingAuth) error {
	if err := validatePendingAuth(state, time.Now().UTC()); err != nil {
		return &ValidationError{Msg: err.Error()}
	}
	if !state.ExpiresAt.After(time.Now().UTC()) {
		return &ValidationError{Msg: "pending auth state is expired"}
	}
	path, err := pendingWritePath(pendingAuthFile)
	if err != nil {
		return err
	}
	return writeIndented(path, "pending auth", state)
}

// Email login checks the created directory. Deletion checks before creating it.
func pendingWritePath(name string) (string, error) {
	lookup := configDir
	if name == pendingAuthFile {
		lookup = ConfigDir
	}
	dir, err := lookup()
	if err == nil {
		err = CheckConfigDirPermissions(dir)
	}
	if err == nil && name == pendingDeletionFile {
		err = ensureConfigDir(dir)
	}
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	return path, checkPendingAuthFile(path)
}

func readPending[T any](path, kind string, validate func(T) error) (*T, error) {
	if err := CheckConfigDirPermissions(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := checkPendingAuthFile(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	var state T
	switch {
	case os.IsNotExist(err):
		return nil, nil
	case err != nil && kind == "auth":
		return nil, fmt.Errorf("reading pending auth: %w", err)
	case err != nil:
		return nil, err
	case len(data) > maxPendingAuthSize:
		return nil, fmt.Errorf("pending %s state is too large", kind)
	case json.Unmarshal(data, &state) != nil:
		return nil, fmt.Errorf("pending %s state is malformed", kind)
	}
	if err := validate(state); err != nil {
		return nil, err
	}
	return &state, nil
}

func readAuth(path string) (*PendingAuth, error) {
	return readPending(path, "auth", func(s PendingAuth) error { return validatePendingAuth(s, time.Now().UTC()) })
}

func LoadPendingAuth() (*PendingAuth, error) {
	path, err := pendingAuthPath()
	if err != nil {
		return nil, err
	}
	return readAuth(path)
}

// ClearPendingAuth requires an exact ID to avoid clearing a replacement challenge.
func ClearPendingAuth(expectedID string) error {
	if !IsPendingAuthID(expectedID) {
		return &ValidationError{Msg: "invalid pending auth challenge ID"}
	}
	path, err := pendingAuthPath()
	if err != nil {
		return err
	}
	state, err := readAuth(path)
	if err != nil || state == nil {
		return err
	}

	if state.ChallengeID != expectedID {
		return errors.New("pending auth challenge changed concurrently")
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove pending auth: %w", err)
	}
	return nil
}
