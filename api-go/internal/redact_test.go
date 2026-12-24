package internal

import (
	"encoding/json"
	"strings"
	"testing"
)

// A redactor nobody verifies is worse than no redactor, because it invites
// false confidence. These tests check both halves: that identity actually
// leaves, and that the context the model needs actually stays.

func testUsers() []User {
	return []User{
		{ID: 1, Name: "Jordan", Username: "jordan", Email: "jordan@example.com",
			HomeAltitudeM: 1609},
		{ID: 2, Name: "Alex", Username: "alex", HomeAltitudeM: 1609},
	}
}

func TestNamesAreStripped(t *testing.T) {
	r := NewRedactor(testUsers(), 1, true)
	got := r.Text("Jordan and Alex are training together on Saturday")
	if strings.Contains(got, "Jordan") || strings.Contains(got, "Alex") {
		t.Errorf("names survived redaction: %q", got)
	}
	if !strings.Contains(got, selfLabel) || !strings.Contains(got, partnerLabel) {
		t.Errorf("expected role labels, got %q", got)
	}
}

// A short name must not corrupt unrelated words.
func TestRedactionRespectsWordBoundaries(t *testing.T) {
	r := NewRedactor([]User{{ID: 1, Name: "Al"}}, 1, true)
	got := r.Text("Already almost at the altitude")
	if got != "Already almost at the altitude" {
		t.Errorf("word-boundary violation: %q", got)
	}
}

func TestContactDetailsAreScrubbed(t *testing.T) {
	r := NewRedactor(testUsers(), 1, true)
	got := r.Text("Reach me at someone@example.org or 555-123-4567")
	if strings.Contains(got, "someone@example.org") {
		t.Errorf("email survived: %q", got)
	}
	if strings.Contains(got, "555-123-4567") {
		t.Errorf("phone survived: %q", got)
	}
}

// The whole point of choosing "strip identity, keep context" is that the model
// keeps what it reasons from. If this test fails, the redaction has gone too
// far and the recommendations will get worse.
func TestTrainingContextSurvives(t *testing.T) {
	r := NewRedactor(testUsers(), 1, true)
	var b ReadinessBrief
	b.Athlete.Name = "Jordan"
	b.Athlete.HomeAltFt = 4331
	b.Event.Name = "Boulder 70.3"
	b.Event.AltitudeFt = 5430
	b.Event.DaysOut = 280
	b.Goals = append(b.Goals, struct {
		Name        string `json:"name"`
		Priority    string `json:"priority"`
		Description string `json:"description,omitempty"`
		Progress    string `json:"progress,omitempty"`
	}{"Swim CSS under 1:45", "A",
		"Swim is the weakest leg. Frequency over volume.", "112 → 105 s"})

	out := r.RedactReadinessBrief(b)

	if out.Athlete.Name == "Jordan" {
		t.Error("athlete name was not stripped")
	}
	// Everything below is signal the model needs.
	if out.Event.Name != "Boulder 70.3" {
		t.Errorf("event name was stripped: %q — it carries altitude and conditions", out.Event.Name)
	}
	if out.Event.AltitudeFt != 5430 || out.Event.DaysOut != 280 {
		t.Error("event altitude or timing was altered")
	}
	if !strings.Contains(out.Goals[0].Description, "Frequency over volume") {
		t.Errorf("goal reasoning was stripped: %q", out.Goals[0].Description)
	}
	if out.Goals[0].Progress != "112 → 105 s" {
		t.Error("goal progress was altered")
	}
}

// An exact altitude is a coordinate; a band is not.
func TestHomeAltitudeIsGeneralised(t *testing.T) {
	r := NewRedactor(testUsers(), 1, true)
	var b ReadinessBrief
	b.Athlete.HomeAltFt = 4331 // Salt Lake City, precisely
	out := r.RedactReadinessBrief(b)

	if out.Athlete.HomeAltFt == 4331 {
		t.Error("exact home altitude was sent unchanged")
	}
	if out.Athlete.HomeAltitudeBand == "" {
		t.Error("no altitude band provided; the model needs this to reason")
	}
	// Rounding must stay close enough that the acclimatization maths holds.
	if diff := out.Athlete.HomeAltFt - 4331; diff > 300 || diff < -300 {
		t.Errorf("rounded altitude %d is too far from 4331 to reason with",
			out.Athlete.HomeAltFt)
	}
}

