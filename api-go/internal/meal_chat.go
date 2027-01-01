package internal

// A planned meal or a recipe that was eaten another way than written: "a
// burrito instead of the bowl, with two tortillas and no pico de gallo".
//
// The model only reads the message as changes: which line goes, what comes in
// its place, how many of what. Finding the food, weighing it and adding up is
// done here, as for any recipe, and so is saying what was changed. What comes
// out is shown to the athlete and counts only once they save it, for that one
// entry: the recipe stays as it is. Without a model the ingredients can be
// changed by hand on the same page.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"workout-tracker/internal/nutrition"
)

const mealRoute = "meal"

// What an item's State can be besides sure (nutrition.Line).
const (
	itemGuess   = "guess"
	itemMissing = "missing" // eaten, but not counted: no food or no weight
	itemNone    = "none"    // no amount to count, such as salt to taste
)

// MealRequest is what the model gets.
type MealRequest struct {
	Meal         string     `json:"meal"`
	Lines        []MealLine `json:"lines"`
	Conversation []ChatLine `json:"conversation,omitempty"`
	Message      string     `json:"message"`
}

type MealLine struct {
	N      int    `json:"n"`
	Food   string `json:"food"`
	Amount string `json:"amount,omitempty"`
}

// ChatLine is a turn of the conversation about a meal.
type ChatLine struct {
	Role string `json:"role"` // user | assistant
	Text string `json:"text"`
}

// MealRead is the model's reading of a message.
type MealRead struct {
	Changes []MealChange `json:"changes"`
	// Portion is how much of the whole meal was eaten beside what is listed: 0.5
	// for half. 0 and 1 change nothing.
	Portion  float64 `json:"portion"`
	Question string  `json:"question"`
}

