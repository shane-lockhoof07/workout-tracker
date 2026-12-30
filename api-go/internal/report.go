package internal

import (
	"fmt"
	"net/http"
	"slices"
	"time"
)

// The weekly report: how last week went, the athlete's health against their
// own normal, and how each planned event is coming along. It is worked out when
// it is opened; on Sunday morning a notification (notify.go) says it is ready.

const (
	reportHour = 9 // on Sunday, after that morning's sync and assessment
	// What a week's training, and its health, are compared with.
	usualWeeks, usualDays = 4, 56
)

type WeeklyReport struct {
	WeekStart string `json:"week_start"`
	WeekEnd   string `json:"week_end"`
	Summary   string `json:"summary"` // also what the notification says
	Minutes   int    `json:"minutes"`
	// UsualMinutes is the average of the four weeks before.
	UsualMinutes   int            `json:"usual_minutes"`
	MinutesBySport map[string]int `json:"minutes_by_sport"`
	// Plan is nil when nothing was planned for the week. Unrecorded is how many
	// of its sessions are neither done nor marked missed yet: Saturday's, on
	// Sunday morning (missedAfterDays).
	Plan       *Compliance      `json:"plan"`
	Unrecorded int              `json:"unrecorded"`
	Health     []ReportHealth   `json:"health"`
	Events     []EventReadiness `json:"events"`
}

// ReportHealth is one measure's average over the week, and usually.
type ReportHealth struct {
	Key   string  `json:"key"` // the DailyMetric field
	Avg   float64 `json:"avg"`
	Usual float64 `json:"usual"` // 0: no readings
}

var reportHealth = []struct {
	key string
	get func(DailyMetric) float64
}{
	{"hrv_ms", func(m DailyMetric) float64 { return float64(m.HRVMs) }},
	{"resting_hr", func(m DailyMetric) float64 { return float64(m.RestingHR) }},
	{"sleep_h", func(m DailyMetric) float64 { return m.SleepH }},
	{"stress_avg", func(m DailyMetric) float64 { return float64(m.StressAvg) }},
	{"weight_kg", func(m DailyMetric) float64 { return m.WeightKg }},
}

// meanMetric skips days without a reading, which are stored as 0.
func meanMetric(metrics []DailyMetric, from, to string, get func(DailyMetric) float64) float64 {
	sum, n := 0.0, 0.0
	for _, m := range metrics {
		if v := get(m); v > 0 && m.Date >= from && m.Date <= to {
			sum, n = sum+v, n+1
		}
	}
	return round1(sum / max(n, 1))
}

// weeklyReport is on the last week that has closed where the athlete is.
func (a *API) weeklyReport(u User, now time.Time) WeeklyReport {
	start, _ := WeekBounds(now.In(userZone(u)))
	from := start.AddDate(0, 0, -7).Format("2006-01-02")
	to := addDays(from, 6)
	acts := a.activitiesLive(u.ID)
	trained := func(from, to string, plan []PlannedSession) Compliance { // with no plan, everything done is Unplanned
		return ComputeCompliance(from, plan, slices.DeleteFunc(slices.Clone(acts), func(x Activity) bool {
			d := LocalDate(x.StartTime)
			return d < from || d > to
		}))
	}
	week := trained(from, to, nil)
	r := WeeklyReport{WeekStart: from, WeekEnd: to, Minutes: week.ActualMinutes, MinutesBySport: week.MinutesBySport,
		UsualMinutes: trained(addDays(from, -7*usualWeeks), addDays(from, -1), nil).ActualMinutes / usualWeeks,
		Health:       []ReportHealth{}, Events: readinessOrEmpty(a.readinessFor(u.ID))}
	metrics := a.S.Metrics(u.ID)
	for _, h := range reportHealth {
		if avg := meanMetric(metrics, from, to, h.get); avg > 0 {
			r.Health = append(r.Health, ReportHealth{h.key, avg,
				meanMetric(metrics, addDays(from, -usualDays), addDays(from, -1), h.get)})
		}
	}
	// Not complianceFor: it leaves out what is still "planned", and a skipped
	// long run on Saturday would read as a week with every key session done.
	var plan []PlannedSession
	for _, s := range a.sessionsLive(u.ID) {
		if d := s.ComplianceDate(); d >= from && d <= to {
			plan = append(plan, s)
			if s.Status == "planned" {
				r.Unrecorded++
			}
		}
	}
	if len(plan) > 0 {
		c := trained(from, to, plan)
		r.Plan = &c
	}
	r.Summary = reportSummary(r, week.Unplanned)
	return r
}

