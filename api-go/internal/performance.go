package internal

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// What the athlete's tests say about intensity, in the units a session is
// prescribed in.
//
// The reference values from testing — FTP, swim CSS, a run reference, 1RMs —
// fed race prediction and readiness, but never the planner. So every session
// came out as "steady aerobic effort" or "5k pace": words, where the athlete
// had already paid for numbers. A 70.3 is raced at a specific fraction of
// threshold in each discipline, and a plan that cannot say what that fraction
// is cannot train it.
//
// Zones are computed here rather than left to the model. The arithmetic is
// standard and deterministic, and a model asked to derive "76–90% of 212 W"
// will occasionally get it wrong in a way nobody notices until the session.

// staleTestDays is when a reference is old enough to say so. Eight weeks is
// about how long a build takes to move threshold measurably.
const staleTestDays = 56

// latestTest returns the most recent result of a kind that was applied to the
// references, or of any kind when applied does not matter.
func latestTest(tests []TestResult, kinds ...TestKind) (TestResult, bool) {
	want := map[TestKind]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	var best TestResult
	found := false
	for _, t := range tests {
		if !want[t.Kind] || t.notForPredictions() {
			continue
		}
		if !found || t.Date > best.Date {
			best, found = t, true
		}
	}
	return best, found
}

func testAge(t TestResult, now time.Time) (int, bool) {
	d, err := time.Parse("2006-01-02", t.Date)
	if err != nil {
		return 0, false
	}
	return int(now.Sub(d).Hours() / 24), true
}

// describeSource says where a reference came from and how old it is.
func describeSource(m map[string]any, t TestResult, ok bool, now time.Time) {
	if !ok {
		return
	}
	m["tested"] = t.Date
	if age, ok := testAge(t, now); ok {
		m["age_days"] = age
		if age > staleTestDays {
			m["stale"] = true
		}
	}
}

// paceRange formats a pace band, slower bound last.
func paceRange(fast, slow float64, unit string) string {
	return fmt.Sprintf("%s–%s %s", fmtPace(fast), fmtPace(slow), unit)
}

