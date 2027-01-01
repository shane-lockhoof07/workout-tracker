package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"workout-tracker/internal/ai"
)

// Client for service-planner.
//
// Every call falls back to the deterministic stub when the service is
// unreachable or unconfigured. That is not politeness — a planner outage
// should degrade the app, not break it, and the stub is good enough to keep
// someone training while a key is rotated.

type PlannerClient struct {
	BaseURL string
	HTTP    *http.Client
	// OnUsage records what each call cost. See UsageRecorder.
	OnUsage UsageRecorder
	// OnCall receives every attempt, failed ones included (call_log.go).
	OnCall func([]ModelCall)
	// Resolve returns the "ai" block for a route: the attempts (provider,
	// model, key) the stateless worker should make. An error (no provider,
	// limit reached) means no call is made and the caller falls back to the
	// deterministic planner. Nil sends no block, and the worker refuses.
	Resolve func(c Call, route string) (any, error)

	// call is who this client's calls are for. Set by For.
	call Call
}

// For is the same client making its calls on c's account.
func (p *PlannerClient) For(c Call) *PlannerClient {
	cp := *p
	cp.call = c
	return &cp
}

func NewPlannerClient(baseURL string) *PlannerClient {
	return &PlannerClient{
		BaseURL: baseURL,
		// Onboarding designs a first week and a whole block on Opus with a
		// 32k budget, and those calls are streamed precisely because they can
		// run long. Three minutes would cut off a call the model side is
		// still happily working on, and the user would see the deterministic
		// stub with no indication why.
		//
		// Twelve minutes: past the SDK's ten-minute streaming threshold, with
		// room for the request to fail on its own terms rather than ours.
		HTTP: &http.Client{Timeout: 12 * time.Minute},
	}
}

// OnUsage is called once per successful model call, with what it cost.
//
// A hook on the one method every route funnels through, rather than a call at
// each site: routes get added, and the ones that were forgotten were exactly
// the expensive ones. The onboarding chat — Opus, 32k budget, multi-turn —
// recorded nothing anywhere while dominating the bill.
//
// Set by the API at construction. Nil is fine and means no accounting.
type UsageRecorder func(c Call, route string, raw map[string]any)

func (p *PlannerClient) post(path string, body, out any) error {
	return p.postAs(path, strings.TrimPrefix(path, "/"), body, out)
}

// postAs posts with another route's provider settings: the split planner's
// small calls use the week's and the chat's rather than needing their own.
func (p *PlannerClient) postAs(path, route string, body, out any) error {
	var ai any
	if p.Resolve != nil {
		var err error
		if ai, err = p.Resolve(p.call, route); err != nil {
			p.record(strings.TrimPrefix(path, "/"), ModelCall{Status: CallSkipped, Error: err.Error()})
			return err
		}
	}
	return p.send(path, body, ai, out)
}

// record logs an outcome the planner service sent no log for.
func (p *PlannerClient) record(route string, m ModelCall) {
	if p.OnCall != nil {
		m.UserID, m.Trace, m.Route = p.call.UserID, p.call.Trace, route
		p.OnCall([]ModelCall{m})
	}
}

// recordLog logs the attempts a reply reports, and says whether it had any.
func (p *PlannerClient) recordLog(route string, raw json.RawMessage) bool {
	var l workerLog
	if len(raw) == 0 || json.Unmarshal(raw, &l) != nil || len(l.Attempts) == 0 {
		return false
	}
	if p.OnCall != nil {
		p.OnCall(l.calls(p.call, route))
	}
	return true
}

