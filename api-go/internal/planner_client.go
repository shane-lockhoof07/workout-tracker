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
	// Resolve returns the "ai" block for a route: the attempts (provider,
	// model, key) the stateless worker should make. An error (no provider,
	// limit reached) means no call is made and the caller falls back to the
	// deterministic planner. Nil sends no block, and the worker refuses.
	Resolve func(route string) (any, error)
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
type UsageRecorder func(route string, raw map[string]any)

func (p *PlannerClient) post(path string, body, out any) error {
	return p.postAs(path, strings.TrimPrefix(path, "/"), body, out)
}

// postAs posts with another route's provider settings: the split planner's
// small calls use the week's and the chat's rather than needing their own.
func (p *PlannerClient) postAs(path, route string, body, out any) error {
	var ai any
	if p.Resolve != nil {
		var err error
		if ai, err = p.Resolve(route); err != nil {
			return err
		}
	}
	return p.send(path, body, ai, out)
}

// send posts body with the "ai" block added.
func (p *PlannerClient) send(path string, body, ai, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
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
		return fmt.Errorf("reaching planner: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var e map[string]any
		json.NewDecoder(resp.Body).Decode(&e)
		if d, ok := e["detail"]; ok {
			return fmt.Errorf("%v", d)
		}
		return fmt.Errorf("planner returned %d", resp.StatusCode)
	}

	// Decode once into a map so the usage hook can see provider, model and
	// cost whatever the route's own response shape is, then re-encode into
	// the caller's type. The extra round trip is trivial beside a model call.
	if p.OnUsage != nil {
		var raw map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
			return err
		}
		p.OnUsage(strings.TrimPrefix(path, "/"), raw)
		rb, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		return json.Unmarshal(rb, out)
	}
	return json.NewDecoder(resp.Body).Decode(out)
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

// ReviseePlan asks whether the remaining weeks of a plan should change.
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
