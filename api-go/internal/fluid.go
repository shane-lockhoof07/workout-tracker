package internal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"
)

// Fluid intake: the smart coaster's endpoint, and the page's read side.
//
// The coaster posts one payload per session — a mug of water or coffee, drunk
// over a while — and holds unsent payloads in NVS when WiFi is down. It
// retries them later and cannot distinguish "the server never got it" from
// "the reply was lost", so duplicates are expected rather than exceptional.
// Everything here is built around that: the device's session id is the
// idempotency key, and a repeat POST is a success that stores nothing.

// maxCoasterVolumeML rejects a physically implausible session.
//
// A load cell that loses calibration reports nonsense, and a 40-litre "drink"
// stored once is a wrong number on the page forever. The coaster already
// filters implausible loads; this is the server's own backstop.
const maxCoasterVolumeML = 3000

// coasterPayload is what the device sends.
//
// Grams and millilitres both travel: ml is what the page and Garmin want, and
// the raw grams are kept so a wrong conversion can be recomputed later rather
// than having lost the measurement.
type coasterPayload struct {
	SessionID string `json:"session_id"`
	UserID    int    `json:"user_id"`
	// "water" or "caffeine". The device's profile name ("coffee") is a label;
	// this is the routing decision.
	Kind string `json:"kind"`
	// Legacy field from the first firmware, which sent only a profile name.
	Mode string `json:"mode"`

	TotalML     float64 `json:"total_ml"`
	TotalGrams  float64 `json:"total_grams"`
	CaffeineMG  float64 `json:"caffeine_mg"`
	ClockSynced bool    `json:"clock_synced"`
	StartedAt   string  `json:"started_at"`
	EndedAt     string  `json:"ended_at"`

	DurationS  int       `json:"duration_s"`
	Sips       []float64 `json:"sips"`
	Refills    int       `json:"refills"`
	DriftGrams float64   `json:"baseline_drift_grams"`
	BatteryPct int       `json:"battery_pct"`
	Firmware   string    `json:"fw"`
}

// normaliseKind maps whatever the device called it onto the two kinds the
// table accepts. Older firmware sends only `mode`, whose value is the profile
// name rather than the kind.
func normaliseKind(p coasterPayload) string {
	switch p.Kind {
	case "water", "caffeine":
		return p.Kind
	}
	switch p.Mode {
	case "water":
		return "water"
	case "coffee", "caffeine", "tea":
		return "caffeine"
	}
	return ""
}

