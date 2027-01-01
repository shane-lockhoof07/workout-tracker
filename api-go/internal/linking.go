package internal

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

// Matching what you actually did to what was planned.
//
// Without this, "compliance" is only a session count and the evaluator cannot
// tell a missed session from a substituted one — which look identical in a
// tally and mean opposite things.
//
// Thresholds are in docs/training-model.md §4, Linking activities to planned
// sessions.
const (
	autoLinkThreshold = 0.75
	suggestThreshold  = 0.45
	// A linked session whose load differs by more than this is "modified"
	// rather than "completed" — you did something, but not the thing planned.
	modifiedLoadDelta = 0.25
	// The same, for sessions matched on distance. Tighter than load because
	// distance is measured rather than modelled: a watch counts lengths and
	// GPS to within a few percent, so 15% short is a shorter session, not
	// noise.
	modifiedDistanceDelta = 0.15
	// How long after a planned session we stop expecting an activity for it.
	// Two days allows for a session shifted a day and logged late.
	missedAfterDays = 2
)

// LinkResult is one proposed or applied match.
type LinkResult struct {
	ActivityID       int     `json:"activity_id"`
	PlannedSessionID int     `json:"planned_session_id"`
	Score            float64 `json:"score"`
	Status           string  `json:"status"` // completed | modified | substituted
	Auto             bool    `json:"auto"`
	Reason           string  `json:"reason"`
}

// LinkSuggestion is a match good enough to show but not to apply.
type LinkSuggestion struct {
	Activity Activity       `json:"activity"`
	Session  PlannedSession `json:"session"`
	Score    float64        `json:"score"`
	Status   string         `json:"status"`
	Reason   string         `json:"reason"`
}

// ReconcileResult is what a reconciliation pass produced.
type ReconcileResult struct {
	Linked      []LinkResult     `json:"linked"`
	Suggestions []LinkSuggestion `json:"suggestions"`
	Missed      []int            `json:"missed"`    // planned session IDs
	Unplanned   []int            `json:"unplanned"` // activity IDs
	Activities  []Activity       `json:"-"`
	Sessions    []PlannedSession `json:"-"`
}

// deriveStatus decides what a match means once the pair is known.
func deriveStatus(a Activity, p PlannedSession) (string, string) {
	if a.Sport != p.Sport {
		return "substituted", fmt.Sprintf(
			"Did %s instead of the planned %s — credited through the transfer matrix.",
			a.Sport, p.Sport)
	}
	loadDelta, distanceDelta := modifiedLoadDelta, modifiedDistanceDelta
	if isRoadRide(a) { // lights and traffic, not a different session
		loadDelta, distanceDelta = roadLoadDelta, roadDistanceDelta
	}
	// A distance prescription is judged on distance. Load is modelled from
	// elapsed time, so comparing it would call a 2,000 m swim with long rests
	// "more load than planned" and the same swim done briskly "less".
	if distanceComparable(a, p) {
		delta := (a.DistanceM - p.DistanceM) / p.DistanceM
		if math.Abs(delta) > distanceDelta {
			dir := "short of"
			if delta > 0 {
				dir = "more than"
			}
			return "modified", fmt.Sprintf("Completed, but %s %s the planned %s.",
				FormatDistance(math.Abs(a.DistanceM-p.DistanceM), p.Sport), dir,
				FormatDistance(p.DistanceM, p.Sport))
		}
		return "completed", "Matches the planned distance."
	}
	// Compare the dimension that actually carries the session's purpose.
	planned, actual := p.Vectors.AerobicLoad, a.Vectors.AerobicLoad
	if p.Sport == "strength" {
		planned, actual = p.Vectors.Neuromuscular, a.Vectors.Neuromuscular
	}
	if planned > 0 && actual > 0 {
		delta := (actual - planned) / planned
		if math.Abs(delta) > loadDelta {
			dir := "less"
			if delta > 0 {
				dir = "more"
			}
			return "modified", fmt.Sprintf(
				"Completed, but %.0f%% %s load than planned.", math.Abs(delta)*100, dir)
		}
	}
	return "completed", "Matches the planned session."
}

// DistanceTargeted reports whether a session is prescribed by distance, and so
// should be matched on distance rather than elapsed time.
//
// Easy runs and rides are the exception even when a distance is set. They are
// held to a heart-rate ceiling, and on a hot or tired day staying under it
// means covering less ground in the same time — which is the session done
// right, not a shortfall. Time is the honest measure for those.
func DistanceTargeted(p PlannedSession) bool {
	if p.DistanceM <= 0 || p.Sport == "strength" {
		return false
	}
	if p.Intensity == "easy" && (p.Sport == "run" || p.Sport == "bike") {
		return false
	}
	return true
}

