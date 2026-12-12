package internal

import (
	"math"
	"strings"
	"testing"
	"time"
)

// pastBlock is a finished block that predicted a gain in FTP from 200 W, and
// the training done in it as a share of what was planned.
func pastBlock(t *testing.T, start time.Time, trained float64) (TrainingBlock, []Activity) {
	t.Helper()
	b := triBlock(t, start)
	tests := []TestResult{ftpResult(start.AddDate(0, 0, -3), 200)}
	PlanBenchmarks(&b, map[string]float64{"bike": 1}, tests, User{Experience: "recreational"}, 7, nil, start)
	if len(b.Benchmarks) != 1 || b.Benchmarks[0].Expected == nil {
		t.Fatal("no prediction to learn from")
	}
	var acts []Activity
	for _, w := range b.Weeks {
		acts = append(acts, Activity{Sport: "bike", StartTime: mustDate(w.WeekStart).Add(40 * time.Hour),
			DurationS: int(w.Hours * 3600 * trained)})
	}
	return b, acts
}

func ftpResult(d time.Time, watts float64) TestResult {
	return TestResult{Kind: TestFTP20, Date: d.Format("2006-01-02"),
		Derived: map[string]float64{trendMetrics[TestFTP20].metric: watts}}
}

// resultAt is a test on the block's last checkpoint that gained `times` what
// was predicted.
func resultAt(b TrainingBlock, times float64) TestResult {
	e := b.Benchmarks[0].Expected
	return ftpResult(mustDate(e.By), 200*(1+e.Gain*times))
}

func TestRatesMoveTowardsWhatTheAthleteActuallyGains(t *testing.T) {
	b, acts := pastBlock(t, sunday(), 1)
	fit := FitBenchmarkRates([]TrainingBlock{b}, []TestResult{resultAt(b, 2)}, acts)[TestFTP20]
	// One result against a prior worth two: (2 + 2) / 3.
	if fit.Results != 1 || math.Abs(fit.Multiplier-1.33) > 0.03 {
		t.Errorf("after one result at twice the prediction: %+v", fit)
	}
	slow := FitBenchmarkRates([]TrainingBlock{b}, []TestResult{resultAt(b, 0)}, acts)[TestFTP20]
	if slow.Multiplier >= 1 || slow.Multiplier < 0.6 {
		t.Errorf("after one flat result: %+v", slow)
	}
	// The same block rebuilt is the same evidence.
	again := FitBenchmarkRates([]TrainingBlock{b, b}, []TestResult{resultAt(b, 2)}, acts)[TestFTP20]
	if again != fit {
		t.Errorf("a rebuilt block counted twice: %+v", again)
	}

	next := triBlock(t, sunday())
	tests := []TestResult{ftpResult(sunday().AddDate(0, 0, -3), 220)}
	PlanBenchmarks(&next, map[string]float64{"bike": 1}, tests, User{Experience: "recreational"}, 7, nil, sunday())
	typical := next.Benchmarks[0].Expected.Gain
	PlanBenchmarks(&next, map[string]float64{"bike": 1}, tests, User{Experience: "recreational"}, 7,
		map[TestKind]RateFit{TestFTP20: fit}, sunday())
	e := next.Benchmarks[0].Expected
	if e.Gain <= typical || e.Fit != fit.Multiplier || !strings.Contains(e.Basis, "your 1 earlier result") {
		t.Errorf("fitted prediction %+v, typical gain %.3f", e, typical)
	}
	// Judged against the typical rate, so fits do not stack on fits.
	next.Benchmarks[0].Expected.Gain = typical * 1.33
	next.Benchmarks[0].Expected.Fit = 1.33
	hit := ftpResult(mustDate(e.By), 220*(1+typical))
	if f := FitBenchmarkRates([]TrainingBlock{next}, []TestResult{hit}, acts)[TestFTP20]; math.Abs(f.Multiplier-1) > 0.03 {
		t.Errorf("a typical gain after a fitted prediction: %+v, want about 1", f)
	}
}

func TestNothingIsLearnedFromABlockThatWasNotDone(t *testing.T) {
	b, acts := pastBlock(t, sunday(), 0.5)
	if fits := FitBenchmarkRates([]TrainingBlock{b}, []TestResult{resultAt(b, 0)}, acts); len(fits) != 0 {
		t.Errorf("learned %+v from half the training", fits)
	}
	full, acts := pastBlock(t, sunday(), 1)
	soon := ftpResult(sunday().AddDate(0, 0, 10), 230)
	if fits := FitBenchmarkRates([]TrainingBlock{full}, []TestResult{soon}, acts); len(fits) != 0 {
		t.Errorf("learned %+v from a test ten days later", fits)
	}
	if fits := FitBenchmarkRates(nil, nil, nil); len(fits) != 0 {
		t.Errorf("learned %+v from nothing", fits)
	}
}

func TestAFitIsBounded(t *testing.T) {
	b, acts := pastBlock(t, sunday(), 1)
	var blocks []TrainingBlock
	var tests []TestResult
	for i := 0; i < 8; i++ {
		c := b
		c.Benchmarks = append([]BlockBenchmark(nil), b.Benchmarks...)
		base := *b.Benchmarks[0].Baseline
		base.Date = mustDate(base.Date).AddDate(0, 0, -i).Format("2006-01-02")
		c.Benchmarks[0].Baseline = &base
		blocks = append(blocks, c)
	}
	tests = append(tests, resultAt(b, 50))
	if f := FitBenchmarkRates(blocks, tests, acts)[TestFTP20]; f.Multiplier != fitHigh {
		t.Errorf("eight extraordinary results give %+v, want the bound %.1f", f, fitHigh)
	}
}
