package nutrition

import "math"

// Body is what a day's needs are worked out from.
type Body struct {
	Sex      string // female | male
	Age      int    // years
	HeightCm float64
	WeightKg float64
	// Daily is how active the day is apart from training: sitting | standing | physical.
	Daily string
	// WeeklyKg is the change in weight aimed for, negative to lose.
	WeeklyKg float64
	// UsualKcal is what the days apart from training usually burn, as measured.
	// It takes the place of Daily; 0 = not known.
	UsualKcal float64
	// BurnedKcal is what this very day burned, once it is over and measured.
	BurnedKcal float64
}

// Resting is the energy used at rest in a day: Mifflin-St Jeor (1990).
func (b Body) Resting() float64 {
	rest := 10*b.WeightKg + 6.25*b.HeightCm - 5*float64(b.Age) - 161
	if b.Sex == "male" {
		rest += 166
	}
	return rest
}

// TrainingKcal is what sessions cost on top of resting.
func TrainingKcal(kg float64, work []Work) float64 {
	sum := 0.0
	for _, w := range work {
		if w.Minutes > 0 && w.Sport != "walk" { // walking is part of the day already
			sum += kcalPerKgHour(w) * kg * w.Minutes / 60
		}
	}
	return sum
}

// Work is one training session of the day, done or still planned.
type Work struct {
	Sport     string
	Intensity string // easy | moderate | hard | max
	Minutes   float64
}

// Day is a day's targets and how they came about.
type Day struct {
	Energy  float64 `json:"energy"`
	Protein float64 `json:"protein"`
	Carbs   float64 `json:"carbs"`
	Fat     float64 `json:"fat"`

	Resting  float64 `json:"resting"`  // kcal the body uses at rest
	Living   float64 `json:"living"`   // kcal for the day apart from training
	Training float64 `json:"training"` // kcal for the day's sessions
	Change   float64 `json:"change"`   // kcal a day towards the weight aimed for
}

const (
	kcalPerKg     = 7700 // in a kilogram of body weight, about
	maxWeeklyLoss = 0.007
)

// Targets works out a day. Protein
// and carbohydrate per kg follow the joint position of the Academy of
// Nutrition and Dietetics, Dietitians of Canada and the ACSM (2016): protein
// 1.2 to 2.0 g/kg, carbohydrate from 3 g/kg on an easy day to 8 on a very long
// one. Fat is what is left, between a floor and 35% of the energy.
func Targets(b Body, work []Work) Day {
	rest := b.Resting()
	d := Day{Resting: rest, Living: rest * map[string]float64{"standing": 1.45, "physical": 1.65}[b.Daily]}
	if d.Living == 0 {
		d.Living = rest * 1.3
	}
	if b.UsualKcal > 0 {
		d.Living = max(b.UsualKcal, rest)
	}
	d.Training = TrainingKcal(b.WeightKg, work)
	if b.BurnedKcal > 0 {
		// Measured as one figure: training's part stays an estimate, and never
		// leaves less for the day than resting.
		d.Training = min(d.Training, max(b.BurnedKcal-rest, 0))
		d.Living = b.BurnedKcal - d.Training
	}
	hard := 0.0 // minutes, a hard one counting for more
	for _, w := range work {
		if w.Minutes <= 0 || w.Sport == "walk" { // walking is part of the day already
			continue
		}
		hard += w.Minutes * map[string]float64{"moderate": 1.25, "hard": 1.5, "max": 1.5}[w.Intensity]
		if w.Intensity != "moderate" && w.Intensity != "hard" && w.Intensity != "max" {
			hard += w.Minutes
		}
	}
	weekly := max(b.WeeklyKg, -maxWeeklyLoss*b.WeightKg)
	d.Change = weekly * kcalPerKg / 7
	// Losing weight is never paid for with less than the body uses at rest, nor
	// with the fuel for training.
	d.Energy = max(d.Living+d.Training+d.Change, rest+d.Training)
	d.Change = d.Energy - d.Living - d.Training

	perKg := 1.6
	if weekly < 0 {
		perKg = 2 // keeps muscle while losing
	}
	d.Protein = perKg * b.WeightKg
	carbs := (3 + 5*min(hard/240, 1)) * b.WeightKg
	floor := 0.7 * b.WeightKg
	left := d.Energy - 4*d.Protein
	carbs = min(carbs, (left-9*floor)/4)
	d.Carbs = max(carbs, 0, (left-0.35*d.Energy)/4)
	d.Fat = max((left-4*d.Carbs)/9, 0)

	for _, v := range []*float64{&d.Energy, &d.Resting, &d.Living, &d.Training, &d.Change} {
		*v = math.Round(*v/10) * 10
	}
	for _, v := range []*float64{&d.Protein, &d.Carbs, &d.Fat} {
		*v = math.Round(*v)
	}
	return d
}

