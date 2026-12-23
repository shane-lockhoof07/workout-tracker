package internal

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Durable AI jobs.
//
// A week proposal takes a minute; a block design or the weekly assessment can
// take several. Run inside the HTTP request, the result lived only as long as
// the browser tab: close it, lock the phone, lose signal, and the model call
// still ran and was still billed, but the answer had nowhere to go.
//
// So the slow routes can run as jobs. The request is recorded, the handler
// runs on the server against a detached context, and its response is stored
// — in Postgres when there is one — under an id the client polls. Reopening
// the app, on any device, finds the job by what it was for ("the week of
// Oct 4") and picks up where it left off: still running, or finished and
// waiting to be read.
//
// The handlers themselves do not change. A job is the same handler with its
// response captured instead of streamed, which keeps one code path for both
// and means a route can be made durable without being rewritten.

// Job statuses.
const (
	JobRunning     = "running"
	JobDone        = "done"
	JobFailed      = "failed"
	JobInterrupted = "interrupted"
)

// AIJob is one durable run of a slow route.
type AIJob struct {
	ID     string `json:"id"`
	UserID int    `json:"user_id"`
	// Kind is the route ("week", "block_preview", "assessment"); Key is what
	// it was for within that route — a week start, an event — so a reopened
	// dialog can find its own job without having kept the id.
	Kind   string `json:"kind"`
	Key    string `json:"key,omitempty"`
	Status string `json:"status"`
	// Request is the body the job was started with, so a client resuming it
	// can show what was asked ("fewer swims") alongside the answer.
	Request json.RawMessage `json:"request,omitempty"`
	// HTTPStatus and Result are the handler's response, exactly as it would
	// have been returned inline.
	HTTPStatus int             `json:"http_status,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	// Acknowledged is set once the athlete has acted on the result — saved
	// it or dismissed it — so it is not offered again on the next open.
	Acknowledged bool   `json:"acknowledged"`
	CreatedAt    string `json:"created_at"`
	FinishedAt   string `json:"finished_at,omitempty"`
}

// JobPersister stores jobs beyond the life of the process. Optional: the
// Postgres store implements it, and without it jobs live in memory, which
// still survives a closed tab but not a restarted server.
type JobPersister interface {
	SaveJob(j AIJob)
	Job(userID int, id string) (AIJob, bool)
	LatestJob(userID int, kind, key string) (AIJob, bool)
	// InterruptRunningJobs marks jobs left running by a previous process.
	// Their goroutines died with it; leaving them "running" would have a
	// client polling forever for an answer that is never coming.
	InterruptRunningJobs(note string) int
	// PruneJobs deletes jobs older than the cutoff.
	PruneJobs(before time.Time) int
}

// JobRunner starts jobs and tracks them.
type JobRunner struct {
	mu      sync.Mutex
	jobs    map[string]*AIJob
	persist JobPersister
	now     func() time.Time
}

// jobRetention is how long finished jobs are kept. Long enough to come back
// to a proposal after a weekend away; short enough that the table stays small.
const jobRetention = 30 * 24 * time.Hour

// NewJobRunner creates a runner, using persist when the store supports it.
//
// Jobs a previous process left running are marked interrupted here, at
// startup, so their pollers get a clear answer.
func NewJobRunner(store any) *JobRunner {
	r := &JobRunner{jobs: map[string]*AIJob{}, now: time.Now}
	if p, ok := store.(JobPersister); ok {
		r.persist = p
		if n := p.InterruptRunningJobs(
			"The server restarted while this was running, so it did not finish. " +
				"Nothing was saved — run it again."); n > 0 {
			log.Printf("jobs: %d job(s) interrupted by the restart", n)
		}
		p.PruneJobs(time.Now().Add(-jobRetention))
	}
	return r
}

func newJobID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("job-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// Start runs fn as a job, or returns the job already running for the same
// user, kind and key.
//
// Joining rather than starting a second: a reopened dialog, a double tap, or
// a retry after the phone woke up would otherwise each start — and each pay
// for — the same model call.
func (r *JobRunner) Start(uid int, kind, key string, request []byte,
	fn func() (int, []byte)) AIJob {
	return r.start(uid, kind, key, request, func(string) (int, []byte) { return fn() })
}

// start is Start for work that needs the id of the job it runs as.
func (r *JobRunner) start(uid int, kind, key string, request []byte,
	fn func(id string) (int, []byte)) AIJob {

	r.mu.Lock()
	if cur, ok := r.latestLocked(uid, kind, key); ok && cur.Status == JobRunning {
		r.mu.Unlock()
		return cur
	}
	j := &AIJob{
		ID: newJobID(), UserID: uid, Kind: kind, Key: key,
		Status: JobRunning, CreatedAt: r.now().Format(time.RFC3339),
	}
	if json.Valid(request) {
		j.Request = append(json.RawMessage(nil), request...)
	}
	r.jobs[j.ID] = j
	snapshot := *j
	r.mu.Unlock()
	r.save(snapshot)

	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("job %s (%s) panicked: %v", j.ID, kind, rec)
				r.finish(j.ID, 500, nil, fmt.Sprintf("internal error: %v", rec))
			}
		}()
		code, body := fn(j.ID)
		r.finish(j.ID, code, body, "")
	}()
	return snapshot
}

func (r *JobRunner) finish(id string, code int, body []byte, errMsg string) {
	r.mu.Lock()
	j, ok := r.jobs[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	j.HTTPStatus = code
	j.FinishedAt = r.now().Format(time.RFC3339)
	if json.Valid(body) {
		j.Result = append(json.RawMessage(nil), body...)
	}
	j.Status = JobDone
	switch {
	case errMsg != "":
		j.Status, j.Error = JobFailed, errMsg
	case code >= 400:
		// The handler's own error is the most useful thing to show.
		j.Status = JobFailed
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			j.Error = e.Error
		} else {
			j.Error = fmt.Sprintf("request failed (%d)", code)
		}
	}
	snapshot := *j
	// Finished jobs are served from the persister from here on; keeping
	// every result in memory too would grow without bound.
	if r.persist != nil {
		delete(r.jobs, id)
	}
	r.mu.Unlock()
	r.save(snapshot)
}

func (r *JobRunner) save(j AIJob) {
	if r.persist != nil {
		r.persist.SaveJob(j)
	}
}

// Get returns one of the user's jobs.
func (r *JobRunner) Get(uid int, id string) (AIJob, bool) {
	r.mu.Lock()
	if j, ok := r.jobs[id]; ok && j.UserID == uid {
		cp := *j
		r.mu.Unlock()
		return cp, true
	}
	r.mu.Unlock()
	if r.persist != nil {
		return r.persist.Job(uid, id)
	}
	return AIJob{}, false
}

// Latest returns the most recent job for a user, kind and key.
func (r *JobRunner) Latest(uid int, kind, key string) (AIJob, bool) {
	r.mu.Lock()
	if j, ok := r.latestLocked(uid, kind, key); ok && j.Status == JobRunning {
		r.mu.Unlock()
		return j, true
	}
	mem, memOK := r.latestLocked(uid, kind, key)
	r.mu.Unlock()
	if r.persist != nil {
		if j, ok := r.persist.LatestJob(uid, kind, key); ok {
			return j, true
		}
	}
	return mem, memOK
}

func (r *JobRunner) latestLocked(uid int, kind, key string) (AIJob, bool) {
	var best *AIJob
	for _, j := range r.jobs {
		if j.UserID != uid || j.Kind != kind || j.Key != key {
			continue
		}
		if best == nil || j.CreatedAt > best.CreatedAt {
			best = j
		}
	}
	if best == nil {
		return AIJob{}, false
	}
	return *best, true
}

// Acknowledge records that the athlete has dealt with a job's result.
func (r *JobRunner) Acknowledge(uid int, id string) bool {
	j, ok := r.Get(uid, id)
	if !ok {
		return false
	}
	j.Acknowledged = true
	r.mu.Lock()
	if mem, ok := r.jobs[id]; ok {
		mem.Acknowledged = true
	}
	r.mu.Unlock()
	r.save(j)
	return true
}

// jobRecorder captures a handler's response instead of sending it.
type jobRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (w *jobRecorder) Header() http.Header         { return w.header }
func (w *jobRecorder) Write(b []byte) (int, error) { return w.body.Write(b) }
func (w *jobRecorder) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

// maxJobRequestBytes bounds what a job request may carry. A week proposal
// being revised is the largest real body, at a few tens of kilobytes.
const maxJobRequestBytes = 1 << 20

// durable makes a handler runnable as a job.
//
// Without ?async=1 the handler runs inline exactly as before, so nothing
// that calls these routes today changes. With it, the request is answered
// immediately with the job, and the handler runs to completion on the server
// whether or not anyone is still waiting.
//
// keyOf names what the request is for, read from its body and query.
func (a *API) durable(kind string, keyOf func(r *http.Request, body []byte) string,
	h http.HandlerFunc) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {
		if a.Jobs == nil || r.URL.Query().Get("async") != "1" {
			h(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxJobRequestBytes))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "could not read request"})
			return
		}
		uid := userID(r)
		key := ""
		if keyOf != nil {
			key = keyOf(r, body)
		}

		// Detached from the client (the whole point is that it outlives it),
		// but keeping the values the access guard resolved.
		req := r.Clone(context.WithoutCancel(r.Context()))
		q := req.URL.Query()
		q.Del("async")
		req.URL.RawQuery = q.Encode()

		job := a.Jobs.start(uid, kind, key, body, func(id string) (int, []byte) {
			// The model calls it makes are logged under the job's id.
			req = req.WithContext(context.WithValue(req.Context(), traceKey{}, id))
			req.Body = io.NopCloser(bytes.NewReader(body))
			rec := &jobRecorder{header: http.Header{}}
			h(rec, req)
			if rec.code == 0 {
				rec.code = 200
			}
			return rec.code, rec.body.Bytes()
		})
		writeJSON(w, 202, job)
	}
}

// jobs serves GET /api/jobs?kind=&key= (latest for that purpose) and
// GET /api/jobs/{id}, plus POST /api/jobs/{id}/ack.
func (a *API) jobs(w http.ResponseWriter, r *http.Request) {
	if a.Jobs == nil {
		writeJSON(w, 404, map[string]string{"error": "jobs are not enabled"})
		return
	}
	uid := userID(r)
	rest := r.URL.Path[len("/api/jobs"):]
	if len(rest) > 0 && rest[0] == '/' {
		rest = rest[1:]
	}

	if rest == "" {
		kind := r.URL.Query().Get("kind")
		if kind == "" {
			writeJSON(w, 400, map[string]string{"error": "kind is required"})
			return
		}
		j, ok := a.Jobs.Latest(uid, kind, r.URL.Query().Get("key"))
		if !ok {
			writeJSON(w, 200, map[string]any{"job": nil})
			return
		}
		writeJSON(w, 200, map[string]any{"job": j})
		return
	}

	id, action := rest, ""
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			id, action = rest[:i], rest[i+1:]
			break
		}
	}
	switch {
	case action == "ack" && r.Method == http.MethodPost:
		if !a.Jobs.Acknowledge(uid, id) {
			writeJSON(w, 404, map[string]string{"error": "no such job"})
			return
		}
		writeJSON(w, 200, map[string]bool{"acknowledged": true})
	case action == "":
		j, ok := a.Jobs.Get(uid, id)
		if !ok {
			writeJSON(w, 404, map[string]string{"error": "no such job"})
			return
		}
		writeJSON(w, 200, j)
	default:
		writeJSON(w, 404, map[string]string{"error": "unknown job action"})
	}
}

// weekJobKey is the week a generation is for. Normalised to the week's start
// so a dialog opened from any day of the week finds the same job.
func weekJobKey(r *http.Request, body []byte) string {
	var b struct {
		WeekStart string `json:"week_start"`
	}
	json.Unmarshal(body, &b)
	if b.WeekStart == "" {
		return ""
	}
	d, err := time.Parse("2006-01-02", b.WeekStart)
	if err != nil {
		return b.WeekStart
	}
	ws, _ := WeekBounds(d)
	return ws.Format("2006-01-02")
}

// blockJobKey is the event, peak and intent a block is for. The peak is part of it:
// a preview at 9 hours is a different answer from one at 11.
func blockJobKey(r *http.Request, body []byte) string {
	q := r.URL.Query()
	ev, peak, intent := q.Get("event_id"), q.Get("peak_hours"), q.Get("intent")
	var b struct {
		EventID   string  `json:"event_id"`
		PeakHours float64 `json:"peak_hours"`
		Intent    string  `json:"intent"`
	}
	if json.Unmarshal(body, &b) == nil {
		if b.EventID != "" {
			ev = b.EventID
		}
		if b.PeakHours > 0 {
			peak = fmt.Sprintf("%g", b.PeakHours)
		}
		if b.Intent != "" {
			intent = b.Intent
		}
	}
	// Different words are a different block. Left out when empty, so a
	// preview from before plans had an intent is still found. The key is
	// indexed, so very long text is cut, on a character boundary because
	// Postgres refuses a broken one. Two previews that differ only past the
	// cut then share a key; that only costs resuming the wrong one.
	intent = strings.TrimSpace(intent)
	if intent == "" {
		return ev + "|" + peak
	}
	for len(intent) > maxBlockIntent {
		_, size := utf8.DecodeLastRuneInString(intent)
		intent = intent[:len(intent)-size]
	}
	return ev + "|" + peak + "|" + intent
}
