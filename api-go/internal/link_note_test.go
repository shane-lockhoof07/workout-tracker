package internal

import (
	"strings"
	"testing"
	"time"
)

// deriveStatus already explained itself — "Completed, but 37% less load than
// planned" — and the explanation was computed, returned by the link endpoint,
// and then thrown away. Reopening the session showed a bare "Modified" badge
// with nothing to say what had been modified, which reads as the app
// second-guessing the athlete rather than reporting a measurement.

func plannedSession(id int, date, sport string, min int, intensity string) PlannedSession {
	return PlannedSession{
		ID: id, UserID: 1, Date: date, StartTime: "06:00", Sport: sport,
		DurationMin: min, Intensity: intensity, Title: "Planned " + sport,
		Status:  "planned",
		Vectors: ScoreVectors(sport, intensity, min, 0, 75, 0),
	}
}

func recordedActivity(id int, ts, sport string, min int, intensity string) Activity {
	t, err := time.ParseInLocation("2006-01-02T15:04:05", ts, time.Local)
	if err != nil {
		panic(err)
	}
	return Activity{
		ID: id, UserID: 1, Sport: sport, StartTime: t, DurationS: min * 60,
		Name: "Recorded " + sport, Intensity: intensity,
		Vectors: ScoreVectors(sport, intensity, min, 0, 75, 0),
	}
}

// A session short enough to count as modified scores below the auto-link
// threshold, so it arrives as a suggestion the athlete confirms. That is the
// path that produces "modified" in practice, and it is exactly the one where
// the bare badge was confusing — the athlete confirmed a match and got a
// verdict back with no reasoning.
func TestDeriveStatusExplainsWhyASessionIsModified(t *testing.T) {
	p := plannedSession(1, "2026-09-13", "run", 60, "easy")
	a := recordedActivity(9, "2026-09-13T06:00:00", "run", 30, "easy")

	status, reason := deriveStatus(a, p)

	if status != "modified" {
		t.Fatalf("precondition: want modified, got %q", status)
	}
	// The number is the whole point: "modified" alone says nothing.
	if !strings.Contains(reason, "%") {
		t.Errorf("the reason should quantify the difference, got %q", reason)
	}
	if !strings.Contains(reason, "less") {
		t.Errorf("the reason should say which direction, got %q", reason)
	}
}

// ApplyReconcile must carry whatever reason the match produced onto the
// session, rather than computing it and dropping it on the floor.
func TestApplyReconcileKeepsTheReason(t *testing.T) {
	sessions := []PlannedSession{plannedSession(1, "2026-09-13", "run", 60, "easy")}
	acts := []Activity{recordedActivity(9, "2026-09-13T06:00:00", "run", 60, "easy")}

	res := Reconcile(acts, sessions, time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local))
	if len(res.Linked) != 1 {
		t.Fatalf("expected the pair to link, got %d", len(res.Linked))
	}
	want := res.Linked[0].Reason
	if want == "" {
		t.Fatal("precondition: the match produced no reason")
	}

	_, sessions = ApplyReconcile(res, acts, sessions)
	if sessions[0].LinkNote != want {
		t.Errorf("reason lost between matching and the session: %q vs %q",
			sessions[0].LinkNote, want)
	}
}

func TestSubstitutionExplainsWhatWasDoneInstead(t *testing.T) {
	p := plannedSession(1, "2026-09-13", "run", 60, "easy")
	a := recordedActivity(9, "2026-09-13T06:00:00", "bike", 60, "easy")

	status, reason := deriveStatus(a, p)

	if status != "substituted" {
		t.Fatalf("want substituted, got %q", status)
	}
	if !strings.Contains(reason, "bike") || !strings.Contains(reason, "run") {
		t.Errorf("the reason should name both what was done and what was "+
			"planned, got %q", reason)
	}
}

// A session that matches cleanly still says so, rather than leaving the
// athlete to infer that no note means nothing was checked.
func TestACleanMatchSaysSo(t *testing.T) {
	sessions := []PlannedSession{plannedSession(1, "2026-09-13", "run", 60, "easy")}
	acts := []Activity{recordedActivity(9, "2026-09-13T06:00:00", "run", 60, "easy")}

	res := Reconcile(acts, sessions, time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local))
	_, sessions = ApplyReconcile(res, acts, sessions)

	if sessions[0].Status != "completed" {
		t.Fatalf("want completed, got %q", sessions[0].Status)
	}
	if sessions[0].LinkNote == "" {
		t.Error("even a clean match should record that it was checked")
	}
}

// The note describes a link. Without the link it is a measurement attributed
// to nothing.
func TestMissingASessionClearsTheLinkNote(t *testing.T) {
	s := plannedSession(1, "2026-09-01", "run", 60, "easy")
	s.LinkNote = "Completed, but 40% less load than planned."
	sessions := []PlannedSession{s}

	res := Reconcile(nil, sessions, time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local))
	if len(res.Missed) == 0 {
		t.Fatal("precondition: an old planned session should be missed")
	}
	_, sessions = ApplyReconcile(res, nil, sessions)

	if sessions[0].LinkNote != "" {
		t.Errorf("a missed session kept a note about a link it does not have: %q",
			sessions[0].LinkNote)
	}
}

// The two notes answer different questions and must not overwrite each other:
// one is a measurement the app made, the other is the athlete talking.
func TestLinkNoteAndStatusNoteAreIndependent(t *testing.T) {
	s := plannedSession(1, "2026-09-13", "run", 60, "easy")
	s.StatusNote = "shin was sore"
	sessions := []PlannedSession{s}
	acts := []Activity{recordedActivity(9, "2026-09-13T06:00:00", "run", 60, "easy")}

	res := Reconcile(acts, sessions, time.Date(2026, 9, 15, 12, 0, 0, 0, time.Local))
	_, sessions = ApplyReconcile(res, acts, sessions)

	if sessions[0].StatusNote != "shin was sore" {
		t.Errorf("reconciliation overwrote the athlete's own words: %q",
			sessions[0].StatusNote)
	}
	if sessions[0].LinkNote == "" {
		t.Error("the measurement was not recorded alongside it")
	}
}
