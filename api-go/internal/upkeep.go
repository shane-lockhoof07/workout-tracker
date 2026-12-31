package internal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"strings"
	"time"
)

// Keeping the plan written without being asked.
//
// Weeks are only worth writing a few days ahead: they depend on what was done
// in the week before. That left the athlete to remember, every week, to open
// the app and ask. So the nightly job writes next week early on Friday and
// looks at it again early on Saturday, when there is another day of training
// to go on and still a day to read it before it starts.
//
// Three things it never does: change the week being lived, replace a week the
// athlete planned or touched themselves, or call a model when the week would
// come out the same.

// WeekDraft is what the nightly job remembers about a week it wrote.
type WeekDraft struct {
	WrittenAt string `json:"written_at"`
	// Shape identifies the structure the week had when it was written, so a
	// later look can tell whether anything that matters has changed.
	Shape string `json:"shape"`
	// Saved identifies the sessions as they were saved. A week that no
	// longer matches has been edited, and is the athlete's.
	Saved string `json:"saved"`
	// Rough says the AI could not be reached and the workouts kept their
	// built-in text.
	Rough bool `json:"rough,omitempty"`
	// Eased says the week's hours were already judged against how training
	// is going, so it is not eased twice.
	Eased bool `json:"eased,omitempty"`
	// Feedback identifies what the athlete had said about their workouts
	// when the week was written. Their words do not change the week's
	// shape, so without this a "too hard" given after Friday's draft would
	// not be read until the week after.
	Feedback string `json:"feedback,omitempty"`
}

const (
	// upkeepDraftDay and upkeepFinalDay are when next week is written and
	// looked at again.
	upkeepDraftDay = time.Friday
	upkeepFinalDay = time.Saturday

	// hrvDropShare: a week's average this far under the athlete's own
	// baseline is more than day-to-day noise.
	hrvDropShare = 0.10
	// hrvMinDays is how many nights a baseline needs to mean anything.
	hrvMinDays = 14
	// loadSpike is the acute-to-chronic ratio above which more load is a bad
	// idea whatever the plan says, and loadSpikeCTL the fitness below which
	// the ratio is only a small number divided by a smaller one.
	loadSpike    = 1.5
	loadSpikeCTL = 10

	// easedShare is next week's hours after one warning sign, and
	// missedShare how little of this week has to be done to be one.
	easedShare  = 0.85
	missedShare = 0.5
	// missedMinMinutes keeps one skipped short session from counting.
	missedMinMinutes = 120
)

// KeepPlan writes next week, or brings the draft of it up to date. It returns
// what it did in a few words, or "" when there was nothing to look at. synced
// says today's activities are in; without them it only fills an empty week.
func (a *API) KeepPlan(uid int, synced bool) (string, error) {
	now := a.S.Now()
	day := now.Weekday()
	if day != upkeepDraftDay && day != upkeepFinalDay {
		return "", nil
	}
	if a.S.Preferences(uid).ManualWeeks {
		return "", nil
	}
	block := a.activeBlock(uid)
	if block == nil {
		return "", nil
	}
	if a.Fills != nil {
		if st := a.Fills.Status(uid); st != nil && st.Running {
			return "the plan is being filled; next week left to that", nil
		}
	}
	ws, _ := WeekBounds(now)
	next := ws.AddDate(0, 0, 7).Format("2006-01-02")
	bw := block.CurrentWeek(next)
	if bw == nil {
		if n := len(block.Weeks); n > 0 && block.Weeks[n-1].WeekStart == ws.Format("2006-01-02") {
			a.storeRevision(uid, &PlanRevision{Severity: "none", GeneratedAt: now.Format(time.RFC3339),
				Reason:         "The last week of " + block.Name + " is this one.",
				AthleteMessage: "Your plan ends this week. Build the next one from Goals & Events."})
			return "the plan ends this week", nil
		}
		return "", nil
	}

	draft := bw.Draft
	live, err := a.liveWeek(uid, next)
	if err != nil {
		return "", err
	}
	switch {
	case draft == nil && len(live) > 0:
		return "next week is already planned", nil
	case draft != nil && sessionsKey(live, true) != draft.Saved:
		return "next week was changed since it was drafted; left as it is", nil
	case draft != nil && !synced:
		return "", nil
	}

	eased := draft != nil && draft.Eased
	if synced && !eased {
		eased = a.easeNextWeek(uid, block, bw, now)
	}

	setup, err := a.prepareWeekPlan(uid, next)
	if err != nil {
		return "", err
	}
	shape := sessionsKey(StructureWeek(setup.brief, setup.kept, setup.shifts), false) + usualKey(setup.brief)
	said := feedbackKey(setup.brief)
	if draft != nil && draft.Shape == shape && draft.Feedback == said && !draft.Rough {
		return "nothing has changed; next week stands as drafted", nil
	}

	brief := setup.brief
	brief.Background = true
	res := a.runWeekGeneration(uid, setup, brief)
	if res.Stubbed && a.Planner != nil {
		return "", fmt.Errorf("next week not written: %s", res.StubReason)
	}
	sessions, _ := validateWeekSessionsFrom(res.Sessions, next, "")
	if len(sessions) == 0 {
		return "", fmt.Errorf("next week not written: no usable sessions")
	}
	// Writing takes minutes. Anything done to the week meanwhile wins.
	latest, err := a.liveWeek(uid, next)
	if err != nil {
		return "", err
	}
	if sessionsKey(latest, true) != sessionsKey(live, true) {
		return "next week was changed while it was being written; left as it is", nil
	}

	plan := Plan{ID: a.S.NextID(), UserID: uid, WeekStart: next, GeneratedAt: now.Format(time.RFC3339),
		Tier: 3, Status: "active", Summary: res.Summary, Model: res.Model, CostUSD: res.CostUSD}
	if err := a.saveFilledWeeks(uid, plan.ID, sessions); err != nil {
		return "", err
	}
	a.S.SetPlans(uid, append(a.S.Plans(uid), plan))

	// The block is read again for the same reason.
	saved, err := a.liveWeek(uid, next)
	if err != nil {
		return "", err
	}
	if b := a.activeBlock(uid); b != nil {
		if w := b.CurrentWeek(next); w != nil {
			w.Generated = true
			w.Draft = &WeekDraft{WrittenAt: plan.GeneratedAt, Shape: shape,
				Saved: sessionsKey(saved, true), Rough: res.StubReason != "", Eased: eased, Feedback: said}
			a.S.SaveTrainingBlock(uid, *b)
		}
	}
	verb := "wrote"
	if draft != nil {
		verb = "rewrote"
	}
	return fmt.Sprintf("%s next week: %d sessions, %.1f hours", verb, len(sessions), sessionHours(sessions)), nil
}

