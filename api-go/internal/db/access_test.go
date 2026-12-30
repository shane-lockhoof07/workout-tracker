package db

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/auth"
)

// The access matrix: every route, every method it answers, every kind of
// caller. It decides with the guard alone (Authorize), so no handler runs and
// nothing depends on the handler's own checks.

type caller struct {
	name   string
	token  string // "" = no cookie
	csrf   bool
	target string // the ?user= value, "" = none
}

func accessFixture(t *testing.T) (*internal.API, *Store) {
	t.Helper()
	s := testStore(t)
	s.SeedUsers() // 1 jordan, 2 alex
	ctx := context.Background()
	st := s.Auth()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.SetAdmin(ctx, 1, true))
	must(st.SetAdmin(ctx, 2, false))
	inactive, err := st.CreateAccount(ctx, "gone", "Gone", false, "")
	must(err)
	must(st.SetActive(ctx, inactive, false))

	now := time.Now()
	for tok, sess := range map[string]struct {
		uid              int
		created, expires time.Time
	}{
		"tok-admin":    {1, now, now.Add(time.Hour)},
		"tok-member":   {2, now, now.Add(time.Hour)},
		"tok-inactive": {inactive, now, now.Add(time.Hour)},
		"tok-expired":  {2, now.Add(-2 * time.Hour), now.Add(-time.Hour)},
		"tok-idle":     {2, now.Add(-60 * 24 * time.Hour), now.Add(time.Hour)},
	} {
		must(st.CreateSession(ctx, auth.HashToken(tok), sess.uid, "test", sess.created, sess.expires))
	}
	return &internal.API{S: s, Auth: internal.DefaultAuthConfig(st)}, s
}

func request(method, pattern string, c caller) *http.Request {
	path := strings.ReplaceAll(pattern, "{id}", "2")
	if strings.HasSuffix(path, "/") {
		path += "7"
	}
	if c.target != "" {
		path += "?user=" + c.target
	}
	r := httptest.NewRequest(method, path, strings.NewReader("{}"))
	if c.token != "" {
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: c.token})
	}
	if c.csrf {
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
	}
	return r
}

