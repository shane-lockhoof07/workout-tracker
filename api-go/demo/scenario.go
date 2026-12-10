package demo

import (
	"math"
	"math/rand"
	"sort"
	"time"

	"workout-tracker/internal"
)

// Scenario support for the planner evaluation (cmd/planner-eval).
//
// The generated athletes are a triathlete-hunter and a shift-working
// triathlete. Evaluating the planner for a lifter or a runner needs a
// history that looks like one, so a scenario can replace an athlete's
// history with a plain, regular one: so many hours a week per sport.

// ReplaceHistory gives an athlete a regular history over the weeks before
// now: hours per week per sport, in sessions of about an hour, one of them
// moderate when a sport has two or more a week. Their plans, blocks and
// assessments are cleared, since they described the old history.
func (s *Store) ReplaceHistory(uid int, weekly map[string]float64, weeks int, now time.Time) {
	var u internal.User
	for _, x := range s.Users {
		if x.ID == uid {
			u = x
		}
	}
	rng := rand.New(rand.NewSource(int64(uid)*7919 + int64(weeks)))
	refs := s.Refs[uid]

	sports := make([]string, 0, len(weekly))
	for sp := range weekly {
		sports = append(sports, sp)
	}
	sort.Strings(sports)

	ws, _ := internal.WeekBounds(now)
	var acts []internal.Activity
	for w := weeks; w >= 1; w-- {
		start := ws.AddDate(0, 0, -7*w)
		day := 0
		for _, sp := range sports {
			hours := weekly[sp]
			if hours <= 0 {
				continue
			}
			n := int(math.Max(1, math.Round(hours)))
			per := int(hours * 60 / float64(n))
			for i := 0; i < n; i++ {
				intensity := "easy"
				if n >= 2 && i == 0 {
					intensity = "moderate"
				}
				d := start.AddDate(0, 0, day%7)
				day += 2 // spread the sessions out across the week
				acts = append(acts, s.makeActivity(rng, u, d, sp, intensity, per, refs))
			}
		}
	}
	internal.SortActivities(acts)
	s.Activities[uid] = acts
	s.Sessions[uid] = nil
	s.Plans[uid] = nil
	s.TrainingBlocks[uid] = nil
	s.Assessments[uid] = nil
}
