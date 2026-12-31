package internal

// The admin page's AI settings, and the planner's link to them.

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"workout-tracker/internal/ai"
)

// ResolveAI is the planner client's Resolve hook: the attempts for a route,
// for the athlete the call is attributed to, after the spend check.
func (a *API) ResolveAI(c Call, route string) (any, error) {
	if a.AI == nil {
		return nil, ai.ErrNotConfigured
	}
	if route == "test" {
		return nil, errors.New("test calls go through Test")
	}
	ctx := context.Background()
	specs, err := a.AI.Attempts(ctx, route)
	if err != nil {
		return nil, err
	}
	if uid := c.UserID; uid != 0 {
		if err := a.AI.CheckSpend(ctx, uid); errors.Is(err, ai.ErrOverLimit) {
			// Local models are free: the limit stops only the paid attempts.
			specs = slices.DeleteFunc(specs, func(s ai.Spec) bool { return s.Kind != ai.KindOllama })
			if len(specs) == 0 {
				log.Printf("ai: user %d is over this month's limit; %s uses the built-in planner", uid, route)
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
	}
	return map[string]any{"attempts": specs}, nil
}

// fillCost is roughly what writing that many weeks will cost: nothing when a
// local model, or no model, writes them.
func (a *API) fillCost(weeks int) float64 {
	if a.AI == nil {
		return 0
	}
	specs, err := a.AI.Attempts(context.Background(), "week")
	if err != nil || specs[0].Kind == ai.KindOllama {
		return 0
	}
	return EstimateFillCost(weeks)
}

func (a *API) aiReady(w http.ResponseWriter) bool {
	if a.AI == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "AI settings need the database (not available in the demo)"})
		return false
	}
	return true
}

func (a *API) aiFail(w http.ResponseWriter, what string, err error) {
	log.Printf("ai admin: %s: %v", what, err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
}

type routeView struct {
	ai.Route
	Default     ai.RouteDefaults `json:"default"` // on a cloud provider
	LocalModel  string           `json:"local_model"`
	Description string           `json:"description"`
	// What actually runs now, without keys.
	Effective []string `json:"effective"`
	Problem   string   `json:"problem,omitempty"`
}

type userLimitView struct {
	UserID int `json:"user_id"`
	ai.Usage
}

func (a *API) aiSettings(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	ctx := r.Context()
	providers, err := a.AI.Providers(ctx)
	if err != nil {
		a.aiFail(w, "providers", err)
		return
	}
	var routes []routeView
	for _, name := range ai.RouteNames() {
		def := ai.Routes[name]
		rv := routeView{Route: ai.Route{Route: name}, Default: def, Description: def.Description}
		rv.LocalModel, _ = ai.DefaultsFor(name, ai.KindOllama)
		if stored, err := a.AI.StoredRoute(ctx, name); err != nil {
			a.aiFail(w, "routes", err)
			return
		} else if stored != nil {
			rv.Route = *stored
		}
		if specs, err := a.AI.Attempts(ctx, name); err != nil {
			rv.Problem = err.Error()
		} else {
			for _, s := range specs {
				rv.Effective = append(rv.Effective, s.ProviderName+": "+s.Model+" ("+or(s.Effort, "default")+")")
			}
		}
		routes = append(routes, rv)
	}
	def, err := a.AI.DefaultLimitCents(ctx)
	if err != nil {
		a.aiFail(w, "limits", err)
		return
	}
	var users []userLimitView
	for _, u := range a.S.Users() {
		usage, err := a.AI.MonthUsage(ctx, u.ID)
		if err != nil {
			a.aiFail(w, "usage", err)
			return
		}
		users = append(users, userLimitView{UserID: u.ID, Usage: usage})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":           providers,
		"routes":              routes,
		"default_limit_cents": def,
		"users":               users,
		"local_default":       map[string]string{"model": ai.LocalModel, "effort": ai.LocalEffort},
		"keys_can_be_saved":   a.AI.Keys.Configured(),
		"environment_key":     os.Getenv("ANTHROPIC_API_KEY") != "",
		"kinds":               []string{ai.KindAnthropic, ai.KindGoogle, ai.KindOpenAI, ai.KindOllama},
		// Ollama calls go through model-hub's GPU queue (MODELHUB_URL).
		"model_hub": a.AI.Hub != nil,
	})
}