// distanceComparable reports whether an activity and a session can be
// compared on distance. Only within a sport: 40 km on a bike says nothing
// about a planned 10 km run. An activity recorded without a distance — a
// treadmill run with no footpod, a swim with the watch in the bag — falls
// back to time.
func distanceComparable(a Activity, p PlannedSession) bool {
	return a.Sport == p.Sport && a.DistanceM > 0 && DistanceTargeted(p)
}

// setDuration changes a session's length and keeps its distance in
// proportion. A session shortened to three quarters of its time that still
// asks for the full distance is asking for a faster session, which is not
// what trimming it meant.
func setDuration(p *PlannedSession, mins int) {
	if p.DistanceM > 0 && p.DurationMin > 0 {
		p.DistanceM = math.Round(p.DistanceM * float64(mins) / float64(p.DurationMin))
	}
	p.DurationMin = mins
}

// Reconcile matches activities to planned sessions across a date range.
//
// Matching is global rather than greedy per activity: a high-scoring pair can
// otherwise steal a session that another activity matched better. Pairs are
// scored, sorted, and consumed best-first, with each activity and session used
// at most once.
func Reconcile(activities []Activity, sessions []PlannedSession, now time.Time) ReconcileResult {
	type pair struct {
		ai, si int
		score  float64
	}
	var pairs []pair

	for ai, a := range activities {
		// A user's own link is authoritative and never re-decided.
		if a.LinkSource == "user" || a.Archived || a.Sport == sportWalk {
			continue
		}
		for si, p := range sessions {
			if p.Archived {
				continue
			}
			if p.LinkedActivity != nil && *p.LinkedActivity != a.ID {
				continue
			}
			// A session the athlete marked done by hand, with no link, is
			// their statement about what happened. Matching it to some other
			// activity would silently overwrite that — and the sessions most
			// likely to be marked manually are exactly the ones the watch
			// never recorded, so any match here is a guess against a person
			// who already gave the answer.
			if p.LinkedActivity == nil && isDoneStatus(p.Status) {
				continue
			}
			// Only consider sessions within a few days of the activity;
			// anything further apart is not the same session.
			// Compared as local calendar days: truncating the activity to a
			// UTC day put a Denver evening workout on the next date.
			pd, err := time.ParseInLocation("2006-01-02", p.Date, time.Local)
			if err != nil {
				continue
			}
			ad, err := time.ParseInLocation("2006-01-02", LocalDate(a.StartTime), time.Local)
			if err != nil {
				continue
			}
			if math.Abs(math.Round(pd.Sub(ad).Hours()/24)) > 2 {
				continue
			}
			if s := LinkScore(a, p); s >= suggestThreshold {
				pairs = append(pairs, pair{ai, si, s})
			}
		}
	}

	sort.Slice(pairs, func(i, j int) bool { return pairs[i].score > pairs[j].score })

	usedA := map[int]bool{}
	usedS := map[int]bool{}
	res := ReconcileResult{}

	for _, pr := range pairs {
		if usedA[pr.ai] || usedS[pr.si] {
			continue
		}
		a, p := activities[pr.ai], sessions[pr.si]
		status, reason := deriveStatus(a, p)

		if pr.score >= autoLinkThreshold {
			usedA[pr.ai], usedS[pr.si] = true, true
			res.Linked = append(res.Linked, LinkResult{
				ActivityID: a.ID, PlannedSessionID: p.ID,
				Score: round2(pr.score), Status: status, Auto: true, Reason: reason,
			})
		} else {
			// Below the auto threshold: offer it, but leave both free in case
			// something better turns up. Only the best suggestion per activity
			// is kept.
			if !usedA[pr.ai] {
				res.Suggestions = append(res.Suggestions, LinkSuggestion{
					Activity: a, Session: p, Score: round2(pr.score),
					Status: status, Reason: reason,
				})
				usedA[pr.ai] = true
			}
		}
	}

	// Anything planned, in the past, with nothing linked to it is missed —
	// but only once enough time has passed that it is not merely unlogged.
	cutoff := now.AddDate(0, 0, -missedAfterDays).Format("2006-01-02")
	for si, p := range sessions {
		if usedS[si] || p.LinkedActivity != nil || p.Archived {
			continue
		}
		if p.Status == "completed" || p.Status == "modified" || p.Status == "substituted" {
			continue
		}
		if p.Date <= cutoff {
			res.Missed = append(res.Missed, p.ID)
		}
	}

	// Unplanned activities still count toward fitness — they are simply
	// reported separately from plan compliance.
	//
	// Only days that actually had a plan are considered: an activity from
	// before any plan existed is not "unplanned" in any useful sense, and
	// counting it would make the number meaningless.
	plannedDays := map[string]bool{}
	for _, p := range sessions {
		if !p.Archived {
			plannedDays[p.Date] = true
		}
	}
	for ai, a := range activities {
		if usedA[ai] || a.PlannedSessionID != nil || a.Archived {
			continue
		}
		if plannedDays[LocalDate(a.StartTime)] {
			res.Unplanned = append(res.Unplanned, a.ID)
		}
	}

	return res
}

