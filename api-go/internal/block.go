package internal

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Training blocks.
//
// Until now the app planned exactly one week at a time, with no notion of what
// comes after it. That works for "what am I doing on Thursday" and fails at
// the thing training actually is: a sequence of weeks that build toward a date.
//
// A block is that sequence. Its length comes from the event — not from a
// setting — because the weeks between now and race day are the only honest
// answer to "how long should the plan be".

type BlockPhase string

const (
	PhaseBase     BlockPhase = "base"     // aerobic volume, low intensity
	PhaseBuild    BlockPhase = "build"    // race-specific intensity added
	PhasePeak     BlockPhase = "peak"     // highest specific load
	PhaseTaper    BlockPhase = "taper"    // volume down, sharpness kept
	PhaseRecovery BlockPhase = "recovery" // after the event
)

// MaxBlockWeeks bounds how far ahead a block is planned.
//
// Six months. Past that the later weeks are guesswork dressed as a plan, and
// the athlete's fitness, health and priorities will all have moved. It also
// bounds which event a block targets: planning to the farthest race is right
// until that race is two years out.
const MaxBlockWeeks = 26

// TrainingBlock is a dated sequence of weeks aimed at an event.
type TrainingBlock struct {
	ID        int         `json:"id"`
	UserID    int         `json:"user_id"`
	EventID   *int        `json:"event_id,omitempty"`
	Name      string      `json:"name"`
	StartDate string      `json:"start_date"`
	EndDate   string      `json:"end_date"`
	Weeks     []BlockWeek `json:"weeks"`
	// PeakHours is the highest weekly volume the block builds to.
	PeakHours float64 `json:"peak_hours"`
	Status    string  `json:"status"` // active | superseded | complete
	CreatedAt string  `json:"created_at"`
	Note      string  `json:"note,omitempty"`
	// Intent is what the athlete wants this plan to do, in their own words:
	// "get much faster on the bike for the triathlons". Dates and priorities
	// decide the shape of a block, but not what the athlete most wants out
	// of it, and the only way to say that used to be regenerating weeks or
	// setting a harder target time. It goes to the block design and to every
	// week written inside the block (block_intent in the briefs).
	Intent string `json:"intent,omitempty"`

	// Provenance. A block designed by a model and one produced by the
	// built-in periodisation are different artefacts, and the difference
	// should be visible rather than inferred from how the note reads.
	Provider string  `json:"provider,omitempty"`
	Model    string  `json:"model,omitempty"`
	CostUSD  float64 `json:"cost_usd,omitempty"`
	// Warnings are advisory findings from ValidateBlock. A block that trips
	// one is shown with the warning, never withheld — the same contract as
	// the weekly sequence rules.
	Warnings []BlockWarning `json:"warnings,omitempty"`
	Risks    []string       `json:"risks,omitempty"`

	// PeakSetByAthlete marks a block whose peak the athlete chose. The
	// weekly revision may still nudge it, but a larger change becomes a
	// proposal they approve rather than one applied behind their back.
	PeakSetByAthlete bool `json:"peak_set_by_athlete,omitempty"`
	// PendingRevision holds week changes awaiting the athlete's approval.
	// Stored on the block, so it survives a restart.
	PendingRevision *PlanRevision `json:"pending_revision,omitempty"`

	// Benchmarks are the field tests the block schedules and what it
	// predicts they will show (benchmarks.go).
	Benchmarks []BlockBenchmark `json:"benchmarks,omitempty"`
	// Progress is the prediction against the results so far. Computed when
	// blocks are read, never stored.
	Progress *BlockProgress `json:"progress,omitempty"`
}

// maxBlockIntent bounds the plan's intent, like the preference notes: it
// goes into every week's brief.
const maxBlockIntent = 1000

// cleanBlockIntent tidies the athlete's words for a plan and checks their
// length. Nothing else in the app writes this field, so the bound refuses
// only text typed past the counter the form shows. Counted in characters,
// as the form counts them, so accented text is not refused short of it.
func cleanBlockIntent(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxBlockIntent {
		return "", fmt.Errorf("intent: keep it to %d characters or fewer — it goes into every week's plan request", maxBlockIntent)
	}
	return s, nil
}

