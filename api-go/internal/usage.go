package internal

import (
	"log"
	"workout-tracker/internal/ai"
)

// Recording what each model call cost.
//
// The planner client funnels every route through one method, so the hook lives
// there. Who the call is for travels with it (Call, in call_log.go): it was
// once a single value on the API, and two athletes' calls at the same moment
// were counted against whichever of them had asked last.

// RecordPlannerUsage turns a planner response into a usage row.
//
// Best-effort throughout: accounting must never fail the request that produced
// it, and a response without cost fields is simply not recorded.
func (a *API) RecordPlannerUsage(c Call, route string, raw map[string]any) {
	if a.S == nil || raw == nil {
		return
	}
	num := func(k string) float64 {
		if v, ok := raw[k].(float64); ok {
			return v
		}
		return 0
	}
	str := func(k string) string {
		if v, ok := raw[k].(string); ok {
			return v
		}
		return ""
	}

	// Anthropic calls are priced here from their tokens, so the spend
	// limits do not depend on the worker's table.
	cost := ai.CostUSD(str("provider"), str("model"),
		int(num("input_tokens")), int(num("output_tokens")), num("cost_usd"))
	stubbed, _ := raw["stubbed"].(bool)
	// A free stubbed call is still worth a row: a sudden run of them means the
	// planner is failing, which is how a billing outage first presented as
	// "why is it writing 'ruck 34 min'".
	if cost == 0 && !stubbed && str("model") == "" {
		return
	}

	u := ModelUsage{
		UserID:       c.UserID,
		Route:        route,
		Provider:     str("provider"),
		Model:        str("model"),
		InputTokens:  int(num("input_tokens")),
		OutputTokens: int(num("output_tokens")),
		CostUSD:      cost,
		LatencyMs:    int(num("latency_ms")),
		Stubbed:      stubbed,
	}
	if u.UserID == 0 {
		// Better an unattributed row than a lost one: the total still has to
		// add up, and a zero user id is visibly wrong rather than silently
		// missing.
		log.Printf("usage: %s call recorded with no user attributed ($%.4f)", route, cost)
	}
	a.S.RecordUsage(u)
}
