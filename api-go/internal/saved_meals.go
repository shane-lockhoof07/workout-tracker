package internal

// Meals to log again: ones people put together from foods, such as a smoothie,
// and the household's recipes in Mealie.
//
// A saved meal is a custom food with a list of what is in it. So it is found,
// logged and remembered like any other food, and a release from before there
// were saved meals still shows it as one.
//
// Mealie is read through the meal planner, which has the household's sign-in to
// it. A recipe's nutrients are worked out here, as for a planned meal.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"workout-tracker/internal/nutrition"
)

// servingsLabel is the measure of meals and recipes.
const servingsLabel = "servings"

// MealItem is a food in a saved meal, with its nutrients as they were when the
// meal was last saved.
type MealItem struct {
	Food    string          `json:"food"` // as in DiaryEntry, but not a planned meal
	Name    string          `json:"name"`
	Amount  float64         `json:"amount"`
	Measure string          `json:"measure"`
	Grams   float64         `json:"grams"`
	Per100g nutrition.Facts `json:"per_100g"`
	Partial []string        `json:"partial,omitempty"`
	// As and State are only for a meal eaten another way (meal_chat.go): the
	// food it is counted as, and "guess", "missing" or "none" as in
	// nutrition.Line, "" when sure.
	As    string `json:"as,omitempty"`
	State string `json:"state,omitempty"`
}

// SavedMeal is a meal as the phone sends it, and gets it back for changing.
type SavedMeal struct {
	Food     string     `json:"food,omitempty"`
	Mine     bool       `json:"mine"`
	Name     string     `json:"name"`
	Servings float64    `json:"servings"`
	Items    []MealItem `json:"items"`
}

// mealFood adds a meal's foods up.
func mealFood(uid int, id, name string, servings float64, items []MealItem) CustomFood {
	f := CustomFood{ID: id, UserID: uid, Name: name, Servings: servings, Items: items, Per100g: nutrition.Facts{}}
	var parts []nutrition.Part
	grams := 0.0
	for _, i := range items {
		parts = append(parts, nutrition.Part{Per100g: i.Per100g, Grams: i.Grams, Partial: i.Partial})
		grams += i.Grams
	}
	t := nutrition.Sum(parts)
	for _, n := range nutrition.Nutrients {
		if v, known := t.Facts[n.Key]; known {
			f.Per100g[n.Key] = v * 100 / grams
			if t.Unknown[n.Key] > 0 {
				f.Partial = append(f.Partial, n.Key)
			}
		}
	}
	f.Portions = []nutrition.Portion{{Label: servingsLabel, Grams: grams / servings}}
	return f
}

func (a *API) customFood(match func(CustomFood) bool) (*CustomFood, error) {
	foods, err := a.Nutrition.CustomFoods()
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(foods, match); i >= 0 {
		return &foods[i], nil
	}
	return nil, nil
}

// savedMeal is a meal with what is in it, to change or to copy.
func (a *API) savedMeal(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	ref := r.URL.Query().Get("food")
	f, err := a.customFood(func(f CustomFood) bool { return f.ref() == ref && !f.Deleted && len(f.Items) > 0 })
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	if f == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "This meal is no longer there"})
		return
	}
	writeJSON(w, http.StatusOK, SavedMeal{Food: ref, Mine: f.UserID == userID(r), Name: f.Name, Servings: f.Servings, Items: f.Items})
}

// saveMeal keeps a meal. As with the diary, the nutrients of a food the app
// knows are never the phone's.
func (a *API) saveMeal(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	var in SavedMeal
	if !readBody(r, &in) {
		nutritionRefused(w, "Could not read the meal")
		return
	}
	id, uid := r.PathValue("id"), userID(r)
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case !validRef(id):
		nutritionRefused(w, "id: not one the app makes")
		return
	case in.Name == "" || len(in.Name) > 200:
		nutritionRefused(w, "name: is needed, and at most 200 characters")
		return
	case !inRange(in.Servings, 0.1, 100):
		nutritionRefused(w, "servings: must be from 0.1 to 100")
		return
	case len(in.Items) == 0 || len(in.Items) > 60:
		nutritionRefused(w, "items: must be from 1 to 60 ingredients")
		return
	}
	had, err := a.customFood(func(f CustomFood) bool { return f.UserID == uid && f.ID == id })
	if err != nil {
		nutritionFailed(w, err)
		return
	}
	for i := range in.Items {
		x := &in.Items[i]
		if x.Food == fmt.Sprintf("food:%d:%s", uid, id) {
			nutritionRefused(w, "items: a meal cannot be in itself")
			return
		}
		var before *MealItem
		if had != nil {
			if j := slices.IndexFunc(had.Items, func(y MealItem) bool { return y.Food == x.Food }); j >= 0 {
				before = &had.Items[j]
			}
		}
		err := a.fillItem(r.Context(), x, before)
		var no refusal
		if errors.As(err, &no) {
			nutritionRefused(w, fmt.Sprintf("%s: %s", cut(x.Name, 60), no))
			return
		}
		if err != nil {
			log.Printf("nutrition: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": cut(x.Name, 60) + " could not be looked up just now. Try again in a moment."})
			return
		}
	}
	f := mealFood(uid, id, in.Name, in.Servings, in.Items)
	if err := a.Nutrition.SaveCustomFood(f); err != nil {
		nutritionFailed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f.hit(uid))
}

// refusal is an error for whoever sent the request to put right.
type refusal string

