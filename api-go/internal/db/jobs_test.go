package db

import (
	"testing"
	"time"

	"workout-tracker/internal"
)

// Jobs are what lets a model-backed result survive a closed tab and, here, a
// restarted server. These run the real SQL.

func TestJobRoundTripsAndIsScopedToItsUser(t *testing.T) {
	s := testStore(t)
	j := internal.AIJob{ID: "abc", UserID: 2, Kind: "week", Key: "2026-10-04",
		Status: internal.JobRunning, Request: []byte(`{"context":"fewer swims"}`),
		CreatedAt: "2026-10-05T10:00:00-06:00"}
	s.SaveJob(j)

	j.Status, j.HTTPStatus = internal.JobDone, 200
	j.Result = []byte(`{"sessions":[{"title":"Swim"}]}`)
	j.FinishedAt = "2026-10-05T10:01:00-06:00"
	s.SaveJob(j)

	got, ok := s.Job(2, "abc")
	if !ok || got.Status != internal.JobDone || string(got.Result) != string(j.Result) {
		t.Fatalf("job = %+v, want the finished result", got)
	}
	if string(got.Request) != `{"context":"fewer swims"}` {
		t.Errorf("request = %s, want what was asked", got.Request)
	}
	if _, ok := s.Job(1, "abc"); ok {
		t.Error("another athlete could read the job")
	}
	if latest, ok := s.LatestJob(2, "week", "2026-10-04"); !ok || latest.ID != "abc" {
		t.Errorf("latest = %+v, want abc", latest)
	}
	if _, ok := s.LatestJob(2, "week", "2026-10-11"); ok {
		t.Error("a different week found this job")
	}
}

func TestLatestJobIsTheNewest(t *testing.T) {
	s := testStore(t)
	s.SaveJob(internal.AIJob{ID: "old", UserID: 1, Kind: "week", Key: "k",
		Status: internal.JobDone, CreatedAt: "2026-10-05T09:00:00Z"})
	s.SaveJob(internal.AIJob{ID: "new", UserID: 1, Kind: "week", Key: "k",
		Status: internal.JobDone, CreatedAt: "2026-10-05T11:00:00Z"})
	if j, _ := s.LatestJob(1, "week", "k"); j.ID != "new" {
		t.Errorf("latest = %s, want new", j.ID)
	}
}

// A restart kills the goroutine running a job. Its poller must be told,
// not left waiting forever.
func TestRestartInterruptsRunningJobs(t *testing.T) {
	s := testStore(t)
	s.SaveJob(internal.AIJob{ID: "r", UserID: 1, Kind: "week", Status: internal.JobRunning,
		CreatedAt: time.Now().Format(time.RFC3339)})
	s.SaveJob(internal.AIJob{ID: "d", UserID: 1, Kind: "week", Status: internal.JobDone,
		CreatedAt: time.Now().Format(time.RFC3339)})

	runner := internal.NewJobRunner(s)
	got, _ := runner.Get(1, "r")
	if got.Status != internal.JobInterrupted || got.Error == "" {
		t.Errorf("job left running by a dead process = %+v, want interrupted with a reason", got)
	}
	if d, _ := s.Job(1, "d"); d.Status != internal.JobDone {
		t.Error("a finished job was touched by the restart")
	}
}

func TestRunnerPersistsThroughTheStore(t *testing.T) {
	s := testStore(t)
	r := internal.NewJobRunner(s)
	j := r.Start(1, "assessment", "", nil, func() (int, []byte) {
		return 200, []byte(`{"assessments":[]}`)
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got, ok := s.Job(1, j.ID); ok && got.Status == internal.JobDone {
			// A fresh runner — a restarted server — still serves it.
			again, ok := internal.NewJobRunner(s).Get(1, j.ID)
			if !ok || string(again.Result) != `{"assessments":[]}` {
				t.Errorf("after restart = %+v", again)
			}
			if !r.Acknowledge(1, j.ID) {
				t.Fatal("acknowledge failed")
			}
			if acked, _ := s.Job(1, j.ID); !acked.Acknowledged {
				t.Error("acknowledgement was not stored")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job never reached the store as done")
}

func TestPruneDropsOldJobs(t *testing.T) {
	s := testStore(t)
	s.SaveJob(internal.AIJob{ID: "ancient", UserID: 1, Kind: "week", Status: internal.JobDone,
		CreatedAt: time.Now().AddDate(0, -2, 0).Format(time.RFC3339)})
	s.SaveJob(internal.AIJob{ID: "recent", UserID: 1, Kind: "week", Status: internal.JobDone,
		CreatedAt: time.Now().Format(time.RFC3339)})
	if n := s.PruneJobs(time.Now().AddDate(0, 0, -30)); n != 1 {
		t.Errorf("pruned %d, want 1", n)
	}
	if _, ok := s.Job(1, "recent"); !ok {
		t.Error("a recent job was pruned")
	}
}

// Job times must parse as RFC 3339; the browser computes a job's age from them.
func TestJobTimesAreRFC3339(t *testing.T) {
	s := testStore(t)
	s.SaveJob(internal.AIJob{ID: "t", UserID: 1, Kind: "week", Status: internal.JobDone,
		CreatedAt: "2026-10-05T19:04:50-06:00", FinishedAt: "2026-10-05T19:07:32-06:00"})
	j, _ := s.Job(1, "t")
	for _, v := range []string{j.CreatedAt, j.FinishedAt} {
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			t.Errorf("%q is not RFC 3339: %v", v, err)
		}
	}
	if j.CreatedAt != "2026-10-06T01:04:50Z" {
		t.Errorf("created_at = %q, want the same instant in UTC", j.CreatedAt)
	}
}
