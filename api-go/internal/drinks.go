package internal

// Drinks by name, and logging them from a phone's home screen.
//
// A phone widget (an Apple Shortcut, see docs/phone-widget.md) keeps its
// drinks in a file and posts the whole file, deleting it only when the answer
// contains "Logged". So everything here must be safe to receive twice, and no
// failure may answer with that word.
//
// The route is on the main port, as a phone reaches the app through the
// ingress like a browser does. It takes a device token rather than a session,
// and that token can do nothing but log drinks for its owner.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	mlPerOz = 29.5735
	// A measured US cup of coffee, 8 oz.
	mlPerCup = 8 * mlPerOz
	// A shot is about an ounce.
	mlPerShot = mlPerOz
	// Above this many cups at once it is a typo.
	maxCups = 10
	// The queue a phone may send in one go, about a thousand drinks.
	maxDrinksBody = 64 << 10
)

// DrinkStrengths is how much caffeine this person's coffee holds.
type DrinkStrengths struct {
	DripMgPerCup      float64 `json:"drip_mg_per_cup"`
	EspressoMgPerShot float64 `json:"espresso_mg_per_shot"`
}

// DefaultDrinkStrengths are USDA averages: 8 oz of brewed coffee, 1 oz of
// espresso.
var DefaultDrinkStrengths = DrinkStrengths{DripMgPerCup: 95, EspressoMgPerShot: 63}

// DrinkStore keeps strengths; someone who never set any gets the defaults.
type DrinkStore interface {
	DrinkStrengths(userID int) (DrinkStrengths, error)
	SaveDrinkStrengths(userID int, d DrinkStrengths) error
}

// MemDrinks is the demo's DrinkStore.
type MemDrinks struct {
	mu sync.Mutex
	m  map[int]DrinkStrengths
}

func (s *MemDrinks) DrinkStrengths(uid int) (DrinkStrengths, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.m[uid]; ok {
		return d, nil
	}
	return DefaultDrinkStrengths, nil
}

func (s *MemDrinks) SaveDrinkStrengths(uid int, d DrinkStrengths) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[int]DrinkStrengths{}
	}
	s.m[uid] = d
	return nil
}

func (a *API) drinkStrengths(uid int) (DrinkStrengths, error) {
	if a.Drinks == nil {
		return DefaultDrinkStrengths, nil
	}
	return a.Drinks.DrinkStrengths(uid)
}

