package internal

import "testing"

// A block fill is one model call per week, uncapped. A single onboarding for a
// 26-week block is 26 calls, which lands in dollars rather than cents — and
// nothing said so before it ran. The per-week figure shown in the UI made each
// call look trivial while the total was anything but.

func TestFillCostScalesWithTheNumberOfWeeks(t *testing.T) {
	one := EstimateFillCost(1)
	if one <= 0 {
		t.Fatalf("a week should cost something, got %v", one)
	}
	if got := EstimateFillCost(26); got <= one {
		t.Errorf("26 weeks should cost more than one: %v vs %v", got, one)
	}
	// The property that matters: the estimate is in dollars, not cents, so
	// somebody reads it and pauses.
	if got := EstimateFillCost(26); got < 1 {
		t.Errorf("a 26-week fill should read as dollars, got $%.2f", got)
	}
}

func TestFillCostIsZeroForAnEmptyBlock(t *testing.T) {
	if got := EstimateFillCost(0); got != 0 {
		t.Errorf("want 0, got %v", got)
	}
	if got := EstimateFillCost(-3); got != 0 {
		t.Errorf("want 0 for a nonsense count, got %v", got)
	}
}

// Money must not be rounded to two places before summing: per-call costs are
// fractions of a cent and the total would vanish.
func TestRound4KeepsSubCentCosts(t *testing.T) {
	if got := round4(0.00042); got != 0.0004 {
		t.Errorf("want 0.0004, got %v", got)
	}
	if got := round2(0.00042); got != 0 {
		t.Fatalf("precondition: round2 should lose this, got %v", got)
	}
}

// Cost used to be recorded only on the artefact a call produced — a plan row,
// a block. Routes that produce neither were invisible, and the most expensive
// one is exactly that shape: the onboarding chat is Opus with a 32,000-token
// budget, multi-turn, several dollars for one setup, and it saved nothing.
// The result was a bill several times larger than the app could account for.

type recordingStore struct {
	Store
	recorded []ModelUsage
}

func (r *recordingStore) RecordUsage(u ModelUsage) { r.recorded = append(r.recorded, u) }
func (r *recordingStore) Usage(uid, limit int) []ModelUsage {
	var out []ModelUsage
	for _, u := range r.recorded {
		if u.UserID == uid {
			out = append(out, u)
		}
	}
	return out
}

func TestEveryPricedCallIsRecorded(t *testing.T) {
	st := &recordingStore{}
	a := &API{S: st}

	// The shape a planner response has, whatever the route.
	a.RecordPlannerUsage(Call{UserID: 2}, "onboard", map[string]any{
		"provider": "anthropic", "model": "claude-opus-5",
		"input_tokens": float64(12000), "output_tokens": float64(20000),
		"cost_usd": 0.56, "latency_ms": float64(41000),
	})

	if len(st.recorded) != 1 {
		t.Fatalf("the call was not recorded: %v", st.recorded)
	}
	got := st.recorded[0]
	if got.Route != "onboard" || got.CostUSD != 0.56 {
		t.Errorf("wrong row: %+v", got)
	}
	if got.UserID != 2 {
		t.Errorf("spend attributed to user %d, want 2", got.UserID)
	}
	if got.Model != "claude-opus-5" || got.InputTokens != 12000 {
		t.Errorf("provenance lost: %+v", got)
	}
}

// A free stubbed call is still worth a row: a run of them means the planner is
// failing, which is how a billing outage first showed up as odd-looking weeks.
func TestStubbedCallsAreRecordedAtZero(t *testing.T) {
	st := &recordingStore{}
	a := &API{S: st}

	a.RecordPlannerUsage(Call{UserID: 1}, "week", map[string]any{"cost_usd": 0.0, "stubbed": true})

	if len(st.recorded) != 1 {
		t.Fatalf("a stubbed call should still be counted: %v", st.recorded)
	}
	if !st.recorded[0].Stubbed || st.recorded[0].CostUSD != 0 {
		t.Errorf("want a free stubbed row, got %+v", st.recorded[0])
	}
}

// A response with nothing to account for is not a row.
func TestResponsesWithoutCostAreNotRecorded(t *testing.T) {
	st := &recordingStore{}
	a := &API{S: st}

	a.RecordPlannerUsage(Call{UserID: 1}, "health", map[string]any{"status": "ok"})

	if len(st.recorded) != 0 {
		t.Errorf("nothing priced happened, got %v", st.recorded)
	}
}

// Two athletes' calls must not be attributed to each other.
func TestUsageAttributionFollowsTheAthlete(t *testing.T) {
	st := &recordingStore{}
	a := &API{S: st}

	a.RecordPlannerUsage(Call{UserID: 1}, "week", map[string]any{"cost_usd": 0.11, "model": "claude-sonnet-5"})
	a.RecordPlannerUsage(Call{UserID: 2}, "week", map[string]any{"cost_usd": 0.09, "model": "claude-sonnet-5"})

	if n := len(st.Usage(1, 0)); n != 1 {
		t.Errorf("user 1 should own exactly one call, got %d", n)
	}
	if got := st.Usage(2, 0); len(got) != 1 || got[0].CostUSD != 0.09 {
		t.Errorf("user 2's row is wrong: %v", got)
	}
}