// send posts body with the "ai" block added.
func (p *PlannerClient) send(path string, body, ai, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	// What to log when the service sends no log of its own. Taken before the
	// "ai" block goes in, which holds the keys.
	route, asked, started := strings.TrimPrefix(path, "/"), string(b), time.Now()
	fail := func(err error) error {
		p.record(route, ModelCall{Status: CallFailed, Error: err.Error(), Prompt: asked,
			LatencyMs: int(time.Since(started).Milliseconds())})
		return err
	}
	if ai != nil {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return fmt.Errorf("planner request for %s is not an object", path)
		}
		m["ai"] = ai
		if b, err = json.Marshal(m); err != nil {
			return err
		}
	}
	resp, err := p.HTTP.Post(p.BaseURL+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return fail(fmt.Errorf("reaching planner: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var e struct {
			Detail any             `json:"detail"`
			Log    json.RawMessage `json:"call_log"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		err := fmt.Errorf("planner returned %d", resp.StatusCode)
		if e.Detail != nil {
			err = fmt.Errorf("%v", e.Detail)
		}
		if !p.recordLog(route, e.Log) {
			return fail(err)
		}
		return err
	}

	// Decode into a map first, so the log comes off and the usage hook can see
	// provider, model and cost whatever the route's own response shape is,
	// then into the caller's type. The extra round trip is trivial beside a
	// model call.
	var fields map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&fields); err != nil {
		return fail(fmt.Errorf("reading the planner's reply: %w", err))
	}
	callLog := fields["call_log"]
	delete(fields, "call_log")
	rb, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var raw map[string]any
	if err := json.Unmarshal(rb, &raw); err != nil {
		return err
	}
	if !p.recordLog(route, callLog) {
		m := ModelCall{Status: CallOK, Prompt: asked, Response: string(rb),
			LatencyMs: int(time.Since(started).Milliseconds())}
		m.Provider, _ = raw["provider"].(string)
		m.Model, _ = raw["model"].(string)
		p.record(route, m)
	}
	if p.OnUsage != nil {
		p.OnUsage(p.call, route, raw)
	}
	return json.Unmarshal(rb, out)
}

// Test makes a tiny call with exactly these attempts ("test this provider").
func (p *PlannerClient) Test(attempts any) (map[string]any, error) {
	var out map[string]any
	err := p.send("/test", map[string]any{}, attempts, &out)
	return out, err
}

func (p *PlannerClient) Health() (map[string]any, error) {
	resp, err := p.HTTP.Get(p.BaseURL + "/health")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

// Assess asks a model for judgment on a computed brief.
func (p *PlannerClient) Assess(brief ReadinessBrief) (*ReadinessAssessment, error) {
	var raw struct {
		TargetVerdict   string           `json:"target_verdict"`
		Confidence      string           `json:"confidence"`
		Headline        string           `json:"headline"`
		Assessment      string           `json:"assessment"`
		Limiter         string           `json:"limiter"`
		LimiterReason   string           `json:"limiter_reason"`
		Recommendations []Recommendation `json:"recommendations"`
		Risks           []string         `json:"risks"`
		SuggestedTarget string           `json:"suggested_target"`
		Provider        string           `json:"provider"`
		Model           string           `json:"model"`
		CostUSD         float64          `json:"cost_usd"`
	}
	if err := p.post("/assessment", map[string]any{"brief": brief}, &raw); err != nil {
		return nil, err
	}
	return &ReadinessAssessment{
		TargetVerdict: raw.TargetVerdict, Confidence: raw.Confidence,
		Headline: raw.Headline, Assessment: raw.Assessment,
		Limiter: raw.Limiter, LimiterReason: raw.LimiterReason,
		Recommendations: raw.Recommendations, Risks: raw.Risks,
		SuggestedTarget: raw.SuggestedTarget,
		Provider:        raw.Provider, Model: raw.Model, CostUSD: raw.CostUSD,
		Stubbed: false,
	}, nil
}

// Chat runs a conversational replan turn.
func (p *PlannerClient) Chat(msg string, history []ChatMessage,
	sessions []PlannedSession, ctx map[string]any) (*ChatResponse, error) {

	type turn struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}
	// Empty, not nil: a nil slice marshals to JSON null, which the service
	// rejects as "not a valid list". That makes the very first turn of a
	// conversation — the one with no history — fail every time.
	hist := []turn{}
	for _, m := range history {
		hist = append(hist, turn{m.Role, m.Text})
	}

	var raw struct {
		Reply       string           `json:"reply"`
		Reasoning   []string         `json:"reasoning"`
		Sessions    []PlannedSession `json:"sessions"`
		Changes     []PlanChange     `json:"changes"`
		Summary     string           `json:"summary"`
		Suggestions []string         `json:"suggestions"`
		Provider    string           `json:"provider"`
		Model       string           `json:"model"`
		CostUSD     float64          `json:"cost_usd"`
		LatencyMs   int              `json:"latency_ms"`
	}
	body := map[string]any{
		"message": msg, "history": hist,
		"sessions": sessions, "context": ctx,
	}
	if err := p.post("/chat", body, &raw); err != nil {
		return nil, err
	}

	return &ChatResponse{
		Reply: ChatMessage{
			Role: "assistant", Text: raw.Reply, Thinking: raw.Reasoning,
			Proposal: &PlanResponse{
				Path: 3, Provider: raw.Provider, Model: raw.Model,
				CostUSD: raw.CostUSD, LatencyMs: raw.LatencyMs,
				Summary: raw.Summary, Reasoning: raw.Reasoning,
				Sessions: raw.Sessions, Changes: raw.Changes,
			},
		},
		Sessions:    raw.Sessions,
		Suggestions: raw.Suggestions,
	}, nil
}

// OnboardTurn is one exchange in first-run setup.
type OnboardTurn struct {
	Reply        string            `json:"reply"`
	Phase        string            `json:"phase"` // asking | ready
	Questions    []OnboardQuestion `json:"questions,omitempty"`
	Observations []string          `json:"observations,omitempty"`
	Sessions     []PlannedSession  `json:"sessions,omitempty"`
	PlanSummary  string            `json:"plan_summary,omitempty"`
	// Preferences are what the answers say about every week, not only the
	// first. Saved with the plan, so the weeks after it keep the focus.
	Preferences *PlanPreferences `json:"preferences,omitempty"`
	// Block is the arc the first week belongs to — phases, weekly hours,
	// recovery placement, taper. Present only once the athlete has named a
	// target event and the conversation has reached "ready".
	Block    *BlockDesign `json:"block,omitempty"`
	Provider string       `json:"provider,omitempty"`
	Model    string       `json:"model,omitempty"`
	CostUSD  float64      `json:"cost_usd,omitempty"`
	Stubbed  bool         `json:"stubbed"`
}

type OnboardQuestion struct {
	ID       string   `json:"id"`
	Question string   `json:"question"`
	Why      string   `json:"why,omitempty"`
	Options  []string `json:"options,omitempty"`
}

func (p *PlannerClient) Onboard(msg string, history []ChatMessage,
	profile map[string]any, events []map[string]any) (*OnboardTurn, error) {

	type turn struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}
	// Empty, not nil: a nil slice marshals to JSON null, which the service
	// rejects as "not a valid list". That makes the very first turn of a
	// conversation — the one with no history — fail every time.
	hist := []turn{}
	for _, m := range history {
		hist = append(hist, turn{m.Role, m.Text})
	}

	var out OnboardTurn
	// Events are what let the model design a block rather than just a week.
	body := map[string]any{
		"message": msg, "history": hist, "profile": profile, "events": events,
	}
	if err := p.post("/onboard", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReviewPredictions asks the model to adjust formula-produced race times.
//
// A failure is not an error the caller must handle: the unadjusted prediction
// is a correct, usable answer. Callers check for nil and carry on.
func (p *PlannerClient) ReviewPredictions(brief PredictionBrief) (*PredictionReview, error) {
	var out PredictionReview
	if err := p.post("/prediction", map[string]any{"brief": brief}, &out); err != nil {
		return nil, err
	}
	out.Stubbed = false
	return &out, nil
}

// BlockDesign is what the model returns for a training block.
type BlockDesign struct {
	Name      string      `json:"name"`
	PeakHours float64     `json:"peak_hours"`
	Weeks     []BlockWeek `json:"weeks"`
	Rationale string      `json:"rationale"`
	Risks     []string    `json:"risks,omitempty"`
	Provider  string      `json:"provider,omitempty"`
	Model     string      `json:"model,omitempty"`
	CostUSD   float64     `json:"cost_usd,omitempty"`
	Stubbed   bool        `json:"stubbed"`
}

// DesignBlock asks the model to lay out the weeks to an event.
func (p *PlannerClient) DesignBlock(brief map[string]any) (*BlockDesign, error) {
	var out BlockDesign
	if err := p.post("/block", map[string]any{"brief": brief}, &out); err != nil {
		return nil, err
	}
	out.Stubbed = false
	return &out, nil
}

// GenerateWeek asks the model to write one week of sessions.
func (p *PlannerClient) GenerateWeek(brief WeekBrief) (*WeekResult, error) {
	var out WeekResult
	if err := p.postAs("/week", weekRoute(brief.Background), map[string]any{"brief": brief}, &out); err != nil {
		return nil, err
	}
	out.Stubbed = false
	return &out, nil
}

// weekRoute is the week's provider settings, queued behind interactive calls
// when nobody is waiting.
func weekRoute(background bool) string {
	if background {
		return "week" + ai.Background
	}
	return "week"
}

// WriteWeek asks the model to write up sessions whose structure is fixed.
func (p *PlannerClient) WriteWeek(req WriteRequest, background bool) (*WriteResult, error) {
	var out WriteResult
	if err := p.postAs("/write", weekRoute(background), map[string]any{"brief": req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ChooseWorkouts asks the model to pick from each session's menu.
func (p *PlannerClient) ChooseWorkouts(req ChooseRequest, background bool) (*ChooseResult, error) {
	var out ChooseResult
	if err := p.postAs("/choose", weekRoute(background), map[string]any{"brief": req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Repick asks the model what a message changes inside some sessions.
func (p *PlannerClient) Repick(req RepickRequest) (*ChooseResult, error) {
	var out ChooseResult
	if err := p.postAs("/repick", "chat", map[string]any{"brief": req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReadRequest asks the model to read a message as changes to a week.
func (p *PlannerClient) ReadRequest(req AdjustRequest) (*WeekAdjust, error) {
	var out WeekAdjust
	if err := p.postAs("/adjust", "chat", map[string]any{"brief": req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReadMeal asks the model what somebody says was different about a meal.
func (p *PlannerClient) ReadMeal(req MealRequest) (*MealRead, error) {
	var out MealRead
	if err := p.post("/"+mealRoute, map[string]any{"brief": req}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Warm has a route's model loaded ahead of the first question, where that is
// possible (model-hub). It is no model call, so nothing is logged.
func (p *PlannerClient) Warm(route string) error {
	if p.Resolve == nil {
		return nil
	}
	attempts, err := p.Resolve(p.call, route)
	if err != nil {
		return err
	}
	b, err := json.Marshal(map[string]any{"ai": attempts})
	if err != nil {
		return err
	}
	resp, err := p.HTTP.Post(p.BaseURL+"/warm", "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("planner returned %d", resp.StatusCode)
	}
	return nil
}

// RevisePlan asks whether the remaining weeks of a plan should change.
//
// Named for what it asks rather than what it does: the expected answer most
// weeks is "no change", and a nil error with NeedsRevision false is the normal
// successful outcome.
func (p *PlannerClient) RevisePlan(brief RevisionBrief) (*PlanRevision, error) {
	var out PlanRevision
	if err := p.post("/revision", map[string]any{"brief": brief}, &out); err != nil {
		return nil, err
	}
	out.Stubbed = false
	return &out, nil
}
