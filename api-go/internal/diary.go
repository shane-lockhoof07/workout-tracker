package internal

// The food diary: what someone ate, the day's nutrients, and its targets.
//
// The phone keeps an entry first and sends it when there is signal, as for a
// workout (frontend/src/lib/diary.js), so a save may come twice or late. An
// entry holds its food's nutrients as they were when it was logged: correcting
// a food later does not rewrite what was eaten. The phone never sends those for
// a food the app knows, nor works out a total.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"workout-tracker/internal/nutrition"
)

// Meals are the parts of a day, in order.
var Meals = []string{"breakfast", "lunch", "dinner", "snack"}

// DiaryEntry is one food eaten.
type DiaryEntry struct {
	ID   string `json:"id"`
	Rev  int    `json:"rev"`
	Date string `json:"date"` // YYYY-MM-DD, where the athlete was
	Meal string `json:"meal"`
	// Food is where the nutrients came from: "usda:171287", "food:2:<id>",
	// "meal:<date>:<id>" for a planned meal (planned_meals.go) and "recipe:<id>"
	// for one of Mealie's (saved_meals.go), whose Amount is servings, or "quick"
	// for figures typed in, which are then per 100 "grams".
	Food string `json:"food"`
	Name string `json:"name"`
	// Amount of Measure is what was chosen ("2" of "1 cup, sliced"), for
	// showing. Grams is what counts.
	Amount  float64         `json:"amount"`
	Measure string          `json:"measure"`
	Grams   float64         `json:"grams"`
	Per100g nutrition.Facts `json:"per_100g"`
	// Partial are nutrients some of the food has no figure for.
	Partial []string `json:"partial,omitempty"`
	// Skipped is a planned meal that was not eaten: an answer, but no food.
	Skipped bool `json:"skipped,omitempty"`
	Deleted bool `json:"deleted,omitempty"`
	// Items are what was in a planned meal or a recipe when it was eaten another
	// way than written (meal_chat.go): the amounts eaten, for all of Amount.
	Items []MealItem `json:"items,omitempty"`
	// Adjusted says that Items are to be taken as sent. Without it an entry
	// keeps the ones it had.
	Adjusted bool `json:"adjusted,omitempty"`
	// Refresh asks for the food's nutrients as they are now, after a correction.
	Refresh bool `json:"refresh,omitempty"`
}

func (e DiaryEntry) part() nutrition.Part {
	return nutrition.Part{Per100g: e.Per100g, Grams: e.Grams, Partial: e.Partial}
}

// CustomFood is a food someone entered, from a label for instance.
type CustomFood struct {
	ID       string              `json:"id"`
	UserID   int                 `json:"user_id"`
	Name     string              `json:"name"`
	Brand    string              `json:"brand,omitempty"`
	Barcode  string              `json:"barcode,omitempty"`
	Per100g  nutrition.Facts     `json:"per_100g"`
	Portions []nutrition.Portion `json:"portions"`
	// Partial, Servings and Items are a saved meal's (saved_meals.go).
	Partial  []string   `json:"partial,omitempty"`
	Servings float64    `json:"servings,omitempty"`
	Items    []MealItem `json:"items,omitempty"`
	// Deleted hides it from searches. Entries that used it keep their figures.
	Deleted bool `json:"deleted,omitempty"`
}

func (f CustomFood) ref() string { return fmt.Sprintf("food:%d:%s", f.UserID, f.ID) }

// NutritionProfile is what the targets are worked out from.
type NutritionProfile struct {
	// Shared lets the rest of the household read the diary. Never change it.
	Shared   bool    `json:"shared"`
	Sex      string  `json:"sex"`
	BirthDay string  `json:"birth_day"` // YYYY-MM-DD
	HeightCm float64 `json:"height_cm"`
	// WeightKg is used while no scale has reported one.
	WeightKg float64 `json:"weight_kg"`
	Daily    string  `json:"daily"` // sitting | standing | physical
	WeeklyKg float64 `json:"weekly_kg"`
	// Own are targets the athlete set, by nutrient, instead of the worked out ones.
	Own map[string]float64 `json:"own,omitempty"`
	// RemindAt is when to be told of a day with something missing (HH:MM), ""
	// for never. RemindedOn is the last day that happened.
	RemindAt   string `json:"remind_at"`
	RemindedOn string `json:"-"`
}

