package internal

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// blockStore is the smallest store the intent handler needs: each user's
// blocks, kept apart.
type blockStore struct {
	Store
	blocks map[int][]TrainingBlock
}

func (s *blockStore) TrainingBlocks(uid int) []TrainingBlock { return s.blocks[uid] }

func (s *blockStore) SaveTrainingBlock(uid int, b TrainingBlock) TrainingBlock {
	for i := range s.blocks[uid] {
		if s.blocks[uid][i].ID == b.ID {
			s.blocks[uid][i] = b
			return b
		}
	}
	s.blocks[uid] = append(s.blocks[uid], b)
	return b
}

func putIntent(a *API, uid int, body string) *httptest.ResponseRecorder {
	r := WithUser(httptest.NewRequest("PUT", "/api/blocks/intent", strings.NewReader(body)), uid)
	w := httptest.NewRecorder()
	a.saveBlockIntent(w, r)
	return w
}

func TestAPlansIntentReachesEveryWeekWrittenInIt(t *testing.T) {
	block := &TrainingBlock{Intent: "Get much faster on the bike",
		Weeks: []BlockWeek{{Index: 1, WeekStart: "2026-09-07", Phase: PhaseBase, Hours: 8}}}
	b := BuildWeekBrief("2026-09-07", User{}, block, &block.Weeks[0], nil, nil, nil, nil, nil,
		time.Date(2026, 9, 5, 12, 0, 0, 0, time.Local), nil)
	if b.BlockIntent != block.Intent {
		t.Fatalf("week brief block_intent = %q", b.BlockIntent)
	}
	raw, _ := json.Marshal(b)
	if !strings.Contains(string(raw), `"block_intent":"Get much faster on the bike"`) {
		t.Errorf("the planner is not sent the intent: %s", raw)
	}
	// The split planner's writer and chooser get it too: in the default
	// mode they are the only model calls a week makes.
	if wr := writeRequest(b, nil, nil); wr.Intent != block.Intent {
		t.Errorf("write request intent = %q", wr.Intent)
	}
}

func TestAWeekOutsideAPlanHasNoIntent(t *testing.T) {
	b := BuildWeekBrief("2026-09-07", User{}, &TrainingBlock{Intent: "bike"}, nil, nil, nil, nil, nil, nil,
		time.Date(2026, 9, 5, 12, 0, 0, 0, time.Local), nil)
	if b.BlockIntent != "" {
		t.Errorf("a maintenance week carried the plan's intent: %q", b.BlockIntent)
	}
}

func TestTheWeeklyRevisionKeepsThePlansIntent(t *testing.T) {
	rb := BuildRevisionBrief(TrainingBlock{Intent: "bike speed"}, nil, nil, nil, ReadinessBrief{},
		"2026-09-07", nil, time.Date(2026, 9, 5, 12, 0, 0, 0, time.Local))
	if rb.BlockIntent != "bike speed" {
		t.Errorf("revision brief block_intent = %q", rb.BlockIntent)
	}
}

func TestThePlansIntentIsRedacted(t *testing.T) {
	users := []User{{ID: 1, Name: "Alex Example", Username: "alex"}, {ID: 2, Name: "Sam Sample", Username: "sam"}}
	red := NewRedactor(users, 1, true)
	b := WeekBrief{BlockIntent: "Keep up with Sam Sample on the bike"}
	redactWeekFreeText(red, &b)
	if strings.Contains(b.BlockIntent, "Sam Sample") {
		t.Errorf("name leaked from the week brief: %q", b.BlockIntent)
	}
	rb := red.RedactRevisionBrief(RevisionBrief{BlockIntent: "Keep up with Sam Sample"})
	if strings.Contains(rb.BlockIntent, "Sam Sample") {
		t.Errorf("name leaked from the revision brief: %q", rb.BlockIntent)
	}
}

func TestAnIntentIsTrimmedAndATooLongOneNamesTheField(t *testing.T) {
	if got, err := cleanBlockIntent("  bike  \n"); err != nil || got != "bike" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := cleanBlockIntent(strings.Repeat("a", maxBlockIntent)); err != nil {
		t.Errorf("text at the limit was refused: %v", err)
	}
	_, err := cleanBlockIntent(strings.Repeat("a", maxBlockIntent+1))
	if err == nil || !strings.HasPrefix(err.Error(), "intent:") {
		t.Errorf("err = %v", err)
	}
}

func TestAPreviewForDifferentWordsIsADifferentJob(t *testing.T) {
	key := func(q string) string {
		return blockJobKey(httptest.NewRequest("GET", "/api/blocks/preview?"+q, nil), nil)
	}
	if got := key("event_id=3&peak_hours=10"); got != "3|10" {
		t.Errorf("a preview without words changed its key: %q", got)
	}
	if key("event_id=3&intent=bike") == key("event_id=3&intent=swim") {
		t.Error("previews for different words share a key, so one is resumed for the other")
	}
	if got := key("event_id=3&intent=%20bike%20"); got != "3||bike" {
		t.Errorf("key = %q", got)
	}
}

func TestChangingTheIntentKeepsThePlanAndTouchesOnlyYourOwn(t *testing.T) {
	st := &blockStore{blocks: map[int][]TrainingBlock{
		1: {{ID: 1, Name: "old", Status: "superseded"}, {ID: 2, Name: "current", Status: "active",
			Weeks: []BlockWeek{{Index: 1, WeekStart: "2026-09-07"}}}},
		2: {{ID: 3, Name: "theirs", Status: "active", Intent: "run"}},
	}}
	a := &API{S: st}
	if w := putIntent(a, 1, `{"intent":"  much faster on the bike "}`); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	got := st.blocks[1]
	if got[1].Intent != "much faster on the bike" || len(got[1].Weeks) != 1 || got[1].Name != "current" {
		t.Errorf("active block = %+v", got[1])
	}
	if got[0].Intent != "" {
		t.Error("a superseded block was changed")
	}
	if st.blocks[2][0].Intent != "run" {
		t.Error("another athlete's plan was changed")
	}

	w := putIntent(a, 1, `{"intent":"`+strings.Repeat("a", maxBlockIntent+1)+`"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "intent") {
		t.Errorf("too long: %d %s", w.Code, w.Body)
	}
	if w := putIntent(&API{S: &blockStore{blocks: map[int][]TrainingBlock{}}}, 1, `{"intent":"x"}`); w.Code != 404 {
		t.Errorf("no plan: %d", w.Code)
	}
}

func TestAccentedTextIsCountedInCharactersAndItsJobKeyStaysValid(t *testing.T) {
	long := strings.Repeat("é", maxBlockIntent) // two bytes each
	if _, err := cleanBlockIntent(long); err != nil {
		t.Errorf("text the form accepts was refused: %v", err)
	}
	r := httptest.NewRequest("POST", "/api/blocks/restart", nil)
	key := blockJobKey(r, []byte(`{"event_id":"3","intent":"`+long+`"}`))
	if !utf8.ValidString(key) || len(key) > maxBlockIntent+10 {
		t.Errorf("key is %d bytes, valid UTF-8 %v", len(key), utf8.ValidString(key))
	}
}