func or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

type providerBody struct {
	Name    *string `json:"name"`
	Kind    string  `json:"kind"`
	BaseURL *string `json:"base_url"`
	APIKey  *string `json:"api_key"`
}

func (a *API) checkProvider(ctx context.Context, w http.ResponseWriter, in *ai.ProviderInput) bool {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Name: 1-64 characters"})
		return false
	}
	if !ai.ValidKind(in.Kind) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown provider kind"})
		return false
	}
	u, err := ai.CheckBaseURL(ctx, in.Kind, strings.TrimSpace(in.BaseURL))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Base URL: " + err.Error()})
		return false
	}
	in.BaseURL = u
	if in.APIKey != nil {
		k := strings.TrimSpace(*in.APIKey)
		if len(k) > 512 || strings.ContainsAny(k, " \t\r\n") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That does not look like an API key"})
			return false
		}
		in.APIKey = &k
		if k != "" && !a.AI.Keys.Configured() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "Keys cannot be saved: WT_MASTER_KEYS is not set"})
			return false
		}
	}
	return true
}

func (a *API) saveProviderErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ai.ErrNameTaken):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, sql.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such provider"})
	default:
		a.aiFail(w, "save provider", err)
	}
}

func (a *API) aiCreateProvider(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	var b providerBody
	if !readBody(r, &b) || b.Name == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	in := ai.ProviderInput{Name: *b.Name, Kind: b.Kind, APIKey: b.APIKey}
	if b.BaseURL != nil {
		in.BaseURL = *b.BaseURL
	}
	if !a.checkProvider(r.Context(), w, &in) {
		return
	}
	id, err := a.AI.SaveProvider(r.Context(), 0, in)
	if err != nil {
		a.saveProviderErr(w, err)
		return
	}
	a.audit(r, "ai.provider_created", "ai_provider", strconv.Itoa(id),
		map[string]any{"name": in.Name, "kind": in.Kind, "key_set": in.APIKey != nil && *in.APIKey != ""})
	p, _ := a.AI.Provider(r.Context(), id)
	writeJSON(w, http.StatusCreated, p)
}

func (a *API) pathProvider(w http.ResponseWriter, r *http.Request) (ai.Provider, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err == nil {
		p, err := a.AI.Provider(r.Context(), id)
		if err == nil {
			return p, true
		}
		if !errors.Is(err, sql.ErrNoRows) {
			a.aiFail(w, "load provider", err)
			return p, false
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such provider"})
	return ai.Provider{}, false
}

func (a *API) aiUpdateProvider(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	p, ok := a.pathProvider(w, r)
	if !ok {
		return
	}
	var b providerBody
	if !readBody(r, &b) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	in := ai.ProviderInput{Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, APIKey: b.APIKey}
	if b.Name != nil {
		in.Name = *b.Name
	}
	if b.BaseURL != nil {
		in.BaseURL = *b.BaseURL
	}
	if !a.checkProvider(r.Context(), w, &in) {
		return
	}
	if _, err := a.AI.SaveProvider(r.Context(), p.ID, in); err != nil {
		a.saveProviderErr(w, err)
		return
	}
	detail := map[string]any{"name": in.Name}
	if in.APIKey != nil {
		detail["key_changed"] = true
	}
	a.audit(r, "ai.provider_updated", "ai_provider", strconv.Itoa(p.ID), detail)
	p, _ = a.AI.Provider(r.Context(), p.ID)
	writeJSON(w, http.StatusOK, p)
}

func (a *API) aiDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	p, ok := a.pathProvider(w, r)
	if !ok {
		return
	}
	if err := a.AI.DeleteProvider(r.Context(), p.ID); err != nil {
		a.saveProviderErr(w, err)
		return
	}
	a.audit(r, "ai.provider_deleted", "ai_provider", strconv.Itoa(p.ID), map[string]any{"name": p.Name})
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) aiTestProvider(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	p, ok := a.pathProvider(w, r)
	if !ok {
		return
	}
	var in struct {
		Model string `json:"model"`
	}
	if !readBody(r, &in) || !ai.ValidModel(in.Model) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Name a model to test with"})
		return
	}
	if a.Planner == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "The planner service is not configured"})
		return
	}
	spec, err := a.AI.SpecForTest(r.Context(), p.ID, in.Model)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Billed to the admin who pressed the button.
	out, err := a.Planner.For(callFor(r, caller(r).ID)).Test(map[string]any{"attempts": []ai.Spec{spec}})
	a.audit(r, "ai.provider_tested", "ai_provider", strconv.Itoa(p.ID), map[string]any{"model": in.Model, "ok": err == nil})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "model": out["model"],
		"latency_ms": out["latency_ms"]})
}