type NutritionStore interface {
	// NutritionProfile is nil when it was never set up.
	NutritionProfile(uid int) (*NutritionProfile, error)
	SaveNutritionProfile(uid int, p NutritionProfile) error
	// DiaryEntries are those from one day to another, both included, without
	// the deleted ones.
	DiaryEntries(uid int, from, to string) ([]DiaryEntry, error)
	// DiaryEntry is nil when there is none; a deleted one is returned.
	DiaryEntry(uid int, id string) (*DiaryEntry, error)
	// SaveDiaryEntry keeps whichever has the higher rev.
	SaveDiaryEntry(uid int, e DiaryEntry) error
	// CustomFoods are the whole household's, deleted ones included.
	CustomFoods() ([]CustomFood, error)
	SaveCustomFood(f CustomFood) error
	// FoodMatches are what the household said ingredients are, by key; the
	// latest word counts.
	FoodMatches() (map[string]nutrition.Match, error)
	SaveFoodMatch(uid int, m nutrition.Match) error
	MarkReminded(uid int, day string) error
}

// diaryShared is whether someone lets the household read their diary. Anything
// going wrong counts as no.
func (a *API) diaryShared(uid int) bool {
	if a.Nutrition == nil {
		return false
	}
	p, err := a.Nutrition.NutritionProfile(uid)
	if err != nil {
		log.Printf("nutrition: %v", err)
	}
	return err == nil && p != nil && p.Shared
}

func nutritionFailed(w http.ResponseWriter, err error) {
	log.Printf("nutrition: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
}

func nutritionRefused(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

func (a *API) nutritionReady(w http.ResponseWriter) bool {
	if a.Nutrition == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "The food diary is not available"})
		return false
	}
	return true
}

// --- checks -------------------------------------------------------------------

func validDay(s string) bool { _, err := time.Parse("2006-01-02", s); return err == nil }

func validRef(id string) bool {
	return len(id) >= 8 && len(id) <= 64 && strings.Trim(id, "0123456789abcdefghijklmnopqrstuvwxyz-") == ""
}

// inRange is false for NaN too.
func inRange(v, low, high float64) bool { return v >= low && v <= high }

func checkFacts(f nutrition.Facts) error {
	for k, v := range f {
		i := slices.IndexFunc(nutrition.Nutrients, func(n nutrition.Nutrient) bool { return n.Key == k })
		if i < 0 {
			return fmt.Errorf("%q is not a nutrient the app knows", k)
		}
		if !inRange(v, 0, 1e6) {
			return fmt.Errorf("%s: %v is not a possible amount", nutrition.Nutrients[i].Name, v)
		}
	}
	if _, ok := f["energy"]; !ok {
		return errors.New("Energy is needed")
	}
	return nil
}

func (e *DiaryEntry) check() error {
	e.Name = strings.TrimSpace(e.Name)
	switch {
	case !validRef(e.ID):
		return errors.New("id: not one the app makes")
	case e.Rev < 1:
		return errors.New("rev: must be 1 or more")
	case !validDay(e.Date):
		return errors.New("date: must be YYYY-MM-DD")
	case !slices.Contains(Meals, e.Meal):
		return errors.New("meal: must be one of " + strings.Join(Meals, ", "))
	case e.Deleted:
		return nil
	case e.Skipped || strings.HasPrefix(e.Food, "meal:"):
		if !strings.HasPrefix(e.Food, "meal:") || len(e.Food) > 100 {
			return errors.New("skipped: only a planned meal can be")
		}
		if !e.Skipped && !inRange(e.Amount, 0.01, 50) {
			return errors.New("amount: must be more than 0 and at most 50 servings")
		}
	case strings.HasPrefix(e.Food, recipePrefix):
		if !inRange(e.Amount, 0.01, 50) {
			return errors.New("amount: must be more than 0 and at most 50 servings")
		}
	case !inRange(e.Grams, 0.01, 20000):
		return errors.New("grams: must be more than 0 and at most 20,000")
	case !inRange(e.Amount, 0, 20000):
		return errors.New("amount: must be from 0 to 20,000")
	case len(e.Name) > 300 || len(e.Measure) > 200:
		return errors.New("name: too long")
	}
	return nil
}

