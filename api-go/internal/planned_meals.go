package internal

// Meals from the household's meal planner, waiting in the diary to be confirmed.
//
// The planner says what is cooked and with what; what a serving holds is worked
// out here, from the same foods as everything else. Nothing counts until the
// athlete says they ate it and how much.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"workout-tracker/internal/nutrition"
)

// PlannedMeal is a lunch or dinner as the planner gives it.
type PlannedMeal struct {
	ID          int64                  `json:"id"`
	Date        string                 `json:"date"`
	Type        string                 `json:"type"`
	Name        string                 `json:"name"`
	Leftovers   bool                   `json:"leftovers"`
	Servings    float64                `json:"servings"` // 0 = the recipe doesn't say
	Ingredients []nutrition.Ingredient `json:"ingredients"`
}

func (m PlannedMeal) ref() string { return fmt.Sprintf("meal:%s:%d", m.Date, m.ID) }

// MealSource is where planned meals come from: the planner, or the demo's.
type MealSource interface {
	PlannedMeals(ctx context.Context, date string) ([]PlannedMeal, error)
	// Recipes are all of the household's, without their ingredients.
	Recipes(ctx context.Context) ([]Recipe, error)
	// Recipe is ErrNotFound when there is none.
	Recipe(ctx context.Context, id string) (Recipe, error)
}

// MealPlanner reads github.com/shane-lockhoof07/meal-planner with one of its
// read-only tokens.
type MealPlanner struct {
	base, token string
	http        *http.Client
	mu          sync.Mutex
	kept        map[string]keptMeals

	recipesMu sync.Mutex
	recipes   []Recipe
	recipesAt time.Time
}

type keptMeals struct {
	at    time.Time
	meals []PlannedMeal
}

func NewMealPlanner(base, token string) *MealPlanner {
	return &MealPlanner{base: strings.TrimRight(base, "/"), token: token, kept: map[string]keptMeals{}, http: &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// PlannedMeals keeps an answer for five minutes: opening the diary and
// confirming a meal ask for the same day.
func (p *MealPlanner) PlannedMeals(ctx context.Context, date string) ([]PlannedMeal, error) {
	p.mu.Lock()
	k, ok := p.kept[date]
	p.mu.Unlock()
	if ok && time.Since(k.at) < 5*time.Minute {
		return k.meals, nil
	}
	var out struct{ Meals []PlannedMeal }
	if err := p.get(ctx, "/api/meals?"+url.Values{"from": {date}, "to": {date}}.Encode(), &out); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.kept) > 60 {
		clear(p.kept)
	}
	p.kept[date] = keptMeals{time.Now(), out.Meals}
	return out.Meals, nil
}

func (p *MealPlanner) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", p.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := p.http.Do(req)
	if err != nil {
		return errors.New("the meal planner is not answering")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("the meal planner answered 404: %w", ErrNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the meal planner answered %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("the meal planner's answer: %w", err)
	}
	return nil
}

// usualServings is what the planner takes a recipe to make when it doesn't say.
const usualServings = 4

// cookedMeal is a planned meal with what one serving holds.
type cookedMeal struct {
	Food string `json:"food"`
	Type string `json:"type"`
	Name string `json:"name"`
	// Leftovers of the dinner before.
	Leftovers       bool             `json:"leftovers"`
	Servings        float64          `json:"servings"`
	ServingsGuessed bool             `json:"servings_guessed"`
	ServingGrams    float64          `json:"serving_grams"`
	Facts           nutrition.Facts  `json:"facts"` // of one serving
	Partial         []string         `json:"partial"`
	Lines           []nutrition.Line `json:"lines"`
	// Entry is the diary's answer to it: eaten, or skipped. "" while it waits.
	Entry   string `json:"entry"`
	Skipped bool   `json:"skipped"`

	per100g nutrition.Facts
	names   []string // what the recipe calls each of Lines
}

func (a *API) cook(m PlannedMeal) (cookedMeal, error) {
	foods, err := nutrition.USDA()
	if err != nil {
		return cookedMeal{}, err
	}
	matches, err := a.Nutrition.FoodMatches()
	if err != nil {
		return cookedMeal{}, err
	}
	r := foods.Cook(m.Ingredients, matches, func(ref string) (string, nutrition.Facts, bool) {
		f, err := a.foodByRef(context.Background(), ref)
		return f.name, f.per100g, err == nil
	})
	c := cookedMeal{Food: m.ref(), Type: m.Type, Name: m.Name, Leftovers: m.Leftovers, Servings: m.Servings,
		Partial: r.Partial, Lines: r.Lines, per100g: r.Per100g}
	for _, in := range m.Ingredients {
		c.names = append(c.names, in.Food)
	}
	if c.Partial == nil {
		c.Partial = []string{}
	}
	if c.Servings <= 0 {
		c.Servings, c.ServingsGuessed = usualServings, true
	}
	c.ServingGrams = r.Grams / c.Servings
	c.Facts = nutrition.Sum([]nutrition.Part{{Per100g: r.Per100g, Grams: c.ServingGrams}}).Facts
	return c, nil
}

// plannedMeals are the day's meals from the planner, with the diary's answer to
// each. The planner being down is said, and costs nothing else on the page.
func (a *API) plannedMeals(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	date := r.URL.Query().Get("date")
	if !validDay(date) {
		nutritionRefused(w, "date: must be YYYY-MM-DD")
		return
	}
	out := []cookedMeal{}
	if a.Meals == nil {
		writeJSON(w, http.StatusOK, map[string]any{"connected": false, "meals": out})
		return
	}
	meals, err := a.Meals.PlannedMeals(r.Context(), date)
	if err != nil {
		log.Printf("nutrition: %v", err)
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "error": "The meal planner is not answering", "meals": out})
		return
	}
	entries, err := a.Nutrition.DiaryEntries(userID(r), date, date)
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	for _, m := range meals {
		c, err := a.cook(m)
		if err != nil {
			nutritionFailed(w, err)
			return
		}
		if i := slices.IndexFunc(entries, func(e DiaryEntry) bool { return e.Food == c.Food }); i >= 0 {
			c.Entry, c.Skipped = entries[i].ID, entries[i].Skipped
		}
		out = append(out, c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"connected": true, "meals": out})
}