// moveSessionToActivity puts a linked session on the day the work was actually
// done, remembering where it was planned.
//
// Without this a session linked across a day boundary stays on its planned
// date showing "completed", while the activity renders on the day it really
// happened — the same training twice, on two days, and a calendar that no
// longer says what the athlete did. The 48-hour matching window in Reconcile
// means this is routine rather than exotic: an early Sunday ride matched to a
// Saturday long ride is a normal weekend.
//
// PlannedDate is set only on the first move, so re-linking or re-running
// reconciliation cannot lose the original intent by overwriting it with an
// already-moved date. It stays set while the session is away from home, which
// is what unlinking reads to put it back.
func moveSessionToActivity(p *PlannedSession, a Activity) {
	day := LocalDate(a.StartTime)
	if day == "" || day == p.Date {
		return
	}
	if p.PlannedDate == "" {
		p.PlannedDate = p.Date
	}
	p.Date = day
	// Landing back on the original day — say the athlete re-linked the
	// activity that was there all along — means the session is home again and
	// there is no move left to describe.
	if p.PlannedDate == p.Date {
		p.PlannedDate = ""
	}
}

// restoreSessionDate returns a moved session to the day it was planned.
//
// Called when a link is broken: the reason the session was somewhere else was
// the activity, so without the activity it belongs back on the plan's day.
func restoreSessionDate(p *PlannedSession) {
	if p.PlannedDate == "" {
		return
	}
	p.Date = p.PlannedDate
	p.PlannedDate = ""
}

// ApplyReconcile writes a reconciliation onto the activities and sessions.
// Returns the updated copies; the caller persists them.
func ApplyReconcile(res ReconcileResult, activities []Activity, sessions []PlannedSession) ([]Activity, []PlannedSession) {
	actByID := map[int]int{}
	for i, a := range activities {
		actByID[a.ID] = i
	}
	sesByID := map[int]int{}
	for i, s := range sessions {
		sesByID[s.ID] = i
	}

	for _, l := range res.Linked {
		if i, ok := actByID[l.ActivityID]; ok {
			activities[i].PlannedSessionID = &l.PlannedSessionID
			activities[i].LinkConfidence = l.Score
			activities[i].LinkSource = "auto"
		}
		if i, ok := sesByID[l.PlannedSessionID]; ok {
			id := l.ActivityID
			sessions[i].LinkedActivity = &id
			sessions[i].Status = l.Status
			// The reason was computed and then discarded, so the calendar
			// showed a bare "Modified" badge with nothing to explain it.
			sessions[i].LinkNote = l.Reason
			// The session follows the training onto the day it happened.
			if ai, ok := actByID[l.ActivityID]; ok {
				moveSessionToActivity(&sessions[i], activities[ai])
			}
		}
	}
	for _, id := range res.Missed {
		if i, ok := sesByID[id]; ok {
			sessions[i].Status = "missed"
			sessions[i].LinkNote = ""
		}
	}
	return activities, sessions
}

// saveReconciled applies a reconciliation and saves the lists it changed. Most
// runs only find the links that are already there, and saving a whole list to
// change nothing costs a read and a comparison of every row in it.
func (a *API) saveReconciled(uid int, res ReconcileResult, acts []Activity, sessions []PlannedSession) {
	actsWere, sessionsWere := slices.Clone(acts), slices.Clone(sessions)
	acts, sessions = ApplyReconcile(res, acts, sessions)
	if !slices.EqualFunc(acts, actsWere, sameLink) {
		a.S.SetActivities(uid, acts)
	}
	if !reflect.DeepEqual(sessions, sessionsWere) {
		a.S.SetSessions(uid, sessions)
	}
}

