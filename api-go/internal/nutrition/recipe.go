package nutrition

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ingredient is a recipe's line, with its amount as the meal planner gives it:
// Kind "g", "ml", or "count" of Unit ("" = pieces). An empty Kind is no
// amount, as in "to taste".
type Ingredient struct {
	Text string  `json:"text"`
	Food string  `json:"food"`
	Note string  `json:"note"`
	Kind string  `json:"kind"`
	N    float64 `json:"n"`
	Unit string  `json:"unit"`
}

// kitchen words say how an ingredient is cut or bought, not what it is.
var kitchen = map[string]bool{"chopped": true, "diced": true, "minced": true, "sliced": true, "grated": true, "shredded": true,
	"fresh": true, "freshly": true, "large": true, "small": true, "medium": true, "boneless": true, "skinless": true, "extra": true,
	"virgin": true, "organic": true, "peeled": true, "finely": true, "roughly": true, "of": true, "or": true, "and": true, "the": true,
	"a": true, "ripe": true, "optional": true, "low": true, "reduced": true, "kosher": true, "sea": true, "clove": true}

// plain is what the everyday name of an ingredient is called in USDA's list,
// where a search would find something else first.
var plain = map[string]string{
	"garlic": "garlic raw", "onion": "onions raw", "yellow onion": "onions raw", "red onion": "onions raw", "green onion": "onions spring scallions",
	"scallion": "onions spring scallions", "shallot": "shallots raw", "carrot": "carrots raw", "celery": "celery raw", "potato": "potatoes flesh and skin raw",
	"tomato": "tomatoes red ripe raw", "cherry tomato": "tomatoes red ripe raw", "bell pepper": "peppers sweet red raw", "red bell pepper": "peppers sweet red raw",
	"green bell pepper": "peppers sweet green raw", "olive oil": "oil olive salad or cooking", "vegetable oil": "oil vegetable soybean", "butter": "butter salted",
	"egg": "egg whole raw fresh", "milk": "milk reduced fat fluid 2% milkfat", "flour": "wheat flour white all-purpose enriched bleached",
	"all purpose flour": "wheat flour white all-purpose enriched bleached", "sugar": "sugars granulated", "brown sugar": "sugars brown", "salt": "salt table",
	"black pepper": "spices pepper black", "pepper": "spices pepper black", "chicken": "chicken broilers or fryers meat only raw",
	"chicken breast": "chicken broilers or fryers breast meat only raw", "chicken thigh": "chicken broilers or fryers thigh meat only raw",
	"ground beef": "beef ground 85% lean raw", "ground turkey": "turkey ground raw", "salmon": "fish salmon atlantic farmed raw", "cod": "fish cod atlantic raw",
	"shrimp": "crustaceans shrimp raw", "rice": "rice white long-grain regular raw enriched", "white rice": "rice white long-grain regular raw enriched",
	"brown rice": "rice brown long-grain raw", "quinoa": "quinoa uncooked", "pasta": "pasta dry enriched", "spaghetti": "pasta dry enriched",
	"noodle": "pasta dry enriched", "lentil": "lentils raw", "chickpea": "chickpeas canned drained", "black bean": "beans black canned",
	"white bean": "beans white canned", "kidney bean": "beans kidney red canned drained solids", "white kidney bean": "beans white canned",
	"cannellini bean": "beans white canned", "cannellini": "beans white canned", "flour tortilla": "tortillas ready-to-bake flour",
	"corn tortilla": "tortillas ready-to-bake corn", "soy sauce": "soy sauce made from soy and wheat", "lemon": "lemons raw without peel",
	"lime": "limes raw", "lemon juice": "lemon juice raw", "lime juice": "lime juice raw", "honey": "honey", "cumin": "spices cumin seed",
	"paprika": "spices paprika", "oregano": "spices oregano dried", "parsley": "parsley fresh", "cilantro": "coriander cilantro leaves raw",
	"ginger": "ginger root raw", "spinach": "spinach raw", "kale": "kale raw", "broccoli": "broccoli raw", "zucchini": "squash summer zucchini raw",
	"mushroom": "mushrooms white raw", "cheddar cheese": "cheese cheddar", "parmesan cheese": "cheese parmesan grated", "parmesan": "cheese parmesan grated",
	"feta cheese": "cheese feta", "feta": "cheese feta", "greek yogurt": "yogurt greek plain", "coconut milk": "nuts coconut milk canned",
	"tomato paste": "tomato products canned paste", "diced tomato": "tomatoes red ripe canned", "canned tomato": "tomatoes red ripe canned",
	"tofu": "tofu raw firm", "turkey": "turkey breast meat only raw", "bun": "rolls hamburger or hotdog plain", "hamburger bun": "rolls hamburger or hotdog plain",
	"whole wheat tortilla": "tortillas ready-to-bake whole wheat", "apple": "apples raw with skin", "farro": "farro pearled dry raw",
	"smoked paprika": "spices paprika", "ground cumin": "spices cumin seed", "green bean": "beans snap green raw", "cabbage": "cabbage raw",
	"can tomato": "tomatoes red ripe canned", "can black bean": "beans black canned", "can white bean": "beans white canned", "avocado": "avocados raw all", "tortilla": "tortillas ready-to-bake flour", "sweet potato": "sweet potato raw unprepared",
	"chicken broth": "soup chicken broth ready-to-serve", "vegetable broth": "soup vegetable broth ready to serve", "sesame oil": "oil sesame",
}

