package internal

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Redaction at the provider boundary.
//
// Every path that sends data to a model goes through here first. The full
// brief is built and stored intact — that is what makes a plan debuggable —
// and identity is stripped only at the moment of the outbound call.
//
// The principle is: strip WHO, keep WHAT.
//
// Names, emails, and usernames go. Event names, goal text, altitudes, and
// every physiological value stay, because those are what the model reasons
// from — "Boulder 70.3" tells it altitude, distance and likely heat in a way
// "Event A" does not, and "the pack-out is what breaks people" is exactly the
// context that makes a recommendation good.
//
// Why bother at all, given paid-tier terms exclude training on this data:
//
//   - Logs, breaches and future policy changes are not under our control, and
//     sending less means less exposure when something upstream goes wrong.
//   - The second user's health data and shift pattern are not the first user's
//     to disclose. That is the argument that actually decides it.
//   - Providers differ. Redacting at the boundary means the decision does not
//     have to be re-made for each one.

// Redactor rewrites identity out of outbound text and maps it back on the way
// in, so the user still sees their own name in the reply.
type Redactor struct {
	// forward maps a real value to its placeholder; reverse maps back.
	forward map[string]string
	reverse map[string]string
	// order is forward's keys, longest first. "sam" replaced before
	// "Sam Sample" would leave the surname in the text.
	order   []string
	enabled bool
}

// Role labels rather than opaque tokens: a model writes better prose about
// "the athlete" than about "USER_1", and the reply reads naturally even in the
// rare case a placeholder survives un-mapped.
const (
	selfLabel    = "the athlete"
	partnerLabel = "their training partner"
)