func TestRoundTripRestoresTheUsersOwnName(t *testing.T) {
	r := NewRedactor(testUsers(), 1, true)
	a := &ReadinessAssessment{
		Headline:   "the athlete is on track for Boulder 70.3",
		Assessment: "Swim is the limiter for the athlete.",
	}
	r.RestoreAssessment(a)
	if !strings.Contains(a.Headline, "Jordan") {
		t.Errorf("name not restored for display: %q", a.Headline)
	}
	if !strings.Contains(a.Assessment, "Jordan") {
		t.Errorf("name not restored in assessment: %q", a.Assessment)
	}
}

func TestSessionTextIsRedactedAndRestored(t *testing.T) {
	r := NewRedactor(testUsers(), 1, true)
	sessions := []PlannedSession{{
		ID: 1, Title: "Long ride with Alex",
		Description: "Jordan leads the first hour.",
	}}
	out := r.RedactSessions(sessions)
	if strings.Contains(out[0].Title, "Alex") || strings.Contains(out[0].Description, "Jordan") {
		t.Errorf("names survived in session text: %+v", out[0])
	}
	// The original must be untouched — redaction returns a copy.
	if !strings.Contains(sessions[0].Title, "Alex") {
		t.Error("redaction mutated the caller's sessions")
	}
}

func TestDisabledRedactorIsAPassThrough(t *testing.T) {
	r := NewRedactor(testUsers(), 1, false)
	in := "Jordan trained with Alex"
	if got := r.Text(in); got != in {
		t.Errorf("disabled redactor altered text: %q", got)
	}
}

// The audit is what keeps this honest: it checks a real serialized payload
// rather than trusting that the redactor was called.
func TestAuditCatchesLeakedIdentity(t *testing.T) {
	users := testUsers()
	if found := AuditOutbound("the athlete is on track", users); len(found) != 0 {
		t.Errorf("clean payload flagged: %v", found)
	}
	found := AuditOutbound("Jordan is on track, reach him at jordan@example.com", users)
	if len(found) < 2 {
		t.Errorf("audit missed a leak, found only: %v", found)
	}
}

// End to end: serialize what would actually be sent and audit the bytes.
func TestSerializedBriefCarriesNoIdentity(t *testing.T) {
	users := testUsers()
	r := NewRedactor(users, 1, true)

	var b ReadinessBrief
	b.Athlete.Name = "Jordan"
	b.Athlete.HomeAltFt = 4331
	b.Event.Name = "Boulder 70.3"
	b.Goals = append(b.Goals, struct {
		Name        string `json:"name"`
		Priority    string `json:"priority"`
		Description string `json:"description,omitempty"`
		Progress    string `json:"progress,omitempty"`
	}{"Beat Alex's time", "B", "Jordan's stretch goal, email jordan@example.com", ""})

	payload, err := json.Marshal(r.RedactReadinessBrief(b))
	if err != nil {
		t.Fatal(err)
	}
	if found := AuditOutbound(string(payload), users); len(found) > 0 {
		t.Errorf("identity present in the outbound payload: %v\n%s", found, payload)
	}
}

func TestChatRequestIsRedacted(t *testing.T) {
	users := testUsers()
	r := NewRedactor(users, 1, true)
	req := ChatRequest{
		Message: "Alex and I want to ride together Saturday",
		History: []ChatMessage{{Role: "user", Text: "Jordan here"}},
		Sessions: []PlannedSession{{
			Title: "Ride with Alex", Description: "Jordan sets the pace",
		}},
	}
	out := r.RedactChat(req)
	payload, _ := json.Marshal(out)
	if found := AuditOutbound(string(payload), users); len(found) > 0 {
		t.Errorf("identity present in outbound chat: %v\n%s", found, payload)
	}
}

// --- Unit-conversion tolerance ------------------------------------------

// Altitudes are entered in feet and converted, so a client naturally sends
// 17.0688 for 56 ft. Rejecting that surfaced a raw Go decode error to someone
// filling in a form.
func TestAltitudeAcceptsAConvertedFloat(t *testing.T) {
	var e Event
	body := []byte(`{"name":"Desert Springs 70.3","altitude_m":17.0688}`)
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("a converted altitude was rejected: %v", err)
	}
	if e.AltitudeM.Int() != 17 {
		t.Errorf("altitude = %d, want 17", e.AltitudeM.Int())
	}
}

func TestAltitudeStillAcceptsAnInteger(t *testing.T) {
	var e Event
	if err := json.Unmarshal([]byte(`{"altitude_m":1655}`), &e); err != nil {
		t.Fatal(err)
	}
	if e.AltitudeM.Int() != 1655 {
		t.Errorf("altitude = %d, want 1655", e.AltitudeM.Int())
	}
}