func (p *NutritionProfile) check(today time.Time) error {
	born, err := time.Parse("2006-01-02", p.BirthDay)
	switch {
	case p.Sex != "male" && p.Sex != "female":
		return errors.New("sex: must be male or female, which is what the energy formula knows")
	case err != nil:
		return errors.New("birth_day: must be YYYY-MM-DD")
	case ageOn(born, today) < 18 || ageOn(born, today) > 110:
		return errors.New("birth_day: the targets are for adults")
	case !inRange(p.HeightCm, 100, 250):
		return errors.New("height_cm: must be from 100 to 250")
	case !inRange(p.WeightKg, 30, 350):
		return errors.New("weight_kg: must be from 30 to 350")
	case p.Daily != "sitting" && p.Daily != "standing" && p.Daily != "physical":
		return errors.New("daily: must be sitting, standing or physical")
	case !inRange(p.WeeklyKg, -1, 0.5):
		return errors.New("weekly_kg: must be from -1 to 0.5")
	}
	if _, err := time.Parse("15:04", p.RemindAt); p.RemindAt != "" && (err != nil || len(p.RemindAt) != 5) {
		return errors.New("remind_at: must be HH:MM")
	}
	for k, v := range p.Own {
		if !slices.ContainsFunc(nutrition.Nutrients, func(n nutrition.Nutrient) bool { return n.Key == k }) || !inRange(v, 0, 1e6) {
			return fmt.Errorf("own: %q cannot be a target of %v", k, v)
		}
	}
	return nil
}

func ageOn(born, day time.Time) int {
	n := day.Year() - born.Year()
	if day.Month() < born.Month() || day.Month() == born.Month() && day.Day() < born.Day() {
		n--
	}
	return n
}

// --- the day --------------------------------------------------------------------

// DiaryLine is an entry with what it comes to.
type DiaryLine struct {
	DiaryEntry
	Facts nutrition.Facts `json:"facts"`
}

// NutritionTarget is a day's targets with where they come from.
type NutritionTarget struct {
	nutrition.Day
	WeightKg float64 `json:"weight_kg"`
	// Burned is what the day burns, and BurnedFrom how that is known (energy.go).
	Burned     float64 `json:"burned"`
	BurnedFrom string  `json:"burned_from"`
	// Own names the targets the athlete set themselves.
	Own        []string                       `json:"own"`
	References map[string]nutrition.Reference `json:"references"`
}

// diaryDay is one day, for the page.
func (a *API) diaryDay(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	uid, date := userID(r), r.URL.Query().Get("date")
	if !validDay(date) {
		nutritionRefused(w, "date: must be YYYY-MM-DD")
		return
	}
	entries, err := a.Nutrition.DiaryEntries(uid, date, date)
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	p, err := a.Nutrition.NutritionProfile(uid)
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	lines := []DiaryLine{}
	for _, e := range entries {
		if !e.Skipped {
			lines = append(lines, DiaryLine{e, nutrition.Sum([]nutrition.Part{e.part()}).Facts})
		}
	}
	drinks := a.dayDrinks(uid, date, date)[date]
	out := map[string]any{"date": date, "entries": lines, "total": dayTotal(entries, drinks), "drinks": drinks, "nutrients": nutrition.Nutrients}
	// As the drinks beside it. On an error it is the default, which still reads right.
	unit, err := a.fluidUnit(uid)
	if err != nil {
		log.Printf("nutrition: %v", err)
		unit = DefaultFluidUnit
	}
	out["fluid_unit"] = unit
	if p != nil {
		out["target"] = a.energyLog(uid).target(*p, date)
	}
	writeJSON(w, http.StatusOK, out)
}

