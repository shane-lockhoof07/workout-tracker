package main

import (
	"bytes"
	"testing"
)

// Every scenario must load and run with the built-in planner, and give the
// same result twice: a benchmark that moves on its own measures nothing.
func TestEveryScenarioRunsAndRepeats(t *testing.T) {
	scenarios, err := loadScenarios("../../../eval/scenarios", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(scenarios) < 20 {
		t.Fatalf("only %d scenarios", len(scenarios))
	}
	for _, sc := range scenarios {
		a, _, _, err := runScenario(sc, nil)
		if err != nil {
			t.Errorf("%s: %v", sc.ID, err)
			continue
		}
		b, _, _, err := runScenario(sc, nil)
		if err != nil {
			t.Errorf("%s, second run: %v", sc.ID, err)
			continue
		}
		if a.Score != b.Score || a.Hours != b.Hours || len(a.Sessions) != len(b.Sessions) {
			t.Errorf("%s: %.1f/%.1fh then %.1f/%.1fh", sc.ID, a.Score, a.Hours, b.Score, b.Hours)
		}
		for _, c := range a.Checks {
			if c.Name == "primary" && c.Value != 1 {
				// The timeline is Go's side of the plan: it must be right
				// whatever planner writes the sessions.
				t.Errorf("%s: %s", sc.ID, c.Detail)
			}
			if c.Name == "conflict" && c.Value != 1 {
				t.Errorf("%s: expected conflict not found", sc.ID)
			}
		}
	}
}

// The multi-week scenarios run, repeat, and grade the weeks together.
func TestEveryBlockScenarioRunsAndRepeats(t *testing.T) {
	scenarios, err := loadScenarios("../../../eval/blocks", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(scenarios) < 4 {
		t.Fatalf("only %d block scenarios", len(scenarios))
	}
	for _, sc := range scenarios {
		_, a, _, err := runScenario(sc, nil)
		if err != nil {
			t.Errorf("%s: %v", sc.ID, err)
			continue
		}
		_, b, _, err := runScenario(sc, nil)
		if err != nil {
			t.Errorf("%s, second run: %v", sc.ID, err)
			continue
		}
		if a == nil || len(a.Weeks) != sc.Weeks || len(a.Checks) == 0 {
			t.Errorf("%s: want %d weeks graded together, got %+v", sc.ID, sc.Weeks, a)
			continue
		}
		if a.Score != b.Score {
			t.Errorf("%s: %.1f then %.1f", sc.ID, a.Score, b.Score)
		}
		// Each week is planned after the one before is done, so the weeks
		// are consecutive and none is empty.
		for i, w := range a.Weeks {
			if len(w.Sessions) == 0 {
				t.Errorf("%s: week %d is empty", sc.ID, i+1)
			}
		}
	}
}

func TestReportPrintsChanges(t *testing.T) {
	var buf bytes.Buffer
	rep := report{Planner: "built-in", Mean: 80}
	printReport(&buf, rep, &report{Planner: "old", Mean: 70}, false)
	if !bytes.Contains(buf.Bytes(), []byte("was 70.0 with old")) {
		t.Errorf("%s", buf.String())
	}
}