// saveDrinkStrengths changes what later coffees count as. Those already
// logged keep the milligrams they were logged with.
func (a *API) saveDrinkStrengths(w http.ResponseWriter, r *http.Request) {
	var d DrinkStrengths
	if !readBody(r, &d) {
		writeJSON(w, 400, map[string]string{"error": "malformed request"})
		return
	}
	for _, f := range []struct {
		name string
		mg   float64
	}{{"Drip coffee, mg per cup", d.DripMgPerCup}, {"Espresso, mg per shot", d.EspressoMgPerShot}} {
		if f.mg < 1 || f.mg > 500 {
			writeJSON(w, 400, map[string]string{"error": f.name + " must be between 1 and 500"})
			return
		}
	}
	if a.Drinks == nil {
		writeJSON(w, 503, map[string]string{"error": "Strengths can't be saved here"})
		return
	}
	if err := a.Drinks.SaveDrinkStrengths(userID(r), d); err != nil {
		log.Printf("drinks: %v", err)
		writeJSON(w, 500, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, 200, d)
}

// namedDrink is a drink worked out from its name.
type namedDrink struct {
	Kind, Label          string
	VolumeML, CaffeineMG float64
}

var (
	waterRe    = regexp.MustCompile(`^water (\d+(?:\.\d+)?) ?(oz|ml)$`)
	dripRe     = regexp.MustCompile(`^drip coffee(?: (\d+(?:\.\d+)?) cups?)?$`)
	espressoRe = regexp.MustCompile(`^espresso (single|double)$`)
)

// parseDrink reads "Water 16 oz", "Drip coffee 1.5 cups" or "Espresso
// double". Drip coffee with no amount is one cup.
func parseDrink(name string, s DrinkStrengths) (namedDrink, error) {
	text := strings.ToLower(strings.Join(strings.Fields(name), " "))
	if m := waterRe.FindStringSubmatch(text); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		ml := n
		if m[2] == "oz" {
			ml = n * mlPerOz
		}
		if ml <= 0 || ml > maxCoasterVolumeML {
			return namedDrink{}, fmt.Errorf("water must be more than 0 and at most %d ml", maxCoasterVolumeML)
		}
		return namedDrink{Kind: "water", Label: "Water " + trimNum(n) + " " + m[2], VolumeML: ml}, nil
	}
	if m := dripRe.FindStringSubmatch(text); m != nil {
		cups := 1.0
		if m[1] != "" {
			cups, _ = strconv.ParseFloat(m[1], 64)
		}
		if cups <= 0 || cups > maxCups || cups*2 != math.Trunc(cups*2) {
			return namedDrink{}, fmt.Errorf("drip coffee must be in half cups, up to %d", maxCups)
		}
		unit := " cups"
		if cups <= 1 {
			unit = " cup"
		}
		return namedDrink{Kind: "caffeine", Label: "Drip coffee " + trimNum(cups) + unit,
			VolumeML: cups * mlPerCup, CaffeineMG: cups * s.DripMgPerCup}, nil
	}
	if m := espressoRe.FindStringSubmatch(text); m != nil {
		shots := 1.0
		if m[1] == "double" {
			shots = 2
		}
		return namedDrink{Kind: "caffeine", Label: "Espresso " + m[1],
			VolumeML: shots * mlPerShot, CaffeineMG: shots * s.EspressoMgPerShot}, nil
	}
	return namedDrink{}, errors.New(`drink must be like "Water 16 oz", "Drip coffee 1.5 cups" or "Espresso double"`)
}

