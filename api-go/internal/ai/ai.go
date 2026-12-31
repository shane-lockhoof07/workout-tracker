// Package ai decides which provider and model answer each planner route,
// keeps the keys (encrypted), and enforces monthly spend limits.
//
// Call sites name a route ("week", "assessment"), never a model. Settings come
// from the database (the admin page), else a local model: through model-hub, or
// an Ollama provider added in the admin page. Nothing paid runs unless an
// admin chose it for that route. With no local model either, the app uses its
// deterministic planner, which is less good but never broken.
//
// The planner worker is stateless: for every call the API sends it the
// ordered attempts (the route's provider, then its backup), key included,
// over the cluster network only.
package ai

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"workout-tracker/internal/crypto"
	"workout-tracker/internal/netguard"
)

const (
	KindAnthropic = "anthropic"
	KindGoogle    = "google"
	KindOpenAI    = "openai_compatible"
	// KindOllama is a model on Ollama, called through its native API, which
	// (unlike its OpenAI-compatible one) takes a context size per request.
	// With model-hub set up (Hub), the call goes through model-hub's GPU
	// queue instead of to the provider's base URL.
	KindOllama = "ollama"
)

func ValidKind(k string) bool {
	return k == KindAnthropic || k == KindGoogle || k == KindOpenAI || k == KindOllama
}

// ValidEffort: "none" turns a local model's thinking off; for the cloud
// providers it means the same as "".
func ValidEffort(e string) bool {
	return e == "" || e == "none" || e == "low" || e == "medium" || e == "high" || e == "xhigh" || e == "max"
}

// Hub is a model-hub server (the household's GPU queue). Ollama calls go
// through it when it is set: it runs them one at a time, keeps big models to
// their nightly window, wakes the GPU machine and logs each call as a job.
type Hub struct {
	URL   string // e.g. http://api.model-hub.svc.cluster.local:8080
	Token string // an app token: model-hub client-add workout-tracker --role app
}

// HubSpec is how the worker reaches model-hub for one attempt.
type HubSpec struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	Priority string `json:"priority"` // interactive | bulk
}

// interactiveRoutes are the ones someone is waiting on at the screen. The
// rest (the weekly assessment, revisions, predictions) run unattended and
// queue as bulk, behind anyone who is waiting.
var interactiveRoutes = map[string]bool{"week": true, "chat": true, "onboard": true, "block": true, "meal": true}

// Background is added to a route's name by a call nobody is waiting for: the
// same settings, queued as bulk.
const Background = ":background"

// HubPriority is the queue priority for a route.
func HubPriority(route string) string {
	if interactiveRoutes[route] {
		return "interactive"
	}
	return "bulk"
}

// DefaultMonthlyCents is each user's limit when none is set ($10).
const DefaultMonthlyCents = 1000

// Every route's default: a local model, with its thinking off (the plans were
// evaluated that way, and thinking shares the output budget).
const (
	LocalModel  = "gemma4:26b"
	LocalEffort = "none"
)

// LocalModels are the routes with another local model than LocalModel. "meal"
// is a short question from someone holding a phone, so a small fast one: the
// one the meal planner uses for questions while cooking.
var LocalModels = map[string]string{"meal": "qwen3.5:4b"}

// RouteDefaults is a route's built-in model choice on a cloud provider, used
// when an admin gives the route one without naming a model.
type RouteDefaults struct {
	Model, Effort, Description string
}

// DefaultsFor is the model and effort a route uses on a kind of provider.
func DefaultsFor(route, kind string) (model, effort string) {
	if kind == KindOllama {
		return or(LocalModels[route], LocalModel), LocalEffort
	}
	d := Routes[route]
	return d.Model, d.Effort
}

// RouteKind is the kind of provider a route without one runs on: local,
// unless a Claude model was named, which asks for the environment's key.
func RouteKind(model string) string {
	if strings.HasPrefix(model, "claude-") {
		return KindAnthropic
	}
	return KindOllama
}