// reportSummary leaves health out: as a notification it is on the lock screen.
func reportSummary(r WeeklyReport, workouts int) string {
	s := "No training was recorded last week"
	if workouts > 0 {
		s = fmt.Sprintf("You trained %dh %02dm last week (%s)", r.Minutes/60, r.Minutes%60, count(workouts, "workout"))
	}
	if p := r.Plan; p != nil {
		s += fmt.Sprintf(", with %d of %s done", p.Completed+p.Modified+p.Substituted, count(p.Planned, "planned session"))
	}
	return s + "."
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// userZone is the athlete's time zone, or the server's if theirs is unknown.
func userZone(u User) *time.Location {
	if loc, err := time.LoadLocation(u.Timezone); err == nil && u.Timezone != "" {
		return loc
	}
	return time.Local
}

// SendReport tells the athlete's phone their report is ready, if it is Sunday
// from nine on where they are, and says whether it did. The rest of the day
// counts, once an hour, for a server that was off at nine or ntfy not answering.
func (a *API) SendReport(u User, now time.Time) (bool, error) {
	t := now.In(userZone(u))
	if t.Weekday() != time.Sunday || t.Hour() < reportHour || t.Minute() >= 15 || !a.canNotify() {
		return false, nil
	}
	week := t.AddDate(0, 0, -7).Format("2006-01-02")
	topic, err := a.Notify.Store.NotifyTopic(u.ID)
	if err != nil || topic == nil || topic.ReportedWeek == week {
		return false, err
	}
	if err := a.notify(u.ID, topic, "Your weekly report is ready"); err != nil {
		return false, err
	}
	return true, a.Notify.Store.MarkReported(u.ID, week)
}

// reportLoop wakes on the quarter hour, apart from the main loop: that one
// ticks from whenever the server started and can spend minutes in a sync.
func (s *Scheduler) reportLoop() {
	failed, unreminded := map[int]string{}, map[int]string{}
	for {
		time.Sleep(time.Until(time.Now().Truncate(15 * time.Minute).Add(15 * time.Minute)))
		for _, u := range s.api.S.Users() {
			failed[u.ID] = s.runReport(u, time.Now(), failed[u.ID])
			unreminded[u.ID] = s.runReminder(u, time.Now(), unreminded[u.ID])
			s.runDiaryReminder(u, time.Now())
		}
	}
}

// runReport returns what went wrong. The same failure as last time is not
// recorded again: a day of retries would push everything else out of the history.
func (s *Scheduler) runReport(u User, now time.Time, last string) (failure string) {
	return s.runNotification("weekly_report", s.api.SendReport, u, now, last)
}

// runReminder is the same for maintenance that has come due.
func (s *Scheduler) runReminder(u User, now time.Time, last string) (failure string) {
	return s.runNotification("maintenance_reminder", s.api.RemindMaintenance, u, now, last)
}

func (s *Scheduler) runNotification(job string, send func(User, time.Time) (bool, error), u User, now time.Time, last string) (failure string) {
	run, sent := JobRun{Job: job, UserID: u.ID, StartedAt: now, Detail: "notification"}, false
	defer func() {
		if rec := recover(); rec != nil {
			run.Err = fmt.Sprintf("panic: %v", rec)
		}
		if run.FinishedAt, run.OK = time.Now(), run.Err == ""; sent || !run.OK && run.Err != last {
			s.record(run)
		}
		failure = run.Err
	}()
	sent, err := send(u, run.StartedAt)
	if err != nil {
		run.Err = err.Error()
	}
	return
}

func (a *API) report(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.weeklyReport(a.userByID(userID(r)), a.S.Now()))
}