// vague words say nothing of what a food is when they stand alone: "curry
// paste" is not any paste.
var vague = map[string]bool{"paste": true, "sauce": true, "mix": true, "seasoning": true, "powder": true, "broth": true, "stock": true,
	"juice": true, "oil": true, "cheese": true, "seed": true, "leaf": true, "bean": true, "bread": true, "vinegar": true, "blend": true, "dressing": true}

// FoodKey is an ingredient's name without how it is cut, for finding it and
// for remembering what someone said it is.
func FoodKey(name string) string {
	name, _, _ = strings.Cut(strings.ToLower(name), ",")
	var keep []string
	for _, w := range words(name) {
		if !kitchen[w] {
			keep = append(keep, w)
		}
	}
	return strings.Join(keep, " ")
}

// Guess finds the food an ingredient's name most likely means. sure is false
// when it is only the best the search could do, and wants checking.
func (fs *Foods) Guess(in Ingredient) (f Food, sure, ok bool) {
	key := FoodKey(in.Food)
	if key == "" {
		return Food{}, false, false
	}
	q, known := plain[key]
	if in.Unit == "can" && plain["can "+key] != "" {
		q, known = plain["can "+key], true
	}
	if known {
		if hits := fs.Search(q, 1); len(hits) > 0 {
			return hits[0], true, true
		}
	}
	w := strings.Fields(key)
	// "smoked wild salmon" is still salmon: drop words from the front until
	// something is found, but only say so with doubt.
	for i := range w {
		if i > 0 && i == len(w)-1 && vague[w[i]] {
			break
		}
		if hits := fs.Search(strings.Join(w[i:], " "), 1); len(hits) > 0 {
			return hits[0], false, true
		}
	}
	return Food{}, false, false
}

const (
	mlPerCup  = 236.588
	mlPerTbsp = mlPerCup / 16
	mlPerTsp  = mlPerCup / 48
	mlPerFlOz = mlPerCup / 8
)

var measure = regexp.MustCompile(`^([\d.]+) (cup|tbsp|tablespoon|tsp|teaspoon|fl oz)\b`)

// usual weights of things sold by the piece that USDA has no weight for.
var usual = map[string]float64{"can": 425, "jar": 450, "packet": 30, "package": 400, "block": 400, "bunch": 150, "slice": 28, "pinch": 0.3, "dash": 0.6}

// drained is what is left of a can of beans.
const drained = 255

// piece is about what one of these weighs, where USDA does not say.
var piece = map[string]float64{"avocado": 150, "broccoli": 350, "bok choy": 170, "lettuce": 450, "romaine": 450, "butternut squash": 1000, "sweet potato": 150,
	"bun": 50, "hamburger bun": 50, "whole wheat tortilla": 45, "cauliflower": 575, "eggplant": 450, "trout": 170, "egg": 50}

// dry grains weigh less than water by volume.
var dry = map[string]float64{"brown rice": 0.8, "rice": 0.8, "white rice": 0.8, "farro": 0.75, "quinoa": 0.72, "barley": 0.8}

