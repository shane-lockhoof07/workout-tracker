package internal

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Looking after equipment: a job to do every so many miles, sessions, hours or
// days, such as cleaning a bike chain or treating swim goggles. Use is added up
// from the activities since the job was last done, and never kept as a counter:
// a late sync, an archived duplicate or an undo is then right by itself.

const (
	measureDistance = "distance" // metres
	measureSessions = "sessions"
	measureTime     = "time" // seconds
	measureDays     = "days"

	statusOK, statusSoon, statusDue = "ok", "soon", "due"
	// soonShare is how much of the interval is used when a job is nearly due.
	soonShare = 0.8

	maxMaintenanceName, maxMaintenanceNotes = 80, 500
)

// maxEvery is the longest interval worth accepting, by measure.
var maxEvery = map[string]float64{
	measureDistance: 100_000 * 1000, measureSessions: 10_000, measureTime: 100_000 * 3600, measureDays: 3650,
}

// maintenanceSports are the sports a job can count; "" is all of them.
var maintenanceSports = []string{"", "run", "bike", "swim", "ruck", "strength", "hike", "walk", "hunt", "other"}

// MaintenanceItem is one job and how often it is due.
type MaintenanceItem struct {
	ID      int     `json:"id"`
	Name    string  `json:"name"`
	Notes   string  `json:"notes"`
	Measure string  `json:"measure"`
	Every   float64 `json:"every"` // metres, sessions, seconds or days
	// GearID counts only what Garmin says that gear was used on. Without it
	// Sport counts, and without either every activity does.
	Sport  string `json:"sport"`
	GearID string `json:"gear_id"`
	// Indoor counts trainer rides as well. Only for a sport: gear knows its own.
	Indoor bool `json:"indoor"`

	Since      time.Time  `json:"-"` // where counting starts until it is first done
	NotifiedAt *time.Time `json:"-"`
}

// MaintenanceDone is one time a job was done.
type MaintenanceDone struct {
	ID     int
	ItemID int
	At     time.Time
	Used   float64 // since the time before
}

// Gear is a piece of equipment in the athlete's Garmin account.
type Gear struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // Bike, Shoes, Other: Garmin's word
	Retired bool   `json:"retired"`
	// Activities are the Garmin ids it was used on. Nil from the sync means
	// they were not asked for, and the ones stored stay.
	Activities []int64 `json:"activities"`
}

type MaintenanceStore interface {
	MaintenanceItems(uid int) ([]MaintenanceItem, error)
	SaveMaintenanceItem(uid int, m MaintenanceItem) error
	DeleteMaintenanceItem(uid, id int) error // with its history
	// MaintenanceHistory is newest first.
	MaintenanceHistory(uid int) ([]MaintenanceDone, error)
	AddMaintenanceDone(uid int, d MaintenanceDone) error
	DeleteMaintenanceDone(uid, id int) error
	// MarkMaintenanceNotified with nil lets it notify again.
	MarkMaintenanceNotified(uid, id int, at *time.Time) error
	Gear(uid int) ([]Gear, error)
	// SaveGear replaces what is known: gear not listed is gone.
	SaveGear(uid int, gear []Gear) error
}

// MaintenanceView is a job as the page shows it.
type MaintenanceView struct {
	MaintenanceItem
	GearName string `json:"gear_name,omitempty"`
	// GearMissing: it counts gear that Garmin no longer lists, so nothing.
	GearMissing bool    `json:"gear_missing,omitempty"`
	Used        float64 `json:"used"`
	Percent     int     `json:"percent"`
	Status      string  `json:"status"` // ok | soon | due
	Progress    string  `json:"progress"`
	// LastDone is a date, or "" when it has not been done since it was added.
	LastDone string                `json:"last_done"`
	Since    string                `json:"since"`
	History  []MaintenanceDoneView `json:"history"`
}

type MaintenanceDoneView struct {
	Date string `json:"date"`
	Used string `json:"used"`
}

// check returns what is wrong with a job, naming the field, or "".
func (m *MaintenanceItem) check() string {
	m.Name, m.Notes = strings.TrimSpace(m.Name), strings.TrimSpace(m.Notes)
	most, ok := maxEvery[m.Measure]
	switch {
	case m.Name == "":
		return "name: give it a name"
	case utf8.RuneCountInString(m.Name) > maxMaintenanceName:
		return fmt.Sprintf("name: at most %d characters", maxMaintenanceName)
	case utf8.RuneCountInString(m.Notes) > maxMaintenanceNotes:
		return fmt.Sprintf("notes: at most %d characters", maxMaintenanceNotes)
	case !ok:
		return "measure: must be distance, sessions, time or days"
	case !(m.Every > 0) || m.Every > most: // NaN fails too
		return "every: must be more than 0, and not longer than a lifetime of use"
	case (m.Measure == measureSessions || m.Measure == measureDays) && m.Every != math.Trunc(m.Every):
		return "every: must be a whole number of " + m.Measure
	case !slices.Contains(maintenanceSports, m.Sport):
		return "sport: not one the app knows"
	}
	if m.Measure == measureDays {
		m.Sport, m.GearID = "", "" // the calendar counts for everything
	}
	if m.GearID != "" {
		// Garmin says which rides used it: the athlete's own bike on a trainer
		// is one, and a gym's bike is not.
		m.Sport, m.Indoor = "", true
	}
	return ""
}

