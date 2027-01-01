package internal

import (
	"strings"
	"testing"
)

func addBrief() WeekBrief {
	b := WeekBrief{WeekStart: "2026-12-20", Training: structureBrief().Training}
	for i, d := range []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"} {
		day := DayAvailability{Date: addDays("2026-12-20", i), Weekday: d, Windows: []string{"06:00–21:00"}}
		b.Availability = append(b.Availability, day)
	}
	return b
}

// The week of the conversation that failed on 2026-12-19.
func realWeek() []PlannedSession {
	s := func(id int, date, at, sport string, min int, intensity, title string) PlannedSession {
		return PlannedSession{ID: id, PlanID: 9, Date: date, StartTime: at, Sport: sport, DurationMin: min,
			Intensity: intensity, Title: title, Description: title, Status: "planned", Key: intensity == "hard"}
	}
	return []PlannedSession{
		s(31, "2026-12-20", "07:00", "bike", 35, "easy", "Indoor steady endurance ride"),
		s(32, "2026-12-20", "16:00", "swim", 25, "easy", "Easy pool volume"),
		s(33, "2026-12-21", "17:30", "run", 70, "easy", "Steady trail or path run"),
		s(34, "2026-12-22", "06:00", "bike", 30, "hard", "VO2 max bike intervals"),
		s(35, "2026-12-22", "17:30", "swim", 25, "easy", "Easy pool volume"),
		s(36, "2026-12-23", "17:30", "run", 40, "easy", "Rolling terrain steady run"),
		s(38, "2026-12-24", "17:30", "bike", 20, "easy", "Recovery indoor spin"),
	}
}

func mileAndFTP() *WeekAdjust {
	return &WeekAdjust{Volume: "same", Workouts: []int{3}, Add: []SessionAdd{
		{Date: "2026-12-21", Sport: "run", Test: "run_time_trial", Miles: 1},
		{Date: "2026-12-25", Sport: "bike", Test: "ftp_20", Indoors: true},
	}}
}

// What is asked for is added. Every planned session stays, and what changes to
// make room is said.
func TestAddedTestsKeepTheWeekAndFitItRoundThem(t *testing.T) {
	b, week, adj := addBrief(), realWeek(), mileAndFTP()
	adj.Workouts = nil
	cleanAdds(b, week, nil, adj)
	fitWeek(b, week, nil, nil, adj)
	said := strings.Join(adj.Describe(week), "\n")
	t.Logf("%s\n%s", said, adj.Note)
	for _, want := range []string{
		"Add a mile time trial on Monday Dec 21\n",
		"Add a 20-minute FTP test on Friday Dec 25, indoors\n",
		"Move “Steady trail or path run” from Monday Dec 21 to ",
		"Make “VO2 max bike intervals” on Tuesday Dec 22 easy, as the 20-minute FTP test is the week's hard ride",
	} {
		if !strings.Contains(said+"\n", want) {
			t.Errorf("not said: %s", want)
		}
	}
	if strings.Contains(said, "in place of") {
		t.Error("an addition replaced a session")
	}

	ch := ApplyAdjust(b, week, *adj, nil, nil)
	if len(ch.Sessions) != len(week)+2 {
		t.Fatalf("%d sessions, want %d", len(ch.Sessions), len(week)+2)
	}
	tests := map[string]PlannedSession{}
	by := map[int]PlannedSession{}
	for i, s := range ch.Sessions {
		if i > 0 && s.Date < ch.Sessions[i-1].Date {
			t.Error("the week is out of order")
		}
		if s.TestKind != "" {
			tests[s.Date] = s
		} else {
			by[s.ID] = s
		}
	}
	mile, ftp := tests["2026-12-21"], tests["2026-12-25"]
	if mile.Title != "Mile time trial" || !strings.Contains(mile.Description, "1 mile as fast") || mile.ID != 0 || mile.PlanID != 9 {
		t.Errorf("Monday: %+v", mile)
	}
	if ftp.TestKind != "ftp_20" || ftp.Venue != "trainer" || ftp.DurationMin != 60 {
		t.Errorf("Friday: %+v", ftp)
	}
	long := by[33]
	if long.DurationMin != 70 || long.Title != week[2].Title || long.Date == "2026-12-20" ||
		long.Date == "2026-12-21" || long.Date == "2026-12-24" || long.Date == "2026-12-25" {
		t.Errorf("the long run: %+v", long)
	}
	if s := by[34]; s.Intensity != "easy" || s.Key || strings.Contains(s.Title, "VO2") {
		t.Errorf("Tuesday was not eased: %+v", s)
	}
	for _, i := range ch.Rewrite {
		if ch.Sessions[i].TestKind != "" {
			t.Error("a test's protocol is to be rewritten")
		}
	}
}