// named are units the planner passes on by name, as it does when Mealie was
// never told what they are worth.
var named = map[string]struct {
	kind string
	n    float64
}{
	"pound": {"g", 453.592}, "lb": {"g", 453.592}, "ounce": {"g", 28.3495}, "oz": {"g", 28.3495},
	"gram": {"g", 1}, "g": {"g", 1}, "kilogram": {"g", 1000}, "kg": {"g", 1000},
	"cup": {"ml", mlPerCup}, "tablespoon": {"ml", mlPerTbsp}, "tbsp": {"ml", mlPerTbsp}, "teaspoon": {"ml", mlPerTsp}, "tsp": {"ml", mlPerTsp},
	"fluid ounce": {"ml", mlPerFlOz}, "fl oz": {"ml", mlPerFlOz}, "pint": {"ml", 2 * mlPerCup}, "quart": {"ml", 4 * mlPerCup},
	"milliliter": {"ml", 1}, "ml": {"ml", 1}, "liter": {"ml", 1000}, "l": {"ml", 1000},
}

func (in Ingredient) plainUnit() Ingredient {
	if in.Kind == "count" {
		in.Unit = strings.ToLower(strings.Trim(in.Unit, " ."))
		u, ok := named[in.Unit]
		if !ok {
			u, ok = named[singular(in.Unit)]
		}
		if ok {
			in.Kind, in.N, in.Unit = u.kind, in.N*u.n, ""
		}
	}
	return in
}

// GramsOf is what an ingredient weighs as a given food. ok is false when the
// amount cannot be turned into a weight, or there is none; sure when it did
// not take a usual weight.
func GramsOf(in Ingredient, f Food) (grams float64, sure, ok bool) {
	in = in.plainUnit()
	switch in.Kind {
	case "g":
		return in.N, true, in.N > 0
	case "ml":
		for _, p := range f.Portions {
			if m := measure.FindStringSubmatch(p.Label); m != nil {
				n, _ := strconv.ParseFloat(m[1], 64)
				ml := map[string]float64{"cup": mlPerCup, "tbsp": mlPerTbsp, "tablespoon": mlPerTbsp, "tsp": mlPerTsp, "teaspoon": mlPerTsp, "fl oz": mlPerFlOz}[m[2]]
				if n > 0 {
					return in.N * p.Grams / (n * ml), true, true
				}
			}
		}
		if d := dry[FoodKey(in.Food)]; d > 0 {
			return in.N * d, false, in.N > 0
		}
		return in.N, false, in.N > 0 // as water
	case "count":
		key := FoodKey(in.Food)
		if in.N <= 0 {
			return 0, false, false
		}
		if in.Unit == "can" && (strings.HasSuffix(key, "bean") || key == "chickpea" || key == "lentil") {
			return in.N * drained, false, true
		}
		if key == "egg" && in.Unit == "" {
			return in.N * piece[key], true, true // recipes mean large ones
		}
		want := []string{in.Unit}
		if in.Unit == "" {
			// "1 tortilla" is the usual one, before any of a named size.
			w := words(key)
			for _, p := range f.Portions {
				if len(w) > 0 && p.Label == "1 "+w[len(w)-1] {
					return in.N * p.Grams, true, true
				}
			}
			want = []string{"medium", "whole", "large", "fruit", "each", "piece"}
			if key == "garlic" || strings.Contains(strings.ToLower(in.Food), "clove") {
				want = []string{"clove"}
			}
		}
		for _, w := range want {
			for _, p := range f.Portions {
				n, label, _ := strings.Cut(p.Label, " ")
				if q, err := strconv.ParseFloat(n, 64); err == nil && q > 0 && slices.Contains(words(label), singular(w)) {
					return in.N * p.Grams / q, true, true
				}
			}
		}
		if g := piece[key]; g > 0 && (in.Unit == "" || in.Unit == "head") {
			return in.N * g, false, true
		}
		if g := usual[in.Unit]; g > 0 {
			return in.N * g, false, true
		}
	}
	return 0, false, false
}

// OneOf is what one of something weighs, for an amount someone tells in words:
// a piece for unit "", else a cup, a slice, an ounce. Beyond what a recipe is
// weighed by, it takes a label's serving for a piece; sure is false then.
func OneOf(name, unit string, f Food, m Match) (grams float64, sure, ok bool) {
	in := Ingredient{Food: name, Kind: "count", N: 1, Unit: unit}.plainUnit()
	if per := m.Grams[in.Measured()]; per > 0 {
		return per * in.N, true, true
	}
	if g, sure, ok := GramsOf(in, f); ok {
		// A cup of something unknown is weighed as water. That is far off for
		// crisps or lettuce, and here there is someone to ask.
		if unit == "cup" && !sure && dry[FoodKey(name)] == 0 {
			return 0, false, false
		}
		return g, sure, true
	}
	if in.Kind != "count" || in.Unit != "" && in.Unit != "serving" {
		return 0, false, false
	}
	want := []string{"serving"}
	if w := words(FoodKey(name)); len(w) > 0 {
		want = []string{w[len(w)-1], "serving"}
	}
	for _, w := range want {
		for _, p := range f.Portions {
			n, label, _ := strings.Cut(p.Label, " ")
			if q, err := strconv.ParseFloat(n, 64); err == nil && q > 0 && slices.Contains(words(label), w) {
				return p.Grams / q, false, true
			}
		}
	}
	// A food from a label has one measure, whatever it is called.
	if f.ID == 0 && len(f.Portions) == 1 {
		return f.Portions[0].Grams, false, true
	}
	return 0, false, false
}

