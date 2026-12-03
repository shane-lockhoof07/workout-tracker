package internal

import "testing"

// Intent parsing is the part of the chat most likely to regress, and the part
// where being subtly wrong is worst: reading "confident in the swim" as "more
// swim" would do the opposite of what the user asked.

func findIntent(is []intent, kind, disc string) bool {
	for _, i := range is {
		if i.kind == kind && i.discipline == disc {
			return true
		}
	}
	return false
}

func TestParsesOpposingIntentsInOneSentence(t *testing.T) {
	// The motivating case: one sentence, two opposite asks.
	got := parseIntents("I'm training for a triathlon, feel very confident in the swim, but am worried about the bike")
	if !findIntent(got, "deemphasise", "swim") {
		t.Errorf("did not read 'confident in the swim' as de-emphasis; got %+v", got)
	}
	if !findIntent(got, "emphasise", "bike") {
		t.Errorf("did not read 'worried about the bike' as emphasis; got %+v", got)
	}
}

func TestParsesSingleEmphasis(t *testing.T) {
	for _, msg := range []string{
		"I need more bike work",
		"can we focus on cycling",
		"I'm behind on the bike",
		"nervous about the bike leg",
	} {
		if got := parseIntents(msg); !findIntent(got, "emphasise", "bike") {
			t.Errorf("%q did not parse as bike emphasis; got %+v", msg, got)
		}
	}
}

func TestParsesRest(t *testing.T) {
	for _, msg := range []string{
		"I'm knackered, make it an easy week",
		"feeling wrecked this week",
		"I need a deload",
	} {
		got := parseIntents(msg)
		if len(got) == 0 || got[0].kind != "rest" {
			t.Errorf("%q did not parse as rest; got %+v", msg, got)
		}
	}
}

func TestParsesExplain(t *testing.T) {
	got := parseIntents("why is the week built this way?")
	if len(got) != 1 || got[0].kind != "explain" {
		t.Errorf("explain not parsed; got %+v", got)
	}
}

func TestUnparseableMessageAsksRatherThanGuessing(t *testing.T) {
	res := Respond(ChatRequest{Message: "hello there"}, RuleContext{}, nil, AthleteRefs{})
	if res.Reply.Proposal != nil {
		t.Error("changed the plan from an unparseable message; should have asked instead")
	}
	if len(res.Suggestions) == 0 {
		t.Error("no suggestions offered on an unparseable message")
	}
}

func week() []PlannedSession {
	return []PlannedSession{
		sess(1, "2026-09-14", "06:00", "swim", "moderate", 45, false),
		sess(2, "2026-09-15", "06:00", "strength", "moderate", 50, false),
		sess(3, "2026-09-16", "06:00", "bike", "easy", 60, false),
		sess(4, "2026-09-17", "06:00", "strength", "moderate", 45, false),
		sess(5, "2026-09-19", "08:00", "run", "hard", 90, true),
	}
}

func countSport(ss []PlannedSession, sport string) int {
	n := 0
	for _, s := range ss {
		if s.Sport == sport {
			n++
		}
	}
	return n
}

func TestEmphasisRaisesFrequency(t *testing.T) {
	before := week()
	res := Respond(ChatRequest{
		Message:  "I'm worried about the bike",
		Sessions: before,
	}, RuleContext{}, nil, AthleteRefs{WeightKg: 78})

	if countSport(res.Sessions, "bike") <= countSport(before, "bike") {
		t.Errorf("bike emphasis did not add a bike session: %d -> %d",
			countSport(before, "bike"), countSport(res.Sessions, "bike"))
	}
}

func TestKeySessionsSurviveEmphasis(t *testing.T) {
	res := Respond(ChatRequest{
		Message:  "much more bike please",
		Sessions: week(),
	}, RuleContext{}, nil, AthleteRefs{WeightKg: 78})

	keys := 0
	for _, s := range res.Sessions {
		if s.Key {
			keys++
		}
	}
	if keys != 1 {
		t.Errorf("key session count changed from 1 to %d", keys)
	}
}

// Dropping a discipline to zero loses feel; when only one session exists it
// should be trimmed instead.
func TestDeemphasisKeepsTheLastSession(t *testing.T) {
	before := week()
	res := Respond(ChatRequest{
		Message:  "I'm confident in the swim",
		Sessions: before,
	}, RuleContext{}, nil, AthleteRefs{WeightKg: 78})

	if countSport(res.Sessions, "swim") == 0 {
		t.Error("de-emphasis removed the only swim session; should have trimmed it")
	}
	for _, s := range res.Sessions {
		if s.Sport == "swim" && s.DurationMin >= 45 {
			t.Errorf("swim session was not trimmed: %dmin", s.DurationMin)
		}
	}
}

