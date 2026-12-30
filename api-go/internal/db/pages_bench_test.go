package db

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
	"workout-tracker/internal/auth"
)

// BenchmarkPages times the pages opened most over about four years of
// training. It needs TEST_DATABASE_URL, as the store's tests do.
func BenchmarkPages(b *testing.B) {
	s := testStore(b)
	s.SeedUsers()
	history(b, s, 1, 1500)
	made := demo.Generate(time.Now(), nil)
	s.SetSessions(1, made.Sessions[1])
	s.SetMetrics(1, made.Metrics[1])
	for _, e := range made.Events[1] {
		s.SaveEvent(1, e)
	}
	for _, t := range made.TrainingBlocks[1] {
		s.SaveTrainingBlock(1, t)
	}
	now := time.Now()
	if err := s.Auth().CreateSession(context.Background(), auth.HashToken("tok"), 1, "bench", now, now.Add(time.Hour)); err != nil {
		b.Fatal(err)
	}
	h := (&internal.API{S: s, Auth: internal.DefaultAuthConfig(s.Auth()), Persistent: true}).Routes()
	for name, path := range map[string]string{
		"dashboard": "/api/dashboard", "schedule": "/api/schedule", "activities": "/api/activities?limit=80",
		"activity": "/api/activities/3", "setup": "/api/onboarding/state", "report": "/api/report",
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r := request("GET", path, caller{token: "tok"})
				w := httptest.NewRecorder()
				if h.ServeHTTP(w, r); w.Code != 200 {
					b.Fatalf("%d: %s", w.Code, w.Body)
				}
			}
		})
	}
}
