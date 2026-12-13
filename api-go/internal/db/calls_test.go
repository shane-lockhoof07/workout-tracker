package db

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/ai"
)

// callFixture is an API whose planner service is h, logging to Postgres.
func callFixture(t *testing.T, h http.HandlerFunc) (*internal.API, *Store) {
	t.Helper()
	a, s := aiFixture(t)
	a.Calls = &Calls{DB: s.conn}
	a.AI.Hub = &ai.Hub{URL: "http://hub:8080", Token: "mh_test"}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	a.Planner = internal.NewPlannerClient(srv.URL)
	a.Planner.Resolve, a.Planner.OnUsage, a.Planner.OnCall = a.ResolveAI, a.RecordPlannerUsage, a.RecordCalls
	return a, s
}

func logged(t *testing.T, a *internal.API, f internal.CallFilter) []internal.ModelCall {
	t.Helper()
	if f.Limit == 0 {
		f.Limit = 100
	}
	got, err := a.Calls.Calls(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEveryAttemptIsLogged(t *testing.T) {
	a, _ := callFixture(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"name":"B","provider":"ollama","model":"gemma4:26b","call_log":{
			"system":"rules","prompt":"brief","schema":"{}","attempts":[
			{"provider":"ollama","model":"gemma4:26b","ok":false,"error":"truncated","response":"{\"na\u0000","max_tokens":2000},
			{"provider":"ollama","model":"gemma4:26b","ok":true,"response":"{\"name\":\"B\"}","max_tokens":4000,"output_tokens":9}]}}`)
	})
	c := internal.NewCall(2)
	if d, err := a.Planner.For(c).DesignBlock(map[string]any{}); err != nil || d.Name != "B" {
		t.Fatalf("the answer was lost: %+v %v", d, err)
	}
	got := logged(t, a, internal.CallFilter{Trace: c.Trace})
	if len(got) != 2 || got[0].Status != internal.CallOK || got[1].Status != internal.CallFailed ||
		got[0].UserID != 2 || got[0].Route != "block" || got[0].Attempt != 2 {
		t.Fatalf("logged %+v", got)
	}
	if got[0].Prompt != "" || got[0].Response != "" {
		t.Error("a list must not carry prompts or replies")
	}
	full, ok, err := a.Calls.Call(context.Background(), got[1].ID)
	if err != nil || !ok || full.System != "rules" || full.Prompt != "brief" ||
		full.Response != `{"na` || full.Error != "truncated" || len(full.PromptHash) != 64 {
		t.Errorf("full call: %+v %v", full, err)
	}
}

func TestFailuresAreLogged(t *testing.T) {
	reply := func(w http.ResponseWriter) {
		w.WriteHeader(503)
		io.WriteString(w, `{"detail":"block design unavailable: boom","call_log":{"system":"s","prompt":"p","schema":"{}",
			"attempts":[{"provider":"ollama","model":"m","ok":false,"error":"boom","response":"not json"}]}}`)
	}
	a, _ := callFixture(t, func(w http.ResponseWriter, r *http.Request) { reply(w) })
	ctx := context.Background()
	last := func() internal.ModelCall {
		c, _, err := a.Calls.Call(ctx, logged(t, a, internal.CallFilter{Limit: 1})[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	design := func() error {
		_, err := a.Planner.For(internal.NewCall(1)).DesignBlock(map[string]any{"hours": 7})
		return err
	}

	if err := design(); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error: %v", err)
	}
	if c := last(); c.Status != internal.CallFailed || c.Response != "not json" || c.Attempt != 1 {
		t.Errorf("attempts of a failed request: %+v", c)
	}

	// The service answered without a log, as when it crashed: the request is
	// kept, and the tokens sent beside it are not.
	reply = func(w http.ResponseWriter) { w.WriteHeader(500) }
	design()
	if c := last(); c.Status != internal.CallFailed || c.Attempt != 0 || !strings.Contains(c.Prompt, "hours") ||
		strings.Contains(c.Prompt, "mh_test") {
		t.Errorf("no log sent: %+v", c)
	}

	// Never sent: nothing is set up.
	a.AI.Hub = nil
	t.Setenv("ANTHROPIC_API_KEY", "")
	design()
	if c := last(); c.Status != internal.CallSkipped || c.Prompt != "" {
		t.Errorf("not configured: %+v", c)
	}
}

// Two people's calls in flight together stay their own. The user was once one
// value on the API, and the later request took both.
func TestOverlappingCallsKeepTheirUser(t *testing.T) {
	var both sync.WaitGroup
	both.Add(2)
	a, s := callFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Brief struct{ Who int } }
		json.NewDecoder(r.Body).Decode(&in)
		both.Done()
		both.Wait() // both are in flight before either is answered
		fmt.Fprintf(w, `{"provider":"ollama","model":"m%d"}`, in.Brief.Who)
	})
	var done sync.WaitGroup
	for _, uid := range []int{1, 2} {
		done.Add(1)
		go func() {
			defer done.Done()
			a.Planner.For(internal.NewCall(uid)).DesignBlock(map[string]any{"who": uid})
		}()
	}
	done.Wait()
	for _, uid := range []int{1, 2} {
		want := fmt.Sprintf("m%d", uid)
		if got := logged(t, a, internal.CallFilter{UserID: uid}); len(got) != 1 || got[0].Model != want {
			t.Errorf("user %d's calls: %+v", uid, got)
		}
		if got := s.Usage(uid, 0); len(got) != 1 || got[0].Model != want {
			t.Errorf("user %d's usage: %+v", uid, got)
		}
	}
}

func TestCallsAreKept180DaysUnlessPinned(t *testing.T) {
	_, s := aiFixture(t)
	ctx := context.Background()
	calls := &Calls{DB: s.conn}
	for _, sys := range []string{"old", "pinned", "recent"} {
		if err := calls.SaveCalls(ctx, []internal.ModelCall{{UserID: 1, Route: "week",
			Status: internal.CallOK, System: sys, PromptHash: sys}}); err != nil {
			t.Fatal(err)
		}
	}
	age := func(hash string, days int) {
		s.conn.Exec(`UPDATE model_calls SET created_at = now() - make_interval(days => $2) WHERE prompt_hash = $1`, hash, days)
		s.conn.Exec(`UPDATE model_prompts SET last_used_at = now() - make_interval(days => $2) WHERE hash = $1`, hash, days)
	}
	age("old", 181)
	age("pinned", 181)
	age("recent", 179)
	if _, err := s.conn.Exec(`UPDATE model_calls SET pinned = TRUE WHERE prompt_hash = 'pinned'`); err != nil {
		t.Fatal(err)
	}
	if n, err := calls.PruneCalls(ctx, time.Now().Add(-internal.CallRetention)); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	for _, table := range []string{"model_calls", "model_prompts"} {
		var left int
		s.conn.QueryRow(`SELECT count(*) FROM ` + table).Scan(&left)
		if left != 2 {
			t.Errorf("%s: %d left, want the pinned and the recent", table, left)
		}
	}
}

func TestCallLogAPI(t *testing.T) {
	a, s := callFixture(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"provider":"ollama","model":"m"}`)
	})
	h := a.Routes()
	do := func(tok, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: a.Auth.CookieName, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	a.Planner.For(internal.NewCall(2)).DesignBlock(map[string]any{})
	id := logged(t, a, internal.CallFilter{})[0].ID
	one := fmt.Sprintf("/api/admin/ai/calls/%d", id)

	if w := do("tok-member", "GET", one, ""); w.Code != 403 {
		t.Errorf("a member read a call: %d", w.Code)
	}
	if w := do("tok-admin", "GET", "/api/admin/ai/calls?user=2&status=ok&route=block", ""); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"route":"block"`) {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	if w := do("tok-admin", "GET", "/api/admin/ai/calls?user=x", ""); w.Code != 400 {
		t.Errorf("bad filter: %d", w.Code)
	}
	if w := do("tok-admin", "GET", one, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"prompt"`) {
		t.Errorf("one: %d %s", w.Code, w.Body)
	}
	if w := do("tok-admin", "PUT", one+"/pin", `{"pinned":true}`); w.Code != 204 {
		t.Errorf("pin: %d %s", w.Code, w.Body)
	}
	if w := do("tok-admin", "GET", "/api/admin/ai/calls/999999", ""); w.Code != 404 {
		t.Errorf("missing: %d", w.Code)
	}
	var pinned bool
	var audits int
	s.conn.QueryRow(`SELECT pinned FROM model_calls WHERE id = $1`, id).Scan(&pinned)
	s.conn.QueryRow(`SELECT count(*) FROM audit_log WHERE action IN ('ai.call_read', 'ai.call_pinned')`).Scan(&audits)
	if !pinned || audits != 2 {
		t.Errorf("pinned %v, %d audit rows", pinned, audits)
	}
}

// Everything a job's request leads to is logged under the job's id.
func TestAJobsCallsCarryItsID(t *testing.T) {
	a, _ := callFixture(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	a.Jobs = internal.NewJobRunner(nil)
	a.SplitWeeks = true
	r := httptest.NewRequest("POST", "/api/plan/week?async=1", strings.NewReader(`{"mode":"propose"}`))
	r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
	r.AddCookie(&http.Cookie{Name: a.Auth.CookieName, Value: "tok-member"})
	w := httptest.NewRecorder()
	a.Routes().ServeHTTP(w, r)
	var job internal.AIJob
	if json.Unmarshal(w.Body.Bytes(), &job); job.ID == "" {
		t.Fatalf("no job: %d %s", w.Code, w.Body)
	}
	for i := 0; i < 200; i++ {
		if j, _ := a.Jobs.Get(2, job.ID); j.Status != internal.JobRunning {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	all, mine := logged(t, a, internal.CallFilter{}), logged(t, a, internal.CallFilter{Trace: job.ID, UserID: 2})
	if len(mine) == 0 || len(mine) != len(all) {
		t.Errorf("%d of %d calls carry the job's id", len(mine), len(all))
	}
}