// coasterIntake records one session from the smart coaster.
//
// POST only, shared-secret authenticated, and idempotent on session_id: a
// duplicate returns 200 with duplicate:true rather than an error, because the
// device treats any non-2xx as "retry later" and would queue it forever.
func (a *API) coasterIntake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}

	// The device's own token decides whose drink this is.
	uid, ok := a.deviceUser(r)
	if !ok {
		writeJSON(w, 401, map[string]string{"error": "bad or missing device token"})
		return
	}

	var p coasterPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, 400, map[string]string{"error": "malformed payload: " + err.Error()})
		return
	}

	if p.SessionID == "" {
		// Without it there is no idempotency key, so a retry would double the
		// day. Better to reject than to store something that cannot be
		// de-duplicated.
		writeJSON(w, 400, map[string]string{"error": "session_id is required"})
		return
	}
	kind := normaliseKind(p)
	if kind == "" {
		writeJSON(w, 400, map[string]string{
			"error": "kind must be water or caffeine",
		})
		return
	}

	// Volume: prefer what the device computed, fall back to grams. Water is
	// 1g/ml and coffee close enough that the difference is far below the
	// load cell's noise floor.
	ml := p.TotalML
	if ml == 0 {
		ml = p.TotalGrams
	}
	if ml <= 0 {
		writeJSON(w, 400, map[string]string{"error": "no volume in payload"})
		return
	}
	if ml > maxCoasterVolumeML {
		log.Printf("coaster: rejecting implausible %0.f ml session %s", ml, p.SessionID)
		writeJSON(w, 400, map[string]string{
			"error": "implausible volume; is the scale calibrated?",
		})
		return
	}

	if p.UserID != 0 && p.UserID != uid {
		// Older firmware names a user; it must be the device's owner. A
		// device can never log for someone else.
		writeJSON(w, 403, map[string]string{"error": "user_id does not match this device's owner"})
		return
	}

	now := a.S.Now()
	ended := p.EndedAt
	// A payload posted before NTP landed has no trustworthy time. Record it
	// — the drink did happen — but stamp it as unsynced so the daily totals
	// can leave it out rather than attributing it to the wrong day.
	if !p.ClockSynced || ended == "" {
		ended = now.Format(time.RFC3339)
	}
	endT, err := time.Parse(time.RFC3339, ended)
	if err != nil {
		endT = now
		ended = now.Format(time.RFC3339)
	}

	f := FluidIntake{
		UserID:    uid,
		SessionID: p.SessionID,
		Kind:      kind,
		Source:    "coaster",
		VolumeML:  round1(ml),
		Grams:     round1(p.TotalGrams),
		// Trust the device's own figure when it sends one; it knows which
		// profile was active. Zero for water either way.
		CaffeineMG:  round1(p.CaffeineMG),
		StartedAt:   p.StartedAt,
		EndedAt:     ended,
		LocalDate:   endT.In(time.Local).Format("2006-01-02"),
		Sips:        len(p.Sips),
		Refills:     p.Refills,
		DurationS:   p.DurationS,
		DriftGrams:  round1(p.DriftGrams),
		BatteryPct:  p.BatteryPct,
		Firmware:    p.Firmware,
		ClockSynced: p.ClockSynced,
	}

	saved, created := a.S.SaveFluidIntake(f)
	if !created {
		// A retry of something already stored. 200, not an error: the device
		// treats any non-2xx as "queue and try again", and a 409 here would
		// have it retrying a row that is already safely recorded.
		log.Printf("coaster: duplicate session %s ignored", p.SessionID)
		writeJSON(w, 200, map[string]any{
			"ok": true, "duplicate": true, "session_id": p.SessionID,
		})
		return
	}

	log.Printf("coaster: user %d %s %.0f ml (%.0f mg caffeine) session %s",
		uid, kind, saved.VolumeML, saved.CaffeineMG, saved.SessionID)
	writeJSON(w, 201, map[string]any{
		"ok": true, "id": saved.ID, "kind": saved.Kind,
		"volume_ml": saved.VolumeML, "local_date": saved.LocalDate,
	})
}