// BuildPerformanceProfile turns references and test history into intensity
// targets. Returns nil when nothing useful is known.
//
// Missing references are listed by the test that would supply them, so the
// planner can say what would sharpen the plan rather than silently writing
// effort-based sessions forever.
func BuildPerformanceProfile(refs AthleteRefs, tests []TestResult, units string,
	now time.Time) map[string]any {

	out := map[string]any{}
	var missing []string
	imperial := units != "metric"

	// Bike: FTP and power zones (Coggan).
	if refs.FTPWatts > 0 {
		ftp := refs.FTPWatts
		w := func(lo, hi float64) string {
			return fmt.Sprintf("%.0f–%.0f W", ftp*lo, ftp*hi)
		}
		bike := map[string]any{
			"ftp_w": math.Round(ftp),
			"zones": map[string]string{
				"recovery":  fmt.Sprintf("under %.0f W", ftp*0.55),
				"endurance": w(0.56, 0.75),
				"tempo":     w(0.76, 0.90),
				"threshold": w(0.91, 1.05),
				"vo2max":    w(1.06, 1.20),
			},
			// The intensity a 70.3 bike leg is usually held at, so race-pace
			// work in training has a number to practise.
			"half_iron_race_power": w(0.70, 0.78),
		}
		if refs.WeightKg > 0 {
			bike["w_per_kg"] = math.Round(ftp/refs.WeightKg*100) / 100
		}
		t, ok := latestTest(tests, TestFTP20)
		describeSource(bike, t, ok, now)
		out["bike"] = bike
	} else {
		missing = append(missing, "bike FTP (20-minute FTP test)")
	}

	// Swim: CSS and pace zones per 100.
	if refs.SwimCSSPer100S > 0 {
		css := refs.SwimCSSPer100S // per 100 m
		unit := "/100m"
		if imperial {
			css *= metresPerYard // per 100 yd
			unit = "/100yd"
		}
		swim := map[string]any{
			"css": fmtPace(css) + " " + unit,
			"zones": map[string]string{
				"easy":      paceRange(css+10, css+15, unit),
				"aerobic":   paceRange(css+5, css+8, unit),
				"threshold": paceRange(css-2, css+2, unit),
				"fast":      paceRange(css-5, css-3, unit),
				"race_70_3": paceRange(css+3, css+6, unit),
			},
		}
		t, ok := latestTest(tests, TestCSS)
		if ok {
			if lt := t.Derived["lt_per_100yd_s"]; lt > 0 {
				v := lt
				if !imperial {
					v = lt / metresPerYard
				}
				swim["lactate_threshold"] = fmtPace(v) + " " + unit
			}
		}
		describeSource(swim, t, ok, now)
		out["swim"] = swim
	} else {
		missing = append(missing, "swim CSS (CSS test: 400 + 200 time trial)")
	}

	// Run: threshold from the reference effort via Riegel, then zones as
	// multiples of threshold pace.
	if refs.RunRefDistanceM > 0 && refs.RunRefTimeS > 0 {
		exp := refs.RunExponent
		if exp <= 0 {
			exp = riegelExponent
		}
		// Threshold is roughly the pace sustainable for an hour: solve the
		// Riegel curve for the distance whose predicted time is 3600 s.
		thrDist := refs.RunRefDistanceM * math.Pow(3600/refs.RunRefTimeS, 1/exp)
		perUnit := 1000.0
		unit := "/km"
		if imperial {
			perUnit, unit = metresPerMile, "/mi"
		}
		thr := 3600 / thrDist * perUnit // seconds per unit at threshold
		half := PredictRun(refs.RunRefDistanceM, refs.RunRefTimeS, 21097.5, exp)
		pace := func(lo, hi float64) string { return paceRange(thr*lo, thr*hi, unit) }
		run := map[string]any{
			"reference":      fmt.Sprintf("%s in %s", FormatDistance(refs.RunRefDistanceM, "run"), FormatDuration(int(refs.RunRefTimeS))),
			"threshold_pace": fmtPace(thr) + " " + unit,
			"zones": map[string]string{
				"easy":      pace(1.20, 1.32),
				"steady":    pace(1.08, 1.14),
				"tempo":     pace(1.03, 1.06),
				"threshold": pace(0.99, 1.02),
				"intervals": pace(0.92, 0.96),
			},
			"predicted_half_marathon": FormatDuration(int(half)),
			// Off the bike a 70.3 run is slower than a standalone half; the
			// factor is the same one race prediction uses.
			"half_iron_run_pace": fmtPace(half*runOffBikeFactor("triathlon_70.3")/21097.5*perUnit) + " " + unit,
			"riegel_exponent":    exp,
		}
		t, ok := latestTest(tests, TestRunTT, TestRunThresh)
		describeSource(run, t, ok, now)
		out["run"] = run
	} else {
		missing = append(missing, "run reference (30-minute threshold run or a time trial)")
	}

	// Strength: the latest 1RM per lift, so loads can be prescribed.
	lifts := map[string]map[string]any{}
	for _, t := range tests {
		if t.Kind != TestOneRM {
			continue
		}
		v := t.Derived["one_rm_lb"]
		if v <= 0 {
			continue
		}
		name := t.Notes
		if name == "" {
			name = "unspecified lift"
		}
		if cur, ok := lifts[name]; ok && cur["tested"].(string) >= t.Date {
			continue
		}
		lifts[name] = map[string]any{"one_rm_lb": math.Round(v), "tested": t.Date}
	}
	if len(lifts) > 0 {
		names := make([]string, 0, len(lifts))
		for n := range lifts {
			names = append(names, n)
		}
		sort.Strings(names)
		var list []map[string]any
		for _, n := range names {
			m := lifts[n]
			m["lift"] = n
			list = append(list, m)
		}
		out["strength_1rm"] = list
	}

	if refs.WeightKg > 0 {
		out["body_weight_lb"] = math.Round(KgToPounds(refs.WeightKg))
	}
	if t, ok := latestTest(tests, TestRestingHR); ok {
		if v := t.Derived["resting_hr"]; v > 0 {
			out["resting_hr"] = math.Round(v)
		}
	}

	if len(missing) > 0 {
		out["missing"] = missing
	}
	// Nothing to prescribe from: only the missing list and maybe a weight.
	if out["bike"] == nil && out["swim"] == nil && out["run"] == nil &&
		out["strength_1rm"] == nil {
		if len(missing) == 0 {
			return nil
		}
	}
	return out
}

