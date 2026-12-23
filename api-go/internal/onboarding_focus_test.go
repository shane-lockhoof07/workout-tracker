package internal_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

func TestSetupSavesTheFocusButNotOverWhatTheAthleteChose(t *testing.T) {
	a := &internal.API{S: demo.NewStore(time.Now(), nil)}
	finish := func(uid int, prefs string) int {
		body := `{"sessions":[{"sport":"strength","duration_min":60,"intensity":"hard","date":"2027-01-04"}],"preferences":` + prefs + `}`
		w := httptest.NewRecorder()
		a.OnboardingComplete(w, internal.WithUser(httptest.NewRequest("POST", "/x", strings.NewReader(body)), uid))
		return w.Code
	}
	a.S.SavePreferences(1, internal.PlanPreferences{Notes: "Long ride Saturdays"})
	if c := finish(1, `{"sport_weights":{"strength":3},"strength_style":"muscle"}`); c != 200 {
		t.Fatalf("%d", c)
	}
	p := a.S.Preferences(1)
	if p.StrengthStyle != "muscle" || p.SportWeights["strength"] != 3 || p.Notes != "Long ride Saturdays" {
		t.Errorf("%+v", p)
	}
	finish(1, `{"sport_weights":{"bike":3}}`)
	if p := a.S.Preferences(1); p.SportWeights["bike"] != 0 || p.StrengthStyle != "muscle" {
		t.Errorf("a second setup replaced their own: %+v", p)
	}
	if c := finish(2, "null"); c != 200 {
		t.Errorf("a plan with no focus: %d", c)
	}
}