// fluidIntake serves the drinks on the Nutrition page: one day's totals and
// drinks, and a daily series up to it. The day is today unless `date` is given.
func (a *API) fluidIntake(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 365 {
			days = n
		}
	}

	end, err := time.Parse("2006-01-02", a.S.Now().Format("2006-01-02"))
	if v := r.URL.Query().Get("date"); v != "" {
		end, err = time.Parse("2006-01-02", v)
	}
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "date: must be YYYY-MM-DD"})
		return
	}
	last := end.Format("2006-01-02")
	since := end.AddDate(0, 0, -(days - 1)).Format("2006-01-02")

	rows := slices.DeleteFunc(a.S.FluidIntake(uid, since), func(f FluidIntake) bool { return f.LocalDate > last })
	// Garmin's own totals, which is what the page shows for water: they
	// include the coaster's pushes and anything logged by hand in the Garmin
	// app. Our coaster rows stay the audit trail and the push queue.
	garmin := a.S.GarminHydration(uid, since)
	removals := a.S.DrinkRemovals(uid, since)

	// Bucket by day. Unsynced rows are recorded but left out of the totals:
	// their date is arrival time, not drinking time, and quietly attributing
	// a late-evening coffee to the wrong day is exactly the error that makes
	// a caffeine-versus-sleep comparison useless.
	byDay := map[string]*FluidDay{}
	dayRows := map[string][]FluidIntake{}
	unsynced := 0
	for _, f := range rows {
		if !f.ClockSynced {
			unsynced++
			continue
		}
		d := byDay[f.LocalDate]
		if d == nil {
			d = &FluidDay{Date: f.LocalDate}
			byDay[f.LocalDate] = d
		}
		dayRows[f.LocalDate] = append(dayRows[f.LocalDate], f)
		d.Drinks++
		d.CaffeineMG += f.CaffeineMG
		if f.Kind != "water" {
			d.CoffeeML += f.VolumeML
		}
	}

	// Every day in the window, including the empty ones — a gap in a chart
	// should read as "drank nothing", not as a missing sample.
	series := []FluidDay{}
	for i := days - 1; i >= 0; i-- {
		d := end.AddDate(0, 0, -i).Format("2006-01-02")
		day := FluidDay{Date: d}
		if got := byDay[d]; got != nil {
			day = *got
			day.CoffeeML = round1(day.CoffeeML)
			day.CaffeineMG = round1(day.CaffeineMG)
		}
		// Water comes from Garmin when we have a snapshot, plus what has not
		// reached it yet. Our own figure stays in CoasterWaterML so the page
		// can say which one it is showing.
		g, ok := garmin[d]
		day.setWater(waterOf(dayRows[d], removalsOn(removals, d), g, ok))
		series = append(series, day)
	}

	totals := FluidDay{Date: last}
	if got := byDay[last]; got != nil {
		totals = *got
	}
	g, ok := garmin[last]
	totals.setWater(waterOf(dayRows[last], removalsOn(removals, last), g, ok))
	if totals.WaterFromGarmin {
		totals.GarminSyncedAt = g.SyncedAt
	}

	// Newest first, and only that day's drinks: the page lists them so a
	// surprising total can be traced to the sessions behind it.
	drinks := []FluidIntake{}
	for _, f := range rows {
		if f.LocalDate == last {
			drinks = append(drinks, f)
		}
	}
	sort.Slice(drinks, func(i, j int) bool {
		return drinks[i].EndedAt > drinks[j].EndedAt
	})

	// What still needs to reach Garmin, so the page can show it beside the
	// push button rather than leaving a stuck queue invisible.
	pending := len(a.S.PendingGarminPush(uid))

	strengths, err := a.drinkStrengths(uid)
	if err != nil {
		log.Printf("drinks: %v", err)
	}

	unit, err := a.fluidUnit(uid)
	if err != nil {
		log.Printf("drinks: %v", err)
	}

	writeJSON(w, 200, map[string]any{
		"day":            totals,
		"today":          totals, // the name a page opened before v1.22 reads
		"series":         series,
		"drinks":         drinks,
		"days":           days,
		"unsynced":       unsynced,
		"pending_push":   pending,
		"garmin_enabled": a.Garmin != nil,
		"strengths":      strengths,
		"unit":           unit,
	})
}

func (d *FluidDay) setWater(w dayWater) {
	d.WaterML = round1(w.TotalML)
	d.CoasterWaterML = round1(w.OwnML)
	d.WaterWaitingML = round1(w.WaitingML)
	d.WaterFromGarmin = w.FromGarmin
}