func TestRestWeekReducesTotalVolume(t *testing.T) {
	before := week()
	total := func(ss []PlannedSession) int {
		n := 0
		for _, s := range ss {
			n += s.DurationMin
		}
		return n
	}
	res := Respond(ChatRequest{
		Message:  "I'm exhausted, make this an easy week",
		Sessions: before,
	}, RuleContext{}, nil, AthleteRefs{WeightKg: 78})

	if total(res.Sessions) >= total(before) {
		t.Errorf("rest week did not reduce volume: %d -> %d",
			total(before), total(res.Sessions))
	}
	// Including the key session — a recovery week that keeps a 90min hard
	// session is not a recovery week.
	for _, s := range res.Sessions {
		if s.Key && s.DurationMin >= 90 {
			t.Errorf("key session untouched in a rest week: %dmin", s.DurationMin)
		}
	}
}

// Recovery sessions exist to be easy; lengthening one turns an easy week hard.
func TestEmphasisLeavesRecoverySessionsAlone(t *testing.T) {
	sessions := []PlannedSession{
		sess(1, "2026-09-14", "06:00", "swim", "moderate", 45, false),
		sess(2, "2026-09-15", "06:00", "strength", "moderate", 50, false),
		{ID: 3, Date: "2026-09-16", StartTime: "06:00", Sport: "bike",
			Intensity: "easy", DurationMin: 45, Title: "Recovery spin", Status: "planned"},
	}
	res := Respond(ChatRequest{Message: "more bike", Sessions: sessions},
		RuleContext{}, nil, AthleteRefs{WeightKg: 78})

	for _, s := range res.Sessions {
		if s.Title == "Recovery spin" && s.DurationMin > 45 {
			t.Errorf("recovery session was lengthened to %dmin", s.DurationMin)
		}
	}
}

// Conversations compose: turn two refines turn one rather than starting over.
func TestRefinementCompounds(t *testing.T) {
	refs := AthleteRefs{WeightKg: 78}
	first := Respond(ChatRequest{Message: "more bike", Sessions: week()},
		RuleContext{}, nil, refs)
	second := Respond(ChatRequest{Message: "even more bike", Sessions: first.Sessions},
		RuleContext{}, nil, refs)

	if countSport(second.Sessions, "bike") <= countSport(first.Sessions, "bike") {
		t.Errorf("second turn did not build on the first: %d -> %d",
			countSport(first.Sessions, "bike"), countSport(second.Sessions, "bike"))
	}
}

// The proposal must carry the validator's verdict, not a claim of success.
func TestProposalIsScored(t *testing.T) {
	res := Respond(ChatRequest{Message: "more bike", Sessions: week()},
		RuleContext{}, nil, AthleteRefs{WeightKg: 78})
	if res.Reply.Proposal == nil {
		t.Fatal("no proposal attached to a plan-changing turn")
	}
	if res.Reply.Proposal.QualityScore <= 0 {
		t.Error("proposal was not scored by the validator")
	}
}

func TestSharedWindowsFindCommonSport(t *testing.T) {
	scheds := []userSchedule{
		{User: User{ID: 1, Name: "A"}, Sessions: []PlannedSession{
			sess(1, "2026-09-14", "06:00", "bike", "easy", 60, false),
		}},
		{User: User{ID: 2, Name: "B"}, Sessions: []PlannedSession{
			sess(2, "2026-09-14", "07:00", "bike", "easy", 60, false),
			sess(3, "2026-09-15", "06:00", "run", "easy", 40, false),
		}},
	}
	got := sharedWindows(scheds)
	if len(got) != 1 {
		t.Fatalf("expected 1 shared window, got %d: %+v", len(got), got)
	}
	if got[0].Date != "2026-09-14" || !got[0].Overlap {
		t.Errorf("wrong window: %+v", got[0])
	}
}

func TestSharedWindowsIgnoreDifferentSports(t *testing.T) {
	scheds := []userSchedule{
		{User: User{ID: 1}, Sessions: []PlannedSession{
			sess(1, "2026-09-14", "06:00", "bike", "easy", 60, false)}},
		{User: User{ID: 2}, Sessions: []PlannedSession{
			sess(2, "2026-09-14", "06:00", "swim", "easy", 40, false)}},
	}
	if got := sharedWindows(scheds); len(got) != 0 {
		t.Errorf("different sports reported as shared: %+v", got)
	}
}
