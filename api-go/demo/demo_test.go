package demo_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
	"workout-tracker/internal/auth"
)

func TestPublicDemo(t *testing.T) {
	const pw = "demo-password-123"
	hash, _ := auth.Hash(pw)
	store := demo.NewStore(time.Now(), nil)
	memAuth := demo.NewMemAuth(store, hash)
	cfg := internal.DefaultAuthConfig(memAuth)
	cfg.Secure = false
	a := &internal.API{S: store, Auth: cfg, Demo: internal.NewDemoConfig([]string{"jordan", "alex"}, pw)}
	h := a.Routes()

	do := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.RemoteAddr = "203.0.113.9:5000"
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "wt_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := do("GET", "/api/health", "", ""); !strings.Contains(w.Body.String(), `"password":"`+pw+`"`) {
		t.Fatalf("health does not publish the demo sign-in: %s", w.Body)
	}
	w := do("POST", "/api/auth/login", `{"username":"jordan","password":"`+pw+`"}`, "")
	if w.Code != 200 {
		t.Fatalf("demo sign-in: %d %s", w.Code, w.Body)
	}
	var tok string
	for _, c := range w.Result().Cookies() {
		if c.Name == "wt_session" {
			tok = c.Value
		}
	}
	if w := do("GET", "/api/dashboard", "", tok); w.Code != 200 {
		t.Errorf("dashboard: %d", w.Code)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/auth/password"},
		{"POST", "/api/admin/users"},
		{"POST", "/api/garmin/login"},
		{"POST", "/api/garmin/sync"},
		{"POST", "/api/devices"},
		{"POST", "/api/app-tokens"},
	} {
		if w := do(c.method, c.path, `{}`, tok); w.Code != 403 || !strings.Contains(w.Body.String(), internal.MsgDemo) {
			t.Errorf("%s %s in the demo: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	// Reading Garmin's status is fine.
	if w := do("GET", "/api/garmin/status", "", tok); w.Code == 403 {
		t.Error("garmin status refused in the demo")
	}
	// The write budget runs out.
	limited := false
	for i := 0; i < 130; i++ {
		if do("POST", "/api/shifts", `{}`, tok).Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("no write limit in the demo")
	}
}