// feedbackKey identifies the athlete's feedback in a brief: "" when there is
// none, so a week written before feedback existed is not rewritten for it.
func feedbackKey(b WeekBrief) string {
	h := sha256.New()
	found := false
	for _, list := range [][]map[string]any{b.LastWeek, b.LastWeekActual, b.ThisWeekSoFar} {
		for _, m := range list {
			if m["feel"] == nil && m["feedback"] == nil {
				continue
			}
			found = true
			fmt.Fprintf(h, "%v|%v|%v|%v\n", m["date"], m["sport"], m["feel"], m["feedback"])
		}
	}
	if !found {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// liveWeek is the live sessions dated in a week.
func (a *API) liveWeek(uid int, weekStart string) ([]PlannedSession, error) {
	stored, err := a.S.ReadSessions(uid)
	if err != nil {
		return nil, notRead(uid, err)
	}
	return weekOf(stored, weekStart), nil
}

func weekOf(sessions []PlannedSession, weekStart string) []PlannedSession {
	end := addDays(weekStart, 6)
	var out []PlannedSession
	for _, s := range liveSessions(sessions) {
		if s.Date >= weekStart && s.Date <= end {
			out = append(out, s)
		}
	}
	SortSessions(out)
	return out
}

// sessionsKey identifies a set of sessions: their structure, and with text
// also their words, status and time of day.
func sessionsKey(sessions []PlannedSession, text bool) string {
	ss := append([]PlannedSession(nil), sessions...)
	SortSessions(ss)
	h := sha256.New()
	for _, s := range ss {
		fmt.Fprintf(h, "%s|%s|%d|%s|%v|%.0f|%s\n", s.Date, s.Sport, s.DurationMin, s.Intensity, s.Key,
			s.DistanceM, s.TestKind)
		if text {
			fmt.Fprintf(h, "%d|%s|%s|%s|%s\n", s.ID, s.StartTime, s.Status, s.Title, s.Description)
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// easeNextWeek lowers next week's hours when the week just gone says the plan
// is too much right now. It reports whether the week has been judged, so it
// is eased once.
//
// The weekly review runs on Sunday and cannot touch the week that starts that
// day, so without this the signs of a bad week reached the plan eight days
// late. These are rules rather than a model: there are three signs, each has
// one sensible answer, and all of them only ever take work away. On a block
// whose peak the athlete set, a cut this size waits for their yes.
func (a *API) easeNextWeek(uid int, block *TrainingBlock, bw *BlockWeek, now time.Time) bool {
	if bw.Recovery || bw.Phase == PhaseTaper {
		return false
	}
	rec := recoveryFrom(a.S.Metrics(uid))
	tired := rec.Nights >= hrvMinDays && rec.HRV7d > 0 && rec.HRV7d < rec.HRVBaseline*(1-hrvDropShare)
	load := LatestLoad(ComputeLoadSeries(a.activitiesLive(uid), now.AddDate(0, 0, -120), now))["aerobic_load"]
	spiked := load.ACWR > loadSpike && load.CTL >= loadSpikeCTL
	planned, done, missed := 0, 0, false
	ws, _ := WeekBounds(now)
	for _, c := range a.complianceFor(uid, 0) {
		if c.WeekStart == ws.Format("2006-01-02") {
			planned, done = c.PlannedMinutes, c.ActualMinutes
			// Short of both the time and the sessions: one done with the watch
			// at home has no minutes, and one swapped for another has no tick.
			// One skipped for want of motivation is no sign of too much; if it
			// was tiredness, HRV and load say so above.
			ticked, asked, ok := c.Fit()
			missed = ok && asked >= missedMinMinutes && float64(done) < float64(asked)*missedShare &&
				ticked < missedShare*100
		}
	}

	var why []string
	if tired {
		why = append(why, fmt.Sprintf("HRV has averaged %.0f ms this week against your usual %.0f",
			rec.HRV7d, rec.HRVBaseline))
	}
	if spiked {
		why = append(why, fmt.Sprintf("your recent load is %.1f times what you are used to", load.ACWR))
	}
	if missed {
		why = append(why, fmt.Sprintf("%.1f of this week's %.1f planned hours so far were done",
			float64(done)/60, float64(planned)/60))
	}
	if len(why) == 0 {
		return false
	}

	change := WeekRevision{WeekStart: bw.WeekStart, Why: capitalise(strings.Join(why, ", and ")) + "."}
	share := easedShare
	if tired && spiked {
		down := true
		share, change.Recovery, change.Focus = recoveryShare, &down, "Recovery week"
	}
	hours := round1(bw.Hours * share)
	change.Hours = &hours
	was := bw.Hours
	rev := &PlanRevision{NeedsRevision: true, Severity: "minor", Reason: change.Why,
		Revisions: []WeekRevision{change}, GeneratedAt: now.Format(time.RFC3339), Model: "rules"}

	ev := a.eventByID(uid, block.EventID)
	rev.Rejected = ValidateRevision(rev, block, ws.Format("2006-01-02"), ev)
	if !tired && !spiked {
		// Only behind, not worn out: no lower than what they do anyway.
		ref, _ := ReferenceHours(a.activitiesLive(uid), a.blockDisciplines(uid, *block, ev),
			a.S.Events(uid), ws, false)
		rev.Rejected = append(rev.Rejected, FloorRevisionToRecentVolume(rev, block, ref)...)
	}
	if len(rev.Revisions) == 0 || *rev.Revisions[0].Hours >= was {
		return true // looked at, and nothing to take away
	}
	to := *rev.Revisions[0].Hours
	if held := SplitForApproval(rev, block); len(held) > 0 {
		p := *rev
		p.Revisions, p.Pending = held, 0
		p.AthleteMessage = fmt.Sprintf("Next week could come down from %.1f to %.1f hours.", was, to)
		block.PendingRevision = &p
		rev.Pending = len(held)
		rev.AthleteMessage = p.AthleteMessage + " You set this plan's peak, so it waits for your yes."
	} else {
		ApplyRevision(block, rev)
		block.Warnings = ValidateBlock(*block, ev, a.userByID(uid))
		rev.AthleteMessage = fmt.Sprintf("Next week comes down from %.1f to %.1f hours. "+
			"The rest of the plan is unchanged.", was, to)
	}
	a.S.SaveTrainingBlock(uid, *block)
	a.storeRevision(uid, rev)
	log.Printf("upkeep: user %d, week %s eased from %.1fh to %.1fh (%d held for approval)",
		uid, bw.WeekStart, was, to, rev.Pending)
	return true
}

// eventByID is one of the athlete's events, or nil.
func (a *API) eventByID(uid int, id *int) *Event {
	if id == nil {
		return nil
	}
	for _, e := range a.S.Events(uid) {
		if e.ID == *id {
			cp := e
			return &cp
		}
	}
	return nil
}

// recoveryMarkers is the athlete's recent nights against their own normal.
type recoveryMarkers struct {
	HRV7d, HRVBaseline, Sleep7d float64
	// Nights is how many of the last 60 had an HRV reading.
	Nights int
}

// recoveryFrom averages the last week against the last 60 days. A night with
// no reading is left out: counted as zero, a watch left on the desk for three
// nights looked like a collapse in HRV.
func recoveryFrom(metrics []DailyMetric) recoveryMarkers {
	mean := func(days int, get func(DailyMetric) float64) (float64, int) {
		sum, n := 0.0, 0
		for _, m := range metrics[max(0, len(metrics)-days):] {
			if v := get(m); v > 0 {
				sum += v
				n++
			}
		}
		if n == 0 {
			return 0, 0
		}
		return sum / float64(n), n
	}
	hrv := func(m DailyMetric) float64 { return float64(m.HRVMs) }
	var r recoveryMarkers
	r.HRV7d, _ = mean(7, hrv)
	r.HRVBaseline, r.Nights = mean(60, hrv)
	r.Sleep7d, _ = mean(7, func(m DailyMetric) float64 { return m.SleepH })
	r.HRV7d, r.HRVBaseline, r.Sleep7d = math.Round(r.HRV7d), math.Round(r.HRVBaseline), round1(r.Sleep7d)
	return r
}
