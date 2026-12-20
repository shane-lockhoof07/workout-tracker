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

func TestAddedTestsTakeTheirDayAndEaseTheWorkBesideThem(t *testing.T) {
	b, week, adj := addBrief(), realWeek(), mileAndFTP()
	cleanAdds(b, week, nil, adj)
	protectTests(week, adj)
	if len(adj.Workouts) != 0 {
		t.Error("a session the test replaces is still to be changed")
	}
	said := strings.Join(adj.Describe(week), "\n")
	want := "Add a mile time trial on Monday Dec 21, in place of “Steady trail or path run”\n" +
		"Add a 20-minute FTP test on Friday Dec 25, indoors\n" +
		"Make “VO2 max bike intervals” on Tuesday Dec 22 easy, as it is the day after a test"
	if said != want {
		t.Errorf("said:\n%s\nwant:\n%s", said, want)
	}

	ch := ApplyAdjust(b, week, *adj, nil, nil)
	if len(ch.Sessions) != len(week)+1 {
		t.Fatalf("%d sessions, want %d", len(ch.Sessions), len(week)+1)
	}
	for i, s := range ch.Sessions {
		if i > 0 && s.Date < ch.Sessions[i-1].Date {
			t.Error("the week is out of order")
		}
		switch {
		case s.Date == "2026-12-21":
			if s.TestKind != "run_time_trial" || s.Title != "Mile time trial" || s.StartTime != "17:30" ||
				!strings.Contains(s.Description, "1 mile as fast") || s.ID != 0 || s.PlanID != 9 {
				t.Errorf("Monday: %+v", s)
			}
		case s.Date == "2026-12-25":
			if s.TestKind != "ftp_20" || s.Venue != "trainer" || s.StartTime == "" || s.DurationMin != 60 {
				t.Errorf("Friday: %+v", s)
			}
		case s.ID == 34:
			if s.Intensity != "easy" || s.Key || strings.Contains(s.Title, "VO2") {
				t.Errorf("Tuesday was not eased: %+v", s)
			}
		default:
			for _, was := range week {
				if was.ID == s.ID && (was.Date != s.Date || was.StartTime != s.StartTime || was.Title != s.Title) {
					t.Errorf("%s moved or changed", was.Title)
				}
			}
		}
	}
	for _, i := range ch.Rewrite {
		if ch.Sessions[i].TestKind != "" {
			t.Error("a test's protocol is to be rewritten")
		}
	}
}

func TestHardWorkBesideATestCanStayOrMove(t *testing.T) {
	week := realWeek()
	keep := mileAndFTP()
	keep.KeepHard = true
	protectTests(week, keep)
	moved := mileAndFTP()
	moved.Moves = []SessionMove{{Session: 4, To: "2026-12-23"}}
	protectTests(week, moved)
	if len(keep.Ease)+len(moved.Ease) != 0 {
		t.Errorf("eased anyway: %v %v", keep.Ease, moved.Ease)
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