func (e refusal) Error() string { return string(e) }

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// fillItem checks an ingredient and gives it its nutrients. before is the same
// food in the meal as it was: what counts when it cannot be looked up now, so
// that a meal can be changed with the planner down or a recipe gone.
func (a *API) fillItem(ctx context.Context, x, before *MealItem) error {
	x.Name = strings.TrimSpace(x.Name)
	switch {
	case strings.HasPrefix(x.Food, "meal:"):
		return refusal("a planned meal belongs to its day; add its recipe instead")
	case len(x.Name) > 300 || len(x.Measure) > 200:
		return refusal("its name is too long")
	case perServing(x.Food) && !inRange(x.Amount, 0.01, 50):
		return refusal("must be more than 0 and at most 50 servings")
	case !perServing(x.Food) && (!inRange(x.Grams, 0.01, 20000) || !inRange(x.Amount, 0, 20000)):
		return refusal("must weigh more than 0 and at most 20,000 g")
	}
	x.Partial = nil
	if x.Food == "quick" {
		if x.Name == "" {
			x.Name = "Quick add"
		}
		if err := checkFacts(x.Per100g); err != nil {
			return refusal(err.Error())
		}
		return nil
	}
	f, err := a.foodByRef(ctx, x.Food)
	if err != nil {
		if before == nil {
			if errors.Is(err, ErrNotFound) {
				return refusal("the app does not have this food")
			}
			return err
		}
		x.Name, x.Per100g, x.Partial = before.Name, before.Per100g, before.Partial
		if perServing(x.Food) {
			x.Grams = before.Grams / before.Amount * x.Amount
		}
		return nil
	}
	x.Per100g, x.Partial = f.per100g, f.partial
	if f.serving > 0 {
		x.Grams = f.serving * x.Amount
	}
	if x.Name == "" {
		x.Name = f.name
	}
	return nil
}

// --- recipes --------------------------------------------------------------------

// Recipe is one of the household's in Mealie, as the planner gives it.
// Ingredients are only there when it is asked for by itself.
type Recipe struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Tags        []string               `json:"tags"`
	Servings    float64                `json:"servings"` // 0 = the recipe doesn't say
	Ingredients []nutrition.Ingredient `json:"ingredients"`
}

const recipePrefix = "recipe:"

// perServing is whether a food is counted in servings, whose weight the server
// knows: a planned meal or a recipe.
func perServing(food string) bool {
	return strings.HasPrefix(food, "meal:") || strings.HasPrefix(food, recipePrefix)
}

// Recipes keeps the list for five minutes, since every letter typed asks for it.
func (p *MealPlanner) Recipes(ctx context.Context) ([]Recipe, error) {
	p.recipesMu.Lock()
	defer p.recipesMu.Unlock()
	if p.recipes != nil && time.Since(p.recipesAt) < 5*time.Minute {
		return p.recipes, nil
	}
	var out struct{ Recipes []Recipe }
	if err := p.get(ctx, "/api/meals/recipes", &out); err != nil {
		return nil, err
	}
	if out.Recipes == nil {
		out.Recipes = []Recipe{}
	}
	p.recipes, p.recipesAt = out.Recipes, time.Now()
	return out.Recipes, nil
}

func (p *MealPlanner) Recipe(ctx context.Context, id string) (Recipe, error) {
	var out Recipe
	return out, p.get(ctx, "/api/meals/recipes/"+url.PathEscape(id), &out)
}

// findRecipes searches the names and tags of the household's recipes.
func (a *API) findRecipes(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	q := r.URL.Query().Get("q")
	if len(q) > 200 {
		nutritionRefused(w, "q: too long")
		return
	}
	type hit struct {
		Food     string  `json:"food"`
		Name     string  `json:"name"`
		Servings float64 `json:"servings"`
	}
	named, tagged := []hit{}, []hit{}
	if a.Meals == nil {
		writeJSON(w, http.StatusOK, map[string]any{"connected": false, "recipes": named})
		return
	}
	all, err := a.Meals.Recipes(r.Context())
	if err != nil {
		log.Printf("nutrition: recipes: %v", err)
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "error": "Your recipes can't be searched right now", "recipes": named})
		return
	}
	for _, x := range all {
		h := hit{recipePrefix + x.ID, x.Name, x.Servings}
		if nutrition.Matches(x.Name, q) {
			named = append(named, h)
		} else if nutrition.Matches(x.Name+" "+strings.Join(x.Tags, " "), q) {
			tagged = append(tagged, h)
		}
	}
	named = append(named, tagged...)
	writeJSON(w, http.StatusOK, map[string]any{"connected": true, "recipes": named[:min(len(named), 30)]})
}

// recipeFood is a recipe with what a serving holds and how each ingredient was
// understood.
func (a *API) recipeFood(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	c, err := a.cookRecipe(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "This recipe is no longer there"})
		return
	}
	if err != nil {
		log.Printf("nutrition: recipe: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "The meal planner is not answering, so this recipe can't be read. Try again in a moment."})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		cookedMeal
		Per100g nutrition.Facts `json:"per_100g"`
	}{c, c.per100g})
}

func (a *API) cookRecipe(ctx context.Context, id string) (cookedMeal, error) {
	if a.Meals == nil || !validRef(id) {
		return cookedMeal{}, ErrNotFound
	}
	x, err := a.Meals.Recipe(ctx, id)
	if err != nil {
		return cookedMeal{}, err
	}
	c, err := a.cook(PlannedMeal{Name: x.Name, Servings: x.Servings, Ingredients: x.Ingredients})
	c.Food = recipePrefix + id
	return c, err
}