// Routes are the planner's routes and their cloud models. The strong model where the judgment is
// rare and long-lived; the mid model where the work happens inside an
// envelope the formulas and the block already fixed.
var Routes = map[string]RouteDefaults{
	"assessment": {"claude-opus-5-5", "high", "Weekly readiness judgment, per event."},
	"block":      {"claude-opus-5-5", "high", "Designing a training block (months of direction)."},
	"onboard":    {"claude-opus-5-5", "high", "The first plan and its block, once per athlete."},
	"revision":   {"claude-opus-5-5", "high", "Whether the remaining weeks of a plan should change."},
	"week":       {"claude-sonnet-5-5", "high", "Writing one week of sessions."},
	"chat":       {"claude-sonnet-5-5", "medium", "The replan conversation, per message."},
	"prediction": {"claude-sonnet-5-5", "medium", "Reviewing race predictions, weekly."},
	"meal":       {"claude-haiku-5-5", "low", "Reading what was different about a meal, for the food diary."},
	"adjust":     {"claude-haiku-5-5", "low", "Small adjustments (currently unused)."},
}

// RouteNames in a stable order.
func RouteNames() []string {
	out := make([]string, 0, len(Routes))
	for k := range Routes {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// FallbackModels take Anthropic's server-side refusal fallback.
var FallbackModels = map[string]bool{
	"claude-fable-5-2": true, "claude-fable-5-1": true, "claude-opus-5-5": true,
	"claude-opus-5": true, "claude-sonnet-5-5": true,
}

// FallbackProblem says why a model/fallback pair is invalid, or "".
func FallbackProblem(kind, model, fallback string) string {
	if fallback == "" || fallback == "default" || fallback == "off" {
		return ""
	}
	if kind != KindAnthropic || !FallbackModels[model] {
		return model + " has no refusal fallback; choose Automatic or Off"
	}
	if model == "claude-sonnet-5-5" && fallback != "claude-sonnet-5" {
		return "claude-sonnet-5-5 can only fall back to claude-sonnet-5"
	}
	if fallback == model {
		return "a model cannot fall back to itself"
	}
	return ""
}

// Provider is a configured endpoint. The key is never sent to the browser.
type Provider struct {
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	BaseURL   string    `json:"base_url"`
	HasKey    bool      `json:"has_key"`
	KeyLast4  string    `json:"key_last4"`
	UpdatedAt time.Time `json:"updated_at"`
	sealed    string
}

func keyContext(id int) string { return "ai_provider:" + strconv.Itoa(id) + ":api_key" }

// Route is one route's stored settings ("" / nil = the default).
type Route struct {
	Route          string `json:"route"`
	ProviderID     *int   `json:"provider_id"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	Fallback       string `json:"fallback"`
	BackupProvider *int   `json:"backup_provider_id"`
	BackupModel    string `json:"backup_model"`
	BackupEffort   string `json:"backup_effort"`
}

// Spec is one attempt as the worker needs it, key included. It only ever
// travels API -> worker inside the cluster, and is never logged.
type Spec struct {
	Kind     string `json:"kind"`
	BaseURL  string `json:"base_url,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	// Hub routes an Ollama attempt through model-hub's queue.
	Hub *HubSpec `json:"hub,omitempty"`
	// Not sent:
	ProviderName string `json:"-"`
	Source       string `json:"-"` // database | environment
}

func (s Spec) String() string { return s.Kind + "/" + s.Model }

var (
	ErrNotConfigured = errors.New("no local model is set up; connect model-hub or add an Ollama provider in Admin > AI")
	ErrOverLimit     = errors.New("this month's AI limit is used up")
	ErrNoSuchRoute   = errors.New("unknown AI route")
)

// Store keeps the settings in Postgres.
type Store struct {
	DB   *sql.DB
	Keys *crypto.Keyring
	Now  func() time.Time
	// Hub, when set, carries Ollama calls (see Hub). Nil: they go to the
	// provider's base URL directly.
	Hub *Hub
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ----------------------------------------------------------- providers --

func (s *Store) Providers(ctx context.Context) ([]Provider, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, kind, COALESCE(base_url, ''),
		COALESCE(api_key_ciphertext, ''), COALESCE(key_last4, ''), updated_at FROM ai_providers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		var p Provider
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.sealed, &p.KeyLast4, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.HasKey = p.sealed != ""
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Provider(ctx context.Context, id int) (Provider, error) {
	ps, err := s.Providers(ctx)
	if err != nil {
		return Provider{}, err
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return Provider{}, sql.ErrNoRows
}

// ProviderInput is a create or update. APIKey nil = leave as is; "" = remove.
type ProviderInput struct {
	Name    string
	Kind    string
	BaseURL string
	APIKey  *string
}

// CheckBaseURL validates a provider's URL (the application half of the SSRF
// defence; the worker's NetworkPolicy is the network half).
func CheckBaseURL(ctx context.Context, kind, raw string) (string, error) {
	if raw == "" {
		// OpenAI's own endpoint; for Ollama, model-hub (which knows where
		// the model server is) or the worker's localhost.
		return "", nil
	}
	if kind == KindGoogle {
		return "", errors.New("a Google provider takes no base URL")
	}
	return netguard.Check(ctx, raw)
}

var ErrNameTaken = errors.New("a provider with that name exists")

// SaveProvider creates (id == 0) or updates a provider.
func (s *Store) SaveProvider(ctx context.Context, id int, in ProviderInput) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	if id == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO ai_providers (name, kind, base_url)
			VALUES ($1, $2, NULLIF($3, '')) RETURNING id`, in.Name, in.Kind, in.BaseURL).Scan(&id)
	} else {
		var res sql.Result
		res, err = tx.ExecContext(ctx, `UPDATE ai_providers SET name = $2, base_url = NULLIF($3, ''),
			updated_at = now() WHERE id = $1`, id, in.Name, in.BaseURL)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return 0, sql.ErrNoRows
			}
		}
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return 0, ErrNameTaken
	}
	if err != nil {
		return 0, err
	}
	if in.APIKey != nil {
		var sealed, last4 any
		if *in.APIKey != "" {
			c, err := s.Keys.Seal(keyContext(id), *in.APIKey)
			if err != nil {
				return 0, err
			}
			sealed, last4 = c, crypto.Last4(*in.APIKey)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE ai_providers SET api_key_ciphertext = $2, key_last4 = $3,
			updated_at = now() WHERE id = $1`, id, sealed, last4); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func (s *Store) DeleteProvider(ctx context.Context, id int) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM ai_providers WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) providerKey(p Provider) (string, error) {
	if p.sealed == "" {
		return "", nil
	}
	return s.Keys.Open(keyContext(p.ID), p.sealed)
}

// --------------------------------------------------------------- routes --

func (s *Store) StoredRoute(ctx context.Context, name string) (*Route, error) {
	var r Route
	var pid, bid sql.NullInt64
	var model, effort, fb, bmodel, beffort sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT route, provider_id, model, effort, fallback,
		backup_provider_id, backup_model, backup_effort FROM ai_routes WHERE route = $1`, name).Scan(
		&r.Route, &pid, &model, &effort, &fb, &bid, &bmodel, &beffort)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if pid.Valid {
		v := int(pid.Int64)
		r.ProviderID = &v
	}
	if bid.Valid {
		v := int(bid.Int64)
		r.BackupProvider = &v
	}
	r.Model, r.Effort, r.Fallback = model.String, effort.String, fb.String
	r.BackupModel, r.BackupEffort = bmodel.String, beffort.String
	return &r, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) SaveRoute(ctx context.Context, r Route) error {
	if _, ok := Routes[r.Route]; !ok {
		return ErrNoSuchRoute
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ai_routes (route, provider_id, model, effort, fallback,
		backup_provider_id, backup_model, backup_effort, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (route) DO UPDATE SET provider_id = EXCLUDED.provider_id, model = EXCLUDED.model,
		effort = EXCLUDED.effort, fallback = EXCLUDED.fallback,
		backup_provider_id = EXCLUDED.backup_provider_id, backup_model = EXCLUDED.backup_model,
		backup_effort = EXCLUDED.backup_effort, updated_at = now()`,
		r.Route, r.ProviderID, nullable(r.Model), nullable(r.Effort), nullable(r.Fallback),
		r.BackupProvider, nullable(r.BackupModel), nullable(r.BackupEffort))
	return err
}

// Attempts resolves a route to the ordered specs to try: its provider, then
// its backup. A route with no provider runs locally. ANTHROPIC_API_KEY is used
// only by a route that names a Claude model and no provider.
func (s *Store) Attempts(ctx context.Context, route string) ([]Spec, error) {
	priority := HubPriority(route)
	route = strings.TrimSuffix(route, Background)
	if _, ok := Routes[route]; !ok {
		return nil, ErrNoSuchRoute
	}
	stored, err := s.StoredRoute(ctx, route)
	if err != nil {
		return nil, err
	}
	var model, effort, fallback string
	var pid, bid *int
	var bmodel, beffort string
	if stored != nil {
		model, effort, fallback = stored.Model, stored.Effort, stored.Fallback
		pid, bid, bmodel, beffort = stored.ProviderID, stored.BackupProvider, stored.BackupModel, stored.BackupEffort
	}

	var out []Spec
	if pid != nil {
		spec, err := s.specFor(ctx, *pid, model, effort, fallback)
		if err != nil {
			return nil, err
		}
		out = append(out, spec)
	} else if RouteKind(model) == KindAnthropic {
		if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
			out = append(out, Spec{Kind: KindAnthropic, APIKey: key, Model: model, Effort: effort,
				Fallback: fallback, ProviderName: "Anthropic (environment)", Source: "environment"})
		}
	} else if spec, ok, err := s.local(ctx, model, effort); err != nil {
		return nil, err
	} else if ok {
		out = append(out, spec)
	}
	if bid != nil && bmodel != "" {
		if spec, err := s.specFor(ctx, *bid, bmodel, beffort, ""); err == nil {
			out = append(out, spec)
		}
	}
	if len(out) == 0 {
		return nil, ErrNotConfigured
	}
	for i := range out {
		m, e := DefaultsFor(route, out[i].Kind)
		out[i].Model, out[i].Effort = or(out[i].Model, m), or(out[i].Effort, e)
		if out[i].Kind == KindOllama && s.Hub != nil {
			out[i].Hub = &HubSpec{URL: s.Hub.URL, Token: s.Hub.Token, Priority: priority}
		}
	}
	return out, nil
}

// local is the attempt for a route nobody gave a provider: model-hub when it
// is set up, else the first Ollama provider. ok is false when there is neither.
func (s *Store) local(ctx context.Context, model, effort string) (spec Spec, ok bool, err error) {
	if s.Hub != nil {
		return Spec{Kind: KindOllama, Model: model, Effort: effort,
			ProviderName: "model-hub", Source: "default"}, true, nil
	}
	ps, err := s.Providers(ctx)
	if err != nil {
		return Spec{}, false, err
	}
	for _, p := range ps {
		if p.Kind == KindOllama {
			spec, err := s.specFor(ctx, p.ID, model, effort, "")
			return spec, err == nil, err
		}
	}
	return Spec{}, false, nil
}

func (s *Store) specFor(ctx context.Context, pid int, model, effort, fallback string) (Spec, error) {
	p, err := s.Provider(ctx, pid)
	if err != nil {
		return Spec{}, ErrNotConfigured
	}
	key, err := s.providerKey(p)
	if err != nil {
		return Spec{}, fmt.Errorf("provider %s: %w", p.Name, err)
	}
	if p.Kind != KindOpenAI && p.Kind != KindOllama && key == "" {
		return Spec{}, fmt.Errorf("provider %s has no key", p.Name)
	}
	// Checked again before every call, not only when saved: a host name can
	// resolve somewhere else later (DNS rebinding).
	if p.BaseURL != "" {
		if _, err := netguard.Check(ctx, p.BaseURL); err != nil {
			return Spec{}, fmt.Errorf("provider %s: %w", p.Name, err)
		}
	}
	return Spec{Kind: p.Kind, BaseURL: p.BaseURL, APIKey: key, Model: model, Effort: effort,
		Fallback: fallback, ProviderName: p.Name, Source: "database"}, nil
}

// SpecForTest builds one spec for "test this provider".
func (s *Store) SpecForTest(ctx context.Context, pid int, model string) (Spec, error) {
	spec, err := s.specFor(ctx, pid, model, "low", "")
	if err == nil && spec.Kind == KindOllama && s.Hub != nil {
		spec.Hub = &HubSpec{URL: s.Hub.URL, Token: s.Hub.Token, Priority: "interactive"}
	}
	return spec, err
}

func or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// --------------------------------------------------------------- limits --

func (s *Store) monthStart() time.Time {
	n := s.now()
	return time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, n.Location())
}