type MealChange struct {
	Action string `json:"action"` // add | swap | remove | amount
	Line   int    `json:"line"`   // MealLine.N, 0 for add
	Food   string `json:"food"`
	// Quantity of Unit; 0 when the message does not say. The unit "times" is of
	// what is there now.
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// eaten are the ingredients in so many servings.
func (c cookedMeal) eaten(servings float64) []MealItem {
	var out []MealItem
	for i, l := range c.Lines {
		if l.Food == "none" {
			continue // the household said to leave it out
		}
		x := MealItem{Food: l.Food, Name: strings.TrimSpace(c.names[i]), As: l.Name, State: l.State}
		if x.Name == "" {
			x.Name = l.Text
		}
		if x.State == "sure" {
			x.State = ""
		}
		if l.Grams > 0 {
			x.Grams = l.Grams * servings / c.Servings
			x.Amount, x.Measure = x.Grams, "g"
		}
		out = append(out, x)
	}
	return out
}

func (x MealItem) uncounted() bool { return x.State == itemMissing || x.State == itemNone }

func scaleItems(items []MealItem, by float64) []MealItem {
	out := slices.Clone(items)
	for i := range out {
		out[i].Amount *= by
		out[i].Grams *= by
	}
	return out
}

// fillItems checks what was eaten and gives it its nutrients.
func (a *API) fillItems(ctx context.Context, items, before []MealItem) error {
	if len(items) == 0 || len(items) > 60 {
		return refusal("items: must be from 1 to 60 ingredients")
	}
	for i := range items {
		x := &items[i]
		x.As = cut(x.As, 300)
		if x.uncounted() {
			if x.Name = strings.TrimSpace(x.Name); x.Name == "" || len(x.Name) > 300 || len(x.Food) > 100 {
				return refusal("items: an ingredient needs a name")
			}
			x.Amount, x.Grams, x.Measure, x.Per100g, x.Partial = 0, 0, "", nil, nil
			continue
		}
		if x.State != itemGuess {
			x.State = ""
		}
		var was *MealItem
		if j := slices.IndexFunc(before, func(y MealItem) bool { return y.Food == x.Food && y.Grams > 0 }); j >= 0 {
			was = &before[j]
		}
		if err := a.fillItem(ctx, x, was); err != nil {
			var no refusal
			if errors.As(err, &no) {
				return refusal(fmt.Sprintf("%s: %s", cut(x.Name, 60), no))
			}
			return err
		}
	}
	return nil
}

// addItems adds up what was eaten, as one food. ok is false when none of it
// can be counted.
func addItems(items []MealItem) (f CustomFood, ok bool) {
	counted := slices.DeleteFunc(slices.Clone(items), MealItem.uncounted)
	if len(counted) == 0 {
		return CustomFood{}, false
	}
	f = mealFood(0, "", "", 1, counted)
	for _, n := range nutrition.Nutrients {
		if _, known := f.Per100g[n.Key]; !known || slices.Contains(f.Partial, n.Key) {
			continue
		}
		if slices.ContainsFunc(items, func(x MealItem) bool {
			return x.State == itemMissing || x.State == itemNone && n.Key == "sodium"
		}) {
			f.Partial = append(f.Partial, n.Key)
		}
	}
	return f, true
}

// takeItems gives a diary entry the ingredients that were eaten. On false the
// answer has been written.
func (a *API) takeItems(w http.ResponseWriter, r *http.Request, e *DiaryEntry, items, before []MealItem) bool {
	if !perServing(e.Food) || len(e.Food) > 100 {
		nutritionRefused(w, "adjusted: only a planned meal or a recipe can be")
		return false
	}
	err := a.fillItems(r.Context(), items, before)
	var no refusal
	if errors.As(err, &no) {
		nutritionRefused(w, no.Error())
		return false
	}
	if err != nil {
		nutritionFailed(w, err)
		return false
	}
	f, ok := addItems(items)
	if !ok {
		nutritionRefused(w, "items: none of these can be counted. Say what they are, or enter it as a quick add")
		return false
	}
	e.Items, e.Per100g, e.Partial, e.Grams = items, f.Per100g, f.Partial, f.Portions[0].Grams
	return true
}

// --- the conversation -------------------------------------------------------------

// mealChatReady is whether a message can be read at all.
func (a *API) mealChatReady(ctx context.Context) bool {
	if a.Planner == nil {
		return false
	}
	if a.Planner.Resolve == nil {
		return true
	}
	if a.AI == nil {
		return false
	}
	_, err := a.AI.Attempts(ctx, mealRoute)
	return err == nil
}

// readyMealChat has the route's model loaded while the athlete starts to type,
// when an admin chose one that is not kept loaded. Best effort: without it the
// first answer takes longer.
func (a *API) readyMealChat(w http.ResponseWriter, r *http.Request) {
	if a.mealChatReady(r.Context()) {
		if err := a.Planner.For(callFor(r, userID(r))).Warm(mealRoute); err != nil {
			log.Printf("nutrition: loading the meal model: %v", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// adjustMeal works out a meal as it was eaten. Without a message it gives the
// ingredients to start from. Nothing is saved: the phone sends the outcome as
// a diary entry.
func (a *API) adjustMeal(w http.ResponseWriter, r *http.Request) {
	if !a.nutritionReady(w) {
		return
	}
	var in struct {
		Food         string     `json:"food"`
		Name         string     `json:"name"`
		Amount       float64    `json:"amount"`
		Items        []MealItem `json:"items"` // as they are now; none to start from the recipe
		Message      string     `json:"message"`
		Conversation []ChatLine `json:"conversation"`
	}
	if !readBody(r, &in) {
		nutritionRefused(w, "Could not read the meal")
		return
	}
	in.Message = strings.TrimSpace(in.Message)
	switch {
	case !perServing(in.Food) || len(in.Food) > 100:
		nutritionRefused(w, "food: must be a planned meal or a recipe")
		return
	case !inRange(in.Amount, 0.01, 50):
		nutritionRefused(w, "amount: must be more than 0 and at most 50 servings")
		return
	case len([]rune(in.Message)) > 1000:
		nutritionRefused(w, "message: at most 1,000 characters")
		return
	}
	ctx := r.Context()
	if len(in.Items) == 0 {
		c, err := a.cookedByRef(ctx, in.Food)
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "This meal is no longer in the meal planner"})
			return
		}
		if err != nil {
			log.Printf("nutrition: adjusting: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "The meal planner is not answering, so this meal can't be read. Try again in a moment."})
			return
		}
		if len(c.Lines) == 0 {
			nutritionRefused(w, "This recipe lists no ingredients, so there is nothing to change")
			return
		}
		in.Name, in.Items = c.Name, c.eaten(in.Amount)
	}
	if err := a.fillItems(ctx, in.Items, nil); err != nil {
		var no refusal
		if errors.As(err, &no) {
			nutritionRefused(w, no.Error())
		} else {
			nutritionFailed(w, err)
		}
		return
	}

	said, ready := "", a.mealChatReady(ctx)
	if in.Message != "" {
		if !ready {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "No model is connected, so change the ingredients by hand"})
			return
		}
		uid := userID(r)
		red := NewRedactor(a.S.Users(), uid, a.RedactPII)
		req := MealRequest{Meal: cut(in.Name, 200), Message: red.Text(in.Message)}
		for i, x := range in.Items {
			req.Lines = append(req.Lines, MealLine{N: i + 1, Food: x.Name, Amount: amountText(x)})
		}
		for _, l := range in.Conversation[max(0, len(in.Conversation)-6):] {
			if l.Role == "user" || l.Role == "assistant" {
				req.Conversation = append(req.Conversation, ChatLine{l.Role, red.Text(cut(l.Text, 1000))})
			}
		}
		read, err := a.Planner.For(callFor(r, uid)).ReadMeal(req)
		if err != nil {
			log.Printf("nutrition: reading a meal message: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "The model is not answering. Try again, or change the ingredients by hand."})
			return
		}
		if in.Items, in.Amount, said, err = a.changeMeal(in.Items, in.Amount, *read, in.Message); err != nil {
			nutritionFailed(w, err)
			return
		}
		if err := a.fillItems(ctx, in.Items, nil); err != nil && len(in.Items) > 0 {
			nutritionFailed(w, err)
			return
		}
	}
	if in.Items == nil {
		in.Items = []MealItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": in.Name, "amount": in.Amount, "items": in.Items, "said": said, "chat": ready})
}

func amountText(x MealItem) string {
	n := strconv.FormatFloat(math.Round(x.Amount*100)/100, 'f', -1, 64)
	switch {
	case x.uncounted():
		return ""
	case x.Measure == "g":
		return fmt.Sprintf("%.0f g", x.Grams)
	case x.Measure == servingsLabel:
		return n + " servings"
	}
	return fmt.Sprintf("%s x %s, %.0f g", n, x.Measure, x.Grams)
}

// changeMeal makes the changes the model read, and says each in words: the
// athlete is told what was done, not what the model believes it did.
func (a *API) changeMeal(items []MealItem, amount float64, read MealRead, message string) ([]MealItem, float64, string, error) {
	matches, err := a.Nutrition.FoodMatches()
	if err != nil {
		return nil, 0, "", err
	}
	custom, err := a.Nutrition.CustomFoods()
	if err != nil {
		return nil, 0, "", err
	}
	usda, err := nutrition.USDA()
	if err != nil {
		return nil, 0, "", err
	}
	k := kitchen{matches, custom, usda}
	items = slices.Clone(items)
	var say, asks []string
	p := read.Portion
	scaled := p != 1 && inRange(p, 0.05, 20) && inRange(p*amount, 0.01, 50)
	if scaled {
		items, amount = scaleItems(items, p), amount*p
		say = append(say, fmt.Sprintf("Counted %s servings of it.", strconv.FormatFloat(math.Round(amount*100)/100, 'f', -1, 64)))
	}
	gone := map[int]bool{}
	var added []MealItem
	for _, c := range read.Changes[:min(len(read.Changes), 30)] {
		c.Food = cut(strings.TrimSpace(c.Food), 100)
		if !inRange(c.Quantity, 0, 20000) {
			c.Quantity = 0
		}
		i := c.Line - 1
		known := i >= 0 && i < len(items) && !gone[i]
		// "I ate half of it" can come back as half the meal and half of a line
		// too. Only a line they spoke of is changed on top of the meal.
		if scaled && known && c.Action == "amount" && c.Unit == "times" && c.Quantity == p && !speaksOf(message, items[i].Name) {
			continue
		}
		var x MealItem
		switch {
		case c.Action == "add" && c.Food != "":
			if c.Unit == "times" {
				c.Unit = "piece"
			}
			x = k.item(c.Food)
			k.weigh(&x, c.Quantity, c.Unit)
			added = append(added, x)
			if !x.uncounted() {
				say = append(say, fmt.Sprintf("Added %s, %.0f g.", x.Name, x.Grams))
			}
		case !known:
			if c.Action != "add" {
				asks = append(asks, "I could not tell which ingredient you mean"+quoted(c.Food)+".")
			}
			continue
		case c.Action == "remove":
			gone[i] = true
			say = append(say, "Left out "+items[i].Name+".")
			continue
		case c.Action == "swap" && c.Food != "":
			was := items[i]
			x = k.item(c.Food)
			switch {
			case c.Quantity > 0 && c.Unit != "times":
				k.weigh(&x, c.Quantity, c.Unit)
			case x.Food != "" && was.Grams > 0: // as much of it as of the other
				if c.Quantity > 0 {
					was.Grams *= c.Quantity
				}
				x.setGrams(was.Grams)
			}
			items[i] = x
			if !x.uncounted() {
				say = append(say, fmt.Sprintf("%s instead of %s, %.0f g.", capital(x.Name), was.Name, x.Grams))
			}
		case c.Action == "amount" && c.Quantity > 0:
			x = items[i]
			if c.Unit == "times" {
				x.Amount, x.Grams = x.Amount*c.Quantity, x.Grams*c.Quantity
			} else {
				k.weigh(&x, c.Quantity, c.Unit)
			}
			items[i] = x
			if !x.uncounted() {
				say = append(say, fmt.Sprintf("%s: %.0f g now.", capital(x.Name), x.Grams))
			}
		default:
			continue
		}
		switch {
		case x.Food == "":
			asks = append(asks, "I don't know "+x.Name+", so it is not counted. Tap it to choose the food.")
		case x.uncounted():
			if c.Unit == "cup" && c.Quantity > 0 {
				asks = append(asks, "I don't know what a cup of "+x.Name+" weighs. How many grams was it?")
				continue
			}
			asks = append(asks, "How much "+x.Name+" was it?")
		}
	}
	var left []MealItem
	for i, x := range items {
		if !gone[i] {
			left = append(left, x)
		}
	}
	left = append(left, added...)
	if q := strings.TrimSpace(read.Question); q != "" && len(asks) == 0 {
		asks = append(asks, cut(q, 300))
	}
	say = append(say, asks...)
	if len(say) == 0 {
		say = append(say, "I found nothing to change in that. Say which ingredient, and what you had instead.")
	}
	return left, amount, strings.Join(say, " "), nil
}

// speaksOf is whether a message has a word of a food's name in it.
func speaksOf(message, food string) bool {
	return slices.ContainsFunc(strings.Fields(nutrition.FoodKey(food)), func(w string) bool { return nutrition.Matches(message, w) })
}

func quoted(s string) string {
	if s == "" {
		return ""
	}
	return " with “" + s + "”"
}

func capital(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func (x *MealItem) setGrams(g float64) {
	x.Amount, x.Measure, x.Grams = g, "g", g
	if x.uncounted() {
		x.State = itemGuess // its weight is known now, its food is still the app's guess
	}
}

// kitchen finds foods by the names people use, and what they weigh.
type kitchen struct {
	matches map[string]nutrition.Match
	custom  []CustomFood
	usda    *nutrition.Foods
}

// food is a food with its household measures, by its reference.
func (k kitchen) food(ref string) (nutrition.Food, bool) {
	if id, ok := strings.CutPrefix(ref, "usda:"); ok {
		n, _ := strconv.Atoi(id)
		return k.usda.Get(n)
	}
	for _, f := range k.custom {
		if f.ref() == ref {
			return nutrition.Food{Name: f.Name, Per100g: f.Per100g, Portions: f.Portions}, true
		}
	}
	return nutrition.Food{}, false
}

// item is what a name most likely means: what the household said it is, an
// everyday food, one of the household's own ("mission tortillas", once somebody
// scanned them), or the best the search can do.
func (k kitchen) item(name string) MealItem {
	x := MealItem{Name: name}
	key := nutrition.FoodKey(name)
	if ref := k.matches[key].Food; ref != "" && ref != "none" {
		if f, ok := k.food(ref); ok {
			x.Food, x.As = ref, f.Name
			return x
		}
	}
	usda := func(f nutrition.Food) { x.Food, x.As = "usda:"+strconv.Itoa(f.ID), f.Name }
	best, sure, found := k.usda.Guess(nutrition.Ingredient{Food: key})
	if sure {
		usda(best)
		return x
	}
	if plain, ok := strings.CutPrefix(key, "canned "); ok {
		if f, sure, _ := k.usda.Guess(nutrition.Ingredient{Food: plain, Unit: "can"}); sure {
			usda(f)
			return x
		}
	}
	x.State = itemGuess
	for _, f := range k.custom {
		if !f.Deleted && nutrition.Matches(f.Name+" "+f.Brand, key) {
			x.Food, x.As = f.ref(), f.Name
			return x
		}
	}
	if found {
		usda(best)
		return x
	}
	x.State = itemMissing
	return x
}

// weigh gives an item an amount told in words. One that cannot be weighed is
// not counted, and asked about.
func (k kitchen) weigh(x *MealItem, n float64, unit string) {
	guessed := x.State != ""
	x.Amount, x.Grams, x.Measure = 0, 0, ""
	if x.Food == "" || n <= 0 {
		x.State = itemMissing
		return
	}
	if unit == "g" {
		x.setGrams(min(n, 20000))
		return
	}
	if unit == "piece" {
		unit = ""
	}
	f, _ := k.food(x.Food)
	each, sure, ok := nutrition.OneOf(x.Name, unit, f, k.matches[nutrition.FoodKey(x.Name)])
	if !ok || !inRange(n*each, 0.01, 20000) {
		x.State = itemMissing
		return
	}
	x.Amount, x.Grams, x.Measure, x.State = n, n*each, "1 "+or(unit, "piece"), ""
	if guessed || !sure {
		x.State = itemGuess
	}
}
