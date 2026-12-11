// Command planner-eval writes one week for each of a fixed set of athletes
// and grades it, so planners can be compared on the same ground: the
// built-in planner, a model, a prompt change, a per-sport specialist.
//
//	cd api-go
//	go run ./cmd/planner-eval                       # built-in planner, every scenario
//	go run ./cmd/planner-eval -only deadlift        # scenarios whose id contains "deadlift"
//	go run ./cmd/planner-eval -out run.json         # keep the results
//	go run ./cmd/planner-eval -compare run.json     # and show the change from a kept run
//	go run ./cmd/planner-eval -briefs briefs/       # also save each brief as sent
//	go run ./cmd/planner-eval -planner http://localhost:8000 -ai local.json
//	                                                # through the planner service, with a model
//
// Each scenario starts from a fresh copy of the generated demo data at a
// fixed date, with the athlete's events, goals, preferences and (optionally)
// history replaced. The week is written through the same code path as the
// week dialog, unattended, and graded by internal.EvalWeek. Scenarios are
// JSON files in eval/scenarios; see eval/README.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
)

type scenarioGoal struct {
	internal.Goal
	// Event links the goal to one of the scenario's events, by name.
	Event string `json:"event,omitempty"`
}

type busy struct {
	Date  string `json:"date"`
	Start string `json:"start"`
	End   string `json:"end"`
}

type profile struct {
	Experience         string  `json:"experience,omitempty"`
	TypicalWeeklyHours float64 `json:"typical_weekly_hours,omitempty"`
	ShiftWorker        *bool   `json:"shift_worker,omitempty"`
	WorkStart          string  `json:"work_start,omitempty"`
	WorkEnd            string  `json:"work_end,omitempty"`
}

type scenario struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	// Today is the date the scenario is set on. The demo data is generated
	// up to it, so a scenario is the same on every run.
	Today string `json:"today"`
	// Athlete is the demo account to start from: jordan (triathlon and
	// hunting, desk hours) or alex (sprint triathlon, shift work).
	Athlete string   `json:"athlete"`
	Profile *profile `json:"profile,omitempty"`
	// History, when set, replaces the generated history: hours per week by
	// sport over HistoryWeeks (default 12).
	History      map[string]float64 `json:"history,omitempty"`
	HistoryWeeks int                `json:"history_weeks,omitempty"`
	// Events and Goals replace the athlete's own. Focus choices in
	// Preferences name events and goals rather than giving their keys.
	Events      []internal.Event         `json:"events"`
	Goals       []scenarioGoal           `json:"goals"`
	Preferences internal.PlanPreferences `json:"preferences"`
	// Block names an event to build a training block toward first.
	Block string `json:"block,omitempty"`
	// Week is "next" (default) or "current" — the week already underway.
	Week    string `json:"week,omitempty"`
	Request string `json:"request,omitempty"`
	Busy    []busy `json:"busy,omitempty"`

	Expect internal.EvalExpect `json:"expect"`
}

type result struct {
	ID          string            `json:"id"`
	Description string            `json:"description"`
	Error       string            `json:"error,omitempty"`
	Run         *internal.EvalRun `json:"run,omitempty"`
}

type report struct {
	When      string   `json:"when"`
	Planner   string   `json:"planner"`
	Mean      float64  `json:"mean_score"`
	Scenarios []result `json:"scenarios"`
}

