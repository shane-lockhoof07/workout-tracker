package db

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"workout-tracker/internal"
	"workout-tracker/internal/ai"
	"workout-tracker/internal/crypto"
)

const fakeKey = "sk-ant-api-test-key-000000000000wxyz" // gitleaks:allow (fake)

func aiFixture(t *testing.T) (*internal.API, *Store) {
	t.Helper()
	a, s := accessFixture(t)
	keys, err := crypto.Parse("1:" + crypto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	a.AI = &ai.Store{DB: s.conn, Keys: keys}
	return a, s
}

func TestAttemptsResolve(t *testing.T) {
	a, s := aiFixture(t)
	ctx := context.Background()
	t.Setenv("ANTHROPIC_API_KEY", "")

	if _, err := a.AI.Attempts(ctx, "week"); !errors.Is(err, ai.ErrNotConfigured) {
		t.Fatalf("nothing configured: %v", err)
	}
	if _, err := a.AI.Attempts(ctx, "nonsense"); !errors.Is(err, ai.ErrNoSuchRoute) {
		t.Fatalf("unknown route: %v", err)
	}

	// The environment key alone is not a choice to pay.
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890") // gitleaks:allow (test value)
	if specs, err := a.AI.Attempts(ctx, "assessment"); !errors.Is(err, ai.ErrNotConfigured) {
		t.Fatalf("the key was used without being chosen: %+v %v", specs, err)
	}
	// Naming a Claude model is.
	if err := a.AI.SaveRoute(ctx, ai.Route{Route: "assessment", Model: "claude-opus-5-5"}); err != nil {
		t.Fatal(err)
	}
	specs, err := a.AI.Attempts(ctx, "assessment")
	if err != nil || len(specs) != 1 || specs[0].Model != "claude-opus-5-5" || specs[0].Effort != "high" ||
		specs[0].Source != "environment" {
		t.Fatalf("env attempts: %+v %v", specs, err)
	}

	// A saved provider wins, and the key is only stored sealed.
	key := fakeKey
	pid, err := a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "Anthropic", Kind: ai.KindAnthropic, APIKey: &key})
	if err != nil {
		t.Fatal(err)
	}
	var sealed, last4 string
	s.conn.QueryRow(`SELECT api_key_ciphertext, key_last4 FROM ai_providers WHERE id = $1`, pid).Scan(&sealed, &last4)
	if strings.Contains(sealed, fakeKey) || last4 != "wxyz" || !strings.HasPrefix(sealed, "v1.") {
		t.Fatalf("stored key: %q last4 %q", sealed, last4)
	}
	backupKey := "AIza-test-backup-key-1234"
	bid, _ := a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "Gemini", Kind: ai.KindGoogle, APIKey: &backupKey})
	if err := a.AI.SaveRoute(ctx, ai.Route{Route: "week", ProviderID: &pid, Effort: "medium",
		BackupProvider: &bid, BackupModel: "gemini-3.5-flash"}); err != nil {
		t.Fatal(err)
	}
	specs, err = a.AI.Attempts(ctx, "week")
	if err != nil || len(specs) != 2 {
		t.Fatalf("db attempts: %+v %v", specs, err)
	}
	if specs[0].APIKey != fakeKey || specs[0].Model != "claude-sonnet-5-5" || specs[0].Effort != "medium" ||
		specs[0].Source != "database" || specs[1].Kind != ai.KindGoogle || specs[1].APIKey != backupKey {
		t.Fatalf("db attempts: %+v", specs)
	}
	// A spec never prints its key.
	if strings.Contains(specs[0].String(), fakeKey) {
		t.Error("Spec.String shows the key")
	}

	// A ciphertext copied to another row does not open there.
	s.conn.Exec(`UPDATE ai_providers SET api_key_ciphertext = $1 WHERE id = $2`, sealed, bid)
	if _, err := a.AI.Attempts(ctx, "week"); err != nil {
		t.Fatalf("the backup failing must not block the primary: %v", err)
	}
	if got, _ := a.AI.Attempts(ctx, "week"); len(got) != 1 {
		t.Errorf("a backup whose key does not open was still used: %+v", got)
	}
}

