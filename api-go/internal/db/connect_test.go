package db

import (
	"errors"
	"testing"

	"github.com/lib/pq"
)

func TestPermanentErrorsAreNotRetried(t *testing.T) {
	// A wrong password will still be wrong in 90 seconds. Retrying it buries
	// the real problem behind a pod that looks like it is starting.
	for _, tc := range []struct {
		name string
		code pq.ErrorCode
		want bool
	}{
		{"bad password", "28P01", true},
		{"no such role", "28000", true},
		{"no such database", "3D000", true},
		{"permission denied", "42501", true},
		{"cannot create table", "42P01", true},
		{"too many connections", "53300", false},
		{"cannot connect now (starting up)", "57P03", false},
		{"admin shutdown", "57P01", false},
	} {
		got := isPermanent(&pq.Error{Code: tc.code})
		if got != tc.want {
			t.Errorf("%s (%s): permanent = %v, want %v", tc.name, tc.code, got, tc.want)
		}
	}
}

func TestDialFailuresAreRetried(t *testing.T) {
	// "connection refused" is not a *pq.Error — it is the transient case that
	// happens when the pod starts while Postgres is still replaying WAL.
	if isPermanent(errors.New("dial tcp 10.43.167.245:5432: connect: connection refused")) {
		t.Error("a dial failure was treated as permanent — this is the exact case retry exists for")
	}
}