func TestASwapReplacesOnlyWhatWasNamed(t *testing.T) {
	b, week := addBrief(), realWeek()
	adj := &WeekAdjust{Workouts: []int{3}, Remove: []int{3}, Add: []SessionAdd{
		{Date: "2026-12-21", Sport: "run", Test: "run_time_trial", Miles: 1, Replaces: 3}}}
	cleanAdds(b, week, nil, adj)
	fitWeek(b, week, nil, nil, adj)
	if len(adj.Workouts)+len(adj.Remove) != 0 ||
		adj.Describe(week)[0] != "Add a mile time trial on Monday Dec 21, in place of “Steady trail or path run”" {
		t.Errorf("%+v", adj)
	}
	ch := ApplyAdjust(b, week, *adj, nil, nil)
	if len(ch.Sessions) != len(week) {
		t.Errorf("%d sessions, want %d", len(ch.Sessions), len(week))
	}
	for _, s := range ch.Sessions {
		if s.ID == 33 || s.TestKind != "" && s.StartTime != "17:30" {
			t.Errorf("%+v", s)
		}
	}
}

func TestTheRestOfTheWeekCanBeLeftAlone(t *testing.T) {
	b, week, adj := addBrief(), realWeek(), mileAndFTP()
	adj.KeepRest = true
	cleanAdds(b, week, nil, adj)
	fitWeek(b, week, nil, nil, adj)
	ch := ApplyAdjust(b, week, *adj, nil, nil)
	same := 0
	for _, s := range ch.Sessions {
		for _, was := range week {
			if s.ID == was.ID && s.Date == was.Date && s.StartTime == was.StartTime && s.Intensity == was.Intensity && s.DurationMin == was.DurationMin {
				same++
			}
		}
	}
	if same != len(week) || len(ch.Sessions) != len(week)+2 {
		t.Errorf("%d of %d sessions unchanged", same, len(week))
	}
}

// Hard work in another sport keeps its place in the week, on a clearer day.
func TestHardWorkInAnotherSportMovesClearOfATest(t *testing.T) {
	b, week := addBrief(), realWeek()
	adj := &WeekAdjust{Add: []SessionAdd{{Date: "2026-12-21", Sport: "run", Test: "run_time_trial", Miles: 1}}}
	cleanAdds(b, week, nil, adj)
	fitWeek(b, week, nil, nil, adj)
	if len(adj.Ease) != 0 || len(adj.Shift) != 2 {
		t.Fatalf("ease %v, shift %v", adj.Ease, adj.Shift)
	}
	for _, m := range adj.Shift {
		if m.Session == 4 && m.To < "2026-12-23" {
			t.Errorf("the intervals are still beside the test: %+v", m)
		}
	}
}

// A small addition is just added; a recovery week makes room for it.
func TestAnEasyAdditionOnlyTrimsAFullWeek(t *testing.T) {
	b, week := addBrief(), realWeek()
	add := func() *WeekAdjust {
		return &WeekAdjust{Add: []SessionAdd{{Date: "2026-12-25", Sport: "swim", Test: "none", Minutes: 20}}}
	}
	adj := add()
	cleanAdds(b, week, nil, adj)
	fitWeek(b, week, nil, nil, adj)
	if len(adj.Shift)+len(adj.Ease)+len(adj.Trim) != 0 {
		t.Errorf("changed the week for a short swim: %v", adj.Describe(week))
	}
	b.Recovery = true
	adj = add()
	cleanAdds(b, week, nil, adj)
	fitWeek(b, week, nil, nil, adj)
	if len(adj.Trim) == 0 {
		t.Error("a recovery week grew")
	}
	for _, x := range adj.Trim {
		if x.Session == 3 {
			t.Error("trimmed the long run")
		}
	}
}

func TestAddsThatCannotBeDoneAreSaid(t *testing.T) {
	b, week := addBrief(), realWeek()
	b.PlanFrom = "2026-12-21"
	adj := &WeekAdjust{FreeDays: []string{"2026-12-25"}, AvoidSports: []string{"swim"}, Add: []SessionAdd{
		{Date: "2026-12-20", Sport: "bike", Test: "ftp_20"}, // gone by
		{Date: "2026-12-25", Sport: "bike", Test: "none"},   // kept free
		{Date: "2026-12-24", Sport: "swim", Test: "css"},    // no swimming
		{Date: "2026-12-24", Sport: "yoga", Test: "none"},
	}}
	cleanAdds(b, week, nil, adj)
	if len(adj.Add) != 0 || len(adj.Skipped) != 3 {
		t.Errorf("add %v, skipped %q", adj.Add, adj.Skipped)
	}
	if r := honestReply(&WeekAdjust{Reply: "Done!", Skipped: adj.Skipped}); !strings.Contains(r, "Sunday Dec 20") {
		t.Errorf("reply %q", r)
	}
}

