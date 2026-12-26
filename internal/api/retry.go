package api

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"time"
)

type RetryConfig struct {
	MaxRetries          int
	BaseDelay, MaxDelay time.Duration
	PreserveKey         bool
}

func DefaultRetryConfig() RetryConfig {
	return RetryConfig{MaxRetries: 3, BaseDelay: time.Second, MaxDelay: 30 * time.Second}
}

type SpeakFunc func(string) (*TTSResponse, int, error)

type RetryResult struct {
	Response        *TTSResponse
	Status          int
	Err             error
	EffectiveKey    string // Always the last key sent, even on cancellation during rotation.
	RotationBlocked bool
}

func WithRetry(ctx context.Context, cfg RetryConfig, fn SpeakFunc, key string) (*TTSResponse, int, error) {
	r := WithRetryResult(ctx, cfg, fn, key)
	return r.Response, r.Status, r.Err
}

func WithRetryResult(ctx context.Context, cfg RetryConfig, fn SpeakFunc, key string) RetryResult {
	for attempt := 0; attempt <= cfg.MaxRetries; attempt++ {
		r := RetryResult{EffectiveKey: key}
		r.Response, r.Status, r.Err = fn(key)
		if r.Err == nil {
			return r
		}
		if errors.Is(r.Err, ErrJobIdentity) || errors.Is(r.Err, ErrJobEndpoint) {
			r.Response = nil
			return r
		}
		var failure *APIResponseError
		rotate := false
		if errors.As(r.Err, &failure) {
			// A provider may still run the job after a persistence error.
			if IsJobPersistenceFailure(&failure.Response) || !IsRetryable(failure.ErrorCode(), failure.StatusCode) {
				return r
			}
			rotate = NeedsNewIdempotencyKey(failure.Response.Error)
		}
		r.RotationBlocked = rotate && cfg.PreserveKey
		if r.RotationBlocked || attempt == cfg.MaxRetries {
			return r
		}
		if rotate {
			key = GenerateNew()
		}
		var hint *int
		if failure != nil && r.Response != nil {
			hint = r.Response.RetryAfterSeconds
		}
		var wait time.Duration
		if hint == nil || *hint <= 0 {
			wait = backoffDelay(attempt, cfg)
		} else if cfg.MaxDelay > 0 && int64(*hint) > int64(cfg.MaxDelay/time.Second) {
			return r
		} else {
			wait = time.Duration(*hint) * time.Second
		}
		if failure != nil && cfg.MaxDelay > 0 && wait > cfg.MaxDelay {
			return r
		}
		if r.Err = sleepWithContext(ctx, wait); r.Err != nil {
			return r
		}
	}
	return RetryResult{Err: errors.New("max retries exceeded"), EffectiveKey: key}
}

func backoffDelay(attempt int, cfg RetryConfig) time.Duration {
	delay := float64(cfg.BaseDelay)*math.Pow(2, float64(attempt)) + float64(time.Second)*rand.Float64()
	return time.Duration(math.Min(delay, float64(cfg.MaxDelay)))
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	return sleepContext(ctx, d)
}
