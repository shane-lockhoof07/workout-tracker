package db

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workout-tracker/internal"
)

func TestFeedEndToEnd(t *testing.T) {
	a, s := accessFixture(t)
	h := a.Routes()
	do := func(method, path, body, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	port := func(method, path, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		a.IntakeHandler().ServeHTTP(w, r)
		return w
	}
	create := func(path, tok string) (id int, token string) {
		t.Helper()
		w := do("POST", path, `{"name":"Newspaper"}`, tok)
		var c struct {
			ID    int    `json:"id"`
			Token string `json:"token"`
		}
		json.Unmarshal(w.Body.Bytes(), &c)
		if w.Code != 201 || c.Token == "" {
			t.Fatalf("create %s: %d %s", path, w.Code, w.Body)
		}
		return c.ID, c.Token
	}

	today := s.Now().Format("2006-01-02")
	tomorrow := s.Now().AddDate(0, 0, 1).Format("2006-01-02")
	s.SetSessions(1, []internal.PlannedSession{{ID: 901, UserID: 1, Date: today, Sport: "run", Title: "Someone else's run", Status: "planned"}})
	s.SetSessions(2, []internal.PlannedSession{
		{ID: 902, UserID: 2, Date: today, StartTime: "17:30", Sport: "strength", Title: "Lower body", DurationMin: 45, Status: "planned",
			Blocks: []internal.StrengthBlock{{ID: 1, Label: "A", Kind: "straight", Rounds: 3, Exercises: []internal.BlockExercise{{Name: "Goblet squat", Reps: "8", WeightLb: 52.5}}}}},
		{ID: 903, UserID: 2, Date: today, StartTime: "06:00", Sport: "swim", Title: "Easy swim", DistanceM: 1828.8, Status: "planned",
			StatusNote: "private note", Rationale: "private reason"},
		{ID: 904, UserID: 2, Date: tomorrow, Sport: "run", Title: "Tomorrow's run", Status: "planned"},
		{ID: 905, UserID: 2, Date: today, Sport: "run", Title: "Archived run", Status: "planned", Archived: true},
	})

	id, token := create("/api/app-tokens", "tok-member")
	if !strings.HasPrefix(token, internal.AppTokenPrefix) {
		t.Errorf("token %q", token)
	}
	if w := do("GET", "/api/app-tokens", "", "tok-member"); w.Code != 200 || strings.Contains(w.Body.String(), token) {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	if do("POST", "/api/app-tokens?user=2", `{"name":"x"}`, "tok-admin").Code != 403 {
		t.Error("an admin handed out a member's plan")
	}

	w := port("GET", "/api/feed/today", token)
	var feed struct {
		Date     string                 `json:"date"`
		Sessions []internal.FeedSession `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &feed); err != nil || w.Code != 200 {
		t.Fatalf("feed: %d %s", w.Code, w.Body)
	}
	if feed.Date != today || len(feed.Sessions) != 2 {
		t.Fatalf("feed: %s", w.Body)
	}
	if swim := feed.Sessions[0]; swim.Title != "Easy swim" || swim.Distance != "2000 yd" {
		t.Errorf("first session %+v", swim)
	}
	if lift := feed.Sessions[1]; len(lift.Exercises) != 1 || lift.Exercises[0] != "Goblet squat, 3 x 8, 52.5 lb" {
		t.Errorf("second session %+v", lift)
	}
	if strings.Contains(w.Body.String(), "private") {
		t.Errorf("notes left the app: %s", w.Body)
	}

	// Each kind of token does its own job only.
	_, device := create("/api/devices", "tok-member")
	for name, code := range map[string]int{
		"device token reads the feed": port("GET", "/api/feed/today", device).Code,
		"app token logs a drink":      port("POST", "/api/intake", token).Code,
		"no token":                    port("GET", "/api/feed/today", "").Code,
		"session token":               port("GET", "/api/feed/today", "tok-member").Code,
	} {
		if code != 401 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// The public port does not serve the feed at all.
	if w := do("GET", "/api/feed/today", "", "tok-member"); w.Code != 404 {
		t.Errorf("feed on the main port: %d", w.Code)
	}

	if do("DELETE", "/api/app-tokens/"+itoa(id), "", "tok-admin").Code != 404 {
		t.Error("deleted someone else's token")
	}
	if w := do("DELETE", "/api/app-tokens/"+itoa(id), "", "tok-member"); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := port("GET", "/api/feed/today", token); w.Code != 401 {
		t.Errorf("a revoked token still reads: %d", w.Code)
	}
}