// dayDrinks are the drinks of some days from the fluid log, which is where they
// are kept: the diary counts them, and does not ask for them again.
func (a *API) dayDrinks(uid int, from, to string) map[string]FluidDay {
	out, rows, garmin := map[string]FluidDay{}, map[string][]FluidIntake{}, a.S.GarminHydration(uid, from)
	for _, f := range a.S.FluidIntake(uid, from) {
		if !f.ClockSynced || f.LocalDate > to {
			continue
		}
		rows[f.LocalDate] = append(rows[f.LocalDate], f)
		d := out[f.LocalDate]
		d.CaffeineMG += f.CaffeineMG
		if f.Kind != "water" {
			d.CoffeeML += f.VolumeML
		}
		out[f.LocalDate] = d
	}
	for day := range garmin {
		if day >= from && day <= to {
			out[day] = out[day]
		}
	}
	removals := a.S.DrinkRemovals(uid, from)
	for day, d := range out {
		g, ok := garmin[day]
		d.Date = day
		d.setWater(waterOf(rows[day], removalsOn(removals, day), g, ok)) // the same figure as the drinks card
		out[day] = d
	}
	return out
}

// dayTotal adds up what was eaten and drunk.
func dayTotal(entries []DiaryEntry, drinks FluidDay) nutrition.Total {
	var parts []nutrition.Part
	for _, e := range entries {
		if !e.Skipped {
			parts = append(parts, e.part())
		}
	}
	t := nutrition.Sum(parts)
	if ml := drinks.WaterML + drinks.CoffeeML; ml > 0 {
		t.Facts["water"] += ml // 1 ml weighs 1 g
	}
	if drinks.CaffeineMG > 0 {
		t.Facts["caffeine"] += drinks.CaffeineMG
	}
	return t
}

