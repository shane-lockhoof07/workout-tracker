package internal

import (
	"fmt"
	"math"
	"time"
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
	// Generated is true once real sessions exist for this week.
	Generated bool `json:"generated"`
}

// BuildBlock lays out the weeks between now and an event.
//
// The shape is standard periodisation: build in three-week cycles with a
// recovery week, then taper. What varies is how many cycles fit, which is
// entirely determined by the date.
func BuildBlock(user User, ev *Event, startingHours, peakHours float64,
	now time.Time) (TrainingBlock, error) {

	start, _ := WeekBounds(now)

	var weeks int
	var eventDate time.Time
	if ev != nil {
		d, err := time.Parse("2006-01-02", ev.Date)
		if err != nil {
			return TrainingBlock{}, fmt.Errorf("event has an unusable date: %w", err)
		}
		eventDate = d
		weeks = int(math.Ceil(d.Sub(start).Hours() / (24 * 7)))
		if weeks < 1 {
			return TrainingBlock{}, fmt.Errorf("%s has already passed", ev.Name)
		}
		// Beyond about six months the later weeks are guesswork. Cap the block
		// and let the next one be planned when it is closer.
		if weeks > MaxBlockWeeks {
			weeks = MaxBlockWeeks
		}
	} else {
		// No event: a four-week cycle, which is long enough to have a shape
		// and short enough not to pretend at precision.
		weeks = 4
	}

	taper := taperWeeks(ev)
	if taper >= weeks {
		// Very short runway — the whole thing is a taper.
		taper = weeks - 1
		if taper < 0 {
			taper = 0
		}
	}

	block := TrainingBlock{
		UserID: user.ID, StartDate: start.Format("2006-01-02"),
		Status: "active", CreatedAt: now.Format(time.RFC3339),
		PeakHours: peakHours,
	}
	if ev != nil {
		id := ev.ID
		block.EventID = &id
		block.Name = fmt.Sprintf("%s — %d weeks", ev.Name, weeks)
		block.EndDate = ev.Date
	} else {
		block.Name = fmt.Sprintf("%d-week block", weeks)
		block.EndDate = start.AddDate(0, 0, weeks*7-1).Format("2006-01-02")
	}

	buildWeeks := weeks - taper
	for i := 1; i <= weeks; i++ {
		ws := start.AddDate(0, 0, (i-1)*7)
		w := BlockWeek{Index: i, WeekStart: ws.Format("2006-01-02")}

		if i > buildWeeks {
			// Taper. Volume drops sharply while intensity is retained — the
			// point is freshness, not detraining.
			into := i - buildWeeks
			frac := 1.0 - 0.25*float64(into)
			if frac < 0.4 {
				frac = 0.4
			}
			w.Phase = PhaseTaper
			w.Hours = round1(peakHours * frac)
			w.Focus = "Sharpen and freshen"
			w.Note = "Volume down, intensity kept. Resist adding work — the fitness is already made."
			block.Weeks = append(block.Weeks, w)
			continue
		}

		// Every fourth week is recovery, so the body absorbs the previous
		// three — except the last build week, which is the peak.
		//
		// Without that exception a block whose build phase is a multiple of
		// four makes its biggest week a recovery week, and the 0.7 multiplier
		// leaves the "peak" lighter than the taper that follows it. The point
		// of the peak week is to be the hardest week of the block; a recovery
		// week is the one thing it must not be.
		w.Recovery = i%4 == 0 && i != buildWeeks
		progress := float64(i-1) / math.Max(float64(buildWeeks-1), 1)
		w.Hours = round1(startingHours + (peakHours-startingHours)*progress)
		if w.Recovery {
			w.Hours = round1(w.Hours * 0.7)
		}

		switch {
		case progress < 0.4:
			w.Phase = PhaseBase
			w.Focus = "Aerobic volume"
			w.Note = "Mostly easy. The engine is built here, and it is built slowly."
		case progress < 0.8:
			w.Phase = PhaseBuild
			w.Focus = "Race-specific intensity"
		default:
			w.Phase = PhasePeak
			w.Focus = "Highest specific load"
			w.Note = "The hardest weeks of the block. Recovery matters more than usual."
		}
		if w.Recovery {
			w.Focus = "Recovery week"
			w.Note = "Deliberately light. Adaptation happens now, not during the hard weeks."
		}
		block.Weeks = append(block.Weeks, w)
	}

	if ev != nil && !eventDate.IsZero() {
		block.Note = fmt.Sprintf(
			"%d weeks to %s, ending with a %d-week taper.", weeks, ev.Name, taper)
	}
	return block, nil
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
	b.ID = 0
	b.UserID = uid
	b.Status = "active"
	b.CreatedAt = now.Format(time.RFC3339)
	RepairBlock(&b, b.StartDate, len(b.Weeks))
	for i := range b.Weeks {
		// Nothing has been generated for a block that is not saved yet,
		// whatever the client says.
		b.Weeks[i].Generated = false
	}
	stampDesignedHours(&b)
	b.Warnings = ValidateBlock(b, ev, user)
	b.Warnings = append(b.Warnings, ValidateBlockStart(b.Weeks,
		TrainingBaselineHours(a.activitiesLive(uid), planDisciplines(ev), ws, 4),
		b.StartDate)...)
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