// sameLink compares what ApplyReconcile sets on an activity.
func sameLink(a, b Activity) bool {
	return a.ID == b.ID && equalID(a.PlannedSessionID, b.PlannedSessionID) &&
		a.LinkConfidence == b.LinkConfidence && a.LinkSource == b.LinkSource
}

func equalID(a, b *int) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// Compliance summarises a week once reconciliation has run.
type Compliance struct {
	WeekStart   string `json:"week_start"`
	Planned     int    `json:"planned"`
	Completed   int    `json:"completed"`
	Modified    int    `json:"modified"`
	Substituted int    `json:"substituted"`
	Missed      int    `json:"missed"`
	Unplanned   int    `json:"unplanned"`
	// NotMotivated is how many of the missed sessions the athlete says they
	// did not feel like doing, and NotMotivatedMinutes their planned time.
	// Neither time nor energy ran out, so they do not say the plan is too big.
	NotMotivated        int     `json:"missed_not_motivated,omitempty"`
	NotMotivatedMinutes int     `json:"-"`
	CompliancePct       float64 `json:"compliance_pct"`
	PlannedLoad         Vectors `json:"planned_load"`
	ActualLoad          Vectors `json:"actual_load"`
	LoadRatio           float64 `json:"load_ratio"`
	KeySessionsHit      int     `json:"key_sessions_hit"`
	KeySessions         int     `json:"key_sessions"`
	Note                string  `json:"note"`

	// Minutes, because a session count cannot tell "did not train" from
	// "trained, just not what was planned" — and those call for opposite
	// responses. A week at 0% completion with nine hours recorded is not a
	// plan that is too big.
	PlannedMinutes   int            `json:"planned_minutes"`
	ActualMinutes    int            `json:"actual_minutes"`
	UnplannedMinutes int            `json:"unplanned_minutes"`
	MinutesBySport   map[string]int `json:"minutes_by_sport,omitempty"`
	// OffPlan marks a week where most sessions went undone but the athlete
	// still did at least most of the planned time in the planned sports.
	// The plan was not followed; it was not too big. Revising volume down on
	// such a week shrinks the plan below what the athlete is actually doing.
	OffPlan bool `json:"off_plan"`
}

// offPlanMinutesShare is how much of the planned time, in the planned sports,
// has to have happened for a poorly-completed week to count as off-plan
// rather than under-trained.
const offPlanMinutesShare = 0.75

// ComputeCompliance scores one week. Substituted sessions count as done — you
// trained, and the transfer matrix already credits what it built.
func ComputeCompliance(weekStart string, sessions []PlannedSession, activities []Activity) Compliance {
	c := Compliance{WeekStart: weekStart}
	linked := map[int]bool{}

	plannedSports := map[string]bool{}
	for _, s := range sessions {
		c.Planned++
		if s.Key {
			c.KeySessions++
		}
		c.PlannedLoad = c.PlannedLoad.Add(s.Vectors)
		c.PlannedMinutes += s.DurationMin
		plannedSports[s.Sport] = true
		switch s.Status {
		case "completed":
			c.Completed++
			if s.Key {
				c.KeySessionsHit++
			}
		case "modified":
			c.Modified++
			if s.Key {
				c.KeySessionsHit++
			}
		case "substituted":
			c.Substituted++
			if s.Key {
				c.KeySessionsHit++
			}
		case "missed":
			c.Missed++
			if notMotivated(s) {
				c.NotMotivated++
				c.NotMotivatedMinutes += s.DurationMin
			}
		}
		if s.LinkedActivity != nil {
			linked[*s.LinkedActivity] = true
		}
	}

	inPlannedSports := 0
	for _, a := range activities {
		c.ActualLoad = c.ActualLoad.Add(a.Vectors)
		mins := a.DurationS / 60
		if a.Sport == sportWalk { // its load counts above; the time is not training done
			continue
		}
		c.ActualMinutes += mins
		if c.MinutesBySport == nil {
			c.MinutesBySport = map[string]int{}
		}
		c.MinutesBySport[a.Sport] += mins
		if plannedSports[a.Sport] {
			inPlannedSports += mins
		}
		if !linked[a.ID] {
			c.Unplanned++
			c.UnplannedMinutes += mins
		}
	}

	done := c.Completed + c.Modified + c.Substituted
	if c.Planned > 0 {
		c.CompliancePct = round1(float64(done) / float64(c.Planned) * 100)
	}
	// Only the planned sports count toward this: an afternoon of walking
	// does not stand in for a missed swim and a missed ride.
	c.OffPlan = c.Planned > 0 && c.CompliancePct < 50 && c.PlannedMinutes > 0 &&
		float64(inPlannedSports) >= offPlanMinutesShare*float64(c.PlannedMinutes)
	if c.PlannedLoad.AerobicLoad > 0 {
		c.LoadRatio = round2(c.ActualLoad.AerobicLoad / c.PlannedLoad.AerobicLoad)
	}
	c.Note = complianceNote(c)
	return c
}