func TestAltitudeRoundsRatherThanTruncating(t *testing.T) {
	var e Event
	// 5,430 ft is 1655.06 m; 5,431 ft is 1655.36 m. Both should land on 1655,
	// but a value just over .5 must round up rather than truncate down.
	if err := json.Unmarshal([]byte(`{"altitude_m":1655.7}`), &e); err != nil {
		t.Fatal(err)
	}
	if e.AltitudeM.Int() != 1656 {
		t.Errorf("altitude = %d, want 1656 (rounded, not truncated)", e.AltitudeM.Int())
	}
}

func TestAltitudeSerializesAsAnInteger(t *testing.T) {
	e := Event{AltitudeM: 1655}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"altitude_m":1655`) {
		t.Errorf("altitude did not serialize as a plain integer: %s", b)
	}
}

func TestNonNumericAltitudeIsRejectedClearly(t *testing.T) {
	var e Event
	err := json.Unmarshal([]byte(`{"altitude_m":"high"}`), &e)
	if err == nil {
		t.Fatal("a non-numeric altitude was accepted")
	}
	if !strings.Contains(err.Error(), "altitude must be a number") {
		t.Errorf("unhelpful error for a bad altitude: %v", err)
	}
}

// The timeline carries the athlete's own names for things into every brief,
// and the assessment a revision reads has had its real names put back.
func TestTimelineAndRevisionBriefsAreRedacted(t *testing.T) {
	users := []User{{ID: 1, Name: "Jordan Example", Email: "jordan@example.com"}}
	red := NewRedactor(users, 1, true)
	f := &WeekFocus{Objectives: []FocusEntry{{Name: "Beat Jordan Example", Supporting: []string{"jordan@example.com"}}}}
	o := []OutlineWindow{{Primary: "Jordan Example 10k", Secondary: []string{"Jordan Example"}}}
	p := &PlanPreferences{Notes: "mail jordan@example.com"}
	rb := red.RedactReadinessBrief(ReadinessBrief{Priorities: f, SeasonOutline: o, Preferences: p})
	rv := red.RedactRevisionBrief(RevisionBrief{Priorities: f, SeasonOutline: o, Preferences: p,
		Event:          map[string]any{"name": "Jordan Example 10k"},
		Assessment:     map[string]any{"headline": "Jordan Example is ready"},
		RemainingWeeks: []map[string]any{{"toward": "Jordan Example 10k"}}})
	for name, v := range map[string]any{"assessment": rb, "revision": rv} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); strings.Contains(s, "Jordan Example") || strings.Contains(s, "jordan@") {
			t.Errorf("%s brief still names the athlete: %s", name, s)
		}
	}
	if f.Objectives[0].Name != "Beat Jordan Example" || o[0].Primary != "Jordan Example 10k" {
		t.Error("redacting changed the originals")
	}
}

// A username is often the first name. Replaced before the full name, it left
// the surname behind. Many redactors, because the order used to be random.
func TestAUsernameInsideAFullNameLeavesNoSurnameBehind(t *testing.T) {
	users := []User{
		{ID: 1, Name: "Alex Example", Username: "alex", Email: "alex@example.com"},
		{ID: 2, Name: "Sam Sample", Username: "sam", Email: "sam@example.com"},
	}
	const in = "Sam Sample paced Alex Example; sam wrote to alex@example.com"
	const want = "their training partner paced the athlete; their training partner wrote to the athlete"
	for range 100 {
		if got := NewRedactor(users, 1, true).Text(in); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestEventReviewsAreRedactedWhereverThePlannerReadsThem(t *testing.T) {
	users := []User{{ID: 1, Name: "Alex Example", Username: "alex"}, {ID: 2, Name: "Sam Sample", Username: "sam"}}
	red := NewRedactor(users, 1, true)
	reviews := func() []map[string]any {
		return []map[string]any{{"name": "10k", "review": "Sam Sample paced me too fast"}}
	}
	b := WeekBrief{PastEventReviews: reviews()}
	redactWeekFreeText(red, &b)
	rb := red.RedactRevisionBrief(RevisionBrief{PastEventReviews: reviews()})
	for where, got := range map[string][]map[string]any{
		"week": b.PastEventReviews, "revision": rb.PastEventReviews, "write": writeRequest(b, nil, nil).PastEvents,
	} {
		if len(got) != 1 {
			t.Fatalf("%s: the review was not sent: %v", where, got)
		}
		if s := got[0]["review"].(string); strings.Contains(s, "Sam") || !strings.Contains(s, "too fast") {
			t.Errorf("%s: %q", where, s)
		}
	}
}