func TestSpendLimitStopsCalls(t *testing.T) {
	a, s := aiFixture(t)
	ctx := context.Background()
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890") // gitleaks:allow (test value)

	var calls int
	var mu sync.Mutex
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"summary":"x","provider":"anthropic","model":"claude-opus-5-5","input_tokens":100000,"output_tokens":50000}`)
	}))
	defer worker.Close()
	a.Planner = internal.NewPlannerClient(worker.URL)
	a.Planner.OnUsage = a.RecordPlannerUsage
	a.Planner.Resolve = a.ResolveAI

	if err := a.AI.SaveRoute(ctx, ai.Route{Route: "block", Model: "claude-opus-5-5"}); err != nil {
		t.Fatal(err)
	}
	if err := a.AI.SetUserLimit(ctx, 2, 100); err != nil { // $1
		t.Fatal(err)
	}
	// One call: 100k in at $4 + 50k out at $20 = $1.40, priced in Go.
	if _, err := a.Planner.For(internal.NewCall(2)).DesignBlock(map[string]any{}); err != nil {
		t.Fatalf("first call: %v", err)
	}
	spent, _ := a.AI.SpentUSD(ctx, 2)
	if spent < 1.39 || spent > 1.41 {
		t.Errorf("spent %.4f, want 1.40", spent)
	}
	// Over the limit now: the next call never reaches the worker.
	if _, err := a.Planner.For(internal.NewCall(2)).DesignBlock(map[string]any{}); !errors.Is(err, ai.ErrOverLimit) {
		t.Fatalf("over the limit: %v", err)
	}
	// A local model is free, so the limit does not stop it.
	a.AI.Hub = &ai.Hub{URL: "http://hub:8080", Token: "mh_test"}
	if got, err := a.ResolveAI(internal.Call{UserID: 2}, "week"); err != nil {
		t.Errorf("local over the limit: %v", err)
	} else if specs := got.(map[string]any)["attempts"].([]ai.Spec); len(specs) != 1 || specs[0].Kind != ai.KindOllama {
		t.Errorf("local over the limit: %+v", specs)
	}
	a.AI.Hub = nil
	// Another user is unaffected.
	if _, err := a.Planner.For(internal.NewCall(1)).DesignBlock(map[string]any{}); err != nil {
		t.Fatalf("user 1: %v", err)
	}
	if calls != 2 {
		t.Errorf("worker saw %d calls, want 2", calls)
	}
	var n int
	s.conn.QueryRow(`SELECT count(*) FROM model_usage WHERE user_id = 2`).Scan(&n)
	if n != 1 {
		t.Errorf("model_usage rows for user 2: %d", n)
	}
}

func TestWorkerReceivesTheAttempts(t *testing.T) {
	a, _ := aiFixture(t)
	ctx := context.Background()
	t.Setenv("ANTHROPIC_API_KEY", "")
	key := fakeKey
	pid, _ := a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "A", Kind: ai.KindAnthropic, APIKey: &key})
	a.AI.SaveRoute(ctx, ai.Route{Route: "week", ProviderID: &pid, Fallback: "off"})

	var got map[string]any
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"sessions":[],"provider":"anthropic","model":"claude-sonnet-5-5"}`)
	}))
	defer worker.Close()
	a.Planner = internal.NewPlannerClient(worker.URL)
	a.Planner.Resolve = a.ResolveAI
	a.Planner.For(internal.NewCall(1)).GenerateWeek(internal.WeekBrief{})

	attempts := got["ai"].(map[string]any)["attempts"].([]any)
	first := attempts[0].(map[string]any)
	if len(attempts) != 1 || first["kind"] != "anthropic" || first["model"] != "claude-sonnet-5-5" ||
		first["api_key"] != fakeKey || first["fallback"] != "off" || first["effort"] != "high" {
		t.Fatalf("worker got %v", got["ai"])
	}
	if _, leaked := first["ProviderName"]; leaked {
		t.Error("internal fields reached the worker")
	}
	if _, ok := got["brief"]; !ok {
		t.Error("the route's own body was lost")
	}
}

