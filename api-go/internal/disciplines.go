package internal

import (
	"fmt"
	"sort"
	"strings"
)

// Which disciplines an athlete's goals actually justify.
//
// The planning schema accepts every discipline, which is right — the model has
// to be able to prescribe a bike for a runner's recovery day. But "allowed"
// was being read as "appropriate", and the clearest symptom was rucking:
// loaded carries are specific preparation for hunting, and an athlete with no
// hunt on the calendar was still getting them, because nothing in the brief
// ever said not to.
//
// Rather than removing ruck from the enum — which would break the athletes who
// do hunt — the brief now states which disciplines the events support, and
// anything specific-but-unjustified is named explicitly. The model gets the
// reason, not just a prohibition, so it can still make the exception when the
// athlete asks for one in their own words.

// specificDisciplines are the ones that only make sense as preparation for a
// particular kind of event. Everything else — run, bike, swim, strength — is
// general enough to be useful to anyone regardless of what they are training
// for, so it is never suppressed.
//
// Rucking and hiking are both hunt preparation. Hiking is the subtler of the
// two: it looks like general aerobic work, so it slid past the ruck rule and
// kept appearing in a triathlete's week, where it is simply slower running
// with none of the specificity. The aerobic stimulus a non-hunter wants from
// time on a mountain is better had from a trail run — which is a *run* at a
// trail venue, not a hike, and is unaffected by this.
//
// Swimming looks like a third candidate — a non-triathlete has no event
// reason to be in a pool — but it is also the standard low-impact answer for
// someone carrying a running injury, and the event vocabulary has no
// standalone "swim" kind, so an open-water race entered as "other" would be
// suppressed wrongly. It is deliberately left alone.
var specificDisciplines = map[string][]string{
	// discipline -> event kinds that justify it
	"ruck": {"hunt"},
	"hike": {"hunt"},
}

// justifiedDisciplines reports, for each specific discipline, whether the
// athlete has an event or goal that calls for it. A sub-event naming the
// discipline counts too, so a multi-sport event with a ruck leg justifies
// rucking without the event kind having to say so; and so does a goal in
// that discipline — "carry 50 lb for 10 miles" is a reason to ruck whether
// or not a hunt is on the calendar.
//
// Callers pass current events and goals only. A hunt that is over no longer
// justifies anything.
func justifiedDisciplines(events []Event, goals ...Goal) map[string]bool {
	out := map[string]bool{}
	for disc, kinds := range specificDisciplines {
		for _, g := range goals {
			if g.Discipline == disc {
				out[disc] = true
			}
		}
		for _, ev := range events {
			for _, k := range kinds {
				if ev.Kind == k {
					out[disc] = true
				}
			}
			for _, se := range ev.SubEvents {
				if se.Discipline == disc {
					out[disc] = true
				}
			}
		}
	}
	return out
}

// DisciplineGuidance describes, in the brief, which disciplines this athlete's
// calendar supports — and which to leave out.
//
// Returned as a struct rather than prose so the same facts drive both the
// model's brief and the deterministic check after it, and cannot drift apart.
type DisciplineGuidance struct {
	// Discouraged are specific disciplines with no event justifying them.
	Discouraged []string `json:"discouraged,omitempty"`
	// Note is the instruction, with the reasoning behind it.
	Note string `json:"note,omitempty"`
}

// disciplineGuidance builds the guidance for an athlete's events. Returns the
// zero value when every discipline is justified, so the brief carries nothing
// when there is nothing to say.
func disciplineGuidance(events []Event, goals ...Goal) DisciplineGuidance {
	ok := justifiedDisciplines(events, goals...)

	var g DisciplineGuidance
	for disc := range specificDisciplines {
		if !ok[disc] {
			g.Discouraged = append(g.Discouraged, disc)
		}
	}
	sort.Strings(g.Discouraged)
	if len(g.Discouraged) == 0 {
		return g
	}

	var parts []string
	for _, d := range g.Discouraged {
		switch d {
		case "ruck":
			parts = append(parts, "Do not prescribe rucking or loaded carries. "+
				"They are specific preparation for hunting or load carrying, and "+
				"no upcoming event or goal of this athlete's calls for them; the same aerobic and structural stimulus is "+
				"better had from running or strength work.")
		case "hike":
			parts = append(parts, "Do not prescribe hiking. Like rucking it is "+
				"hunt preparation, and for an athlete with no hunt or hiking goal it is slower "+
				"running with none of the specificity. A trail run gives the "+
				"same vert and uneven ground at a useful intensity — prescribe "+
				"that instead, as a run at a trail venue.")
		default:
			parts = append(parts, fmt.Sprintf(
				"Avoid %s; no upcoming event or goal calls for it.", d))
		}
	}
	g.Note = strings.Join(parts, " ")
	return g
}

// UnjustifiedSessions reports planned sessions using a discipline the
// athlete's events do not support.
//
// Advisory, like every other rule in the planner: the athlete may simply want
// to ruck, and a plan that is 90% right should not be thrown away over one
// session. The caller surfaces these as warnings.
func UnjustifiedSessions(sessions []PlannedSession, events []Event, goals ...Goal) []string {
	g := disciplineGuidance(events, goals...)
	if len(g.Discouraged) == 0 {
		return nil
	}
	bad := map[string]bool{}
	for _, d := range g.Discouraged {
		bad[d] = true
	}

	var warnings []string
	seen := map[string]bool{}
	for _, s := range sessions {
		d := strings.ToLower(s.Sport)
		if !bad[d] || seen[d] {
			continue
		}
		seen[d] = true
		warnings = append(warnings, fmt.Sprintf(
			"plan includes %s, which no upcoming event or goal calls for", d))
	}
	sort.Strings(warnings)
	return warnings
}

// disciplineGuidanceOrNil is disciplineGuidance for the brief structs, where
// an empty object in the JSON is noise the model has to read past.
func disciplineGuidanceOrNil(events []Event, goals ...Goal) *DisciplineGuidance {
	g := disciplineGuidance(events, goals...)
	if len(g.Discouraged) == 0 {
		return nil
	}
	return &g
}