// cookedByRef finds the planned meal "meal:<date>:<id>" names, or a recipe.
func (a *API) cookedByRef(ctx context.Context, ref string) (cookedMeal, error) {
	if id, ok := strings.CutPrefix(ref, recipePrefix); ok {
		return a.cookRecipe(ctx, id)
	}
	date, id, _ := strings.Cut(strings.TrimPrefix(ref, "meal:"), ":")
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || !validDay(date) || a.Meals == nil {
		return cookedMeal{}, ErrNotFound
	}
	meals, err := a.Meals.PlannedMeals(ctx, date)
	if err != nil {
		return cookedMeal{}, err
	}
	for _, m := range meals {
		if m.ID == n {
			return a.cook(m)
		}
	}
	return cookedMeal{}, ErrNotFound
}

func (c cookedMeal) known() (knownFood, error) {
	if c.ServingGrams <= 0 {
		return knownFood{}, ErrNotFound // none of it is known
	}
	return knownFood{name: c.Name, per100g: c.per100g, partial: c.Partial, serving: c.ServingGrams}, nil
}

// saveFoodMatch corrects what an ingredient is, for every recipe it is in.
func (a *API) saveFoodMatch(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	var m nutrition.Match
	if !readBody(r, &m) {
		nutritionRefused(w, "Could not read the correction")
		return
	}
	if m.Key == "" || len(m.Key) > 200 || m.Key != nutrition.FoodKey(m.Key) {
		nutritionRefused(w, "key: not an ingredient's name")
		return
	}
	if m.Food != "" && m.Food != "none" {
		// A recipe could be made of the very ingredient it stands for.
		if perServing(m.Food) {
			nutritionRefused(w, "food: a recipe cannot stand for an ingredient")
			return
		}
		if _, err := a.foodByRef(r.Context(), m.Food); errors.Is(err, ErrNotFound) {
			nutritionRefused(w, "food: the app does not have this one")
			return
		} else if err != nil {
			nutritionFailed(w, err)
			return
		}
	}
	if len(m.Grams) > 20 {
		nutritionRefused(w, "grams: too many")
		return
	}
	for k, g := range m.Grams {
		if len(k) > 100 || !inRange(g, 0.001, 20000) {
			nutritionRefused(w, "grams: must be more than 0 and at most 20,000")
			return
		}
	}
	if err := a.Nutrition.SaveFoodMatch(userID(r), m); err != nil {
		nutritionFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// --- barcodes -----------------------------------------------------------------------

// barcodeFood looks a barcode up: first among the household's own foods, then
// with Open Food Facts through service-garmin, since this service cannot reach
// the internet. Only the number is sent. What comes back is a suggestion: the
// athlete checks it against the packet before it is saved.
func (a *API) barcodeFood(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	code := r.PathValue("id")
	if len(code) < 8 || len(code) > 14 || strings.Trim(code, "0123456789") != "" {
		nutritionRefused(w, "That is not a product's barcode")
		return
	}
	foods, err := a.Nutrition.CustomFoods()
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	for _, f := range foods {
		// The same product scans with or without a leading zero.
		if !f.Deleted && f.Barcode != "" && strings.TrimLeft(f.Barcode, "0") == strings.TrimLeft(code, "0") {
			writeJSON(w, http.StatusOK, map[string]any{"food": f.hit(userID(r))})
			return
		}
	}
	if a.Garmin == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	var out struct {
		Found bool `json:"found"`
		LabelFood
	}
	if err := a.Garmin.service("GET", "foods/barcode/"+code, userID(r), nil, nil, &out); err != nil {
		log.Printf("nutrition: barcode: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Open Food Facts is not answering. Try again, or enter the food yourself."})
		return
	}
	if !out.Found {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	// From outside: keep only what makes sense.
	for k, v := range out.Facts {
		if checkFacts(nutrition.Facts{"energy": 0, k: v}) != nil {
			delete(out.Facts, k)
		}
	}
	out.Barcode = code
	writeJSON(w, http.StatusOK, map[string]any{"label": out.LabelFood, "source": "Open Food Facts"})
}

// --- the evening reminder --------------------------------------------------------------

// SendDiaryReminder tells the athlete's phone, once an evening, that a meal is
// missing or a planned one is waiting, and says whether it did. The message
// does not say which: whoever knows the topic can read it.
func (a *API) SendDiaryReminder(u User, now time.Time) (bool, error) {
	if a.Nutrition == nil || !a.canNotify() {
		return false, nil
	}
	p, err := a.Nutrition.NutritionProfile(u.ID)
	if err != nil || p == nil || p.RemindAt == "" {
		return false, err
	}
	t := now.In(userZone(u))
	today := t.Format("2006-01-02")
	if t.Format("15:04") < p.RemindAt || p.RemindedOn == today {
		return false, nil
	}
	open, err := a.diaryOpen(u.ID, today)
	if err != nil || !open {
		return false, err
	}
	topic, err := a.Notify.Store.NotifyTopic(u.ID)
	if err != nil || topic == nil {
		return false, err
	}
	if err := a.notify(u.ID, topic, "Something is left to fill in for today."); err != nil {
		return false, err
	}
	return true, a.Nutrition.MarkReminded(u.ID, today)
}

// diaryOpen is whether a day lacks breakfast, lunch or dinner, or has a planned
// meal without an answer. With the planner down it goes by the diary alone.
func (a *API) diaryOpen(uid int, date string) (bool, error) {
	entries, err := a.Nutrition.DiaryEntries(uid, date, date)
	if err != nil {
		return false, err
	}
	for _, meal := range Meals[:3] {
		if !slices.ContainsFunc(entries, func(e DiaryEntry) bool { return e.Meal == meal }) {
			return true, nil
		}
	}
	if a.Meals == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	planned, err := a.Meals.PlannedMeals(ctx, date)
	if err != nil {
		log.Printf("nutrition: reminder: %v", err)
	}
	for _, m := range planned {
		if !slices.ContainsFunc(entries, func(e DiaryEntry) bool { return e.Food == m.ref() }) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Scheduler) runDiaryReminder(u User, now time.Time) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("scheduler: diary reminder user=%d panic: %v", u.ID, rec)
		}
	}()
	if _, err := s.api.SendDiaryReminder(u, now); err != nil {
		log.Printf("scheduler: diary reminder user=%d: %v", u.ID, err)
	}
}
