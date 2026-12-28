package internal

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

const easyRun = "- settle in, 5 min: very easy. Relax.\n- steady part, 30 min: easy, 9:30–10:30 /mi, on grass. Hold back.\n- finish, 5 min: ease off to the end"

// The shape of a real treadmill run and trainer ride. The run's warm-up came to
// just a kilometre, which a watch set to miles does not lap at.
func TestAWarmUpOfAKilometreIsNotTheWatchsLap(t *testing.T) {
	run := "- settle in, 5 min: very easy.\n- steady part, 20 min: easy, 8:25–9:16 /mi, on grass.\n- finish, 5 min: ease off."
	laps := []Lap{{DurationS: 301, DistanceM: 1000.4}, mile(472), mile(484), {DurationS: 250, DistanceM: 832}, {DurationS: 295, DistanceM: 893}}
	_, s := CompareLaps("run", "imperial", run, laps)
	if repeats(s) != "1: laps 2–4, 1206 s faster" || s.note != "Steady part faster than planned: 7:59 /mi, planned 8:25–9:16 /mi." {
		t.Errorf("%+v", s)
	}
	ride := "- settle in, 10 min: very easy.\n- steady part, 45 min: easy, 128–171 W. Smooth.\n- finish, 5 min: easy to the end."
	five := func(s float64) Lap {
		return Lap{DurationS: s, DistanceM: 5 * metresPerMile, AvgPower: 160, Estimated: true}
	}
	laps = []Lap{{DurationS: 602, DistanceM: 3460, AvgPower: 130}, five(1246), five(1255), {DurationS: 198, DistanceM: 1262, AvgPower: 160, Estimated: true}, {DurationS: 299, DistanceM: 1770, AvgPower: 120}}
	_, s = CompareLaps("bike", "imperial", ride, laps)
	if repeats(s) != "1: laps 2–4, 2699 s on target" || s.note != "Steady part on target: about 160 W." {
		t.Errorf("%+v", s)
	}
}

// Calibrating a treadmill run corrects its distance and not its laps, which the
// watch still made at what it took for a mile.
func TestACalibratedTreadmillRunIsJudgedAtItsRealPace(t *testing.T) {
	text := "- settle in, 5 min: very easy.\n- steady part, 20 min: easy, 8:25–9:16 /mi.\n- finish, 5 min: ease off."
	laps := []Lap{{DurationS: 301, DistanceM: 1000.4}, mile(472), mile(484), {DurationS: 250, DistanceM: 832}, {DurationS: 295, DistanceM: 893}}
	run := Activity{Sport: "run", SubSport: "treadmill_running", DistanceM: 5230, GarminActivityID: 1}
	views, s := CompareLaps("run", "imperial", text, calibrated(laps, run))
	if repeats(s) != "1: laps 2–4, 1206 s on target" || s.note != "Steady part on target: 9:05 /mi." {
		t.Errorf("%+v", s)
	}
	total := 0.0
	for _, v := range views {
		total += v.DistanceM
	}
	if math.Abs(total-5230) > 0.1 || laps[0].DistanceM != 1000.4 {
		t.Errorf("laps add up to %.1f; the first was changed to %.1f", total, laps[0].DistanceM)
	}
	rec := record(0, [2]float64{300, 479}, [2]float64{1200, 479}, [2]float64{300, 479})
	counted := rec.D[len(rec.D)-1]
	run.DistanceM = counted * 0.88
	same := func(l Lap) Lap { return l }
	if s := compareRecording(run, "imperial", readSets(text), rec, same); s == nil || s.Repeats[0].Verdict != "on target" || rec.D[len(rec.D)-1] != counted {
		t.Errorf("the recording: %+v", s)
	}
	for _, a := range []Activity{{Sport: "run", SubSport: "running", DistanceM: 5230}, {Sport: "run", SubSport: "treadmill_running"},
		{Sport: "run", SubSport: "treadmill_running", DistanceM: 500}} {
		if got := calibrated(laps, a); got[0].DistanceM != 1000.4 {
			t.Errorf("%+v changed the laps", a)
		}
	}
}

func TestTheNoteCountsTheRepeats(t *testing.T) {
	easy := lap(120, 640)
	for _, c := range []struct {
		set  string
		laps []Lap
		want string
	}{
		{"4 × 5 min at threshold (7:04–7:17 /mi), 2 min easy after each",
			[]Lap{lap(600, 600), lap(300, 430), easy, lap(300, 460), easy, lap(300, 430), lap(300, 640)}, "2 of 4 repeats on target, 1 slower, 1 not found."},
		{"3 × 5 min at threshold (effort 7 to 8 out of 10), 2 min easy after each",
			[]Lap{lap(600, 600), lap(300, 430), easy, lap(300, 430), lap(300, 640)}, "2 of 3 repeats done."},
		{"3 × 5 min at threshold (7:04–7:17 /mi), 2 min easy after each", []Lap{lap(2400, 600)}, ""},
	} {
		if _, s := CompareLaps("run", "imperial", mainSet(20, c.set), c.laps); s == nil || s.note != c.want {
			t.Errorf("%s: %+v", c.set, s)
		}
	}
}

