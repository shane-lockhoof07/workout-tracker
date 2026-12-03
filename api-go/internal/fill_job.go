package internal

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// Background block filling.
//
// Generating every week of a block is twenty-odd sequential model calls —
// minutes of work. Doing it inside the HTTP request would time out the browser
// and leave the athlete staring at a spinner with no idea whether it worked.
//
// So it runs in the background and reports progress. The first week is saved
// synchronously before this starts, so there is always something to train on
// while the rest arrives.

// FillStatus is one user's fill job.
type FillStatus struct {
	UserID     int        `json:"user_id"`
	BlockID    int        `json:"block_id"`
	Running    bool       `json:"running"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Done and Total let a UI show real progress rather than a spinner.
	Done   int              `json:"weeks_done"`
	Total  int              `json:"weeks_total"`
	Result *FillBlockResult `json:"result,omitempty"`
	Err    string           `json:"error,omitempty"`
}

// FillTracker holds one in-flight fill per user.
type FillTracker struct {
	mu   sync.RWMutex
	jobs map[int]*FillStatus
}

func NewFillTracker() *FillTracker {
	return &FillTracker{jobs: map[int]*FillStatus{}}
}

// Start begins a fill unless one is already running for this user.
//
// Rejecting rather than queueing: two concurrent fills would race on the same
// sessions and the loser's work would be silently discarded.
func (f *FillTracker) Start(uid, blockID int, run func() FillBlockResult) bool {
	f.mu.Lock()
	if j, ok := f.jobs[uid]; ok && j.Running {
		f.mu.Unlock()
		return false
	}
	f.jobs[uid] = &FillStatus{
		UserID: uid, BlockID: blockID, Running: true, StartedAt: time.Now(),
	}
	f.mu.Unlock()

	go func() {
		// A panic here would otherwise kill the process and lose the block
		// that was just designed.
		defer func() {
			if rec := recover(); rec != nil {
				f.finish(uid, nil, fmt.Sprintf("panic: %v", rec))
				log.Printf("block fill panicked for user %d: %v", uid, rec)
			}
		}()
		res := run()
		f.finish(uid, &res, "")
		log.Printf("block fill for user %d: %d week(s) generated, %d skipped, $%.4f",
			uid, res.WeeksFilled, res.WeeksSkipped, res.CostUSD)
	}()
	return true
}

// Progress updates the running count, so a poller sees movement rather than a
// binary running/finished.
func (f *FillTracker) Progress(uid, done, total int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if j, ok := f.jobs[uid]; ok {
		j.Done, j.Total = done, total
	}
}

func (f *FillTracker) finish(uid int, res *FillBlockResult, errMsg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.jobs[uid]
	if !ok {
		return
	}
	now := time.Now()
	j.Running = false
	j.FinishedAt = &now
	j.Result = res
	j.Err = errMsg
	if res != nil {
		j.Done = res.WeeksFilled
	}
}

// Status returns the user's most recent fill, or nil if there has never been
// one this process lifetime.
func (f *FillTracker) Status(uid int) *FillStatus {
	f.mu.RLock()
	defer f.mu.RUnlock()
	j, ok := f.jobs[uid]
	if !ok {
		return nil
	}
	cp := *j
	return &cp
}
