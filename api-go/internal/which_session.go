package internal

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Asking which session is meant.
//
// "Move my swim to Friday", in a week with three swims, could be any of them.
// A model tends to pick one, or to move them all. Whether the words single one
// out can be checked, so Go does, and asks.

// oneSession matches a sport's session named as if there were only one: "my
// swim", "the strength session". A word between ("the long ride") says which,
// so it doesn't match. Nor does a plural.
var oneSession = map[string]*regexp.Regexp{
	"swim":     regexp.MustCompile(`(?i)\b(my|the) swim\b`),
	"run":      regexp.MustCompile(`(?i)\b(my|the) run\b`),
	"bike":     regexp.MustCompile(`(?i)\b(my|the) (bike ride|bike|ride|cycle)\b`),
	"strength": regexp.MustCompile(`(?i)\b(my|the) (strength|lift|lifting|gym|weights) ?(session|workout|day)?\b`),
	"ruck":     regexp.MustCompile(`(?i)\b(my|the) ruck\b`),
	"hike":     regexp.MustCompile(`(?i)\b(my|the) hike\b`),
}

// saysWhich matches words elsewhere in a message that may single a session out
// ("my run, the short one"), or say that all are meant.
var saysWhich = regexp.MustCompile(`(?i)\b(that|which|one|ones|first|last|second|third|next|other|both|all|every|each|either|any|` +
	`long|longer|longest|short|shorter|shortest|hard|harder|hardest|easy|easier|easiest|` +
	`today|today['’]s|tonight|tomorrow|yesterday|weekend|morning|afternoon|evening|before|after)\b|\d`)

var swaps = regexp.MustCompile(`(?i)\b(swap|switch|trade)\b`)

var weekdayWord = regexp.MustCompile(`(?i)\b(mon|tues|wednes|thurs|fri|satur|sun)days?\b`)

// whichSession is what to ask when a message names a session that could be
// more than one of the week's, and the model chose for itself. Otherwise "".
func whichSession(b WeekBrief, sessions []PlannedSession, msg string, adj *WeekAdjust) string {
	if adj.Question != "" || len(b.Answers) > 0 || saysWhich.MatchString(msg) {
		return ""
	}
	// The sessions the model picked, by sport, and the days it moves them to.
	picked, to := map[string]bool{}, map[string][]string{}
	pick := func(n int) string {
		if n < 1 || n > len(sessions) {
			return ""
		}
		picked[sessions[n-1].Sport] = true
		return sessions[n-1].Sport
	}
	for _, m := range adj.Moves {
		if sport := pick(m.Session); sport != "" && !slices.Contains(to[sport], m.To) {
			to[sport] = append(to[sport], m.To)
		}
	}
	for _, n := range adj.Remove {
		pick(n)
	}
	for _, s := range adj.Add {
		pick(s.Replaces)
	}
	if swaps.MatchString(msg) && !adj.Empty() { // however it was made
		for sport, named := range oneSession {
			picked[sport] = picked[sport] || named.MatchString(msg)
		}
	}
	// A day that is not where something goes says which session: "my swim on
	// Monday".
	for _, day := range weekdayWord.FindAllString(msg, -1) {
		day = strings.TrimSuffix(strings.ToLower(day), "s")
		if !slices.ContainsFunc(adj.Moves, func(m SessionMove) bool {
			t, err := time.Parse("2006-01-02", m.To)
			return err == nil && strings.ToLower(t.Weekday().String()) == day
		}) {
			return ""
		}
	}
	var asks []string
	for _, sport := range []string{"swim", "bike", "run", "strength", "ruck", "hike"} {
		if !picked[sport] || !oneSession[sport].MatchString(msg) || alreadyTalkedOf(b, sport) {
			continue
		}
		var could []string
		for _, s := range sessions {
			// One already on the day it would move to is not the one.
			if s.Sport == sport && (len(to[sport]) != 1 || s.Date != to[sport][0]) {
				could = append(could, fmt.Sprintf("“%s” on %s", s.Title, dayName(s.Date)))
			}
		}
		if len(could) < 2 {
			continue
		}
		noun := map[string]string{"bike": "ride", "strength": "strength session"}[sport]
		if noun == "" {
			noun = sport
		}
		last := len(could) - 1
		asks = append(asks, fmt.Sprintf("hich %s do you mean: %s or %s?", noun, strings.Join(could[:last], ", "), could[last]))
	}
	if len(asks) == 0 {
		return ""
	}
	return "W" + strings.Join(asks, " And w")
}

// alreadyTalkedOf is whether the conversation so far names a sport. "Move the
// swim" may then be about the one just spoken of, which the model can tell.
func alreadyTalkedOf(b WeekBrief, sport string) bool {
	return slices.ContainsFunc(b.Conversation, func(t ChatTurn) bool { return sportWords[sport].MatchString(t.Text) })
}