// BlockWeek is one week's intent — volume and emphasis, not sessions. The
// sessions themselves are generated a week or two ahead, because a plan for
// week nine written today is fiction.
type BlockWeek struct {
	Index     int        `json:"index"` // 1-based
	WeekStart string     `json:"week_start"`
	Phase     BlockPhase `json:"phase"`
	Hours     float64    `json:"hours"`
	// DesignedHours is what the week held before any weekly revision touched
	// it. Revisions are bounded against it as well as against the current
	// hours: a cap of "half per revision" alone let four weekly revisions
	// take a 9h build week to 3.5h, each step individually within bounds.
	// Zero on blocks that predate it; ApplyRevision fills it on first touch.
	DesignedHours float64 `json:"designed_hours,omitempty"`
	// Recovery marks a deliberate down week.
	Recovery bool   `json:"recovery"`
	Focus    string `json:"focus"`
	Note     string `json:"note,omitempty"`
	// Toward names the event or goal this week builds toward, and TowardKey
	// identifies it on the timeline ("event:12"). Empty on a block with
	// nothing dated and on blocks from before they had legs.
	Toward    string `json:"toward,omitempty"`
	TowardKey string `json:"toward_key,omitempty"`
	// Generated is true once real sessions exist for this week.
	Generated bool `json:"generated"`
	// Draft is set on a week the nightly job wrote (upkeep.go).
	Draft *WeekDraft `json:"draft,omitempty"`
	// Tests are the benchmark tests scheduled this week.
	Tests []TestKind `json:"tests,omitempty"`
}

// BuildBlock lays out the weeks between now and one event, or a four-week
// cycle without one. A block with several objectives is laid out the same
// way, one leg per objective: see season_block.go.
//
// The shape is standard periodisation: build in three-week cycles with a
// recovery week, then taper. What varies is how many cycles fit, which is
// entirely determined by the date.
func BuildBlock(user User, ev *Event, startingHours, peakHours float64,
	now time.Time) (TrainingBlock, error) {

	start, _ := WeekBounds(now)
	p := blockPlan{Start: start, StartingHours: startingHours, PeakHours: peakHours, PeakSet: true}
	if ev != nil {
		p.Legs = []blockLeg{{Key: fmt.Sprintf("event:%d", ev.ID), Name: ev.Name, Date: ev.Date,
			End: ev.Date, Taper: taperWeeks(ev), Event: true}}
	}
	return seasonBlock(user, p, now)
}

// taperWeeks is how long to taper for, which depends on the event's demands.
// A long-course triathlon needs more than a 10k.
func taperWeeks(ev *Event) int {
	if ev == nil {
		return 0
	}
	switch ev.Kind {
	case "triathlon_140.6":
		return 3
	case "triathlon_70.3", "hunt":
		return 2
	case "triathlon_olympic", "triathlon_sprint", "run":
		return 1
	default:
		return 1
	}
}

// CurrentWeek returns the block week covering a date, if any.
func (b TrainingBlock) CurrentWeek(date string) *BlockWeek {
	for i := range b.Weeks {
		end := ""
		if d, err := time.Parse("2006-01-02", b.Weeks[i].WeekStart); err == nil {
			end = d.AddDate(0, 0, 6).Format("2006-01-02")
		}
		if date >= b.Weeks[i].WeekStart && date <= end {
			return &b.Weeks[i]
		}
	}
	return nil
}

// Summary describes the block for the brief a model receives.
func (b TrainingBlock) Summary(today string) map[string]any {
	cur := b.CurrentWeek(today)
	out := map[string]any{
		"name": b.Name, "weeks": len(b.Weeks),
		"start": b.StartDate, "end": b.EndDate,
		"peak_hours": b.PeakHours,
	}
	if cur != nil {
		out["current_week"] = map[string]any{
			"index": cur.Index, "of": len(b.Weeks),
			"phase": cur.Phase, "hours": cur.Hours,
			"recovery": cur.Recovery, "focus": cur.Focus,
		}
	}
	return out
}