func TestAdminAIAPI(t *testing.T) {
	a, _ := aiFixture(t)
	h := a.Routes()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(internal.CSRFHeader, internal.CSRFValue)
		r.AddCookie(&http.Cookie{Name: "wt_session", Value: "tok-admin"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := do("POST", "/api/admin/ai/providers", `{"name":"Anthropic","kind":"anthropic","api_key":"`+fakeKey+`"}`)
	if w.Code != 201 || strings.Contains(w.Body.String(), fakeKey) || !strings.Contains(w.Body.String(), `"key_last4":"wxyz"`) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/admin/ai/providers", `{"name":"Anthropic","kind":"anthropic"}`); w.Code != 409 {
		t.Errorf("duplicate name: %d", w.Code)
	}
	if w := do("POST", "/api/admin/ai/providers", `{"name":"Local","kind":"openai_compatible","base_url":"http://192.168.1.5:11434/v1"}`); w.Code != 400 {
		t.Errorf("a private http base URL without OUTBOUND_ALLOW_HOSTS: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/admin/ai/providers", `{"name":"X","kind":"mystery"}`); w.Code != 400 {
		t.Errorf("unknown kind: %d", w.Code)
	}
	w = do("GET", "/api/admin/ai", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), fakeKey) || strings.Contains(w.Body.String(), "v1.") {
		t.Fatalf("settings leak or fail: %d %s", w.Code, w.Body)
	}
	if w := do("PUT", "/api/admin/ai/routes/week", `{"model":"claude-haiku-5-5","fallback":"default"}`); w.Code != 204 {
		t.Errorf("a valid route: %d %s", w.Code, w.Body)
	}
	if w := do("PUT", "/api/admin/ai/routes/week", `{"model":"claude-haiku-5-5","fallback":"claude-opus-5"}`); w.Code != 400 {
		t.Errorf("a refusal fallback on a model without one: %d", w.Code)
	}
	if w := do("PUT", "/api/admin/ai/routes/week", `{"effort":"extreme"}`); w.Code != 400 {
		t.Errorf("a bad effort: %d", w.Code)
	}
	if w := do("PUT", "/api/admin/ai/routes/nope", `{}`); w.Code != 404 {
		t.Errorf("unknown route: %d", w.Code)
	}
	if w := do("PUT", "/api/admin/ai/limits/users/2", `{"cents":-5}`); w.Code != 400 {
		t.Errorf("negative limit: %d", w.Code)
	}
	if w := do("PUT", "/api/admin/ai/limits/users/2", `{"cents":-1}`); w.Code != 204 {
		t.Errorf("clearing a limit: %d", w.Code)
	}
	log, _ := a.Auth.Store.AuditLog(context.Background(), 50)
	b, _ := json.Marshal(log)
	if strings.Contains(string(b), fakeKey) {
		t.Error("the audit log holds the key")
	}
	if !strings.Contains(string(b), "ai.provider_created") || !strings.Contains(string(b), "ai.route_saved") {
		t.Errorf("audit log: %s", b)
	}
	_ = time.Now
}

// Nobody chose anything: every route runs locally, even with a paid key around.
func TestEveryRouteDefaultsToALocalModel(t *testing.T) {
	a, _ := aiFixture(t)
	ctx := context.Background()
	t.Setenv("ANTHROPIC_API_KEY", "env-key-1234567890") // gitleaks:allow (test value)
	key := fakeKey
	a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "Anthropic", Kind: ai.KindAnthropic, APIKey: &key})
	check := func(how string, hub bool) {
		t.Helper()
		for _, route := range ai.RouteNames() {
			specs, err := a.AI.Attempts(ctx, route)
			model := ai.LocalModel
			if route == "meal" {
				model = "qwen3.5:4b" // a quick question, so a quick model
			}
			if err != nil || len(specs) != 1 || specs[0].Kind != ai.KindOllama || specs[0].Model != model ||
				specs[0].Effort != ai.LocalEffort || specs[0].APIKey != "" || (specs[0].Hub != nil) != hub {
				t.Errorf("%s, %s: %+v %v", how, route, specs, err)
			}
		}
	}
	a.AI.Hub = &ai.Hub{URL: "http://hub:8080", Token: "mh_test"}
	check("model-hub", true)
	a.AI.Hub = nil
	pid, err := a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "GPU", Kind: ai.KindOllama})
	if err != nil {
		t.Fatal(err)
	}
	check("an Ollama provider", false)
	// Chosen outright with no model named, it is still a local model's name.
	a.AI.SaveRoute(ctx, ai.Route{Route: "week", ProviderID: &pid})
	check("chosen", false)
}

// An Ollama provider needs no key, and with model-hub set up its calls carry
// the queue's address and token; cloud providers' calls do not.
func TestOllamaGoesThroughModelHub(t *testing.T) {
	a, _ := aiFixture(t)
	ctx := context.Background()
	t.Setenv("ANTHROPIC_API_KEY", "")
	pid, err := a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "GPU", Kind: ai.KindOllama})
	if err != nil {
		t.Fatalf("an ollama provider with no key or URL: %v", err)
	}
	key := fakeKey
	bid, _ := a.AI.SaveProvider(ctx, 0, ai.ProviderInput{Name: "Anthropic", Kind: ai.KindAnthropic, APIKey: &key})
	for _, route := range []string{"week", "assessment"} {
		if err := a.AI.SaveRoute(ctx, ai.Route{Route: route, ProviderID: &pid, Model: "qwen3.5:9b",
			Effort: "none", BackupProvider: &bid, BackupModel: "claude-haiku-5-5"}); err != nil {
			t.Fatal(err)
		}
	}

	specs, err := a.AI.Attempts(ctx, "week")
	if err != nil || len(specs) != 2 || specs[0].Kind != ai.KindOllama || specs[0].Hub != nil {
		t.Fatalf("without model-hub, no hub: %+v %v", specs, err)
	}

	a.AI.Hub = &ai.Hub{URL: "http://hub:8080", Token: "mh_test"}
	specs, _ = a.AI.Attempts(ctx, "week")
	if specs[0].Hub == nil || specs[0].Hub.Token != "mh_test" || specs[0].Hub.Priority != "interactive" {
		t.Errorf("week through model-hub, interactive: %+v", specs[0].Hub)
	}
	if specs[1].Hub != nil {
		t.Error("a cloud backup must not go to model-hub")
	}
	specs, _ = a.AI.Attempts(ctx, "assessment")
	if specs[0].Hub == nil || specs[0].Hub.Priority != "bulk" {
		t.Errorf("the weekly assessment queues as bulk: %+v", specs[0].Hub)
	}
}
