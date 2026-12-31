package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"time"
)

// Ingest from service-garmin.
//
// The Go side owns scoring and reconciliation; the Python service owns talking
// to Garmin. That split means a Garmin breakage cannot take down planning, and
// the load model never has to know what a "typeKey" is.
//
// Ingest is idempotent on garmin_activity_id: re-running a sync updates rather
// than duplicating, which matters because overlapping syncs are normal.

type GarminActivity struct {
	GarminActivityID int64           `json:"garmin_activity_id"`
	Name             string          `json:"name"`
	Sport            string          `json:"sport"`
	SubSport         string          `json:"sub_sport"`
	StartTime        string          `json:"start_time"`
	DurationS        int             `json:"duration_s"`
	DistanceM        float64         `json:"distance_m"`
	ElevGainM        float64         `json:"elevation_gain_m"`
	AvgHR            *int            `json:"avg_hr"`
	MaxHR            *int            `json:"max_hr"`
	AvgPower         *int            `json:"avg_power"`
	Calories         *int            `json:"calories"`
	Intensity        string          `json:"intensity"`
	StrengthSets     []GarminSet     `json:"strength_sets,omitempty"`
	Raw              json.RawMessage `json:"raw,omitempty"`

	// Legs are the swim, ride and run of a race the watch recorded as one.
	Legs []GarminActivity `json:"legs,omitempty"`
}

type GarminSet struct {
	Exercise  string  `json:"exercise"`
	SetNum    int     `json:"set_num"`
	Reps      int     `json:"reps"`
	WeightKg  float64 `json:"weight_kg"`
	DurationS int     `json:"duration_s"`
	Source    string  `json:"source"`
}

type GarminDaily struct {
	Date            string   `json:"date"`
	SleepH          *float64 `json:"sleep_h"`
	SleepScore      *int     `json:"sleep_score"`
	RestingHR       *int     `json:"resting_hr"`
	StressAvg       *int     `json:"stress_avg"`
	BodyBatteryHigh *int     `json:"body_battery_high"`
	HRVMs           *int     `json:"hrv_ms"`
	// WeightKg comes from a smart scale or a manual Connect entry. It is the
	// denominator in the ruck load factor and in power-to-weight, so a stale
	// figure quietly skews both.
	WeightKg   *float64 `json:"weight_kg"`
	BodyFatPct *float64 `json:"body_fat_pct"`
	// What the day burned, resting included, and the part above resting.
	TotalKcal  *float64 `json:"total_kcal"`
	ActiveKcal *float64 `json:"active_kcal"`
}

type GarminClient struct {
	BaseURL string
	HTTP    *http.Client
}

func NewGarminClient(baseURL string) *GarminClient {
	return &GarminClient{
		BaseURL: baseURL,
		// A backfill drain can be slow; the nightly sync is not latency
		// sensitive, so a generous timeout beats a spurious failure.
		HTTP: &http.Client{Timeout: 5 * time.Minute},
	}
}