func trimNum(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func say(w http.ResponseWriter, code int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	io.WriteString(w, text) //nolint:errcheck
}

// phoneDrinks takes a phone's queue: one "<time> | <drink>" per line. The
// answer is a sentence, which the phone shows as it is.
func (a *API) phoneDrinks(w http.ResponseWriter, r *http.Request) {
	if win := a.Auth.DrinksByIP; win != nil {
		ip := clientIP(r)
		if wait := win.RetryAfter(ip); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			say(w, http.StatusTooManyRequests, "Too many tries. Wait a minute; your drinks stay on the phone.")
			return
		}
		win.Hit(ip)
	}
	uid, ok := a.deviceUser(r)
	if !ok {
		say(w, http.StatusUnauthorized, "The app does not know this phone. Check the token in the shortcut.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxDrinksBody+1))
	if err != nil || len(body) > maxDrinksBody {
		say(w, http.StatusBadRequest, "The list of drinks could not be read, or is too long.")
		return
	}
	strengths, err := a.drinkStrengths(uid)
	if err != nil {
		log.Printf("drinks: %v", err)
		say(w, http.StatusInternalServerError, "Something went wrong. Your drinks stay on the phone.")
		return
	}

	now := a.S.Now()
	var saved, refused []string
	known := 0
	for _, line := range strings.Split(strings.TrimPrefix(string(body), "\ufeff"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		when, name, _ := strings.Cut(line, "|")
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(when))
		if err != nil {
			refused = append(refused, fmt.Sprintf("%q: time must be ISO 8601 with the time included", line))
			continue
		}
		if at.After(now.Add(24 * time.Hour)) {
			refused = append(refused, fmt.Sprintf("%q: time is in the future", line))
			continue
		}
		d, err := parseDrink(name, strengths)
		if err != nil {
			refused = append(refused, fmt.Sprintf("%q: %v", strings.TrimSpace(name), err))
			continue
		}
		// The same line sent again is the same drink.
		sum := sha256.Sum256([]byte(at.UTC().Format(time.RFC3339) + "|" + d.Label))
		f := FluidIntake{
			UserID: uid, SessionID: fmt.Sprintf("phone-%d-%x", uid, sum[:12]),
			Kind: d.Kind, Source: "manual", Label: d.Label,
			VolumeML: round1(d.VolumeML), CaffeineMG: round1(d.CaffeineMG),
			EndedAt:     at.Format(time.RFC3339),
			LocalDate:   at.In(time.Local).Format("2006-01-02"),
			ClockSynced: true, Firmware: "phone",
		}
		if _, created := a.S.SaveFluidIntake(f); created {
			saved = append(saved, d.Label)
			continue
		}
		// "Not created" is a repeat or a failed write, and only the first may
		// let the phone forget the drink.
		if !a.hasDrink(f) {
			say(w, http.StatusInternalServerError, "The app could not save that. Your drinks stay on the phone.")
			return
		}
		known++
	}

	if len(saved)+known == 0 {
		msg := "No drinks were sent."
		if len(refused) > 0 {
			msg = "Not saved. " + strings.Join(refused, "; ")
		}
		say(w, http.StatusBadRequest, msg)
		return
	}
	log.Printf("drinks: user %d, %d new, %d repeated, %d refused", uid, len(saved), known, len(refused))

	msg := "Logged " + strings.Join(saved, ", ") + "."
	if len(saved) == 0 {
		msg = "Logged already."
	} else if len(saved) > 3 {
		msg = fmt.Sprintf("Logged %d drinks.", len(saved))
	}
	// Water goes on to Garmin with the scheduler's next tick: a phone back in
	// reach can send many at once, and each is a slow call.
	today := now.Format("2006-01-02")
	var rows []FluidIntake
	for _, f := range a.S.FluidIntake(uid, today) {
		if f.LocalDate == today {
			rows = append(rows, f)
		}
	}
	snap, have := a.S.GarminHydration(uid, today)[today]
	water := waterOf(rows, snap, have)
	caffeine := 0.0
	for _, f := range rows {
		if f.ClockSynced {
			caffeine += f.CaffeineMG
		}
	}
	msg += fmt.Sprintf(" Today: %.0f oz water, %.0f mg caffeine.", water.TotalML/mlPerOz, caffeine)
	if len(refused) > 0 {
		msg += " Not saved: " + strings.Join(refused, "; ")
	}
	say(w, http.StatusOK, msg)
}

func (a *API) hasDrink(f FluidIntake) bool {
	for _, x := range a.S.FluidIntake(f.UserID, f.LocalDate) {
		if x.SessionID == f.SessionID {
			return true
		}
	}
	return false
}

// dayWater is one day's water from both sides.
type dayWater struct {
	TotalML float64
	// OwnML is what was logged in this app, WaitingML the part of it that
	// Garmin's total does not hold yet.
	OwnML, WaitingML float64
	FromGarmin       bool
}

// waterOf joins Garmin's total for a day with the drinks it does not include
// yet. Garmin's total holds everything we sent, so only drinks sent after it
// was read, or not at all, are added.
func waterOf(rows []FluidIntake, g GarminHydrationDay, have bool) dayWater {
	var d dayWater
	synced, syncErr := time.Parse(time.RFC3339, g.SyncedAt)
	for _, f := range rows {
		if f.Kind != "water" || !f.ClockSynced {
			continue
		}
		d.OwnML += f.VolumeML
		pushed, err := time.Parse(time.RFC3339, f.GarminPushedAt)
		if f.GarminPushedAt == "" || (err == nil && syncErr == nil && pushed.After(synced)) {
			d.WaitingML += f.VolumeML
		}
	}
	d.TotalML = d.OwnML
	// Never below what we know was drunk, whatever Garmin says.
	if have && g.TotalML+d.WaitingML >= d.OwnML {
		d.TotalML, d.FromGarmin = g.TotalML+d.WaitingML, true
	}
	return d
}