// manualIntake logs a drink entered by hand on the Nutrition page.
//
// Exists mostly to debug the chain end to end without waiting on hardware:
// water written here goes to Postgres and then to Garmin by the same path a
// coaster session takes, so a manual 250ml exercises everything the device
// would.
//
// Unlike the coaster endpoint this is a normal app route — it is the logged-in
// user acting in their own browser, so it needs no device secret.
func (a *API) manualIntake(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}
	uid := userID(r)

	var body struct {
		// ID is the phone's own, so that a drink sent again after a lost
		// answer is not a second one. Made here when it is missing.
		ID string `json:"id"`
		// Drink names one instead ("Drip coffee 1.5 cups", see parseDrink),
		// and sets the kind, volume and caffeine.
		Drink string `json:"drink"`
		Kind  string `json:"kind"`
		// Millilitres. For caffeine this is the volume of coffee; the
		// milligrams are computed from it unless given explicitly.
		VolumeML   float64  `json:"volume_ml"`
		CaffeineMG *float64 `json:"caffeine_mg"`
		// Optional: when the drink happened. Defaults to now.
		At string `json:"at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "malformed request"})
		return
	}

	if body.Drink != "" {
		strengths, err := a.drinkStrengths(uid)
		if err != nil {
			log.Printf("drinks: %v", err)
			writeJSON(w, 500, map[string]string{"error": "Something went wrong"})
			return
		}
		d, err := parseDrink(body.Drink, strengths)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		body.Drink, body.Kind, body.VolumeML, body.CaffeineMG = d.Label, d.Kind, d.VolumeML, &d.CaffeineMG
	}

	if body.ID == "" {
		body.ID = randomToken(10)
	} else if !validRef(body.ID) {
		writeJSON(w, 400, map[string]string{"error": "id: must be 8 to 64 lowercase letters, digits or dashes"})
		return
	}

	kind := body.Kind
	if kind != "water" && kind != "caffeine" {
		writeJSON(w, 400, map[string]string{"error": "kind must be water or caffeine"})
		return
	}
	if body.VolumeML <= 0 {
		writeJSON(w, 400, map[string]string{"error": "volume must be positive"})
		return
	}
	if body.VolumeML > maxCoasterVolumeML {
		writeJSON(w, 400, map[string]string{
			"error": fmt.Sprintf("volume above %d ml (%.0f oz) looks like a typo",
				maxCoasterVolumeML, maxCoasterVolumeML/mlPerOz),
		})
		return
	}

	now := a.S.Now()
	at := now
	if body.At != "" {
		if t, err := time.Parse(time.RFC3339, body.At); err == nil {
			at = t
		}
	}

	// The same estimate the coaster's coffee profile uses, so a hand-entered
	// cup and a measured one are counted the same way.
	caffeine := 0.0
	if kind == "caffeine" {
		if body.CaffeineMG != nil {
			caffeine = *body.CaffeineMG
		} else {
			caffeine = body.VolumeML * manualCaffeineMgPerML
		}
	}

	// A session id of our own, in the same shape the device uses, so the
	// UNIQUE constraint and every downstream path treat it identically.
	//
	// Random rather than time-derived: the store's clock can be fixed (it is
	// in demo mode), which made every manual entry collide on the same id
	// and be rejected as a duplicate. Two quick clicks against a real clock
	// could do the same. Randomness does not care either way.
	f := FluidIntake{
		UserID:      uid,
		SessionID:   fmt.Sprintf("manual-%d-%s", uid, body.ID),
		Kind:        kind,
		Source:      "manual",
		Label:       body.Drink,
		VolumeML:    round1(body.VolumeML),
		CaffeineMG:  round1(caffeine),
		EndedAt:     at.Format(time.RFC3339),
		LocalDate:   at.In(time.Local).Format("2006-01-02"),
		ClockSynced: true,
		Firmware:    "manual",
	}

	saved, created := a.S.SaveFluidIntake(f)
	if !created && a.hasDrink(f) {
		writeJSON(w, 200, map[string]any{"ok": true, "duplicate": true})
		return
	}
	if !created {
		writeJSON(w, 500, map[string]string{"error": "could not store the entry"})
		return
	}
	log.Printf("manual intake: user %d %s %.0f ml", uid, kind, saved.VolumeML)

	resp := map[string]any{
		"ok": true, "id": saved.ID, "kind": saved.Kind,
		"volume_ml": saved.VolumeML, "caffeine_mg": saved.CaffeineMG,
	}

	// Water goes on to Garmin immediately rather than waiting for the tick.
	//
	// This is the debugging path: someone pressing the button wants to know
	// straight away whether the write worked, and a failure reported here is
	// far more useful than one buried in a log fifteen minutes later. The
	// row stays pending on failure and the scheduled pass retries it, so
	// nothing is lost either way.
	if kind == "water" {
		push := a.PushHydration(uid, false)
		resp["garmin"] = push
		if push.Err != "" {
			resp["garmin_error"] = push.Err
		}
	}

	writeJSON(w, 201, resp)
}

// manualCaffeineMgPerML matches the coaster's coffee profile: roughly drip
// coffee. An estimate, which is why the volume is stored alongside it.
const manualCaffeineMgPerML = 0.40

// pushHydration runs the push on demand, from the button among the drink settings.
//
// The scheduled pass covers the normal case; this exists because the Garmin
// connection is the fragile part of the chain, and when it breaks the useful
// thing is to trigger a push and read the error rather than go hunting
// through pod logs.
func (a *API) pushHydration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST only"})
		return
	}
	uid := userID(r)
	dry := r.URL.Query().Get("dry_run") == "true"
	res := a.PushHydration(uid, dry)
	if !dry {
		// Both ways: what was logged in Garmin comes back too.
		a.syncHydration(uid, 2, 0)
	}
	writeJSON(w, 200, res)
}

// randomToken returns a short random hex string for a manual entry's id.
//
// Falls back to the clock only if the system source fails, which on any
// machine this runs on it does not.
func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