func (g *GarminClient) get(path string, out any) error {
	resp, err := g.HTTP.Get(g.BaseURL + path)
	if err != nil {
		return fmt.Errorf("reaching garmin service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var body map[string]any
		json.NewDecoder(resp.Body).Decode(&body)
		if d, ok := body["detail"]; ok {
			return fmt.Errorf("garmin service: %v", d)
		}
		return fmt.Errorf("garmin service returned %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Health reports service liveness. No user: this is the probe that answers
// "is the Garmin service up", independent of whether anyone is connected.
func (g *GarminClient) Health() (map[string]any, error) {
	var out map[string]any
	err := g.get("/health", &out)
	return out, err
}

// TokenStatus reports whether one user is connected to Garmin. Every call
// below carries a user id for the same reason: two accounts, two sessions, and
// mixing them would attribute one person's training to the other.
func (g *GarminClient) TokenStatus(userID int) (map[string]any, error) {
	var out map[string]any
	err := g.get(fmt.Sprintf("/health?user_id=%d", userID), &out)
	return out, err
}

func (g *GarminClient) Activities(userID, days, limit int) ([]GarminActivity, error) {
	var out struct {
		Activities []GarminActivity `json:"activities"`
	}
	err := g.get(fmt.Sprintf("/activities?user_id=%d&days=%d&limit=%d",
		userID, days, limit), &out)
	return out.Activities, err
}

func (g *GarminClient) Daily(userID, days int) ([]GarminDaily, error) {
	var out struct {
		Metrics []GarminDaily `json:"metrics"`
	}
	err := g.get(fmt.Sprintf("/daily?user_id=%d&days=%d", userID, days), &out)
	return out.Metrics, err
}

func (g *GarminClient) Status(userID int) (map[string]any, error) {
	var out map[string]any
	err := g.get(fmt.Sprintf("/status?user_id=%d", userID), &out)
	return out, err
}

func (g *GarminClient) Drain(userID, max int) ([]GarminActivity, bool, error) {
	var out struct {
		Activities []GarminActivity `json:"activities"`
		Running    bool             `json:"running"`
		Remaining  int              `json:"remaining_buffered"`
	}
	err := g.get(fmt.Sprintf("/backfill/drain?user_id=%d&max_items=%d",
		userID, max), &out)
	return out.Activities, out.Running || out.Remaining > 0, err
}

func (g *GarminClient) StartBackfill(userID, years int) error {
	resp, err := g.HTTP.Post(
		fmt.Sprintf("%s/backfill?user_id=%d&years=%d", g.BaseURL, userID, years),
		"application/json", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var body map[string]any
		json.NewDecoder(resp.Body).Decode(&body)
		return fmt.Errorf("backfill: %v", body["detail"])
	}
	return nil
}

// Import forwards a .fit / CSV / zip export to the service for parsing. This
// path needs no Garmin authentication, which is exactly why it exists.
func (g *GarminClient) Import(filename string, data []byte) ([]GarminActivity, map[string]int, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, nil, err
	}
	mw.Close()

	resp, err := g.HTTP.Post(g.BaseURL+"/import", mw.FormDataContentType(), &buf)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var e map[string]any
		json.NewDecoder(resp.Body).Decode(&e)
		return nil, nil, fmt.Errorf("%v", e["detail"])
	}
	var out struct {
		Activities []GarminActivity `json:"activities"`
		FitFiles   int              `json:"fit_files"`
		CSVRows    int              `json:"csv_rows"`
		Failed     int              `json:"failed"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, nil, err
	}
	return out.Activities, map[string]int{
		"fit_files": out.FitFiles, "csv_rows": out.CSVRows, "failed": out.Failed,
	}, nil
}

func (g *GarminClient) Login(userID int, email, password string) (map[string]any, error) {
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := g.HTTP.Post(
		fmt.Sprintf("%s/login?user_id=%d", g.BaseURL, userID),
		"application/json", bytesReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%v", out["detail"])
	}
	return out, nil
}

// SubmitMFA completes a login that is waiting on a verification code.
func (g *GarminClient) SubmitMFA(userID int, code string) (map[string]any, error) {
	body, _ := json.Marshal(map[string]string{"code": code})
	resp, err := g.HTTP.Post(
		fmt.Sprintf("%s/login/mfa?user_id=%d", g.BaseURL, userID),
		"application/json", bytesReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%v", out["detail"])
	}
	return out, nil
}

// Logout disconnects one user and deletes their stored tokens. The other
// user's session is untouched.
func (g *GarminClient) Logout(userID int) (map[string]any, error) {
	resp, err := g.HTTP.Post(
		fmt.Sprintf("%s/logout?user_id=%d", g.BaseURL, userID),
		"application/json", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%v", out["detail"])
	}
	return out, nil
}

// withLegs lists every race's legs after it, as activities of their own.
func withLegs(incoming []GarminActivity) []GarminActivity {
	out := make([]GarminActivity, 0, len(incoming))
	for _, ga := range incoming {
		out = append(out, ga)
		out = append(out, ga.Legs...)
	}
	return out
}

// archiveSplitRaces archives each race whose legs have just been stored, so
// its hours are not counted twice. The legs are what the load model can use:
// the whole is six hours of no sport in particular. It stays on record, and
// this happens only when a leg is new, so an athlete who brings the whole
// back and archives the legs instead keeps it that way. It says whether it
// archived any.
func archiveSplitRaces(acts []Activity, incoming []GarminActivity, had map[int64]bool) bool {
	split := map[int64]bool{}
	for _, ga := range incoming {
		for _, leg := range ga.Legs {
			if ga.GarminActivityID != 0 && !had[leg.GarminActivityID] {
				split[ga.GarminActivityID] = true
			}
		}
	}
	archived := false
	for i := range acts {
		if split[acts[i].GarminActivityID] && !acts[i].Archived {
			acts[i].Archived, archived = true, true
		}
	}
	return archived
}

// garminIDs is the set of Garmin ids already stored.
func garminIDs(acts []Activity) map[int64]bool {
	out := map[int64]bool{}
	for _, a := range acts {
		if a.GarminActivityID != 0 {
			out[a.GarminActivityID] = true
		}
	}
	return out
}

// ConvertActivity turns an ingested Garmin activity into the app's own, scoring
// it through the same load model everything else uses.
func ConvertActivity(ga GarminActivity, userID int, refs AthleteRefs) (Activity, error) {
	// Garmin returns local time without a zone; treating it as local is
	// correct, and forcing UTC would shift every session by hours.
	start, err := time.ParseInLocation("2006-01-02T15:04:05", ga.StartTime, time.Local)
	if err != nil {
		// Some endpoints return a space separator instead.
		start, err = time.ParseInLocation("2006-01-02 15:04:05", ga.StartTime, time.Local)
		if err != nil {
			// A .fit file holds the instant itself, with its zone.
			start, err = time.Parse(time.RFC3339, ga.StartTime)
		}
		if err != nil {
			return Activity{}, fmt.Errorf("unparseable start time %q: %w", ga.StartTime, err)
		}
	}

	a := Activity{
		UserID: userID, Sport: ga.Sport, SubSport: ga.SubSport,
		StartTime: start, DurationS: ga.DurationS,
		DistanceM: ga.DistanceM, ElevGainM: ga.ElevGainM,
		Name: ga.Name, Intensity: ga.Intensity, LinkSource: "none",
		// Carry the id here rather than leaving each caller to remember.
		//
		// This was set by the ingest handlers individually, and one path
		// missed it — so activities arrived with a zero id, wrote NULL, and
		// bypassed the unique index. Every nightly sync then re-inserted the
		// same sessions: a week-old activity ended up stored three times.
		//
		// It belongs on the conversion, which is the single point every path
		// goes through.
		GarminActivityID: ga.GarminActivityID,
	}
	if ga.AvgHR != nil {
		a.AvgHR = *ga.AvgHR
	}
	if ga.AvgPower != nil {
		a.AvgPower = *ga.AvgPower
	}
	if a.Intensity == "" {
		a.Intensity = "moderate"
	}

	for _, s := range ga.StrengthSets {
		a.StrengthSets = append(a.StrengthSets, StrengthSet{
			Exercise: s.Exercise, SetNum: s.SetNum, Reps: s.Reps,
			WeightKg: s.WeightKg, Source: "garmin",
		})
	}

	// Pack weight is never in Garmin's data, so loaded carries score unloaded
	// until the user sets it. That is why the field is editable.
	a.Vectors = ScoreVectors(a.Sport, a.Intensity, a.DurationS/60, 0, refs.WeightKg, a.ElevGainM)
	a.Contrib = ScoreContrib(a.Sport, a.Vectors)
	return a, nil
}

// MergeActivities inserts or updates by Garmin id, preserving anything the user
// has edited. A re-sync must never silently revert a correction.
func MergeActivities(existing []Activity, incoming []Activity, garminIDs map[int]int64) ([]Activity, int, int) {
	byGarminID := map[int64]int{}
	for i, a := range existing {
		if gid, ok := garminIDs[a.ID]; ok {
			byGarminID[gid] = i
		}
	}

	added, updated := 0, 0
	for _, in := range incoming {
		gid := garminIDs[in.ID]
		idx, exists := byGarminID[gid]
		if !exists || gid == 0 {
			existing = append(existing, in)
			added++
			continue
		}
		old := existing[idx]
		// Preserve user-owned fields: pack weight, edited sets, and any link
		// the user confirmed.
		in.ID = old.ID
		in.PackWeightK = old.PackWeightK
		in.PlannedSessionID = old.PlannedSessionID
		in.LinkSource = old.LinkSource
		in.LinkConfidence = old.LinkConfidence
		if hasUserEdits(old.StrengthSets) {
			in.StrengthSets = old.StrengthSets
		}
		existing[idx] = in
		updated++
	}
	return existing, added, updated
}

// sameActivity reports whether two activities hold the same data. The start
// instant is compared in UTC rounded to the microsecond (as Postgres stores it),
// since a stored activity comes back in local time and a fresh one may not.
func sameActivity(a, b Activity) bool {
	a.StartTime = a.StartTime.UTC().Round(time.Microsecond)
	b.StartTime = b.StartTime.UTC().Round(time.Microsecond)
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

func hasUserEdits(sets []StrengthSet) bool {
	for _, s := range sets {
		if s.Edited || s.Deleted || s.Source == "user" {
			return true
		}
	}
	return false
}

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

// --- hydration ---------------------------------------------------------
//
// Garmin's hydration log is additive: every write appends to the day's total,
// and there is no overwrite. Nothing here de-duplicates — the caller owns
// that, via fluid_intake.garmin_pushed_at.

// Hydration returns the day's total in ml as Garmin holds it.
//
// Read both to display and to reconcile before pushing: a write whose
// response was lost is otherwise indistinguishable from one that never
// happened, and guessing wrong either doubles a drink or drops it.
func (g *GarminClient) Hydration(userID int, date string) (float64, error) {
	var out struct {
		TotalML float64 `json:"total_ml"`
	}
	err := g.get(fmt.Sprintf("/hydration?user_id=%d&cdate=%s", userID, date), &out)
	return out.TotalML, err
}

// AddHydration appends to the hydration log. Positive adds, negative
// subtracts. timestamp is "YYYY-MM-DDThh:mm:ss" and decides the day.
func (g *GarminClient) AddHydration(userID int, ml float64, timestamp string,
	dryRun bool) (map[string]any, error) {

	body, _ := json.Marshal(map[string]any{
		"user_id": userID, "value_ml": ml,
		"timestamp": timestamp, "dry_run": dryRun,
	})
	resp, err := g.HTTP.Post(g.BaseURL+"/hydration", "application/json",
		bytesReader(body))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("%v", out["detail"])
	}
	return out, nil
}