// performanceFor is the profile as the planner sees it: measured values
// only, or nil when nothing has been measured.
//
// Tests only ever add to a plan. A discipline without one is planned exactly
// as it was before test values reached the planner — the model is not told
// what is missing, is not asked to schedule tests, and does not mention them.
// The missing list is for the athlete (the plan check), never for the brief:
// telling a model "no FTP" invites it to plan around the gap, and an untested
// athlete's plan must not come out worse than it used to.
//
// Archived results, and archived tests, are not in it.
func (a *API) performanceFor(uid int, user User) map[string]any {
	tests := a.testsLive(uid)
	p := BuildPerformanceProfile(a.S.Refs(uid), tests, user.Units, a.S.Now())
	archived := map[string]bool{}
	for _, k := range a.S.ArchivedTests(uid) {
		archived[k] = true
	}
	var customs []CustomProtocol
	for _, c := range a.customs(uid) {
		if !archived[string(c.Kind)] {
			customs = append(customs, c)
		}
	}
	if ct := customTestsSummary(tests, customs); len(ct) > 0 {
		if p == nil {
			p = map[string]any{}
		}
		p["custom_tests"] = ct
	}
	return briefPerformance(p)
}

// customTestsSummary describes the athlete's own benchmarks in terms a
// planner can use: what each measures, its latest value in its own units,
// and which way it is moving.
//
// Only tests with at least one result appear — a defined test never done
// says nothing about the athlete.
func customTestsSummary(tests []TestResult, customs []CustomProtocol) []map[string]any {
	var out []map[string]any
	for _, c := range customs {
		var rs []TestResult
		for _, t := range tests {
			if t.Kind == c.Kind {
				if _, ok := t.Derived["value"]; ok {
					rs = append(rs, t)
				}
			}
		}
		if len(rs) == 0 {
			continue
		}
		sort.SliceStable(rs, func(i, j int) bool { return rs[i].Date < rs[j].Date })
		last := rs[len(rs)-1]
		m := map[string]any{
			"name":       c.Name,
			"measures":   c.Measures,
			"value_type": c.ValueType,
			"latest":     CustomDisplay(c, last.Derived["value"]),
			"tested":     last.Date,
			"results":    len(rs),
		}
		if c.Discipline != "" {
			m["discipline"] = c.Discipline
		}
		if c.Unit != "" {
			m["unit"] = c.Unit
		}
		if len(rs) > 1 {
			prev := rs[len(rs)-2].Derived["value"]
			cur := last.Derived["value"]
			m["previous"] = CustomDisplay(c, prev)
			switch {
			case prev == 0 || math.Abs(cur-prev)/math.Abs(prev) < 0.01:
				m["trend"] = "flat"
			case (cur > prev) == c.HigherIsBetter:
				m["trend"] = "improving"
			default:
				m["trend"] = "declining"
			}
		}
		out = append(out, m)
	}
	return out
}

// briefPerformance strips a profile down to what was measured, and drops it
// entirely when no discipline or lift has a number to prescribe from.
func briefPerformance(p map[string]any) map[string]any {
	if p == nil {
		return nil
	}
	if p["bike"] == nil && p["swim"] == nil && p["run"] == nil &&
		p["strength_1rm"] == nil && p["custom_tests"] == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range p {
		if k == "missing" {
			continue
		}
		// Staleness stays visible in the profile the athlete sees, but the
		// model gets the number alone: an eight-week-old FTP is still a far
		// better target than none, and "stale" only prompted hedging.
		if m, ok := v.(map[string]any); ok {
			cp := map[string]any{}
			for mk, mv := range m {
				if mk != "stale" {
					cp[mk] = mv
				}
			}
			v = cp
		}
		out[k] = v
	}
	return out
}