func (a *API) aiSaveRoute(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	name := r.PathValue("route")
	if _, ok := ai.Routes[name]; !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such route"})
		return
	}
	var in ai.Route
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	in.Route = name
	ctx := r.Context()
	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
	for _, m := range []string{in.Model, in.BackupModel} {
		if m != "" && !ai.ValidModel(m) {
			bad("That does not look like a model id")
			return
		}
	}
	if !ai.ValidEffort(in.Effort) || !ai.ValidEffort(in.BackupEffort) {
		bad("Effort: low, medium, high, xhigh or max")
		return
	}
	kind := ai.RouteKind(in.Model)
	for _, id := range []*int{in.ProviderID, in.BackupProvider} {
		if id == nil {
			continue
		}
		p, err := a.AI.Provider(ctx, *id)
		if err != nil {
			bad("No such provider")
			return
		}
		if id == in.ProviderID {
			kind = p.Kind
		}
	}
	if in.BackupProvider != nil && in.BackupModel == "" {
		bad("A backup provider needs a model")
		return
	}
	model, _ := ai.DefaultsFor(name, kind)
	if msg := ai.FallbackProblem(kind, or(in.Model, model), in.Fallback); msg != "" {
		bad(msg)
		return
	}
	if err := a.AI.SaveRoute(ctx, in); err != nil {
		a.aiFail(w, "save route", err)
		return
	}
	a.audit(r, "ai.route_saved", "ai_route", name, map[string]any{
		"provider_id": in.ProviderID, "model": in.Model, "effort": in.Effort, "fallback": in.Fallback,
		"backup_provider_id": in.BackupProvider, "backup_model": in.BackupModel})
	w.WriteHeader(http.StatusNoContent)
}

func readCents(w http.ResponseWriter, r *http.Request, allowClear bool) (int, bool) {
	var in struct {
		Cents *int `json:"cents"`
	}
	if !readBody(r, &in) || in.Cents == nil || *in.Cents > 1_000_000 || (*in.Cents < 0 && !(allowClear && *in.Cents == -1)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cents: 0 to 1000000"})
		return 0, false
	}
	return *in.Cents, true
}

func (a *API) aiSetDefaultLimit(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	c, ok := readCents(w, r, false)
	if !ok {
		return
	}
	if err := a.AI.SetDefaultLimitCents(r.Context(), c); err != nil {
		a.aiFail(w, "default limit", err)
		return
	}
	a.audit(r, "ai.limit_default", "", "", map[string]any{"cents": c})
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) aiSetUserLimit(w http.ResponseWriter, r *http.Request) {
	if !a.aiReady(w) {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || !a.userExists(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such user"})
		return
	}
	c, ok := readCents(w, r, true)
	if !ok {
		return
	}
	if err := a.AI.SetUserLimit(r.Context(), id, c); err != nil {
		a.aiFail(w, "user limit", err)
		return
	}
	a.audit(r, "ai.limit_user", "user", strconv.Itoa(id), map[string]any{"cents": c})
	w.WriteHeader(http.StatusNoContent)
}

// aiUsage is one user's month so far (the household can see each other's).
func (a *API) aiUsage(w http.ResponseWriter, r *http.Request) {
	if a.AI == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	u, err := a.AI.MonthUsage(r.Context(), userID(r))
	if err != nil {
		a.aiFail(w, "usage", err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}