// kcalPerKgHour is what training costs on top of resting, from the Compendium
// of Physical Activities, rounded. Planned and finished sessions use the same
// figures, so doing what was planned does not move the target.
func kcalPerKgHour(w Work) float64 {
	by := map[string][4]float64{
		"run":      {7.5, 9, 11, 12},
		"bike":     {5.5, 7, 9, 11},
		"swim":     {5, 7, 9, 10},
		"ruck":     {5.5, 6.5, 7.5, 8},
		"hike":     {5, 6, 7, 7.5},
		"strength": {3, 4, 5, 5},
	}
	row, ok := by[w.Sport]
	if !ok {
		row = [4]float64{4, 5.5, 7, 8}
	}
	switch w.Intensity {
	case "moderate":
		return row[1]
	case "hard":
		return row[2]
	case "max":
		return row[3]
	}
	return row[0]
}

// Reference is how much of a nutrient an adult needs in a day, and the most
// that is advised. 0 is no figure.
type Reference struct {
	Need float64 `json:"need,omitempty"`
	Most float64 `json:"most,omitempty"`
}

// References are the National Academies' Dietary Reference Intakes for adults
// who are not pregnant or breastfeeding (RDA, or AI where there is none).
// Limits that only count supplements (magnesium, niacin, folic acid, vitamin
// E) are left out, since a diary cannot tell those apart.
func References(sex string, age int) map[string]Reference {
	male, older := sex == "male", age > 50
	pick := func(m, f float64) float64 {
		if male {
			return m
		}
		return f
	}
	r := map[string]Reference{
		"fiber":       {Need: pick(38, 25)},
		"ala":         {Need: pick(1.6, 1.1)},
		"vitamin_a":   {Need: pick(900, 700)},
		"thiamin":     {Need: pick(1.2, 1.1)},
		"riboflavin":  {Need: pick(1.3, 1.1)},
		"niacin":      {Need: pick(16, 14)},
		"pantothenic": {Need: 5},
		"b6":          {Need: 1.3, Most: 100},
		"folate":      {Need: 400},
		"b12":         {Need: 2.4},
		"choline":     {Need: pick(550, 425), Most: 3500},
		"vitamin_c":   {Need: pick(90, 75), Most: 2000},
		"vitamin_d":   {Need: 15, Most: 100},
		"vitamin_e":   {Need: 15},
		"vitamin_k":   {Need: pick(120, 90)},
		"calcium":     {Need: 1000, Most: 2500},
		"copper":      {Need: 0.9, Most: 10},
		"iodine":      {Need: 150, Most: 1100},
		"iron":        {Need: pick(8, 18), Most: 45},
		"magnesium":   {Need: pick(420, 320)},
		"manganese":   {Need: pick(2.3, 1.8), Most: 11},
		"phosphorus":  {Need: 700, Most: 4000},
		"potassium":   {Need: pick(3400, 2600)},
		"selenium":    {Need: 55, Most: 400},
		"sodium":      {Need: 1500, Most: 2300},
		"zinc":        {Need: pick(11, 8), Most: 40},
		"caffeine":    {Most: 400}, // the FDA's figure
	}
	if older {
		r["fiber"] = Reference{Need: pick(30, 21)}
		r["b6"] = Reference{Need: pick(1.7, 1.5), Most: 100}
		r["iron"] = Reference{Need: 8, Most: 45}
		r["calcium"] = Reference{Need: 1000, Most: 2000}
		if !male || age > 70 {
			r["calcium"] = Reference{Need: 1200, Most: 2000}
		}
	}
	if age > 30 {
		r["magnesium"] = Reference{Need: pick(420, 320)}
	} else {
		r["magnesium"] = Reference{Need: pick(400, 310)}
	}
	if age > 70 {
		r["vitamin_d"] = Reference{Need: 20, Most: 100}
		r["phosphorus"] = Reference{Need: 700, Most: 3000}
	}
	return r
}
