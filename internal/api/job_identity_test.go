package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

func TestJobEndpoint(t *testing.T) {
	const id = "Opaque /+?&=#%Å"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if len(q["id"]) != 1 || q.Get("id") != id || q.Get("route") != "abc/" || len(q["v"]) != 2 {
			t.Errorf("unexpected query %q", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(TTSResponse{Status: "completed", JobID: id})
	}))
	defer srv.Close()
	c := NewClient(srv.URL+"/agent?v=1&v=2&route=abc/", "key", "test")
	if _, _, err := c.GetStatus(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"?id=B&view=full", "?id=B#saved", "?%69d=", "?id=A&id=B", "#saved", "?bad=%XX", "?a=1;b=2"} {
		c = NewClient(srv.URL+suffix, "key", "test")
		if resp, _, err := c.GetStatus(t.Context(), id); err == nil || resp != nil {
			t.Errorf("accepted %q", suffix)
		}
		if resp, _, err := c.Speak(t.Context(), SpeakRequest{}, "idem"); err == nil || resp != nil {
			t.Errorf("submitted to %q", suffix)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("expected only valid GET, got %d requests", n)
	}
}

func TestGetStatusPinsJobAcrossRedirects(t *testing.T) {
	const id = "Mixed+Case"
	for _, q := range []string{"id=" + url.QueryEscape(id), "id=other", "id=Mixed%2BCase&id=other", "x=1", "id=Mixed%2BCase&x=%zz"} {
		t.Run(q, func(t *testing.T) {
			var reached atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					http.Redirect(w, r, "/next?"+r.URL.RawQuery, http.StatusTemporaryRedirect)
				case "/next":
					http.Redirect(w, r, "/final?"+q, http.StatusTemporaryRedirect)
				default:
					reached.Store(true)
					_ = json.NewEncoder(w).Encode(TTSResponse{Status: "completed", JobID: id})
				}
			}))
			defer srv.Close()
			resp, _, err := NewClient(srv.URL, "key", "test").GetStatus(t.Context(), id)
			valid := q == "id="+url.QueryEscape(id)
			if reached.Load() != valid || (err == nil) != valid || (resp != nil) != valid {
				t.Fatalf("reached=%v response=%v err=%v", reached.Load(), resp, err)
			}
		})
	}
}

func TestJobResponseIdentity(t *testing.T) {
	for _, tc := range []struct {
		code  int
		state string
	}{{200, "processing"}, {202, "processing"}, {200, "completed"}, {200, "failed"}, {200, "expired"}} {
		for _, id := range []string{"Aa", "aa", "Aa ", "", "  "} {
			t.Run(fmt.Sprintf("%d-%s-%q", tc.code, tc.state, id), func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.code)
					_ = json.NewEncoder(w).Encode(TTSResponse{Status: tc.state, JobID: id})
				}))
				defer srv.Close()
				c := NewClient(srv.URL, "key", "test")
				resp, status, err := c.GetStatus(t.Context(), "Aa")
				if status != tc.code || (err == nil) != (id == "Aa") || (resp != nil) != (id == "Aa") {
					t.Fatalf("status %d response=%v err=%v", status, resp, err)
				}
			})
		}
	}
}

func TestMissingSubmissionJobStopsRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"status":"processing","success":true}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "key", "test")
	result := WithRetryResult(t.Context(), RetryConfig{MaxRetries: 2}, func(key string) (*TTSResponse, int, error) {
		return c.Speak(t.Context(), SpeakRequest{}, key)
	}, "original")
	if !errors.Is(result.Err, ErrJobIdentity) || result.Response != nil || result.EffectiveKey != "original" || calls.Load() != 1 {
		t.Fatalf("requests=%d result=%+v", calls.Load(), result)
	}
}

func TestStatusRejectsNonStringJobID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"completed","job_id":123}`))
	}))
	defer srv.Close()
	resp, _, err := NewClient(srv.URL, "key", "test").GetStatus(t.Context(), "123")
	if !errors.Is(err, ErrJobIdentity) || resp != nil {
		t.Fatalf("response=%v err=%v", resp, err)
	}
}