func TestAccessMatrix(t *testing.T) {
	a, _ := accessFixture(t)
	P := internal.Public

	var public []string
	for _, ri := range a.RouteInfos() {
		if ri.Policy == internal.Public {
			public = append(public, ri.Method+" "+ri.Pattern)
		}
		if strings.Contains(ri.Pattern, "intake") {
			t.Errorf("%s is on the public port; it belongs on the intake port only", ri.Pattern)
		}
	}
	// Anything added to these lists must be a deliberate decision.
	if strings.Join(public, ",") != "GET /api/health,POST /api/auth/login,POST /api/drinks,GET /api/withings/callback,GET /api/calendar/callback" {
		t.Errorf("public routes changed: %v", public)
	}

	type want struct {
		msg    string // the guard's denial, "" = allowed
		target int    // when allowed and the route is about a user
	}
	member := func(target string) caller { return caller{"member", "tok-member", true, target} }
	admin := func(target string) caller { return caller{"admin", "tok-admin", true, target} }

	checked := 0
	for _, ri := range a.RouteInfos() {
		methods := []string{ri.Method}
		if ri.Method == "" {
			methods = []string{"GET", "POST", "PUT", "DELETE"}
		}
		for _, m := range methods {
			read := m == "GET"
			open := ri.Policy == P
			cases := map[caller]want{}

			// Nobody signed in.
			anon := want{msg: internal.MsgSignIn}
			if open {
				anon = want{}
			}
			cases[caller{"anonymous", "", true, ""}] = anon

			// A state change without the CSRF header.
			if !read {
				cases[caller{"no-csrf", "tok-member", false, ""}] = want{msg: internal.MsgCSRF}
			}

			// Sessions that must not work.
			for _, tok := range []string{"tok-inactive", "tok-expired", "tok-idle", "forged"} {
				cases[caller{tok, tok, true, ""}] = anon
			}

			switch ri.Policy {
			case P:
				cases[member("1")] = want{}
			case internal.AnyUser:
				cases[member("")] = want{target: 2}
				// The parameter is ignored: these routes are about the caller.
				cases[member("1")] = want{target: 2}
			case internal.Admin:
				cases[member("")] = want{msg: internal.MsgAdminOnly}
				cases[admin("")] = want{target: 1}
			case internal.Data:
				cases[member("")] = want{target: 2}
				if read {
					cases[member("1")] = want{target: 1} // the household reads everything
				} else {
					cases[member("1")] = want{msg: internal.MsgOwnData}
				}
				cases[admin("2")] = want{target: 2} // an admin may write anyone's
				cases[admin("999")] = want{msg: internal.MsgNoSuchUser}
				cases[admin("x")] = want{msg: internal.MsgNoSuchUser}
			case internal.Self:
				cases[member("")] = want{target: 2}
				cases[member("1")] = want{msg: internal.MsgOwnerOnly}
				cases[admin("2")] = want{msg: internal.MsgOwnerOnly} // not even an admin
			case internal.Private:
				cases[member("")] = want{target: 2}
				cases[admin("2")] = want{msg: internal.MsgPrivate} // nobody here shares theirs
				cases[member("1")] = want{msg: internal.MsgPrivate}
			default:
				t.Errorf("%s %s: unknown policy %v", m, ri.Pattern, ri.Policy)
			}

			for c, w := range cases {
				target, d := a.Authorize(ri, request(m, ri.Pattern, c))
				got := ""
				if d != nil {
					got = d.Message()
				}
				if got != w.msg {
					t.Errorf("%s %s as %s (user=%q): denial %q, want %q", m, ri.Pattern, c.name, c.target, got, w.msg)
				}
				if d == nil && w.target != 0 && target != w.target {
					t.Errorf("%s %s as %s (user=%q): target %d, want %d", m, ri.Pattern, c.name, c.target, target, w.target)
				}
				checked++
			}
		}
	}
	t.Logf("%d route/method/caller combinations checked", checked)
}

func TestExpiredSessionsAreDeleted(t *testing.T) {
	a, s := accessFixture(t)
	ri := internal.RouteInfo{Method: "GET", Pattern: "/api/auth/me", Policy: internal.AnyUser}
	for _, tok := range []string{"tok-expired", "tok-idle"} {
		a.Authorize(ri, request("GET", ri.Pattern, caller{tok, tok, true, ""}))
		if _, _, _, err := s.Auth().Session(context.Background(), auth.HashToken(tok)); err != internal.ErrNotFound {
			t.Errorf("%s: still stored after use (%v)", tok, err)
		}
	}
}

