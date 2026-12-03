package internal

import (
	"sync"
	"testing"
	"time"
)

func TestFillTrackerRejectsConcurrentRuns(t *testing.T) {
	f := NewFillTracker()
	release := make(chan struct{})
	started := make(chan struct{})

	ok := f.Start(1, 10, func() FillBlockResult {
		close(started)
		<-release
		return FillBlockResult{WeeksFilled: 3}
	})
	if !ok {
		t.Fatal("first start was rejected")
	}
	<-started

	// Two fills racing on the same sessions would let one silently discard
	// the other's work.
	if f.Start(1, 10, func() FillBlockResult { return FillBlockResult{} }) {
		t.Error("a second concurrent fill was allowed")
	}
	// A different user is unaffected.
	if !f.Start(2, 11, func() FillBlockResult { return FillBlockResult{} }) {
		t.Error("another user's fill was blocked")
	}

	close(release)
	waitUntil(t, func() bool {
		st := f.Status(1)
		return st != nil && !st.Running
	})

	st := f.Status(1)
	if st.Result == nil || st.Result.WeeksFilled != 3 {
		t.Errorf("result not recorded: %+v", st.Result)
	}
	if st.FinishedAt == nil {
		t.Error("finish time not recorded")
	}

	// Once finished, a new run is allowed.
	if !f.Start(1, 12, func() FillBlockResult { return FillBlockResult{} }) {
		t.Error("could not start a fill after the previous one finished")
	}
}

func TestFillTrackerSurvivesAPanic(t *testing.T) {
	// A panic in a background goroutine takes the process with it, losing the
	// block that was just designed.
	f := NewFillTracker()
	f.Start(1, 10, func() FillBlockResult {
		panic("boom")
	})
	waitUntil(t, func() bool {
		st := f.Status(1)
		return st != nil && !st.Running
	})
	st := f.Status(1)
	if st.Err == "" {
		t.Error("panic was not recorded as an error")
	}
	if !f.Start(1, 11, func() FillBlockResult { return FillBlockResult{} }) {
		t.Error("tracker was left stuck after a panic")
	}
}

func TestFillProgressIsVisibleWhileRunning(t *testing.T) {
	f := NewFillTracker()
	step := make(chan struct{})
	done := make(chan struct{})

	f.Start(1, 10, func() FillBlockResult {
		for i := 1; i <= 3; i++ {
			<-step
			f.Progress(1, i, 3)
		}
		close(done)
		return FillBlockResult{WeeksFilled: 3}
	})

	step <- struct{}{}
	waitUntil(t, func() bool {
		st := f.Status(1)
		return st != nil && st.Done == 1 && st.Total == 3
	})
	// A poller must see movement, not a binary running/finished.
	if st := f.Status(1); !st.Running {
		t.Error("job reported finished while still working")
	}
	step <- struct{}{}
	step <- struct{}{}
	<-done
}

func TestFillStatusIsNilBeforeAnyRun(t *testing.T) {
	if NewFillTracker().Status(99) != nil {
		t.Error("a user who has never filled should have no status")
	}
}

func TestFillTrackerIsConcurrencySafe(t *testing.T) {
	// Status is polled from HTTP handlers while the job goroutine writes
	// progress; the race detector catches an unguarded map here.
	f := NewFillTracker()
	var wg sync.WaitGroup
	f.Start(1, 1, func() FillBlockResult {
		for i := 0; i < 50; i++ {
			f.Progress(1, i, 50)
		}
		return FillBlockResult{}
	})
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = f.Status(1)
			}
		}()
	}
	wg.Wait()
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within 2s")
}
