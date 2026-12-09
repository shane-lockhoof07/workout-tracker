package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func lib(ws ...LibraryWorkout) []LibraryWorkout {
	for i := range ws {
		ws[i].ID = i + 1
		ws[i].Active = true
		if ws[i].Description == "" {
			ws[i].Description = "- steps"
		}
	}
	return ws
}

func titles(ms []map[string]any) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m["title"].(string))
	}
	return out
}

func TestNormaliseWorkout(t *testing.T) {
	w, err := normaliseWorkout(LibraryWorkout{
		Sport: " Run ", Title: " Hill repeats ", Description: "- 6 × 90 s uphill",
		Phases: []string{"Build", "build", ""}, Tags: []string{" Hills ", "hills", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.Sport != "run" || w.Title != "Hill repeats" || w.Intensity != "moderate" {
		t.Errorf("not tidied: %+v", w)
	}
	if len(w.Phases) != 1 || w.Phases[0] != "build" || len(w.Tags) != 1 || w.Tags[0] != "hills" {
		t.Errorf("phases/tags not deduplicated: %v %v", w.Phases, w.Tags)
	}
	for _, bad := range []LibraryWorkout{
		{Sport: "curling", Title: "x", Description: "x"},
		{Sport: "run", Description: "x"},
		{Sport: "run", Title: "x"},
		{Sport: "run", Title: "x", Description: "x", Intensity: "brutal"},
		{Sport: "run", Title: "x", Description: "x", Phases: []string{"offseason"}},
		{Sport: "run", Title: "x", Description: strings.Repeat("a", maxLibraryDescription+1)},
	} {
		if _, err := normaliseWorkout(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// Only sports in play, never a discouraged one, phases respected.
func TestPickFiltersBySportAndPhase(t *testing.T) {
	l := lib(
		LibraryWorkout{Sport: "run", Title: "Tempo", Phases: []string{"build"}},
		LibraryWorkout{Sport: "run", Title: "Taper strides", Phases: []string{"taper"}},
		LibraryWorkout{Sport: "swim", Title: "CSS set"},
		LibraryWorkout{Sport: "ruck", Title: "Pack hike"},
	)
	b := &WeekBrief{
		Mode: "block", Phase: "build",
		RecentByDisc: []map[string]any{{"discipline": "run"}, {"discipline": "ruck"}},
		Disciplines:  &DisciplineGuidance{Discouraged: []string{"ruck"}},
	}
	got := titles(pickReferenceWorkouts(l, b, nil))
	if len(got) != 1 || got[0] != "Tempo" {
		t.Errorf("want only Tempo, got %v", got)
	}
}

func TestPickSkipsBricksWithoutMultisportAndHardInRecovery(t *testing.T) {
	l := lib(
		LibraryWorkout{Sport: "bike", Title: "Brick", Tags: []string{"brick"}},
		LibraryWorkout{Sport: "bike", Title: "VO2 intervals", Intensity: "hard"},
		LibraryWorkout{Sport: "bike", Title: "Easy spin", Intensity: "easy"},
	)
	b := &WeekBrief{Mode: "block", Phase: "build", Recovery: true,
		RecentByDisc: []map[string]any{{"discipline": "bike"}}}
	got := titles(pickReferenceWorkouts(l, b, nil))
	if len(got) != 1 || got[0] != "Easy spin" {
		t.Errorf("recovery week, no triathlon: want Easy spin only, got %v", got)
	}

	b.Recovery = false
	b.UpcomingEvents = []map[string]any{{"kind": "triathlon_70.3"}}
	got = titles(pickReferenceWorkouts(l, b, nil))
	if !hasString(got, "Brick") {
		t.Errorf("a triathlete should be offered the brick, got %v", got)
	}
}

// A session whose tags echo a goal outranks one that does not, and one
// sport cannot take every slot.
func TestPickRanksByGoalsAndCapsPerSport(t *testing.T) {
	l := lib(
		LibraryWorkout{Sport: "run", Title: "Fartlek"},
		LibraryWorkout{Sport: "run", Title: "Progression"},
		LibraryWorkout{Sport: "run", Title: "Hill repeats", Tags: []string{"hills"}},
		LibraryWorkout{Sport: "strength", Title: "Lower body circuit"},
	)
	b := &WeekBrief{Mode: "maintenance",
		RecentByDisc: []map[string]any{{"discipline": "run"}, {"discipline": "strength"}},
		Goals:        []map[string]any{{"name": "Climb hills faster"}}}
	got := titles(pickReferenceWorkouts(l, b, nil))
	if len(got) == 0 || got[0] != "Hill repeats" {
		t.Errorf("hill goal should put Hill repeats first, got %v", got)
	}
	runs := 0
	for _, m := range pickReferenceWorkouts(l, b, nil) {
		if m["sport"] == "run" {
			runs++
		}
	}
	if runs > referenceWorkoutsPerSport {
		t.Errorf("%d runs offered, cap is %d", runs, referenceWorkoutsPerSport)
	}
	if !hasString(got, "Lower body circuit") {
		t.Errorf("strength should still get a slot, got %v", got)
	}
}

func TestPickIgnoresInactiveAndTrimsLongDescriptions(t *testing.T) {
	l := lib(
		LibraryWorkout{Sport: "run", Title: "Long one", Description: strings.Repeat("x", 2000)},
		LibraryWorkout{Sport: "run", Title: "Retired"},
	)
	l[1].Active = false
	got := pickReferenceWorkouts(l, &WeekBrief{RecentByDisc: []map[string]any{{"discipline": "run"}}}, nil)
	if len(got) != 1 {
		t.Fatalf("want one, got %v", titles(got))
	}
	if d := got[0]["description"].(string); len(d) > referenceDescriptionChars+10 {
		t.Errorf("description not trimmed: %d chars", len(d))
	}
}

func TestLibraryHandlers(t *testing.T) {
	a := &API{Library: NewMemLibrary()}

	body, _ := json.Marshal(LibraryWorkout{Sport: "swim", Title: "CSS 10×100",
		Description: "- 400 easy\n- 10 × 100 at CSS, 15 s rest", Active: true})
	rec := httptest.NewRecorder()
	a.libraryCreate(rec, httptest.NewRequest("POST", "/api/admin/library", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var made LibraryWorkout
	json.Unmarshal(rec.Body.Bytes(), &made)

	rec = httptest.NewRecorder()
	a.libraryCreate(rec, httptest.NewRequest("POST", "/api/admin/library",
		strings.NewReader(`{"sport":"swim","title":"no description"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("invalid entry accepted: %d", rec.Code)
	}

	made.Title = "CSS 12×100"
	body, _ = json.Marshal(made)
	req := httptest.NewRequest("PATCH", "/api/admin/library/1", bytes.NewReader(body))
	req.SetPathValue("id", "1")
	rec = httptest.NewRecorder()
	a.libraryUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}

	req = httptest.NewRequest("PATCH", "/api/admin/library/99", bytes.NewReader(body))
	req.SetPathValue("id", "99")
	rec = httptest.NewRecorder()
	a.libraryUpdate(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("update of a missing entry: %d", rec.Code)
	}

	rows, _ := a.Library.ListWorkouts(context.Background())
	if len(rows) != 1 || rows[0].Title != "CSS 12×100" {
		t.Errorf("library = %+v", rows)
	}

	req = httptest.NewRequest("DELETE", "/api/admin/library/1", nil)
	req.SetPathValue("id", "1")
	rec = httptest.NewRecorder()
	a.libraryDelete(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("delete: %d", rec.Code)
	}
	if rows, _ := a.Library.ListWorkouts(context.Background()); len(rows) != 0 {
		t.Errorf("not deleted: %+v", rows)
	}
}
