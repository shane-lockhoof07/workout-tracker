package internal

// The call log: every attempt at a model call, with what was asked and what
// came back, so a bad answer can be looked into and replayed afterwards.
//
// The planner service reports each attempt, failed ones included, in a
// "call_log" beside its answer. The planner client takes that off and hands
// it here. Usage (usage.go) is the accounting; this is the evidence.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// CallRetention is how long calls are kept, unless pinned.
const CallRetention = 180 * 24 * time.Hour

// Call is who a model call is for, and what ties it to the others made for
// the same request.
type Call struct {
	UserID int
	Trace  string
}

// NewCall starts a trace for work that no HTTP request began.
func NewCall(uid int) Call { return Call{UserID: uid, Trace: newJobID()} }

type traceKey struct{}

// callFor is the Call for a request: under the job's id when it runs as one.
func callFor(r *http.Request, uid int) Call {
	if id, ok := r.Context().Value(traceKey{}).(string); ok {
		return Call{UserID: uid, Trace: id}
	}
	return NewCall(uid)
}

// What became of an attempt.
const (
	CallOK      = "ok"
	CallFailed  = "failed"
	CallSkipped = "skipped" // no provider set up, or over the limit
)

// ModelCall is one attempt.
type ModelCall struct {
	ID           int64  `json:"id"`
	CreatedAt    string `json:"created_at"`
	UserID       int    `json:"user_id"`
	Trace        string `json:"trace_id"`
	Route        string `json:"route"`
	Attempt      int    `json:"attempt"`
	Status       string `json:"status"`
	Error        string `json:"error,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	MaxTokens    int    `json:"max_tokens,omitempty"`
	PromptHash   string `json:"prompt_hash,omitempty"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	LatencyMs    int    `json:"latency_ms"`
	Pinned       bool   `json:"pinned"`
	// Left out of lists.
	System   string `json:"system,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	Schema   string `json:"schema,omitempty"`
	Response string `json:"response,omitempty"`
}

// CallFilter narrows a list. Zero values match everything.
type CallFilter struct {
	UserID               int
	Route, Status, Trace string
	Before               int64 // ids below this, for the next page
	Limit                int
}

// CallStore keeps the log. Postgres only: the demo keeps none.
type CallStore interface {
	SaveCalls(ctx context.Context, calls []ModelCall) error
	Calls(ctx context.Context, f CallFilter) ([]ModelCall, error)
	// Call returns one with its prompt and reply; false when there is none.
	Call(ctx context.Context, id int64) (ModelCall, bool, error)
	PinCall(ctx context.Context, id int64, pinned bool) (bool, error)
	PruneCalls(ctx context.Context, before time.Time) (int, error)
}

// workerLog is the planner service's record of one request.
type workerLog struct {
	System   string `json:"system"`
	Prompt   string `json:"prompt"`
	Schema   string `json:"schema"`
	Attempts []struct {
		Provider     string `json:"provider"`
		Model        string `json:"model"`
		Effort       string `json:"effort"`
		MaxTokens    int    `json:"max_tokens"`
		OK           bool   `json:"ok"`
		Error        string `json:"error"`
		Response     string `json:"response"`
		InputTokens  int    `json:"input_tokens"`
		OutputTokens int    `json:"output_tokens"`
		LatencyMs    int    `json:"latency_ms"`
	} `json:"attempts"`
}

func (l workerLog) calls(c Call, route string) []ModelCall {
	hash := ""
	if l.System != "" {
		sum := sha256.Sum256([]byte(l.System))
		hash = hex.EncodeToString(sum[:])
	}
	var out []ModelCall
	for i, a := range l.Attempts {
		m := ModelCall{UserID: c.UserID, Trace: c.Trace, Route: route, Attempt: i + 1,
			Status: CallFailed, Error: a.Error, Provider: a.Provider, Model: a.Model,
			Effort: a.Effort, MaxTokens: a.MaxTokens, InputTokens: a.InputTokens,
			OutputTokens: a.OutputTokens, LatencyMs: a.LatencyMs, PromptHash: hash,
			System: l.System, Prompt: l.Prompt, Schema: l.Schema, Response: a.Response}
		if a.OK {
			m.Status = CallOK
		}
		out = append(out, m)
	}
	return out
}

// RecordCalls is the planner client's OnCall hook. Best-effort, like usage:
// a log that cannot be written must not fail the request.
func (a *API) RecordCalls(calls []ModelCall) {
	if a.Calls == nil || len(calls) == 0 {
		return
	}
	// A diary its owner keeps private is not for admins to read here either.
	for i := range calls {
		if c := &calls[i]; c.Route == mealRoute && !a.diaryShared(c.UserID) {
			c.Prompt, c.Response = "", ""
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Calls.SaveCalls(ctx, calls); err != nil {
		log.Printf("call log: %s: %v", calls[0].Route, err)
	}
}

func (a *API) callsReady(w http.ResponseWriter) bool {
	if a.Calls == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "The call log needs the database (not available in the demo)"})
		return false
	}
	return true
}

// listCalls serves GET /api/admin/ai/calls, newest first, without prompts or
// replies. Filters: user, route, status, trace, before (an id), limit.
func (a *API) listCalls(w http.ResponseWriter, r *http.Request) {
	if !a.callsReady(w) {
		return
	}
	q := r.URL.Query()
	nums := map[string]int64{"user": 0, "before": 0, "limit": 100}
	for name := range nums {
		if v := q.Get(name); v != "" {
			n, err := strconv.ParseInt(v, 10, 32)
			if name == "before" {
				n, err = strconv.ParseInt(v, 10, 64)
			}
			if err != nil || n < 1 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be a positive number"})
				return
			}
			nums[name] = n
		}
	}
	calls, err := a.Calls.Calls(r.Context(), CallFilter{UserID: int(nums["user"]), Route: q.Get("route"),
		Status: q.Get("status"), Trace: q.Get("trace"), Before: nums["before"], Limit: int(min(nums["limit"], 500))})
	if err != nil {
		a.aiFail(w, "call log", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calls": calls})
}

// getCall serves GET /api/admin/ai/calls/{id}: the prompt and the reply.
func (a *API) getCall(w http.ResponseWriter, r *http.Request) {
	if !a.callsReady(w) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, ok, err := a.Calls.Call(r.Context(), id)
	if err != nil {
		a.aiFail(w, "call log", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such call"})
		return
	}
	// A prompt is somebody's health and training detail: reading one is noted.
	a.audit(r, "ai.call_read", "model_call", strconv.FormatInt(id, 10), map[string]any{"user_id": c.UserID})
	writeJSON(w, http.StatusOK, c)
}

// pinCall serves PUT /api/admin/ai/calls/{id}/pin: a pinned call outlives
// the retention period.
func (a *API) pinCall(w http.ResponseWriter, r *http.Request) {
	if !a.callsReady(w) {
		return
	}
	var in struct {
		Pinned *bool `json:"pinned"`
	}
	if !readBody(r, &in) || in.Pinned == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pinned: true or false"})
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ok, err := a.Calls.PinCall(r.Context(), id, *in.Pinned)
	if err != nil {
		a.aiFail(w, "call log", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such call"})
		return
	}
	a.audit(r, "ai.call_pinned", "model_call", strconv.FormatInt(id, 10), map[string]any{"pinned": *in.Pinned})
	w.WriteHeader(http.StatusNoContent)
}

// CleanText makes a model's text storable: Postgres refuses NUL bytes and
// invalid UTF-8.
func CleanText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
}
