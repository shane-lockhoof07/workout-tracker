package db

import (
	"context"
	"net/http"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/auth"
)

const testSessionToken = "test-session-token-for-user-one"

// signedInAPI is an API over s with a live session for user 1, so tests go
// through the same guard as real requests.
func signedInAPI(t *testing.T, s *Store) *internal.API {
	t.Helper()
	now := time.Now()
	if err := s.Auth().CreateSession(context.Background(), auth.HashToken(testSessionToken), 1, "test",
		now, now.Add(time.Hour)); err != nil {
		t.Fatalf("creating a session: %v", err)
	}
	return &internal.API{S: s, Auth: internal.DefaultAuthConfig(s.Auth())}
}

// signIn adds user 1's session cookie and the CSRF header.
func signIn(r *http.Request) {
	r.AddCookie(&http.Cookie{Name: "wt_session", Value: testSessionToken})
	r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
}

func signedIn(r *http.Request) *http.Request { signIn(r); return r }