func main() {
	dir := flag.String("scenarios", "../eval/scenarios", "directory of scenario JSON files")
	only := flag.String("only", "", "run only scenarios whose id contains this")
	out := flag.String("out", "", "write the results as JSON to this file")
	compare := flag.String("compare", "", "a results file from an earlier run to compare against")
	briefs := flag.String("briefs", "", "directory to save each scenario's brief in, as sent")
	plannerURL := flag.String("planner", "", "planner service URL; without it the built-in planner writes every week")
	aiFile := flag.String("ai", "", `with -planner: a JSON file naming the model, as the app sends it:
{"attempts": [{"kind": "openai_compatible", "model": "...", "base_url": "..."}]}.
An "api_key" left out is read from PLANNER_EVAL_API_KEY.`)
	noCorrect := flag.Bool("no-corrections", false, "score the model's first week only: no correction pass")
	verbose := flag.Bool("v", false, "print every check, not just the ones that lost points")
	flag.Parse()
	log.SetFlags(0)
	if !*verbose {
		// The app logs as it plans ("generation failed, using the built-in
		// generator"); the table is the output here.
		log.SetOutput(io.Discard)
	}

	scenarios, err := loadScenarios(*dir, *only)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(scenarios) == 0 {
		fmt.Fprintln(os.Stderr, "no scenarios matched")
		os.Exit(1)
	}

	rep := report{When: time.Now().Format(time.RFC3339), Planner: "built-in"}
	var model *modelConfig
	if *plannerURL != "" {
		if *aiFile == "" {
			// The planner service refuses a request that names no model,
			// and the app falls back to the built-in planner: the run would
			// quietly score the baseline.
			fmt.Fprintln(os.Stderr, "-planner needs -ai: a file naming the model to use")
			os.Exit(2)
		}
		model, err = loadModel(*plannerURL, *aiFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		rep.Planner = model.label
		model.noCorrect = *noCorrect
		if *noCorrect {
			rep.Planner += " (no corrections)"
		}
	}
	for _, sc := range scenarios {
		r := result{ID: sc.ID, Description: sc.Description}
		run, brief, err := runScenario(sc, model)
		if err != nil {
			r.Error = err.Error()
		} else {
			r.Run = run
			if *briefs != "" {
				if err := saveBrief(*briefs, sc.ID, brief); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}
		}
		rep.Scenarios = append(rep.Scenarios, r)
	}
	total, n := 0.0, 0
	for _, r := range rep.Scenarios {
		if r.Run != nil {
			total += r.Run.Score
			n++
		}
	}
	if n > 0 {
		rep.Mean = math.Round(total/float64(n)*10) / 10
	}

	var prev *report
	if *compare != "" {
		prev, err = loadReport(*compare)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	printReport(os.Stdout, rep, prev, *verbose)

	if *out != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(*out, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func loadScenarios(dir, only string) ([]scenario, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []scenario
	seen := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var sc scenario
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&sc); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if sc.ID == "" {
			sc.ID = strings.TrimSuffix(filepath.Base(f), ".json")
		}
		if other, dup := seen[sc.ID]; dup {
			return nil, fmt.Errorf("%s: id %q is also used by %s", f, sc.ID, other)
		}
		seen[sc.ID] = f
		if only != "" && !strings.Contains(sc.ID, only) {
			continue
		}
		out = append(out, sc)
	}
	return out, nil
}

// modelConfig is the planner service and the model it should use.
type modelConfig struct {
	url       string
	ai        map[string]any
	label     string
	noCorrect bool
}

func loadModel(url, path string) (*modelConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ai map[string]any
	if err := json.Unmarshal(b, &ai); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	attempts, _ := ai["attempts"].([]any)
	if len(attempts) == 0 {
		return nil, fmt.Errorf(`%s: needs "attempts", a list of {"kind", "model"}`, path)
	}
	var names []string
	for _, a := range attempts {
		m, _ := a.(map[string]any)
		if m == nil || m["kind"] == nil || m["model"] == nil {
			return nil, fmt.Errorf("%s: every attempt needs a kind and a model", path)
		}
		if m["api_key"] == nil && os.Getenv("PLANNER_EVAL_API_KEY") != "" {
			m["api_key"] = os.Getenv("PLANNER_EVAL_API_KEY")
		}
		names = append(names, fmt.Sprintf("%v/%v", m["kind"], m["model"]))
	}
	return &modelConfig{url: url, ai: ai, label: strings.Join(names, " then ")}, nil
}

// runScenario sets up the scenario's athlete and writes their week. With no
// model, the built-in planner writes it.
func runScenario(sc scenario, model *modelConfig) (*internal.EvalRun, internal.WeekBrief, error) {
	today := sc.Today
	if today == "" {
		today = "2026-12-10"
	}
	// A fixed zone (the demo athletes' Mountain Standard Time), so a
	// scenario is the same on every machine, not just every run.
	day, err := time.ParseInLocation("2006-01-02", today, time.FixedZone("MST", -7*3600))
	if err != nil {
		return nil, internal.WeekBrief{}, fmt.Errorf("today: %w", err)
	}
	// Mid-morning, so "today" has begun but most of it is ahead.
	now := day.Add(9 * time.Hour)

	data := demo.Generate(now, nil)
	uid := 0
	for i, u := range data.Users {
		if u.Username == sc.Athlete {
			uid = u.ID
			if p := sc.Profile; p != nil {
				if p.Experience != "" {
					data.Users[i].Experience = p.Experience
				}
				if p.TypicalWeeklyHours > 0 {
					data.Users[i].TypicalWeeklyHours = p.TypicalWeeklyHours
				}
				if p.ShiftWorker != nil {
					data.Users[i].ShiftWorker = *p.ShiftWorker
				}
				if p.WorkStart != "" {
					data.Users[i].WorkStart, data.Users[i].WorkEnd = p.WorkStart, p.WorkEnd
				}
			}
		}
	}
	if uid == 0 {
		return nil, internal.WeekBrief{}, fmt.Errorf("unknown athlete %q (jordan or alex)", sc.Athlete)
	}
	if len(sc.History) > 0 {
		weeks := sc.HistoryWeeks
		if weeks == 0 {
			weeks = 12
		}
		data.ReplaceHistory(uid, sc.History, weeks, now)
	}

	byName := map[string]int{}
	data.Events[uid] = nil
	for _, e := range sc.Events {
		e.ID = data.NextID()
		e.UserID = uid
		if e.Priority == "" {
			e.Priority = "B"
		}
		byName[e.Name] = e.ID
		data.Events[uid] = append(data.Events[uid], e)
	}
	data.Goals[uid] = nil
	for _, g := range sc.Goals {
		goal := g.Goal
		goal.ID = data.NextID()
		goal.UserID = uid
		goal.Active = true
		if goal.Priority == "" {
			goal.Priority = "B"
		}
		if g.Event != "" {
			id, ok := byName[g.Event]
			if !ok {
				return nil, internal.WeekBrief{}, fmt.Errorf("goal %q: no event named %q", goal.Name, g.Event)
			}
			goal.EventID = &id
		}
		data.Goals[uid] = append(data.Goals[uid], goal)
	}
	// Focus choices name events and goals; the store knows them by key.
	keys := map[string]string{}
	for name, id := range byName {
		keys[name] = fmt.Sprintf("event:%d", id)
	}
	for _, g := range data.Goals[uid] {
		if g.EventID == nil {
			keys[g.Name] = fmt.Sprintf("goal:%d", g.ID)
		}
	}
	p := sc.Preferences
	// Copied before the names are swapped for keys: the slices are shared
	// with the scenario, and rewriting them in place broke a second run.
	p.FocusChoices = append([]internal.FocusChoice(nil), p.FocusChoices...)
	for i, c := range p.FocusChoices {
		c.Names = append([]string(nil), c.Between...)
		c.Between = append([]string(nil), c.Between...)
		for j, name := range c.Between {
			k, ok := keys[name]
			if !ok {
				return nil, internal.WeekBrief{}, fmt.Errorf("focus choice: no event or goal named %q", name)
			}
			c.Between[j] = k
		}
		if k, ok := keys[c.Choice]; ok {
			c.Choice = k
		}
		p.FocusChoices[i] = c
	}
	if err := p.Normalize(); err != nil {
		return nil, internal.WeekBrief{}, fmt.Errorf("preferences: %w", err)
	}
	data.Preferences[uid] = p
	for _, b := range sc.Busy {
		data.Blocks[uid] = append(data.Blocks[uid], internal.CalendarBlock{
			ID: data.NextID(), UserID: uid, Date: b.Date, StartTime: b.Start, EndTime: b.End,
			Busy: true, Label: "busy",
		})
	}

	// Any block the demo built belonged to the old events.
	data.TrainingBlocks[uid] = nil
	if sc.Block != "" {
		var ev *internal.Event
		for i := range data.Events[uid] {
			if data.Events[uid][i].Name == sc.Block {
				ev = &data.Events[uid][i]
			}
		}
		if ev == nil {
			return nil, internal.WeekBrief{}, fmt.Errorf("block: no event named %q", sc.Block)
		}
		var user internal.User
		for _, u := range data.Users {
			if u.ID == uid {
				user = u
			}
		}
		hours := user.TypicalWeeklyHours
		if hours <= 0 {
			hours = 8
		}
		blk, err := internal.BuildBlock(user, ev, hours*0.85, hours*1.3, now)
		if err != nil {
			return nil, internal.WeekBrief{}, fmt.Errorf("block: %w", err)
		}
		blk.ID = data.NextID()
		data.TrainingBlocks[uid] = []internal.TrainingBlock{blk}
	}

	api := &internal.API{S: demo.NewStoreFrom(now, data)}
	if model != nil {
		api.Planner = internal.NewPlannerClient(model.url)
		api.Planner.Resolve = func(string) (any, error) { return model.ai, nil }
		api.NoWeekCorrections = model.noCorrect
	}

	ws, _ := internal.WeekBounds(now)
	if sc.Week == "" || sc.Week == "next" {
		ws = ws.AddDate(0, 0, 7)
	} else if sc.Week != "current" {
		return nil, internal.WeekBrief{}, fmt.Errorf("week must be next or current, not %q", sc.Week)
	}
	run, err := api.EvalWeek(uid, ws.Format("2006-01-02"), sc.Request, sc.Expect)
	if err != nil {
		return nil, internal.WeekBrief{}, err
	}
	return run, run.Brief, nil
}

func saveBrief(dir, id string, b internal.WeekBrief) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(b, "", "  ")
	return os.WriteFile(filepath.Join(dir, id+".json"), data, 0o644)
}

func loadReport(path string) (*report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r report
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

func printReport(w io.Writer, rep report, prev *report, verbose bool) {
	before := map[string]float64{}
	if prev != nil {
		for _, r := range prev.Scenarios {
			if r.Run != nil {
				before[r.ID] = r.Run.Score
			}
		}
	}
	fmt.Fprintf(w, "Planner: %s\n\n", rep.Planner)
	fmt.Fprintf(w, "%-30s %6s %7s %13s %5s  %s\n", "scenario", "score", "change", "hours/target", "sess", "lost points on")
	for _, r := range rep.Scenarios {
		if r.Run == nil {
			fmt.Fprintf(w, "%-30s  ERROR  %s\n", r.ID, r.Error)
			continue
		}
		change := ""
		if old, ok := before[r.ID]; ok {
			change = fmt.Sprintf("%+.1f", r.Run.Score-old)
		}
		var lost []string
		for _, c := range r.Run.Checks {
			if c.Value < 1 {
				lost = append(lost, fmt.Sprintf("%s %.2f", c.Name, c.Value))
			}
		}
		fmt.Fprintf(w, "%-30s %6.1f %7s %6.1f/%-6.1f %5d  %s\n", r.ID, r.Run.Score, change,
			r.Run.Hours, r.Run.Target, len(r.Run.Sessions), strings.Join(lost, ", "))
		// A model run whose week came from the built-in planner is scoring
		// the wrong thing, and must say so rather than blend in.
		if rep.Planner != "built-in" && r.Run.Stubbed {
			fmt.Fprintf(w, "    FELL BACK to the built-in planner: %s\n", r.Run.StubReason)
		}
		if len(r.Run.Corrections) > 0 {
			verdict := "kept the first week"
			if r.Run.Revised {
				verdict = "revised"
			}
			fmt.Fprintf(w, "    corrected (%s): %s\n", verdict, strings.Join(r.Run.Corrections, " | "))
		}
		if verbose {
			for _, c := range r.Run.Checks {
				fmt.Fprintf(w, "    %-22s w%.0f %.2f  %s\n", c.Name, c.Weight, c.Value, c.Detail)
			}
		}
	}
	fellBack := 0
	for _, r := range rep.Scenarios {
		if r.Run != nil && r.Run.Stubbed && rep.Planner != "built-in" {
			fellBack++
		}
	}
	fmt.Fprintf(w, "\nMean score: %.1f", rep.Mean)
	if fellBack > 0 {
		fmt.Fprintf(w, " — %d weeks fell back to the built-in planner; this is not a score for the model", fellBack)
	}
	if prev != nil {
		fmt.Fprintf(w, " (was %.1f with %s)", prev.Mean, prev.Planner)
	}
	fmt.Fprintln(w)
}
