package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"workout-tracker/internal"
)

// Messages that change a week, as an athlete would type them in the plan
// chat: is the change the one asked for, and how long is the wait?

type chatCase struct {
	Message string `json:"message"`
	// History is the conversation before the message.
	History []internal.ChatMessage `json:"history,omitempty"`
	Expect  internal.AdjustExpect  `json:"expect"`
}

type chatRow struct {
	Message string               `json:"message"`
	Result  *internal.AdjustEval `json:"result,omitempty"`
	Error   string               `json:"error,omitempty"`
}

func runChat(w io.Writer, path string, scenarios []scenario, model *modelConfig, full bool, out string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f struct {
		Scenario string     `json:"scenario"`
		Today    string     `json:"today"` // optional: in place of the scenario's
		Cases    []chatCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if model == nil {
		return fmt.Errorf("-chat needs -planner and -ai")
	}
	var sc *scenario
	for i := range scenarios {
		if scenarios[i].ID == f.Scenario {
			sc = &scenarios[i]
		}
	}
	if sc == nil {
		return fmt.Errorf("no scenario %q", f.Scenario)
	}
	if f.Today != "" {
		sc.Today = f.Today
	}
	var rows []chatRow
	passed := 0
	var read, total []float64
	for _, c := range f.Cases {
		api, _, uid, ws, _, err := setUp(*sc, model)
		if err != nil {
			return err
		}
		r, err := api.EvalAdjust(uid, ws.Format("2006-01-02"), c.Message, c.History, c.Expect, full)
		row := chatRow{Message: c.Message, Result: r}
		if err != nil {
			row.Error = err.Error()
			fmt.Fprintf(w, "FAIL  %-62.62s %s\n", c.Message, err)
		} else {
			mark := "ok   "
			if len(r.Missed) == 0 {
				passed++
			} else {
				mark = "WRONG"
			}
			read, total = append(read, r.ReadSeconds), append(total, r.TotalSeconds)
			fmt.Fprintf(w, "%s %-62.62s %5.1fs %6.1fs  %s\n", mark, c.Message, r.ReadSeconds, r.TotalSeconds,
				strings.Join(r.Missed, "; "))
		}
		rows = append(rows, row)
	}
	fmt.Fprintf(w, "\n%d of %d changes right. Median: change shown %.1fs, text rewritten %.1fs (slowest %.1fs). %s\n",
		passed, len(f.Cases), quantile(read, 0.5), quantile(total, 0.5), quantile(total, 1), model.label)
	if out != "" {
		b, _ := json.MarshalIndent(map[string]any{"model": model.label, "full": full, "tools": chatTools, "passed": passed, "rows": rows}, "", "  ")
		return os.WriteFile(out, b, 0o644)
	}
	return nil
}

func quantile(xs []float64, q float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	return s[int(q*float64(len(s)-1)+0.5)]
}

// printSpeed sums up what the run took.
func printSpeed(w io.Writer, rep report, model *modelConfig) {
	var secs []float64
	templated, sessions := 0, 0
	for _, r := range rep.Scenarios {
		runs := []*internal.EvalRun{r.Run}
		if r.Block != nil {
			runs = r.Block.Weeks
		}
		for _, e := range runs {
			if e != nil {
				secs = append(secs, e.Seconds)
				templated += e.Templated
				sessions += len(e.Sessions)
			}
		}
	}
	if model == nil || len(secs) == 0 {
		return
	}
	n := len(secs)
	fmt.Fprintf(w, "Per week: median %.1fs, slowest %.1fs; %d calls, %d tokens read and %d written a week. "+
		"%d of %d sessions kept their template.\n", quantile(secs, 0.5), quantile(secs, 1),
		model.calls, model.in/n, model.out/n, templated, sessions)
}
