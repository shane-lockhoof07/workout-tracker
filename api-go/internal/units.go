package internal

import (
	"fmt"
	"regexp"
	"strconv"
)

// Imperial units.
//
// Everything is stored in metric internally — metres, kilograms, metres of
// gain — because the training-science literature is metric and mixing units in
// the model is how unit bugs get made. Conversion happens at the edge, here.
//
// Swimming is the exception worth knowing about: American pools are yards, and
// swimmers think in yards per 100, not miles. So swim distances format as
// yards regardless of how far they go.

const (
	metresPerMile = 1609.344
	metresPerYard = 0.9144
	metresPerFoot = 0.3048
	kgPerPound    = 0.45359237
)

func MetresToMiles(m float64) float64  { return m / metresPerMile }
func MetresToYards(m float64) float64  { return m / metresPerYard }
func MetresToFeet(m float64) float64   { return m / metresPerFoot }
func KgToPounds(kg float64) float64    { return kg / kgPerPound }
func MilesToMetres(mi float64) float64 { return mi * metresPerMile }
func YardsToMetres(y float64) float64  { return y * metresPerYard }
func FeetToMetres(f float64) float64   { return f * metresPerFoot }
func PoundsToKg(lb float64) float64    { return lb * kgPerPound }

// FormatDistance renders a distance the way someone in the US would say it.
func FormatDistance(metres float64, sport string) string {
	if metres <= 0 {
		return ""
	}
	if sport == "swim" {
		y := MetresToYards(metres)
		if y >= 1000 {
			return fmt.Sprintf("%.0f yd", y)
		}
		return fmt.Sprintf("%.0f yd", y)
	}
	mi := MetresToMiles(metres)
	switch {
	case mi < 0.2:
		return fmt.Sprintf("%.0f yd", MetresToYards(metres))
	case mi < 10:
		return fmt.Sprintf("%.1f mi", mi)
	default:
		return fmt.Sprintf("%.0f mi", mi)
	}
}

func FormatElevation(metres float64) string {
	if metres <= 0 {
		return ""
	}
	return fmt.Sprintf("%.0f ft", MetresToFeet(metres))
}

func FormatWeight(kg float64) string {
	if kg <= 0 {
		return ""
	}
	return fmt.Sprintf("%.0f lb", KgToPounds(kg))
}

// FormatPace renders running pace as minutes per mile, and swim pace as
// minutes per 100 yards — the units each sport actually uses.
func FormatPace(secondsPerKm float64, sport string) string {
	if secondsPerKm <= 0 {
		return ""
	}
	if sport == "swim" {
		// Convert s/km to s/100yd.
		per100y := secondsPerKm / 10 * (metresPerYard * 100 / 100)
		return fmt.Sprintf("%d:%02d /100yd", int(per100y)/60, int(per100y)%60)
	}
	perMile := secondsPerKm * (metresPerMile / 1000)
	return fmt.Sprintf("%d:%02d /mi", int(perMile)/60, int(perMile)%60)
}

// EstimateBlockMinutes works out how long strength work takes from its actual
// structure. Supersets are meaningfully faster than the same volume done as
// straight sets, because the rest is shared rather than repeated — which is
// most of why people superset in the first place.
func EstimateBlockMinutes(blocks []StrengthBlock) int {
	total := 0
	for _, b := range blocks {
		total += blockSeconds(b)
	}
	if total == 0 {
		return 0
	}
	// Warm-up and changeover between blocks.
	return (total + 600) / 60
}

// blockSeconds is a block's sets and rests. Checked against logged workouts:
// 22 sets that took 45 minutes with the warm-up come out at 46.
func blockSeconds(b StrengthBlock) int {
	work := 0
	for _, e := range b.Exercises {
		work += setSeconds(e.Reps)
	}
	rest := b.RestS
	if rest <= 0 {
		rest = 120
		if b.Kind == "superset" || b.Kind == "circuit" {
			rest = 90
		}
	}
	// Straight sets rest after every exercise; a superset rests once per
	// round, after the last exercise, with short changes between.
	if b.Kind == "straight" {
		return max(1, b.Rounds) * (work + rest*len(b.Exercises))
	}
	return max(1, b.Rounds) * (work + max(0, len(b.Exercises)-1)*15 + rest)
}

var setRepsRe = regexp.MustCompile(`(?i)^\s*(\d+)(?:\s*-\s*\d+)?\s*(s|secs?|seconds?)?\s*(ea\b|each\b|/\s*side|per\s*side)?`)

// setSeconds is how long one set takes: about 3 s a rep or as long as it is
// held, and twice that when it is done on each side. A scheme that is not a
// number ("AMRAP") counts as 8 reps.
func setSeconds(reps string) int {
	n, held, each := 0, false, false
	if m := setRepsRe.FindStringSubmatch(reps); m != nil {
		n, _ = strconv.Atoi(m[1])
		held, each = m[2] != "", m[3] != ""
	}
	if n == 0 || n > 50 && !held || n > 600 {
		n, held = 8, false
	}
	if !held {
		n *= 3
	}
	if each {
		n *= 2
	}
	return n
}