func NewRedactor(users []User, currentUserID int, enabled bool) *Redactor {
	r := &Redactor{
		forward: map[string]string{},
		reverse: map[string]string{},
		enabled: enabled,
	}
	if !enabled {
		return r
	}
	for _, u := range users {
		label := partnerLabel
		if u.ID == currentUserID {
			label = selfLabel
		}
		r.add(u.Name, label)
		r.add(u.Username, label)
		if u.Email != "" {
			r.add(u.Email, label)
		}
	}
	for real := range r.forward {
		r.order = append(r.order, real)
	}
	sort.Slice(r.order, func(i, j int) bool {
		a, b := r.order[i], r.order[j]
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
	return r
}

func (r *Redactor) add(real, placeholder string) {
	real = strings.TrimSpace(real)
	if real == "" || len(real) < 2 {
		return
	}
	r.forward[real] = placeholder
	// Only the first mapping to a placeholder is reversed, so a reply saying
	// "the athlete" restores the current user's name rather than the partner's.
	if _, seen := r.reverse[placeholder]; !seen {
		r.reverse[placeholder] = real
	}
}

// Text strips identity from a single string.
func (r *Redactor) Text(s string) string {
	if !r.enabled || s == "" {
		return s
	}
	for _, real := range r.order {
		// Word boundaries so "Al" does not corrupt "Albany" and, more
		// importantly, so a short name does not match inside other words.
		re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(real) + `\b`)
		s = re.ReplaceAllString(s, r.forward[real])
	}
	return scrubContacts(s)
}

// Restore maps placeholders back to real names for display.
func (r *Redactor) Restore(s string) string {
	if !r.enabled || s == "" {
		return s
	}
	for placeholder, real := range r.reverse {
		s = strings.ReplaceAll(s, placeholder, real)
		// Sentence-initial capitalisation.
		if len(placeholder) > 0 {
			cap := strings.ToUpper(placeholder[:1]) + placeholder[1:]
			s = strings.ReplaceAll(s, cap, real)
		}
	}
	return s
}

// Emails and phone numbers should never be in a brief, but free-text fields
// accept anything and a user might paste one into a note.
var (
	emailRe = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	phoneRe = regexp.MustCompile(`\b(\+?1[-. ]?)?\(?\d{3}\)?[-. ]\d{3}[-. ]\d{4}\b`)
)

func scrubContacts(s string) string {
	s = emailRe.ReplaceAllString(s, "[email]")
	s = phoneRe.ReplaceAllString(s, "[phone]")
	return s
}

// altitudeBand generalises an exact home altitude. 1,320 m pins you to a
// specific city; "4,000–5,000 ft" tells the model everything it needs for the
// acclimatization model without doing that.
func altitudeBand(ft int) string {
	switch {
	case ft < 500:
		return "near sea level"
	case ft < 2000:
		return "500–2,000 ft"
	case ft < 4000:
		return "2,000–4,000 ft"
	case ft < 5000:
		return "4,000–5,000 ft"
	case ft < 7000:
		return "5,000–7,000 ft"
	default:
		return "above 7,000 ft"
	}
}

func roundToNearest(v, step int) int {
	if step <= 0 {
		return v
	}
	return (v + step/2) / step * step
}

// RedactReadinessBrief returns a copy safe to send. The original is untouched,
// so the stored brief keeps full fidelity for debugging.
func (r *Redactor) RedactReadinessBrief(b ReadinessBrief) ReadinessBrief {
	if !r.enabled {
		return b
	}
	out := b

	out.Athlete.Name = selfLabel
	// An exact home altitude pins you to a city. The band is all the
	// acclimatization model needs, and the rounded figure keeps the arithmetic
	// working without being a coordinate.
	out.Athlete.HomeAltitudeBand = altitudeBand(b.Athlete.HomeAltFt)
	out.Athlete.HomeAltFt = roundToNearest(b.Athlete.HomeAltFt, 500)

	// Event names and locations stay: they carry real signal about conditions.
	// Free text within them is scrubbed for anything a user pasted in.
	out.Event.Name = r.Text(b.Event.Name)

	out.Goals = nil
	for _, g := range b.Goals {
		g.Name = r.Text(g.Name)
		g.Description = r.Text(g.Description)
		out.Goals = append(out.Goals, g)
	}

	out.GoalLifts = nil
	for _, l := range b.GoalLifts {
		l.Lift = r.Text(l.Lift)
		out.GoalLifts = append(out.GoalLifts, l)
	}

	out.AltitudeNote = r.Text(b.AltitudeNote)
	out.Preferences = r.Preferences(b.Preferences)
	out.Priorities, out.SeasonOutline = r.Timeline(b.Priorities, b.SeasonOutline)
	return out
}

// RedactRevisionBrief strips identity from a revision brief: the event, the
// assessment (written with real names restored), the weeks' focus lines and
// what they build toward, and the athlete's own notes.
func (r *Redactor) RedactRevisionBrief(b RevisionBrief) RevisionBrief {
	if !r.enabled {
		return b
	}
	b.Event = r.RedactMap(b.Event)
	b.Assessment = r.RedactMap(b.Assessment)
	weeks := make([]map[string]any, len(b.RemainingWeeks))
	for i, w := range b.RemainingWeeks {
		weeks[i] = r.RedactMap(w)
	}
	b.RemainingWeeks = weeks
	reviews := make([]map[string]any, len(b.PastEventReviews))
	for i, e := range b.PastEventReviews {
		reviews[i] = r.RedactMap(e)
	}
	b.PastEventReviews = reviews
	b.Preferences = r.Preferences(b.Preferences)
	b.Priorities, b.SeasonOutline = r.Timeline(b.Priorities, b.SeasonOutline)
	b.PostRace = r.Text(b.PostRace)
	b.BlockIntent = r.Text(b.BlockIntent)
	return b
}

// RedactSessions strips identity from the free-text fields of planned sessions,
// which is what the chat and plan paths send.
func (r *Redactor) RedactSessions(sessions []PlannedSession) []PlannedSession {
	if !r.enabled {
		return sessions
	}
	out := make([]PlannedSession, len(sessions))
	copy(out, sessions)
	for i := range out {
		out[i].Title = r.Text(out[i].Title)
		out[i].Description = r.Text(out[i].Description)
		out[i].Rationale = r.Text(out[i].Rationale)
	}
	return out
}

// RedactChat strips the user's message and history before they go out.
func (r *Redactor) RedactChat(req ChatRequest) ChatRequest {
	if !r.enabled {
		return req
	}
	out := req
	out.Message = r.Text(req.Message)
	out.Sessions = r.RedactSessions(req.Sessions)
	out.History = nil
	for _, m := range req.History {
		m.Text = r.Text(m.Text)
		out.History = append(out.History, m)
	}
	return out
}

// RestoreAssessment maps placeholders back before an assessment is stored, so
// the user reads their own name.
func (r *Redactor) RestoreAssessment(a *ReadinessAssessment) {
	if !r.enabled || a == nil {
		return
	}
	a.Headline = r.Restore(a.Headline)
	a.Assessment = r.Restore(a.Assessment)
	a.LimiterReason = r.Restore(a.LimiterReason)
	for i := range a.Recommendations {
		a.Recommendations[i].Action = r.Restore(a.Recommendations[i].Action)
		a.Recommendations[i].Why = r.Restore(a.Recommendations[i].Why)
	}
	for i := range a.Risks {
		a.Risks[i] = r.Restore(a.Risks[i])
	}
}

// RestoreChat maps placeholders back in a chat reply.
func (r *Redactor) RestoreChat(resp *ChatResponse) {
	if !r.enabled || resp == nil {
		return
	}
	resp.Reply.Text = r.Restore(resp.Reply.Text)
	for i := range resp.Reply.Thinking {
		resp.Reply.Thinking[i] = r.Restore(resp.Reply.Thinking[i])
	}
	if p := resp.Reply.Proposal; p != nil {
		p.Summary = r.Restore(p.Summary)
		for i := range p.Reasoning {
			p.Reasoning[i] = r.Restore(p.Reasoning[i])
		}
		for i := range p.Changes {
			p.Changes[i].Why = r.Restore(p.Changes[i].Why)
			p.Changes[i].Session = r.Restore(p.Changes[i].Session)
		}
	}
	for i := range resp.Suggestions {
		resp.Suggestions[i] = r.Restore(resp.Suggestions[i])
	}
}

// AuditOutbound reports what a redacted payload still contains that looks
// identifying. It is the check that keeps this honest: a redactor nobody
// verifies is worse than none, because it invites false confidence.
func AuditOutbound(payload string, users []User) []string {
	var found []string
	for _, u := range users {
		for label, val := range map[string]string{
			"name": u.Name, "username": u.Username, "email": u.Email,
		} {
			if val == "" || len(val) < 3 {
				continue
			}
			if regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(val) + `\b`).MatchString(payload) {
				found = append(found, fmt.Sprintf("%s %q still present", label, val))
			}
		}
	}
	if emailRe.MatchString(payload) {
		found = append(found, "an email address is present")
	}
	if phoneRe.MatchString(payload) {
		found = append(found, "a phone number is present")
	}
	return found
}