// End to end through the real handler: sign in, use the cookie, sign out.
func TestSignInFlow(t *testing.T) {
	a, s := accessFixture(t)
	ctx := context.Background()
	hash, _ := auth.Hash("correct horse battery")
	if err := s.Auth().SetPassword(ctx, 2, hash); err != nil {
		t.Fatal(err)
	}
	h := a.Routes()
	do := func(method, path, body, cookie string, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if csrf {
			r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "wt_session", Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := do("POST", "/api/auth/login", `{"username":"alex","password":"correct horse battery"}`, "", false); w.Code != 403 {
		t.Errorf("login without the CSRF header: %d", w.Code)
	}
	if w := do("POST", "/api/auth/login", `{"username":"alex","password":"wrong password!"}`, "", true); w.Code != 401 {
		t.Errorf("wrong password: %d", w.Code)
	}
	if w := do("POST", "/api/auth/login", `{"username":"nobody","password":"wrong password!"}`, "", true); w.Code != 401 ||
		!strings.Contains(w.Body.String(), "Invalid username or password") {
		t.Errorf("unknown user must look like a wrong password: %d %s", w.Code, w.Body)
	}
	w := do("POST", "/api/auth/login", `{"username":" Alex ","password":"correct horse battery"}`, "", true)
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "wt_session" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/workouts/" ||
		cookie.SameSite != http.SameSiteLaxMode || len(cookie.Value) < 40 {
		t.Fatalf("session cookie: %+v", cookie)
	}
	var me internal.Account
	json.Unmarshal(w.Body.Bytes(), &me)
	if me.ID != 2 || me.Admin {
		t.Errorf("login answered %+v", me)
	}
	// Only the token's hash is stored.
	var n int
	s.conn.QueryRow(`SELECT count(*) FROM sessions WHERE id = $1`, cookie.Value).Scan(&n)
	if n != 0 {
		t.Error("the raw session token is in the database")
	}
	if w := do("GET", "/api/auth/me", "", cookie.Value, false); w.Code != 200 || !strings.Contains(w.Body.String(), `"username":"alex"`) {
		t.Errorf("me: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/api/admin/users", "", cookie.Value, false); w.Code != 403 {
		t.Errorf("a member reached the admin API: %d", w.Code)
	}

	// Changing the password needs the current one and ends other sessions.
	if w := do("POST", "/api/auth/password", `{"current":"nope nope nope","new":"another long password"}`, cookie.Value, true); w.Code != 403 {
		t.Errorf("password change with a wrong current password: %d", w.Code)
	}
	if w := do("POST", "/api/auth/password", `{"current":"correct horse battery","new":"short"}`, cookie.Value, true); w.Code != 400 {
		t.Errorf("weak new password: %d", w.Code)
	}
	if w := do("POST", "/api/auth/password", `{"current":"correct horse battery","new":"another long password"}`, cookie.Value, true); w.Code != 204 {
		t.Errorf("password change: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/api/auth/me", "", "tok-member", false); w.Code != 401 {
		t.Errorf("another session survived a password change: %d", w.Code)
	}
	if w := do("GET", "/api/auth/me", "", cookie.Value, false); w.Code != 200 {
		t.Errorf("the session that changed the password ended: %d", w.Code)
	}

	if w := do("POST", "/api/auth/logout", "", cookie.Value, true); w.Code != 204 {
		t.Errorf("logout: %d", w.Code)
	}
	if w := do("GET", "/api/auth/me", "", cookie.Value, false); w.Code != 401 {
		t.Errorf("session still valid after logout: %d", w.Code)
	}

	// Five failures lock the username for a while, even with the right
	// password afterwards.
	for i := 0; i < 5; i++ {
		do("POST", "/api/auth/login", `{"username":"alex","password":"wrong password!"}`, "", true)
	}
	if w := do("POST", "/api/auth/login", `{"username":"alex","password":"another long password"}`, "", true); w.Code != 429 {
		t.Errorf("after five failures: %d", w.Code)
	}

	// The audit log saw it.
	log, _ := s.Auth().AuditLog(ctx, 100)
	seen := map[string]bool{}
	for _, e := range log {
		seen[e.Action] = true
	}
	for _, act := range []string{"login.failed", "login.succeeded", "password.changed", "login.throttled"} {
		if !seen[act] {
			t.Errorf("audit log lacks %s", act)
		}
	}
}

func TestAdminKeepsOneAdministrator(t *testing.T) {
	a, _ := accessFixture(t)
	h := a.Routes()
	patch := func(path, body string) int {
		r := httptest.NewRequest("PATCH", path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok-admin"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := patch("/api/admin/users/1", `{"admin":false}`); code != 409 {
		t.Errorf("demoting the only admin: %d", code)
	}
	if code := patch("/api/admin/users/1", `{"active":false}`); code != 409 {
		t.Errorf("deactivating the only admin: %d", code)
	}
	if code := patch("/api/admin/users/2", `{"admin":true}`); code != 200 {
		t.Errorf("promoting a member: %d", code)
	}
	if code := patch("/api/admin/users/1", `{"admin":false}`); code != 200 {
		t.Errorf("demoting one of two admins: %d", code)
	}
	// User 1 is no longer an admin, so their session cannot do this at all.
	if code := patch("/api/admin/users/2", `{"active":false}`); code != 403 {
		t.Errorf("a demoted admin still reached the admin API: %d", code)
	}
}