// use adds up what has counted towards a job since a moment. A session counts
// when it started afterwards, so a ride before cleaning the chain does not,
// even when it syncs later.
func (m MaintenanceItem) use(acts []Activity, gear map[int64]bool, since, now time.Time) float64 {
	if m.Measure == measureDays {
		return float64(max(0, daysBetween(LocalDate(since), LocalDate(now))))
	}
	sum := 0.0
	for _, a := range acts {
		if !a.StartTime.After(since) || !m.Indoor && isTrainerRide(a) ||
			m.GearID != "" && !gear[a.GarminActivityID] || m.Sport != "" && a.Sport != m.Sport {
			continue
		}
		switch m.Measure {
		case measureDistance:
			sum += a.DistanceM
		case measureTime:
			sum += float64(a.DurationS)
		default:
			sum++
		}
	}
	return sum
}

// amount is a quantity in the athlete's units, and the unit.
func maintenanceAmount(measure, units string, v float64) (string, string) {
	unit := measure
	switch measure {
	case measureDistance:
		if v, unit = MetresToMiles(v), "mi"; units == "metric" {
			v, unit = v*metresPerMile/1000, "km"
		}
	case measureTime:
		v, unit = v/3600, "hours"
	}
	if v < 10 {
		v = round1(v)
	} else {
		v = math.Round(v)
	}
	return strconv.FormatFloat(v, 'f', -1, 64), unit
}

// maintenanceViews works out where every job stands, the most pressing first.
func maintenanceViews(items []MaintenanceItem, history []MaintenanceDone, gear []Gear, acts []Activity, units string, now time.Time) []MaintenanceView {
	out := []MaintenanceView{}
	for _, m := range items {
		v := MaintenanceView{MaintenanceItem: m, History: []MaintenanceDoneView{}}
		since := m.Since
		for _, d := range history {
			if d.ItemID != m.ID {
				continue
			}
			if v.LastDone == "" {
				since, v.LastDone = d.At, LocalDate(d.At)
			}
			n, unit := maintenanceAmount(m.Measure, units, d.Used)
			if n == "1" {
				unit = strings.TrimSuffix(unit, "s")
			}
			v.History = append(v.History, MaintenanceDoneView{Date: LocalDate(d.At), Used: n + " " + unit})
		}
		v.Since = LocalDate(since)

		used := map[int64]bool{}
		if m.GearID != "" {
			v.GearMissing = true
			for _, g := range gear {
				if g.ID == m.GearID {
					v.GearName, v.GearMissing = g.Name, false
					for _, id := range g.Activities {
						used[id] = id != 0 // 0 is an activity Garmin gave no id
					}
				}
			}
		}
		v.Used = m.use(acts, used, since, now)
		v.Percent = int(v.Used / m.Every * 100)
		// Miles come back from metres a hair off, and 150 of 150 is due.
		switch share := v.Used/m.Every + 1e-9; {
		case share >= 1:
			v.Status = statusDue
		case share >= soonShare:
			v.Status = statusSoon
		default:
			v.Status = statusOK
		}
		n, _ := maintenanceAmount(m.Measure, units, v.Used)
		of, unit := maintenanceAmount(m.Measure, units, m.Every)
		if n == of && v.Status != statusDue { // 149.8 is not 150 yet
			n = "almost " + n
		}
		if of == "1" {
			unit = strings.TrimSuffix(unit, "s")
		}
		v.Progress = n + " of " + of + " " + unit
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b MaintenanceView) int { return b.Percent - a.Percent })
	return out
}

// maintenanceFor reads and works out an athlete's jobs.
func (a *API) maintenanceFor(uid int) ([]MaintenanceView, []Gear, error) {
	items, err := a.Maintenance.MaintenanceItems(uid)
	if err != nil {
		return nil, nil, err
	}
	history, err := a.Maintenance.MaintenanceHistory(uid)
	if err != nil {
		return nil, nil, err
	}
	gear, err := a.Maintenance.Gear(uid)
	if err != nil {
		return nil, nil, err
	}
	return maintenanceViews(items, history, gear, a.activitiesBrief(uid), a.userByID(uid).Units, a.S.Now()), gear, nil
}

// Gear asks Garmin for the athlete's gear and what it was used on.
func (g *GarminClient) Gear(userID int) ([]Gear, error) {
	var out struct {
		Gear []Gear `json:"gear"`
	}
	err := g.get(fmt.Sprintf("/gear?user_id=%d", userID), &out)
	return out.Gear, err
}

// gearEvery is how often gear is read again when nothing new was recorded: it
// can be put on an old ride in Garmin Connect at any time.
const gearEvery = 6 * time.Hour