func TestATestAlreadyInTheWeekMoves(t *testing.T) {
	b, week := addBrief(), realWeek()
	week[6].TestKind, week[6].Intensity = "ftp_20", "hard"
	adj := &WeekAdjust{Add: []SessionAdd{{Date: "2026-12-25", Sport: "bike", Test: "ftp_20"}}}
	cleanAdds(b, week, nil, adj)
	if len(adj.Add) != 0 || len(adj.Moves) != 1 || adj.Moves[0] != (SessionMove{7, "2026-12-25"}) {
		t.Errorf("%+v", adj)
	}
}

func TestAnAddedSessionIsWrittenAndFitsTheDay(t *testing.T) {
	b, week := addBrief(), realWeek()
	ch := ApplyAdjust(b, week, WeekAdjust{Add: []SessionAdd{{Date: "2026-12-22", Sport: "run", Test: "none", Minutes: 30}}}, nil, nil)
	for _, i := range ch.Rewrite {
		s := ch.Sessions[i]
		if s.Sport != "run" || s.DurationMin != 30 || s.Title == "" || s.Description == "" || s.StartTime != "12:00" {
			t.Errorf("%+v", s)
		}
	}
	if len(ch.Rewrite) != 1 || len(ch.Sessions) != len(week)+1 {
		t.Errorf("rewrite %v of %d", ch.Rewrite, len(ch.Sessions))
	}
}

// A reply may answer; it may not claim a change the lists do not hold.
func TestRepliesDoNotClaimChanges(t *testing.T) {
	for reply, kept := range map[string]bool{
		"I will add the mile time trial to your Monday run and update your Friday bike session to an FTP test.": false,
		"I've moved your ride to Friday.":                              false,
		"Your FTP test has been scheduled.":                            false,
		"An FTP test measures the power you can hold for an hour.":     true,
		"Strides have been shown to improve running economy.":          true,
		"There are no squats in this week, so there is nothing to do.": true,
		"I removed all runs this week because your Achilles is sore.":  false,
		"Okay, I just moved the swim to Friday.":                       false,
		"Moved the swim to Friday.":                                    false,
		"Your shoulder needs rest. I dropped both swims.":              false,
		"I've cancelled Thursday's session.":                           false,
		"I have taken the runs out.":                                   false,
		"The swims are now removed.":                                   false,
		"I added a ride on Friday.":                                    false,
		"Done!":                                                        false,
		"All done. Enjoy the week.":                                    false,
		"I added a rest day because you race on Sunday.":               true,
		"I put the long ride on Sunday so you have time for it.":       true,
		"If I moved the ride to Saturday, you'd have two hard days.":   true,
		"I haven't moved anything.":                                    true,
		"I didn't remove the swim.":                                    true,
		"You moved the ride yourself on Monday.":                       true,
		"The FTP test was added to set your zones.":                    true,
		"Enjoy the week!":                                              true,
		"Would you like me to remove all your runs?":                   true,
		"Once you've done the test, your zones are set.":               true,
	} {
		if got := honestReply(&WeekAdjust{Reply: reply}) == reply; got != kept {
			t.Errorf("%q kept: %v", reply, got)
		}
	}
	if honestReply(&WeekAdjust{Reply: "Yes, you can certainly swap it.", Workouts: []int{3}}) != noMatchText {
		t.Error("a change that found nothing was not said")
	}
}

func TestConversationIsTrimmedAndCarriesWhatWasUnderstood(t *testing.T) {
	h := []ChatMessage{{Role: "assistant", Text: "Hello"}, {Role: "user", Text: "Ask Sam"},
		{Role: "assistant", Text: "Shall I?", Understood: []string{"Add a ride"}}, {Role: "assistant"}}
	got := conversation(h, func(s string) string { return strings.ReplaceAll(s, "Sam", "X") })
	if len(got) != 2 || got[0] != (ChatTurn{"user", "Ask X"}) || got[1].Text != "Shall I?\nAdd a ride" {
		t.Errorf("%+v", got)
	}
	for range 20 {
		h = append(h, ChatMessage{Role: "user", Text: strings.Repeat("é", 2000)})
	}
	if got = conversation(h, func(s string) string { return s }); len(got) != chatTurns || len([]rune(got[0].Text)) != chatTurnSize+1 {
		t.Errorf("%d turns", len(got))
	}
}