func mile(perMile float64) Lap { return lap(perMile, perMile) }

func repeats(s *setsView) string {
	var out []string
	if s != nil {
		for _, r := range s.Repeats {
			out = append(out, fmt.Sprintf("%d: laps %s, %.0f s %s", r.Rep, r.Laps, r.DurationS, r.Verdict))
		}
	}
	return strings.Join(out, "; ")
}

func TestLapsTheWatchMadeInsideARepeatAreJoined(t *testing.T) {
	easy := lap(120, 660)
	for _, c := range []struct {
		name, description string
		laps              []Lap
		want, summary     string
	}{
		{"three miles and what was left of an easy run", easyRun,
			[]Lap{lap(300, 660), mile(580), mile(585), mile(580), lap(55, 580), lap(300, 660)},
			"1: laps 2–5, 1800 s on target", "Found in the laps: on target."},
		{"so many miles that they are most of the laps", strings.Replace(easyRun, "30 min", "60 min", 1),
			[]Lap{lap(300, 660), mile(600), mile(600), mile(600), mile(600), mile(600), lap(590, 600), lap(300, 660)},
			"1: laps 2–7, 3590 s on target", "Found in the laps: on target."},
		{"pressed as the third mile ended", easyRun,
			[]Lap{lap(300, 660), mile(600), mile(600), mile(600), lap(300, 660)},
			"1: laps 2–4, 1800 s on target", "Found in the laps: on target."},
		{"a mile in the warm-up too", mainSet(24, "3 × 8 min at threshold (7:04–7:17 /mi), 2 min easy after each"),
			[]Lap{mile(570), lap(40, 570), mile(430), lap(50, 430), easy, mile(430), lap(50, 430), easy, mile(460), lap(20, 460), lap(300, 640)},
			"1: laps 3–4, 480 s on target; 2: laps 6–7, 480 s on target; 3: laps 9–10, 480 s slower",
			"3 of 3 repeats found in the laps: 2 on target, 1 slower."},
		// 7:20 is near enough 8 min to pass for the repeat by itself.
		{"the mile is most of the repeat", mainSet(16, "2 × 8 min at threshold (7:04–7:17 /mi), 2 min easy after each"),
			[]Lap{lap(600, 640), mile(440), lap(40, 380), easy, mile(430), lap(50, 430), easy, lap(300, 640)},
			"1: laps 2–3, 480 s on target; 2: laps 5–6, 480 s on target", "2 of 2 repeats found in the laps: 2 on target."},
	} {
		_, sets := CompareLaps("run", "imperial", c.description, c.laps)
		if got := repeats(sets); sets == nil || got != c.want || sets.Summary != c.summary {
			t.Errorf("%s:\n got %s | %+v\nwant %s | %s", c.name, got, sets, c.want, c.summary)
		}
	}
	views, _ := CompareLaps("run", "imperial", easyRun, []Lap{lap(300, 660), mile(580), mile(585), mile(580), lap(55, 580), lap(300, 660)})
	if got := reps(views); got != "2=1 , 3=1 , 4=1 , 5=1 " {
		t.Errorf("the pieces: %s", got)
	}
	// Nobody has to be told to press lap on an easy run.
	if _, sets := CompareLaps("run", "imperial", easyRun, []Lap{mile(600), mile(600), mile(600), lap(400, 600)}); sets != nil {
		t.Errorf("an easy run with nothing pressed: %+v", sets)
	}
}

// record is a run of stretches, each some seconds at a pace per mile, with a
// pace that wanders as GPS does.
func record(wander float64, stretches ...[2]float64) Recording {
	rec := Recording{T: []float64{0}, D: []float64{0}, HR: []int{100}, W: []int{0}}
	for _, s := range stretches {
		for range int(s[0] / 2) {
			i := len(rec.T)
			speed := 1 + wander*(math.Sin(float64(i)/7)+math.Sin(float64(i)/23))
			if s[1] > 0 {
				speed *= metresPerMile / s[1]
			} else {
				speed = 0
			}
			rec.T, rec.D = append(rec.T, rec.T[i-1]+2), append(rec.D, rec.D[i-1]+2*speed)
			rec.HR, rec.W = append(rec.HR, 150), append(rec.W, 0)
		}
	}
	return rec
}

