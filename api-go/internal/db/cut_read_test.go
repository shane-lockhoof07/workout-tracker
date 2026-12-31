package db

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/auth"
)

// cutter sits between a store and Postgres and, once armed, drops the first
// connection to carry more than limit bytes of answers: a database that
// restarts while a long list is being read.
type cutter struct {
	limit int64
	armed atomic.Bool
}

func (c *cutter) serve(t *testing.T, target string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			down, err := ln.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", target)
			if err != nil {
				down.Close()
				return
			}
			go pipe(up, down, func(int) bool { return true })
			var sent int64
			go pipe(down, up, func(n int) bool {
				if !c.armed.Load() {
					return true
				}
				sent += int64(n)
				return sent <= c.limit || !c.armed.CompareAndSwap(true, false)
			})
		}
	}()
	return ln.Addr().String()
}

func pipe(to, from net.Conn, pass func(n int) bool) {
	defer to.Close()
	defer from.Close()
	buf := make([]byte, 4096)
	for {
		n, err := from.Read(buf)
		if n > 0 {
			if !pass(n) {
				return
			}
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// cutStore is a store whose next long read is cut off, and one beside it with
// a connection of its own to look at what is stored.
func cutStore(t *testing.T) (direct, cut *Store, c *cutter) {
	t.Helper()
	direct = testStore(t)
	direct.SeedUsers()
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	c = &cutter{limit: 60_000}
	u.Host = c.serve(t, u.Host)
	conn, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return direct, NewStore(conn), c
}

func longHistory() ([]internal.Activity, []internal.PlannedSession) {
	var acts []internal.Activity
	var sessions []internal.PlannedSession
	now := time.Now()
	for i := range 1500 {
		day := now.AddDate(0, 0, -i)
		acts = append(acts, internal.Activity{UserID: 1, ID: 1000 + i, Sport: "run", StartTime: day,
			DurationS: 3600, Name: "Run", Intensity: "easy", LinkSource: "none", GarminActivityID: int64(900000 + i)})
		sessions = append(sessions, internal.PlannedSession{UserID: 1, ID: 5000 + i, Date: day.Format("2006-01-02"),
			Sport: "bike", DurationMin: 45, Intensity: "easy", Title: "Ride", Status: "completed"})
	}
	return acts, sessions
}

// The read used to end quietly where the connection dropped, and saving what
// had been read deleted every row after it.
func TestAReadCutOffPartWayDeletesNothing(t *testing.T) {
	direct, cut, c := cutStore(t)
	acts, sessions := longHistory()
	ctx := context.Background()
	if err := direct.Auth().CreateSession(ctx, auth.HashToken("tok"), 1, "test", time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	h := (&internal.API{S: cut, Auth: internal.DefaultAuthConfig(direct.Auth())}).Routes()

	for _, tc := range []struct{ name, path, body string }{
		{"reconcile", "/api/reconcile", `{}`},
		{"link", "/api/link", `{"activity_id":1000,"unlink":true}`},
		{"archive an activity", "/api/archive", `{"type":"activity","id":1000,"archived":true}`},
		{"archive a session", "/api/archive", `{"type":"session","id":6499,"archived":true}`},
		{"move a session", "/api/sessions/move", `{"session_id":5000,"date":"2026-12-01"}`},
		{"edit a session", "/api/sessions/edit", `{"session_id":6499,"title":"Changed"}`},
		{"apply a plan", "/api/plan/apply", `{"sessions":[{"id":9999,"date":"2030-01-01","sport":"run","duration_min":30,"status":"planned"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direct.SetActivities(1, acts)
			direct.SetSessions(1, sessions)
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
			r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok"})
			r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
			w := httptest.NewRecorder()
			c.armed.Store(true)
			h.ServeHTTP(w, r)
			if c.armed.Swap(false) {
				t.Fatal("the read was never cut, so this proves nothing")
			}
			if w.Code != http.StatusInternalServerError {
				t.Errorf("answered %d, want 500: %.200s", w.Code, w.Body)
			}
			if n := len(direct.Activities(1)); n != len(acts) {
				t.Errorf("%d of %d activities left", n, len(acts))
			}
			if n := len(direct.Sessions(1)); n != len(sessions) {
				t.Errorf("%d of %d sessions left", n, len(sessions))
			}
		})
	}
}

// A list to be changed and saved is all of it or an error, never a part.
func TestAListReadForEditingIsWholeOrAnError(t *testing.T) {
	direct, cut, c := cutStore(t)
	acts, sessions := longHistory()
	direct.SetActivities(1, acts)
	direct.SetSessions(1, sessions)

	if got, err := cut.ReadActivities(1); err != nil || len(got) != len(acts) {
		t.Fatalf("uncut: %d activities, %v", len(got), err)
	}
	c.armed.Store(true)
	if got, err := cut.ReadActivities(1); err == nil {
		t.Errorf("a cut read gave %d activities and no error", len(got))
	}
	c.armed.Store(true)
	if got, err := cut.ReadSessions(1); err == nil {
		t.Errorf("a cut read gave %d sessions and no error", len(got))
	}
	c.armed.Store(false)

	// A database that is gone altogether.
	cut.conn.Close()
	for name, read := range map[string]func() error{
		"activities":   func() error { _, err := cut.ReadActivities(1); return err },
		"sessions":     func() error { _, err := cut.ReadSessions(1); return err },
		"metrics":      func() error { _, err := cut.ReadMetrics(1); return err },
		"busy times":   func() error { _, err := cut.ReadBlocks(1); return err },
		"tests":        func() error { _, err := cut.ReadTests(1); return err },
		"archived":     func() error { _, err := cut.ReadArchivedTests(1); return err },
		"own tests":    func() error { _, err := cut.ReadCustomProtocols(1); return err },
		"references":   func() error { _, err := cut.ReadRefs(1); return err },
		"preferences":  func() error { _, err := cut.ReadPreferences(1); return err },
		"bike trainer": func() error { _, err := cut.ReadBikeSetup(1); return err },
	} {
		if read() == nil {
			t.Errorf("%s: no error from a closed database", name)
		}
	}
}