// Match is what someone said an ingredient is, for every recipe it is in.
type Match struct {
	Key string `json:"key"` // FoodKey of its name
	// Food is a reference as a diary entry has it, "" when only a weight was
	// corrected, "none" to leave the ingredient out.
	Food string `json:"food"`
	// Grams is what one weighs, by "ml", "count:" or "count:can".
	Grams map[string]float64 `json:"grams,omitempty"`
}

// Measured is the key an ingredient's amount has in Match.Grams.
func (in Ingredient) Measured() string {
	if in.Kind == "count" {
		return "count:" + in.Unit
	}
	return in.Kind
}

// Line is an ingredient as it was understood.
type Line struct {
	Text  string  `json:"text"`
	Key   string  `json:"key"`
	Per   string  `json:"per"` // Measured
	N     float64 `json:"n"`
	Food  string  `json:"food"`
	Name  string  `json:"name"`
	Grams float64 `json:"grams"`
	// State is "sure", "guess" (counted, but worth checking), "missing" (not
	// counted) or "none" (no amount to count, such as salt to taste).
	State string `json:"state"`
}

// Recipe is what a whole recipe holds.
type Recipe struct {
	Per100g Facts
	Grams   float64
	// Partial are the nutrients some of it has no figure for: the true amount
	// is at least the one given.
	Partial []string
	Lines   []Line
}

// Cook adds up a recipe. lookup finds the food a Match names.
func (fs *Foods) Cook(ings []Ingredient, matches map[string]Match, lookup func(ref string) (string, Facts, bool)) Recipe {
	r := Recipe{Per100g: Facts{}, Lines: []Line{}}
	var parts []Part
	missing, untold := false, false
	for _, in := range ings {
		in = in.plainUnit()
		l := Line{Text: in.Text, Key: FoodKey(in.Food), Per: in.Measured(), N: in.N}
		m := matches[l.Key]
		if l.Key == "" {
			m = Match{}
		}
		if m.Food == "none" {
			l.Food, l.State = "none", "none"
			r.Lines = append(r.Lines, l)
			continue
		}
		f, sureFood, ok := fs.Guess(in)
		facts := f.Per100g
		l.Food, l.Name = "usda:"+strconv.Itoa(f.ID), f.Name
		if m.Food != "" {
			if name, x, found := lookup(m.Food); found {
				l.Food, l.Name, facts, sureFood, ok = m.Food, name, x, true, true
				f = Food{}
				if id, usda := strings.CutPrefix(m.Food, "usda:"); usda {
					n, _ := strconv.Atoi(id)
					f, _ = fs.Get(n)
				}
			}
		}
		if !ok {
			l.Food, l.Name = "", ""
		}
		g, sureGrams, weighed := GramsOf(in, f)
		if per := m.Grams[l.Per]; per > 0 && in.N > 0 {
			g, sureGrams, weighed = per*in.N, true, true
		}
		switch {
		case in.Kind == "" && l.Key != "":
			l.State, untold = "none", true
		case !ok || !weighed:
			l.State, missing = "missing", true
		default:
			l.Grams, l.State = g, "guess"
			if sureFood && sureGrams {
				l.State = "sure"
			}
			parts = append(parts, Part{Per100g: facts, Grams: g})
			r.Grams += g
		}
		r.Lines = append(r.Lines, l)
	}
	t := Sum(parts)
	for _, n := range Nutrients {
		v, known := t.Facts[n.Key]
		if !known {
			continue
		}
		r.Per100g[n.Key] = v * 100 / r.Grams
		if missing || t.Unknown[n.Key] > 0 || untold && n.Key == "sodium" {
			r.Partial = append(r.Partial, n.Key)
		}
	}
	return r
}