func TestRepeatsNobodyLappedAreFoundInTheRecording(t *testing.T) {
	run := Activity{Sport: "run", GarminActivityID: 1}
	same := func(l Lap) Lap { return l }
	five := mainSet(25, "5 × 5 min at threshold (7:04–7:17 /mi), 2 min easy after each")
	warm, hard, rest, cool := [2]float64{600, 600}, [2]float64{300, 430}, [2]float64{120, 640}, [2]float64{300, 620}
	for _, c := range []struct {
		name, description string
		rec               Recording
		starts            []float64
		summary           string
	}{
		{"all five", five, record(0.03, warm, hard, rest, hard, rest, hard, rest, hard, rest, hard, cool),
			[]float64{600, 1020, 1440, 1860, 2280}, "No laps marked the repeats, but the pace shows 5 of 5: 5 on target."},
		{"stopped after three", five, record(0.03, warm, hard, rest, hard, rest, hard, cool),
			[]float64{600, 1020, 1440}, "No laps marked the repeats, but the pace shows 3 of 5: 3 on target."},
		{"stood still between them", five, record(0.03, warm, hard, [2]float64{120, 0}, hard, [2]float64{120, 0}, hard, cool),
			[]float64{600, 1020, 1440}, "No laps marked the repeats, but the pace shows 3 of 5: 3 on target."},
		{"short ones", mainSet(12, "6 × 1 min at interval pace (6:30–6:50 /mi), 1 min easy after each"),
			record(0.03, warm, [2]float64{60, 400}, [2]float64{60, 640}, [2]float64{60, 400}, [2]float64{60, 640}, [2]float64{60, 400}, cool),
			[]float64{600, 720, 840}, "No laps marked the repeats, but the pace shows 3 of 6: 3 on target."},
		{"one long tempo", mainSet(20, "steady at tempo, 7:21–7:34 /mi"), record(0.03, warm, [2]float64{1230, 450}, cool),
			[]float64{600}, "No lap marked it, but the pace shows it: on target."},
		{"easy running instead", five, record(0.03, [2]float64{2700, 600}), nil, ""},
		{"easy running with stops at the lights", five,
			record(0.03, warm, [2]float64{40, 0}, [2]float64{300, 600}, [2]float64{40, 0}, [2]float64{300, 600}, [2]float64{40, 0}, warm), nil, ""},
		{"an easy run by the clock", easyRun, record(0.03, [2]float64{300, 660}, [2]float64{1800, 600}, [2]float64{300, 660}),
			[]float64{300}, "No lap marked the steady part, so this is minutes 5 to 35, as planned: on target."},
		{"an easy run cut short", easyRun, record(0.03, [2]float64{1200, 600}), nil, ""},
	} {
		s := compareRecording(run, "imperial", readSets(c.description), c.rec, same)
		if s == nil {
			if c.starts != nil {
				t.Errorf("%s: nothing found", c.name)
			}
			continue
		}
		ok := len(s.Repeats) == len(c.starts) && s.Summary == c.summary
		for i := range min(len(s.Repeats), len(c.starts)) {
			ok = ok && math.Abs(s.Repeats[i].StartS-c.starts[i]) <= 15
		}
		if !ok {
			t.Errorf("%s: %+v", c.name, *s)
		}
	}
}

func TestARideIsSearchedByItsWatts(t *testing.T) {
	rec := record(0, [2]float64{900, 200}, [2]float64{480, 200}, [2]float64{180, 200}, [2]float64{480, 200}, [2]float64{600, 200})
	for i, at := range rec.T {
		rec.W[i] = 130 + i%30
		if at > 900 && at <= 1380 || at > 1560 && at <= 2040 {
			rec.W[i] = 235 + i%20
		}
	}
	p := readSets(mainSet(22, "2 × 8 min at threshold (228–262 W), 3 min easy after each"))
	road := Activity{Sport: "bike", SubSport: "road_biking", GarminActivityID: 1}
	same := func(l Lap) Lap { return l }
	if s := compareRecording(road, "imperial", p, rec, same); s == nil || s.Summary != "No laps marked the repeats, but the power shows 2 of 2: 2 on target." {
		t.Errorf("%+v", s)
	}
	for i := range rec.W {
		rec.W[i] = 0
	}
	if s := compareRecording(road, "imperial", p, rec, same); s != nil {
		t.Errorf("on the road without a meter: %+v", s)
	}
}

func TestABrokenRecordingIsNotUsed(t *testing.T) {
	for _, r := range []Recording{{}, {T: []float64{0, 1}, D: []float64{0}, HR: []int{0, 0}, W: []int{0, 0}},
		{T: []float64{0, 0}, D: []float64{0, 1}, HR: []int{0, 0}, W: []int{0, 0}}} {
		if r.valid() {
			t.Errorf("%+v passed", r)
		}
	}
}