// peakMultiplier is how far a peak week exceeds a normal one.
//
// A block that tops out at the athlete's habitual volume is not a build — it
// is maintenance with extra steps, and it will not prepare anyone for an
// event that asks more than their ordinary week already does.
//
// 1.3 rather than something bolder: the weekly ramp cap and the recovery weeks
// decide whether the athlete arrives there intact, and a peak they cannot
// reach is worse than a smaller one they can.
const peakMultiplier = 1.3

// minSessionsToTrustVolume is how many recent activities are needed before a
// trailing average describes an athlete rather than an accident.
//
// Eight over four weeks — two a week. Below that the average says more about
// a broken Garmin connection or a holiday than about training, and a plan
// built on it will be wrong in whichever direction the gap happens to fall.
const minSessionsToTrustVolume = 8

// stampDesignedHours records each week's hours as designed, before any
// revision touches them. See BlockWeek.DesignedHours.
func stampDesignedHours(b *TrainingBlock) {
	for i := range b.Weeks {
		if b.Weeks[i].DesignedHours == 0 {
			b.Weeks[i].DesignedHours = b.Weeks[i].Hours
		}
	}
}

// acceptPreviewedBlock checks a block the athlete previewed and is now
// saving, and prepares it to be stored as-is.
//
// The preview came back through the browser, so it is checked rather than
// trusted: the event must be theirs, and the block must still start this
// week — a preview left open over a weekend describes a week already gone.
func (a *API) acceptPreviewedBlock(uid int, b TrainingBlock) (TrainingBlock, error) {
	now := a.S.Now()
	ws, _ := WeekBounds(now)
	if b.StartDate != ws.Format("2006-01-02") {
		return b, fmt.Errorf("this preview starts %s and is out of date; preview the block again", b.StartDate)
	}
	var ev *Event
	if b.EventID != nil {
		for _, e := range a.S.Events(uid) {
			if e.ID == *b.EventID {
				cp := e
				ev = &cp
			}
		}
		if ev == nil {
			return b, fmt.Errorf("the block's event was not found")
		}
	}
	var user User
	for _, u := range a.S.Users() {
		if u.ID == uid {
			user = u
		}
	}
	intent, err := cleanBlockIntent(b.Intent)
	if err != nil {
		return b, err
	}
	b.Intent = intent
	b.ID = 0
	b.UserID = uid
	b.Progress = nil
	b.Status = "active"
	b.CreatedAt = now.Format(time.RFC3339)
	RepairBlock(&b, b.StartDate, len(b.Weeks))
	for i := range b.Weeks {
		// Nothing has been generated for a block that is not saved yet,
		// whatever the client says.
		b.Weeks[i].Generated = false
		b.Weeks[i].Draft = nil
	}
	stampDesignedHours(&b)
	b.Warnings = ValidateBlock(b, ev, user)
	baseline, _ := ReferenceHours(a.activitiesLive(uid), a.blockDisciplines(uid, b, ev),
		a.S.Events(uid), ws, true)
	b.Warnings = append(b.Warnings, ValidateBlockStart(b.Weeks, baseline, b.StartDate)...)
	return b, nil
}

// buildWeeksAfterFirst counts the non-recovery training weeks after the
// first — the number of ramp steps between where a block starts and its peak.
func buildWeeksAfterFirst(b TrainingBlock) int {
	n := 0
	for i, w := range b.Weeks {
		if i == 0 || w.Phase == PhaseTaper || w.Recovery {
			continue
		}
		n++
	}
	return n
}

// BuildBlockFor is the deterministic block the app builds toward an event:
// starting hours from recent training, a peak the runway can reach. With no
// planner configured it is the block the app saves; with one, the shape the
// model's design is compared against. The planner evaluation builds every
// scenario's block this way, so all models are graded on the same block.
func (a *API) BuildBlockFor(uid, eventID int) (TrainingBlock, error) {
	saved := a.Planner
	a.Planner = nil
	defer func() { a.Planner = saved }()
	return a.buildBlockFor(NewCall(uid), strconv.Itoa(eventID), "", "")
}
