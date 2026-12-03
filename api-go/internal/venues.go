package internal

// Where sessions actually happen.
//
// Venue is a planning input, not decoration. An indoor trainer is genuinely
// good for recovery and long steady work and genuinely poor for the kind of
// ride that needs terrain; a treadmill is a fallback rather than a preference.
// Encoding that lets the planner pick sensibly and explain itself.

var Venues = []Venue{
	// --- Swim -------------------------------------------------------------
	{ID: "pool", Label: "Pool", Sport: "swim", Preference: 1, Indoor: true,
		Note:    "Default. Convenient, repeatable, and intervals are measurable.",
		GoodFor: []string{"intervals", "technique", "easy", "threshold"}},
	{ID: "reservoir", Label: "Reservoir (open water)", Sport: "swim", Preference: 2,
		Note:    "Race specificity — sighting, chop, wetsuit. Worth it close to an open-water event.",
		GoodFor: []string{"open_water_prep", "endurance"},
		PoorFor: []string{"intervals", "technique", "recovery"}},

	// --- Bike -------------------------------------------------------------
	{ID: "road", Label: "Road / outdoor", Sport: "bike", Preference: 1,
		Note:    "Default. Real terrain, bike handling, and the position you race in.",
		GoodFor: []string{"intervals", "threshold", "endurance", "hills"}},
	{ID: "trainer", Label: "Indoor trainer", Sport: "bike", Preference: 2, Indoor: true,
		Note:    "Best for recovery spins and long low-effort work. Weather-proof and zero coasting.",
		GoodFor: []string{"recovery", "easy", "long_steady"},
		PoorFor: []string{"hills", "handling", "intervals", "long"}},

	// --- Run --------------------------------------------------------------
	{ID: "trail", Label: "Mountain trail", Sport: "run", Preference: 1,
		// A run at this venue is the answer for an athlete who wants vert and
		// uneven ground but has no hunt to justify hiking: same terrain, same
		// climbing, at an intensity that actually trains something.
		Note:    "Vert and uneven ground. A trail run here covers what a hike would, at a useful intensity.",
		GoodFor: []string{"endurance", "hills", "vert", "hunt_prep"},
		PoorFor: []string{"intervals", "track_intervals", "tempo_pace"}},
	{ID: "bike_path", Label: "Bike trail / paved path", Sport: "run", Preference: 2,
		Note:    "Flat and uninterrupted — good for holding a steady pace.",
		GoodFor: []string{"tempo", "endurance", "easy", "long"}},
	{ID: "track", Label: "Track", Sport: "run", Preference: 3,
		Note:    "Measured intervals with no traffic or gradient to muddy the numbers.",
		GoodFor: []string{"intervals", "speed", "track_intervals"},
		PoorFor: []string{"long", "endurance"}},
	{ID: "treadmill", Label: "Treadmill", Sport: "run", Preference: 4, Indoor: true,
		Note:    "Fallback for weather, darkness, or a tight window. Controlled pace and gradient.",
		GoodFor: []string{"easy", "tempo", "incline"},
		PoorFor: []string{"long", "vert", "intervals"}},

	// --- Ruck / strength --------------------------------------------------
	{ID: "trail_ruck", Label: "Mountain trail", Sport: "ruck", Preference: 1,
		Note:    "Loaded vert on uneven ground — as close to a pack-out as training gets.",
		GoodFor: []string{"vert", "hunt_prep", "endurance"}},
	{ID: "road_ruck", Label: "Road / neighbourhood", Sport: "ruck", Preference: 2,
		Note:    "Convenient when the trail isn't. Less descent loading.",
		GoodFor: []string{"easy", "endurance"}},
	{ID: "gym", Label: "Gym", Sport: "strength", Preference: 1, Indoor: true,
		GoodFor: []string{"heavy", "hypertrophy"}},
	{ID: "home_gym", Label: "Home", Sport: "strength", Preference: 2, Indoor: true,
		Note:    "Fits a tight window; usually limited loading.",
		GoodFor: []string{"accessory", "mobility"}},
}

func VenuesForSport(sport string) []Venue {
	var out []Venue
	for _, v := range Venues {
		if v.Sport == sport {
			out = append(out, v)
		}
	}
	return out
}

func VenueByID(id string) (Venue, bool) {
	for _, v := range Venues {
		if v.ID == id {
			return v, true
		}
	}
	return Venue{}, false
}

// DefaultVenue picks the venue for a session, honouring stated preferences
// while respecting what each place is actually good for.
func DefaultVenue(sport, intensity string, durationMin int, key bool) string {
	switch sport {
	case "swim":
		// Pool unless the session is explicitly open-water preparation —
		// convenience wins for everything else.
		return "pool"
	case "bike":
		// The trainer earns its place on recovery rides and long easy work.
		if intensity == "easy" && (durationMin <= 60 || durationMin >= 150) {
			return "trainer"
		}
		return "road"
	case "run":
		switch {
		case intensity == "hard" || intensity == "max":
			return "track"
		case durationMin >= 90:
			return "trail"
		case intensity == "easy":
			return "bike_path"
		default:
			return "bike_path"
		}
	case "ruck":
		if durationMin >= 90 || key {
			return "trail_ruck"
		}
		return "road_ruck"
	case "strength":
		return "gym"
	}
	return ""
}

// VenueAdvice explains a venue choice, or flags a poor fit. Returned to the UI
// so a surprising choice is legible rather than arbitrary.
func VenueAdvice(venueID, intensity string, durationMin int) string {
	v, ok := VenueByID(venueID)
	if !ok {
		return ""
	}
	character := sessionCharacter(intensity, durationMin)
	for _, p := range v.PoorFor {
		if p == character {
			switch venueID {
			case "trainer":
				return "Hard intervals on the trainer are doable but harsh — outdoors is better if the weather allows."
			case "treadmill":
				return "Long runs on a treadmill are a grind. Fine if it's the only option."
			case "reservoir":
				return "Open water makes intervals hard to measure — the pool is better for this session."
			case "trail":
				return "Trails make it hard to hold a target pace. A path or track suits this session better."
			}
			return "This venue isn't ideal for this kind of session."
		}
	}
	return v.Note
}

func sessionCharacter(intensity string, durationMin int) string {
	switch {
	case intensity == "hard" || intensity == "max":
		return "intervals"
	case durationMin >= 120:
		return "long"
	case intensity == "easy":
		return "recovery"
	default:
		return "endurance"
	}
}