// RedactMap walks an arbitrary brief and redacts every string it contains.
//
// The structured briefs each have their own typed redactor; this is for the
// ones assembled as maps, where the shape is defined at the call site. It
// recurses through nested maps and slices so an event name nested three levels
// down is treated the same as one at the top.
func (r *Redactor) RedactMap(m map[string]any) map[string]any {
	if !r.enabled {
		return m
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = r.redactValue(v)
	}
	return out
}

func (r *Redactor) redactValue(v any) any {
	switch t := v.(type) {
	case string:
		return r.Text(t)
	case map[string]any:
		return r.RedactMap(t)
	case []map[string]any:
		out := make([]map[string]any, len(t))
		for i, m := range t {
			out[i] = r.RedactMap(m)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = r.redactValue(e)
		}
		return out
	default:
		// Numbers, bools and nil carry no identity.
		return v
	}
}

// RedactPredictionBrief strips identity from a prediction brief.
//
// Event names carry location and sometimes a person's name; the rest of the
// brief is distances, times and elevation, which are the whole point of the
// call and are not identifying on their own.
func (r *Redactor) RedactPredictionBrief(b PredictionBrief) PredictionBrief {
	if !r.enabled {
		return b
	}
	b.Event.Name = r.Text(b.Event.Name)
	// The place name goes entirely. Altitude and elevation are what actually
	// inform the review, and those are already in the brief as numbers.
	b.Event.Location = ""
	b.AltitudeNote = r.Text(b.AltitudeNote)
	return b
}