// diaryWeek is the seven days up to a date, and their average. Days without
// food are left out of it: nothing logged is not nothing eaten.
func (a *API) diaryWeek(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	uid := userID(r)
	last, err := time.Parse("2006-01-02", r.URL.Query().Get("date"))
	if err != nil {
		nutritionRefused(w, "date: must be YYYY-MM-DD")
		return
	}
	from, to := last.AddDate(0, 0, -6).Format("2006-01-02"), last.Format("2006-01-02")
	entries, err := a.Nutrition.DiaryEntries(uid, from, to)
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	byDay := map[string][]DiaryEntry{}
	for _, e := range entries {
		if !e.Skipped {
			byDay[e.Date] = append(byDay[e.Date], e)
		}
	}
	drinks := a.dayDrinks(uid, from, to)
	average := nutrition.Total{Facts: nutrition.Facts{}, Unknown: map[string]int{}}
	for day, ate := range byDay {
		t := dayTotal(ate, drinks[day])
		for _, n := range nutrition.Nutrients {
			v, known := t.Facts[n.Key]
			if known {
				average.Facts[n.Key] += v / float64(len(byDay))
			}
			if !known || t.Unknown[n.Key] > 0 {
				average.Unknown[n.Key]++ // in days
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "days": len(byDay), "total": average})
}

// saveDiaryEntry takes an entry from the phone. Sent again, or after a newer
// one, it changes nothing and the answer is the entry as it stands.
func (a *API) saveDiaryEntry(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	var e DiaryEntry
	if !readBody(r, &e) {
		nutritionRefused(w, "Could not read the entry")
		return
	}
	e.ID = r.PathValue("id")
	if err := e.check(); err != nil {
		nutritionRefused(w, err.Error())
		return
	}
	uid := userID(r)
	had, err := a.Nutrition.DiaryEntry(uid, e.ID)
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	if had != nil && had.Rev >= e.Rev {
		writeJSON(w, http.StatusOK, had)
		return
	}
	items, adjusted := e.Items, e.Adjusted
	e.Items, e.Adjusted = nil, false
	var before []MealItem
	if had != nil && had.Food == e.Food {
		before = had.Items
	}
	if e.Refresh && !adjusted && len(before) > 0 {
		items, adjusted = scaleItems(before, e.Amount/had.Amount), true
	}
	switch {
	case e.Deleted:
		// Nothing about what it was is kept.
		e = DiaryEntry{ID: e.ID, Rev: e.Rev, Date: e.Date, Meal: e.Meal, Deleted: true}
	case e.Skipped:
		e.Amount, e.Grams, e.Per100g, e.Partial = 0, 0, nil, nil
	case adjusted:
		if !a.takeItems(w, r, &e, items, before) {
			return
		}
	case had != nil && had.Food == e.Food && e.Food != "quick" && !had.Deleted && !had.Skipped && !e.Refresh:
		e.Per100g, e.Partial = had.Per100g, had.Partial
		if perServing(e.Food) {
			e.Grams = had.Grams / had.Amount * e.Amount
			e.Items = scaleItems(had.Items, e.Amount/had.Amount)
		}
	case e.Food == "quick":
		if err := checkFacts(e.Per100g); err != nil {
			nutritionRefused(w, err.Error())
			return
		}
		e.Partial = nil
	default:
		f, err := a.foodByRef(r.Context(), e.Food)
		if errors.Is(err, ErrNotFound) {
			nutritionRefused(w, "food: the app does not have this one")
			return
		}
		if err != nil {
			nutritionFailed(w, err)
			return
		}
		e.Per100g, e.Partial = f.per100g, f.partial
		if f.serving > 0 {
			e.Grams = f.serving * e.Amount
		}
		if e.Name == "" {
			e.Name = f.name
		}
	}
	e.Refresh = false
	if !e.Deleted && e.Name == "" {
		nutritionRefused(w, "name: is needed")
		return
	}
	if err := a.Nutrition.SaveDiaryEntry(uid, e); err != nil {
		nutritionFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// knownFood is a food by its reference. serving is what one weighs, for a
// planned meal or a recipe.
type knownFood struct {
	name    string
	per100g nutrition.Facts
	partial []string
	serving float64
}

// foodByRef finds the food an entry names. A deleted one still counts: it may
// have been logged on a phone before that.
func (a *API) foodByRef(ctx context.Context, ref string) (knownFood, error) {
	if perServing(ref) {
		c, err := a.cookedByRef(ctx, ref)
		if err != nil {
			return knownFood{}, err
		}
		return c.known()
	}
	if id, ok := strings.CutPrefix(ref, "usda:"); ok {
		foods, err := nutrition.USDA()
		if err != nil {
			return knownFood{}, err
		}
		n, _ := strconv.Atoi(id)
		if f, ok := foods.Get(n); ok {
			return knownFood{name: f.Name, per100g: f.Per100g}, nil
		}
		return knownFood{}, ErrNotFound
	}
	foods, err := a.Nutrition.CustomFoods()
	if err != nil {
		return knownFood{}, err
	}
	for _, f := range foods {
		if f.ref() == ref {
			return knownFood{name: f.Name, per100g: f.Per100g, partial: f.Partial}, nil
		}
	}
	return knownFood{}, ErrNotFound
}

// --- foods ----------------------------------------------------------------------

// FoodHit is a food as the search shows it.
type FoodHit struct {
	Food     string              `json:"food"`
	Name     string              `json:"name"`
	Brand    string              `json:"brand,omitempty"`
	Mine     bool                `json:"mine,omitempty"`
	Per100g  nutrition.Facts     `json:"per_100g"`
	Portions []nutrition.Portion `json:"portions"`
	Partial  []string            `json:"partial,omitempty"`
	// Saved is a meal someone put together.
	Saved bool `json:"saved,omitempty"`
	// Last is how much of it was eaten the last time, for a recent food.
	Last *DiaryEntry `json:"last,omitempty"`
}

func (f CustomFood) hit(uid int) FoodHit {
	return FoodHit{Food: f.ref(), Name: f.Name, Brand: f.Brand, Mine: f.UserID == uid, Per100g: f.Per100g, Portions: f.Portions,
		Partial: f.Partial, Saved: len(f.Items) > 0}
}

// recentFoods are what the athlete ate in the last 30 days, the most often
// eaten first, and then the rest of their saved meals. The phone keeps them, to log with no signal.
func (a *API) recentFoods(w http.ResponseWriter, r *http.Request) {
	now := a.S.Now()
	// To the day after: it may be tomorrow already where the athlete is.
	entries, err := a.Nutrition.DiaryEntries(userID(r), now.AddDate(0, 0, -30).Format("2006-01-02"), now.AddDate(0, 0, 1).Format("2006-01-02"))
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	custom, err := a.Nutrition.CustomFoods()
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	usda, err := nutrition.USDA()
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	times, last := map[string]int{}, map[string]DiaryEntry{}
	for _, e := range entries {
		if len(e.Items) > 0 {
			continue // eaten another way once, which is not what the recipe holds
		}
		times[e.Food]++
		if e.Date >= last[e.Food].Date {
			last[e.Food] = e
		}
	}
	out := []FoodHit{}
	for ref, e := range last {
		hit := FoodHit{Food: ref, Last: &DiaryEntry{Amount: e.Amount, Measure: e.Measure, Grams: e.Grams}}
		if id, ok := strings.CutPrefix(ref, "usda:"); ok {
			n, _ := strconv.Atoi(id)
			f, ok := usda.Get(n)
			if !ok {
				continue
			}
			hit.Name, hit.Per100g, hit.Portions = f.Name, f.Per100g, f.Portions
		} else if strings.HasPrefix(ref, recipePrefix) {
			// As it was eaten: reading them all from the planner would be slow.
			hit.Name, hit.Per100g, hit.Partial = e.Name, e.Per100g, e.Partial
			hit.Portions = []nutrition.Portion{{Label: servingsLabel, Grams: e.Grams / e.Amount}}
		} else {
			i := slices.IndexFunc(custom, func(f CustomFood) bool { return f.ref() == ref && !f.Deleted })
			if i < 0 { // a quick entry, a planned meal, or a food since deleted
				continue
			}
			eaten := hit.Last
			hit = custom[i].hit(userID(r))
			hit.Last = eaten
		}
		out = append(out, hit)
	}
	sort.Slice(out, func(i, j int) bool {
		if x, y := times[out[i].Food], times[out[j].Food]; x != y {
			return x > y
		}
		return out[i].Name < out[j].Name
	})
	out = out[:min(len(out), 40)]
	for _, f := range custom {
		if f.UserID == userID(r) && len(f.Items) > 0 && !f.Deleted && !slices.ContainsFunc(out, func(h FoodHit) bool { return h.Food == f.ref() }) {
			out = append(out, f.hit(f.UserID))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"foods": out, "recent": true})
}

func (a *API) searchFoods(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		nutritionRefused(w, "q: too long")
		return
	}
	if strings.TrimSpace(q) == "" {
		a.recentFoods(w, r)
		return
	}
	out := []FoodHit{}
	own, err := a.Nutrition.CustomFoods()
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	// The household's own come first: someone went to the trouble of adding them.
	for _, f := range own {
		if !f.Deleted && nutrition.Matches(f.Name+" "+f.Brand, q) && len(out) < 20 {
			out = append(out, f.hit(userID(r)))
		}
	}
	foods, err := nutrition.USDA()
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	for _, f := range foods.Search(q, 30) {
		out = append(out, FoodHit{Food: fmt.Sprintf("usda:%d", f.ID), Name: f.Name, Per100g: f.Per100g, Portions: f.Portions})
	}
	writeJSON(w, http.StatusOK, map[string]any{"foods": out})
}

// LabelFood is a food as its label gives it.
type LabelFood struct {
	Name    string          `json:"name"`
	Brand   string          `json:"brand"`
	Barcode string          `json:"barcode"`
	Serving string          `json:"serving"` // "1 bar"
	Grams   float64         `json:"grams"`   // what that weighs
	Facts   nutrition.Facts `json:"facts"`   // of one serving
}

// saveCustomFood takes a food as its label gives it: figures for one serving,
// and what that weighs.
func (a *API) saveCustomFood(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	var in LabelFood
	if !readBody(r, &in) {
		nutritionRefused(w, "Could not read the food")
		return
	}
	f := CustomFood{ID: r.PathValue("id"), UserID: userID(r), Name: strings.TrimSpace(in.Name),
		Brand: strings.TrimSpace(in.Brand), Barcode: strings.TrimSpace(in.Barcode), Per100g: nutrition.Facts{}}
	in.Serving = strings.TrimSpace(in.Serving)
	switch {
	case !validRef(f.ID):
		nutritionRefused(w, "id: not one the app makes")
		return
	case f.Name == "" || len(f.Name) > 200 || len(f.Brand) > 200 || len(in.Serving) > 100:
		nutritionRefused(w, "name: is needed, and at most 200 characters")
		return
	case len(f.Barcode) > 14 || strings.Trim(f.Barcode, "0123456789") != "":
		nutritionRefused(w, "barcode: must be up to 14 digits")
		return
	case !inRange(in.Grams, 0.01, 5000):
		nutritionRefused(w, "grams: what a serving weighs, up to 5,000")
		return
	}
	if err := checkFacts(in.Facts); err != nil {
		nutritionRefused(w, err.Error())
		return
	}
	for k, v := range in.Facts {
		f.Per100g[k] = v * 100 / in.Grams
	}
	if in.Serving == "" {
		in.Serving = "1 serving"
	}
	f.Portions = []nutrition.Portion{{Label: in.Serving, Grams: math.Round(in.Grams*100) / 100}}
	if err := a.Nutrition.SaveCustomFood(f); err != nil {
		nutritionFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f.hit(f.UserID))
}

func (a *API) deleteCustomFood(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	foods, err := a.Nutrition.CustomFoods()
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	for _, f := range foods {
		if f.UserID == userID(r) && f.ID == r.PathValue("id") {
			f.Deleted = true
			if err := a.Nutrition.SaveCustomFood(f); err != nil {
				nutritionFailed(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such food of yours"})
}

// --- the profile ------------------------------------------------------------------

func (a *API) nutritionProfile(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	p, err := a.Nutrition.NutritionProfile(userID(r))
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (a *API) saveNutritionProfile(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	var p NutritionProfile
	if !readBody(r, &p) {
		nutritionRefused(w, "Could not read the profile")
		return
	}
	if err := p.check(a.S.Now()); err != nil {
		nutritionRefused(w, err.Error())
		return
	}
	if err := a.Nutrition.SaveNutritionProfile(userID(r), p); err != nil {
		nutritionFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": p})
}

// --- the demo's store ---------------------------------------------------------------

// MemNutrition is the demo's, lost on exit.
type MemNutrition struct {
	mu       sync.Mutex
	profiles map[int]NutritionProfile
	entries  map[int]map[string]DiaryEntry
	foods    map[string]CustomFood
	matches  map[string]nutrition.Match
}

func NewMemNutrition() *MemNutrition {
	return &MemNutrition{profiles: map[int]NutritionProfile{}, entries: map[int]map[string]DiaryEntry{}, foods: map[string]CustomFood{},
		matches: map[string]nutrition.Match{}}
}

func (m *MemNutrition) NutritionProfile(uid int) (*NutritionProfile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.profiles[uid]; ok {
		return &p, nil
	}
	return nil, nil
}

func (m *MemNutrition) SaveNutritionProfile(uid int, p NutritionProfile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profiles[uid] = p
	return nil
}

func (m *MemNutrition) DiaryEntries(uid int, from, to string) ([]DiaryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []DiaryEntry{}
	for _, e := range m.entries[uid] {
		if !e.Deleted && e.Date >= from && e.Date <= to {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date+out[i].ID < out[j].Date+out[j].ID })
	return out, nil
}

func (m *MemNutrition) DiaryEntry(uid int, id string) (*DiaryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[uid][id]; ok {
		return &e, nil
	}
	return nil, nil
}

func (m *MemNutrition) SaveDiaryEntry(uid int, e DiaryEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[uid] == nil {
		m.entries[uid] = map[string]DiaryEntry{}
	}
	if had, ok := m.entries[uid][e.ID]; !ok || had.Rev < e.Rev {
		m.entries[uid][e.ID] = e
	}
	return nil
}

func (m *MemNutrition) CustomFoods() ([]CustomFood, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []CustomFood{}
	for _, f := range m.foods {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name+out[i].ID < out[j].Name+out[j].ID })
	return out, nil
}

func (m *MemNutrition) SaveCustomFood(f CustomFood) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.foods[f.ref()] = f
	return nil
}

func (m *MemNutrition) FoodMatches() (map[string]nutrition.Match, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.matches), nil
}

func (m *MemNutrition) SaveFoodMatch(_ int, x nutrition.Match) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.matches[x.Key] = x
	return nil
}

func (m *MemNutrition) MarkReminded(uid int, day string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.profiles[uid]
	p.RemindedOn = day
	m.profiles[uid] = p
	return nil
}
