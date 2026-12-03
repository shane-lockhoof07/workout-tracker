package db

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workout-tracker/internal"
)

func TestDeviceTokensEndToEnd(t *testing.T) {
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
	w := do("POST", "/api/devices", `{"name":"Coaster"}`, "tok-member")
	var created struct {
		ID    int    `json:"id"`
		Token string `json:"token"`
	}
	json.Unmarshal(w.Body.Bytes(), &created)
	if w.Code != 201 || !strings.HasPrefix(created.Token, internal.DeviceTokenPrefix) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if do("POST", "/api/devices?user=1", `{"name":"x"}`, "tok-member").Code != 403 {
		t.Error("a member created a device for someone else")
	}
	if w := do("GET", "/api/devices", "", "tok-member"); w.Code != 200 || strings.Contains(w.Body.String(), created.Token) {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	var stored string
	s.conn.QueryRow(`SELECT token_hash FROM devices WHERE id = $1`, created.ID).Scan(&stored)
	if stored == created.Token || stored == "" {
		t.Error("the raw token is stored")
	}

	intake := func(tok, body string) int {
		r := httptest.NewRequest("POST", "/api/intake", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		a.IntakeHandler().ServeHTTP(w, r)
		return w.Code
	}
	body := `{"session_id":"s1","kind":"water","total_ml":250,"clock_synced":true,"ended_at":"2026-11-30T15:00:00Z"}`
	if code := intake(created.Token, body); code != 201 {
		t.Fatalf("intake: %d", code)
	}
	var owner int
	s.conn.QueryRow(`SELECT user_id FROM fluid_intake WHERE session_id = 's1'`).Scan(&owner)
	if owner != 2 {
		t.Errorf("logged for user %d, want the device's owner 2", owner)
	}
	if code := intake(created.Token, strings.Replace(body, `"s1"`, `"s2","user_id":1`, 1)); code != 403 {
		t.Errorf("a payload naming another user: %d", code)
	}

	if do("DELETE", "/api/devices/"+itoa(created.ID)+"?user=1", "", "tok-member").Code != 403 {
		t.Error("a member deleted through someone else's user")
	}
	if w := do("DELETE", "/api/devices/"+itoa(created.ID), "", "tok-member"); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	if code := intake(created.Token, strings.Replace(body, `"s1"`, `"s3"`, 1)); code != 401 {
		t.Errorf("a deleted device still posts: %d", code)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