// reasonNotMotivated is one of the answers offered for a missed session
// (MISSED_REASONS in frontend/src/lib/format.js).
const reasonNotMotivated = "not motivated"

// notMotivated reads the start of the reason, since the athlete can add to it.
func notMotivated(s PlannedSession) bool {
	return s.Status == "missed" &&
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.StatusNote)), reasonNotMotivated)
}

// Fit is the week as evidence of whether the plan is too big: the share of
// sessions done and the minutes planned, without those skipped for want of
// motivation. ok is false when nothing else was planned.
func (c Compliance) Fit() (pct float64, plannedMinutes int, ok bool) {
	n := c.Planned - c.NotMotivated
	if n <= 0 {
		return 0, 0, false
	}
	done := c.Completed + c.Modified + c.Substituted
	return float64(done) / float64(n) * 100, c.PlannedMinutes - c.NotMotivatedMinutes, true
}

// complianceNote says what the numbers mean, since the headline percentage
// hides the distinction that matters — whether the key sessions happened.
func complianceNote(c Compliance) string {
	switch {
	case c.Planned == 0:
		return "Nothing was planned for this week."
	case c.OffPlan:
		return fmt.Sprintf(
			"Trained off-plan: %.0f%% of sessions done, but %.1fh recorded against %.1fh planned. "+
				"The plan was not followed, not too big.",
			c.CompliancePct, float64(c.ActualMinutes)/60, float64(c.PlannedMinutes)/60)
	case c.KeySessions > 0 && c.KeySessionsHit == c.KeySessions && c.Missed > 0:
		return fmt.Sprintf(
			"Missed %d session(s) but hit every key session — the week's primary stimulus landed.", c.Missed)
	case c.KeySessions > 0 && c.KeySessionsHit < c.KeySessions:
		return fmt.Sprintf(
			"Missed %d of %d key session(s). That matters more than the overall count.",
			c.KeySessions-c.KeySessionsHit, c.KeySessions)
	case c.Unplanned > 0 && c.LoadRatio > 1.15:
		return fmt.Sprintf(
			"Trained more than planned (%.0f%% of planned load), including %d unplanned session(s).",
			c.LoadRatio*100, c.Unplanned)
	case c.CompliancePct >= 90:
		return "Followed the plan closely."
	case c.CompliancePct >= 70:
		return "Mostly on plan."
	default:
		return fmt.Sprintf("Only %.0f%% of planned sessions were done.", c.CompliancePct)
	}
}

// isDoneStatus reports whether a session has been accounted for — by
// reconciliation or by the athlete saying so.
func isDoneStatus(s string) bool {
	switch s {
	case "completed", "modified", "substituted":
		return true
	}
	return false
}

// validSessionStatus reports whether a status is one the app understands.
//
// Guarded because status drives compliance, which drives the weekly
// assessment: a typo'd value would silently count as neither done nor missed
// and quietly skew everything downstream.
func validSessionStatus(s string) bool {
	switch s {
	case "planned", "completed", "missed", "modified", "substituted":
		return true
	}
	return false
}

// activityKey identifies an activity that has no Garmin id.
//
// Sport plus start time to the second. Two genuinely distinct sessions do not
// begin at the same instant in the same sport, and Garmin sometimes returns
// activities with no id at all — those bypassed id-based dedup entirely and
// were re-inserted on every sync.
func activityKey(sport string, start time.Time) string {
	return sport + "|" + start.UTC().Format(time.RFC3339)
}

// ComplianceDate is the day a session should be scored against.
//
// Where it was planned, not where it ended up. A Saturday session completed on
// Sunday moves into the next week, and scoring it there would drop it from the
// week whose plan it belonged to — that week's compliance would improve
// because the athlete was a day late, which is backwards.
//
// The calendar still shows the session on the day it was done; only the
// week it counts toward stays put.
func (p PlannedSession) ComplianceDate() string {
	if p.PlannedDate != "" {
		return p.PlannedDate
	}
	return p.Date
}