// syncGear reads gear after a sync. It is a request for each piece, so not
// every hour.
func (a *API) syncGear(uid int, added bool) error {
	if a.Maintenance == nil {
		return nil
	}
	if at, ok := a.gearRead.Load(uid); ok && !added && time.Since(at.(time.Time)) < gearEvery {
		return nil
	}
	gear, err := a.Garmin.Gear(uid)
	if err != nil {
		return err
	}
	if err := a.Maintenance.SaveGear(uid, gear); err != nil {
		return err
	}
	a.gearRead.Store(uid, time.Now())
	return nil
}

const (
	// Reminders wait for the day: nobody cleans a chain at four in the morning.
	remindFrom, remindUntil = 8, 21
)

// RemindMaintenance tells the athlete's phone about jobs that have come due,
// once each, and says whether it did.
func (a *API) RemindMaintenance(u User, now time.Time) (bool, error) {
	if h := now.In(userZone(u)).Hour(); h < remindFrom || h >= remindUntil || a.Maintenance == nil || !a.canNotify() {
		return false, nil
	}
	topic, err := a.Notify.Store.NotifyTopic(u.ID)
	if err != nil || topic == nil {
		return false, err
	}
	views, _, err := a.maintenanceFor(u.ID)
	if err != nil {
		return false, err
	}
	var due []int
	for _, v := range views {
		switch {
		case v.Status == statusDue && v.NotifiedAt == nil:
			due = append(due, v.ID)
		case v.Status != statusDue && v.NotifiedAt != nil:
			if err := a.Maintenance.MarkMaintenanceNotified(u.ID, v.ID, nil); err != nil {
				return false, err
			}
		}
	}
	if len(due) == 0 {
		return false, nil
	}
	// The link kept is the report's. What is due stays out of the message, as
	// anything the athlete wrote does (notify.go).
	t := *topic
	if base, query, ok := strings.Cut(t.Link, "/report"); ok {
		t.Link = base + "/maintenance" + query
	}
	verb := "are"
	if len(due) == 1 {
		verb = "is"
	}
	if err := a.notify(u.ID, &t, count(len(due), "maintenance job")+" "+verb+" due"); err != nil {
		return false, err
	}
	for _, id := range due {
		if err := a.Maintenance.MarkMaintenanceNotified(u.ID, id, &now); err != nil {
			return true, err
		}
	}
	return true, nil
}

// MemMaintenance is the demo's, lost on exit.
type MemMaintenance struct {
	mu    sync.Mutex
	items map[int][]MaintenanceItem
	done  map[int][]MaintenanceDone
	gear  map[int][]Gear
}

func NewMemMaintenance() *MemMaintenance {
	return &MemMaintenance{items: map[int][]MaintenanceItem{}, done: map[int][]MaintenanceDone{}, gear: map[int][]Gear{}}
}

func (s *MemMaintenance) MaintenanceItems(uid int) ([]MaintenanceItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items[uid]), nil
}

func (s *MemMaintenance) SaveMaintenanceItem(uid int, m MaintenanceItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.items[uid], func(x MaintenanceItem) bool { return x.ID == m.ID }); i >= 0 {
		s.items[uid][i] = m
	} else {
		s.items[uid] = append(s.items[uid], m)
	}
	return nil
}

func (s *MemMaintenance) DeleteMaintenanceItem(uid, id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[uid] = slices.DeleteFunc(s.items[uid], func(m MaintenanceItem) bool { return m.ID == id })
	s.done[uid] = slices.DeleteFunc(s.done[uid], func(d MaintenanceDone) bool { return d.ItemID == id })
	return nil
}

func (s *MemMaintenance) MaintenanceHistory(uid int) ([]MaintenanceDone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.done[uid])
	slices.SortFunc(out, func(a, b MaintenanceDone) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return b.ID - a.ID
	})
	return out, nil
}

func (s *MemMaintenance) AddMaintenanceDone(uid int, d MaintenanceDone) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done[uid] = append(s.done[uid], d)
	return nil
}

func (s *MemMaintenance) DeleteMaintenanceDone(uid, id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done[uid] = slices.DeleteFunc(s.done[uid], func(d MaintenanceDone) bool { return d.ID == id })
	return nil
}

func (s *MemMaintenance) MarkMaintenanceNotified(uid, id int, at *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items[uid] {
		if s.items[uid][i].ID == id {
			s.items[uid][i].NotifiedAt = at
		}
	}
	return nil
}

func (s *MemMaintenance) Gear(uid int) ([]Gear, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.gear[uid]), nil
}

func (s *MemMaintenance) SaveGear(uid int, gear []Gear) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	gear = slices.Clone(gear)
	for i := range gear {
		for _, old := range s.gear[uid] {
			if gear[i].Activities == nil && old.ID == gear[i].ID {
				gear[i].Activities = old.Activities
			}
		}
	}
	s.gear[uid] = gear
	return nil
}
