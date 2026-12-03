package internal

import "fmt"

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
	totalS := 0
	for _, b := range blocks {
		rounds := b.Rounds
		if rounds <= 0 {
			rounds = 1
		}
		// Roughly 3s per rep, defaulting to 8 reps when the scheme is not a
		// plain number ("AMRAP", "8-10", "30s").
		workPerRound := 0
		for _, e := range b.Exercises {
			reps := parseRepsForEstimate(e.Reps)
			workPerRound += reps * 3
		}
		rest := b.RestS
		if rest <= 0 {
			if b.Kind == "superset" || b.Kind == "circuit" {
				rest = 90
			} else {
				rest = 120
			}
		}
		// Straight sets rest after every exercise; a superset rests once per
		// round, after the last exercise.
		if b.Kind == "straight" {
			totalS += rounds * (workPerRound + rest*len(b.Exercises))
		} else {
			// Short transitions between paired exercises.
			transitions := (len(b.Exercises) - 1) * 15
			if transitions < 0 {
				transitions = 0
			}
			totalS += rounds * (workPerRound + transitions + rest)
		}
	}
	if totalS == 0 {
		return 0
	}
	// Warm-up and changeover between blocks.
	return (totalS + 600) / 60
}

func parseRepsForEstimate(reps string) int {
	n := 0
	seen := false
	for _, r := range reps {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
			seen = true
		} else if seen {
			break
		}
	}
	if !seen || n == 0 || n > 50 {
		return 8
	}
	return n
}
