package internal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Body weight from a Withings scale.
//
// service-garmin holds the sign-in and talks to Withings
// (service-garmin/app/withings.py). Here the weights are merged into the daily
// metrics, exactly as Garmin's are, and from there reach the weight test and
// the numbers that depend on it.

// withingsFirstDays is how much history is read when a scale is connected.
const withingsFirstDays = 365

func (g *GarminClient) withings(method, path string, uid int, query url.Values, body, out any) error {
	return g.service(method, "withings/"+path, uid, query, body, out)
}

// service calls one of the sign-ins service-garmin holds besides Garmin's.
func (g *GarminClient) service(method, path string, uid int, query url.Values, body, out any) error {
	if query == nil {
		query = url.Values{}
	}
	query.Set("user_id", strconv.Itoa(uid))
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, g.BaseURL+"/"+path+"?"+query.Encode(), strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("the sync service is not answering")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Detail any `json:"detail"`
		}
		json.NewDecoder(resp.Body).Decode(&e)
		if s, ok := e.Detail.(string); ok {
			return fmt.Errorf("%s", s)
		}
		return fmt.Errorf("the sync service answered %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// syncWithings merges the scale's last days into the daily metrics. Someone
// who has not connected a scale has none, which is not an error.
func (a *API) syncWithings(uid, days int) (int, error) {
	if a.Garmin == nil {
		return 0, nil
	}
	var st struct{ Configured, Connected bool }
	if err := a.Garmin.withings("GET", "status", uid, nil, nil, &st); err != nil || !st.Connected {
		return 0, err
	}
	var out struct {
		Metrics []GarminDaily `json:"metrics"`
	}
	if err := a.Garmin.withings("GET", "weights", uid, url.Values{"days": {strconv.Itoa(days)}}, nil, &out); err != nil {
		return 0, err
	}
	if len(out.Metrics) == 0 {
		return 0, nil
	}
	return a.mergeDaily(uid, out.Metrics), nil
}

// runWithings is the scheduled read. Recorded when it fails: a scale that
// quietly stops is otherwise only noticed weeks later.
func (s *Scheduler) runWithings(uid, days int) {
	started := time.Now()
	if _, err := s.api.syncWithings(uid, days); err != nil {
		s.record(JobRun{Job: "withings_sync", UserID: uid, StartedAt: started, FinishedAt: time.Now(), Err: err.Error()})
	}
}

func (a *API) withingsReady(w http.ResponseWriter) bool {
	if a.Garmin == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Withings is not set up on the server"})
		return false
	}
	return true
}

func (a *API) withingsStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"configured": false}
	if a.Garmin != nil {
		if err := a.Garmin.withings("GET", "status", userID(r), nil, nil, &out); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
	}
	if out["connected"] == true {
		last := DailyMetric{}
		for _, m := range a.S.Metrics(userID(r)) {
			if m.WeightKg > 0 && m.Date > last.Date {
				last = m
			}
		}
		if last.Date != "" {
			out["last_date"], out["last_weight_kg"] = last.Date, last.WeightKg
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// withingsStart gives the address of Withings' consent page.
func (a *API) withingsStart(w http.ResponseWriter, r *http.Request) {
	if !a.withingsReady(w) {
		return
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := a.Garmin.withings("POST", "start", userID(r), nil, nil, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// withingsCallback is the address registered with Withings. Public, because
// Withings checks that it answers, and it does nothing but hand the browser
// its own code back inside the app. The app then finishes with an ordinary
// signed-in request, so the sign-in rules hold as everywhere else.
func (a *API) withingsCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back := url.Values{}
	switch {
	case q.Get("code") != "" && q.Get("state") != "":
		back.Set("withings_code", q.Get("code"))
		back.Set("withings_state", q.Get("state"))
	case q.Get("error") != "":
		back.Set("withings_error", "1")
	default: // Withings checking the address
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	http.Redirect(w, r, a.Auth.CookiePath+"account?"+back.Encode(), http.StatusSeeOther)
}

func (a *API) withingsFinish(w http.ResponseWriter, r *http.Request) {
	if !a.withingsReady(w) {
		return
	}
	var in struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Code == "" || in.State == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	uid := userID(r)
	var out map[string]any
	err := a.Garmin.withings("POST", "finish", uid, nil, in, &out)
	a.audit(r, "withings.connect", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	a.withingsRead(w, uid, withingsFirstDays)
}

func (a *API) withingsSync(w http.ResponseWriter, r *http.Request) {
	if a.withingsReady(w) {
		a.withingsRead(w, userID(r), 30)
	}
}

func (a *API) withingsRead(w http.ResponseWriter, uid, days int) {
	n, err := a.syncWithings(uid, days)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"days": n})
}

func (a *API) withingsDisconnect(w http.ResponseWriter, r *http.Request) {
	if !a.withingsReady(w) {
		return
	}
	uid := userID(r)
	var out map[string]any
	err := a.Garmin.withings("POST", "disconnect", uid, nil, nil, &out)
	a.audit(r, "withings.disconnect", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, out)
}