// SpentUSD is what the user's model calls cost this calendar month.
func (s *Store) SpentUSD(ctx context.Context, uid int) (float64, error) {
	var v sql.NullFloat64
	err := s.DB.QueryRowContext(ctx, `SELECT SUM(cost_usd) FROM model_usage
		WHERE user_id = $1 AND created_at >= $2`, uid, s.monthStart()).Scan(&v)
	return v.Float64, err
}

func (s *Store) DefaultLimitCents(ctx context.Context) (int, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = 'ai_default_monthly_cents'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultMonthlyCents, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(v)
}

func (s *Store) SetDefaultLimitCents(ctx context.Context, c int) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO app_settings (key, value) VALUES ('ai_default_monthly_cents', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, strconv.Itoa(c))
	return err
}

// LimitCents is the user's own limit, else the default.
func (s *Store) LimitCents(ctx context.Context, uid int) (cents int, own bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT monthly_cents FROM ai_user_limits WHERE user_id = $1`, uid).Scan(&cents)
	if errors.Is(err, sql.ErrNoRows) {
		d, err := s.DefaultLimitCents(ctx)
		return d, false, err
	}
	return cents, true, err
}

// SetUserLimit sets (cents >= 0) or clears (cents < 0) a user's own limit.
func (s *Store) SetUserLimit(ctx context.Context, uid, cents int) error {
	if cents < 0 {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM ai_user_limits WHERE user_id = $1`, uid)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ai_user_limits (user_id, monthly_cents) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET monthly_cents = EXCLUDED.monthly_cents`, uid, cents)
	return err
}

// CheckSpend refuses once the user has spent their monthly limit.
func (s *Store) CheckSpend(ctx context.Context, uid int) error {
	limit, _, err := s.LimitCents(ctx, uid)
	if err != nil {
		return err
	}
	spent, err := s.SpentUSD(ctx, uid)
	if err != nil {
		return err
	}
	if spent*100 >= float64(limit) {
		return ErrOverLimit
	}
	return nil
}

// Usage is a user's month so far.
type Usage struct {
	SpentUSD   float64 `json:"spent_usd"`
	LimitUSD   float64 `json:"limit_usd"`
	OwnLimit   bool    `json:"own_limit"`
	Calls      int     `json:"calls"`
	PricesAsOf string  `json:"prices_as_of"`
}

func (s *Store) MonthUsage(ctx context.Context, uid int) (Usage, error) {
	var u Usage
	var spent sql.NullFloat64
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*), SUM(cost_usd) FROM model_usage
		WHERE user_id = $1 AND created_at >= $2 AND NOT stubbed`, uid, s.monthStart()).Scan(&u.Calls, &spent); err != nil {
		return u, err
	}
	u.SpentUSD = spent.Float64
	limit, own, err := s.LimitCents(ctx, uid)
	u.LimitUSD, u.OwnLimit, u.PricesAsOf = float64(limit)/100, own, PricesAsOf
	return u, err
}

// Reencrypt re-seals every stored key with the current master key. Run it
// after adding a new key version; then the old one can be retired.
func (s *Store) Reencrypt(ctx context.Context) (int, error) {
	ps, err := s.Providers(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range ps {
		if p.sealed == "" || crypto.Version(p.sealed) == s.Keys.Current() {
			continue
		}
		plain, err := s.providerKey(p)
		if err != nil {
			return n, fmt.Errorf("provider %s: %w", p.Name, err)
		}
		sealed, err := s.Keys.Seal(keyContext(p.ID), plain)
		if err != nil {
			return n, err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE ai_providers SET api_key_ciphertext = $2 WHERE id = $1`,
			p.ID, sealed); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ValidModel is a loose check on a model id typed into the admin page.
func ValidModel(m string) bool {
	if m == "" || len(m) > 100 {
		return false
	}
	return !strings.ContainsAny(m, " \t\r\n\"'\\")
}
