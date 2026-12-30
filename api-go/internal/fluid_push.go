package internal

import (
	"fmt"
	"log"
	"sort"
	"time"
)

// Pushing coaster water to Garmin.
//
// Garmin's hydration log is strictly additive: every write appends to the
// day's total and there is no overwrite, so a duplicate inflates the day
// permanently and the only remedy is a compensating negative. Three things
// follow from that, and they are the whole design here:
//
//   - a row is marked pushed only after Garmin confirms, so a crash retries
//     rather than loses;
//   - before writing, the day's total is read and kept with the drink, and a
//     retry compares against it. A write whose response was lost is
//     otherwise indistinguishable from one that never happened, and guessing
//     wrong either doubles a drink or drops it;
//   - the push never runs from an HTTP handler. The coaster holds up to 20
//     sessions in NVS and dumps them in one burst when WiFi returns, which
//     would be 20 sequential calls against an API that rate-limits.

// PushResult reports one user's push pass.
type PushResult struct {
	UserID int `json:"user_id"`
	// Pushed counts rows written to Garmin on this pass.
	Pushed int `json:"pushed"`
	// Reconciled counts rows Garmin already had — a previous write whose
	// response was lost. Marked without writing again.
	Reconciled int     `json:"reconciled"`
	Pending    int     `json:"pending"`
	TotalML    float64 `json:"total_ml"`
	Err        string  `json:"error,omitempty"`
	DryRun     bool    `json:"dry_run,omitempty"`
}

// pushToleranceML is how far Garmin's total may sit from ours before the
// difference is treated as a real gap rather than rounding.
//
// Garmin stores whole millilitres and we round to one decimal, so exact
// equality would spuriously fail. A litre would hide a genuinely missing
// drink; a few ml hides nothing that matters.
const pushToleranceML = 5.0

// PushHydration writes one user's pending coaster water to Garmin.
//
// dryRun reports what would be sent and touches nothing — worth having for a
// log with no undo.
func (a *API) PushHydration(uid int, dryRun bool) PushResult {
	res := PushResult{UserID: uid, DryRun: dryRun}
	if a.Garmin == nil {
		res.Err = "no Garmin service is configured"
		return res
	}

	a.hydrationMu.Lock()
	defer a.hydrationMu.Unlock()

	pending := a.S.PendingGarminPush(uid)
	res.Pending = len(pending)
	var removals []DrinkRemoval
	for _, r := range a.S.DrinkRemovals(uid, "1970-01-01") {
		if r.RemovedAt == "" {
			removals = append(removals, r)
		}
	}
	if len(pending)+len(removals) == 0 {
		return res
	}

	// Group by the day each drink belongs to. Reconciliation is per day
	// because that is the only granularity Garmin reports back.
	days := map[string]*hydrationDay{}
	var dates []string
	day := func(date string) *hydrationDay {
		if days[date] == nil {
			days[date] = &hydrationDay{uid: uid, date: date, dryRun: dryRun, res: &res}
			dates = append(dates, date)
		}
		return days[date]
	}
	for _, f := range pending {
		d := day(f.LocalDate)
		d.rows = append(d.rows, f)
	}
	for _, r := range removals {
		d := day(r.LocalDate)
		d.removals = append(d.removals, r)
	}

	for _, date := range dates {
		d := days[date]
		// What Garmin holds for this day, from us and from everywhere else.
		total, err := a.Garmin.Hydration(uid, date)
		if err != nil {
			// Without the read-back there is no safe way to write: pushing
			// blind is how a lost response becomes a doubled day. Leave the
			// rows pending and try again next tick.
			res.Err = fmt.Sprintf("reading %s: %v", date, err)
			log.Printf("hydration push: user %d cannot read %s, skipping: %v",
				uid, date, err)
			continue
		}
		d.total = total

		// A write whose answer was lost is recognised by the day's total, so
		// it must be settled before anything else changes that total. Each
		// step stops at its first failure and holds up the other, so a day
		// never has more than one such write.
		sort.SliceStable(d.rows, func(i, j int) bool {
			return d.rows[i].GarminBeforeML != nil && d.rows[j].GarminBeforeML == nil
		})
		sort.SliceStable(d.removals, func(i, j int) bool {
			return d.removals[i].BeforeML != nil && d.removals[j].BeforeML == nil
		})
		if len(d.removals) > 0 && d.removals[0].BeforeML != nil {
			_ = a.takeOut(d) && a.putIn(d)
		} else {
			_ = a.putIn(d) && a.takeOut(d)
		}

		// Refresh the snapshot for the day we just changed, so the page shows
		// Garmin's own number rather than our arithmetic on it.
		if !dryRun {
			a.refreshHydrationSnapshot(uid, date)
		}
	}

	return res
}

// hydrationDay is one day's work in a push.
type hydrationDay struct {
	uid      int
	date     string
	dryRun   bool
	total    float64 // what Garmin holds, kept up as we write
	rows     []FluidIntake
	removals []DrinkRemoval
	res      *PushResult
}

func (d *hydrationDay) fail(what, session string, err error) bool {
	d.res.Err = fmt.Sprintf("%s %s: %v", what, session, err)
	log.Printf("hydration push: user %d %s", d.uid, d.res.Err)
	return false
}

// putIn sends a day's pending drinks. False if one failed: the next one's
// reconciliation would compare against a total that failure left uncertain.
func (a *API) putIn(d *hydrationDay) bool {
	for _, f := range d.rows {
		// A drink sent before whose total has since grown by at least its
		// volume landed, and only the response was lost. Mark it rather
		// than sending again. One never sent is always new, however much
		// water Garmin holds from elsewhere.
		if f.GarminBeforeML != nil && d.total >= *f.GarminBeforeML+f.VolumeML-pushToleranceML {
			if !d.dryRun {
				a.S.MarkGarminPushed(f.ID, a.S.Now().Format(time.RFC3339))
			}
			d.res.Reconciled++
			log.Printf("hydration push: user %d session %s already in Garmin "+
				"(%.0f ml on %s) — marking without rewriting",
				d.uid, f.SessionID, f.VolumeML, d.date)
			continue
		}

		// ended_at is stored with a zone; Garmin wants a local wall-clock
		// stamp and files the entry under that timestamp's own date.
		ts := f.EndedAt
		if t, perr := time.Parse(time.RFC3339, f.EndedAt); perr == nil {
			ts = t.In(time.Local).Format("2006-01-02T15:04:05")
		}

		if !d.dryRun {
			if err := a.S.SetGarminBefore(f.ID, d.total); err != nil {
				// Without this a lost response could not be recognised.
				return d.fail("preparing", f.SessionID, err)
			}
		}
		if _, err := a.Garmin.AddHydration(d.uid, f.VolumeML, ts, d.dryRun); err != nil {
			return d.fail("pushing", f.SessionID, err)
		}
		if !d.dryRun {
			a.S.MarkGarminPushed(f.ID, a.S.Now().Format(time.RFC3339))
		}
		d.total += f.VolumeML
		d.res.Pushed++
		d.res.TotalML += f.VolumeML
	}
	return true
}

// takeOut takes a day's deleted drinks out of Garmin, by adding the same
// amount below zero: its log has no delete. False if one failed.
func (a *API) takeOut(d *hydrationDay) bool {
	if d.dryRun {
		return true
	}
	for _, r := range d.removals {
		// Never below nothing: the water may have been lowered in Garmin too.
		ml := min(r.VolumeML, d.total)
		landed := r.BeforeML != nil &&
			d.total <= *r.BeforeML-min(r.VolumeML, *r.BeforeML)+pushToleranceML
		if !landed && ml > 0 {
			if err := a.S.SetRemovalBefore(d.uid, r.SessionID, d.total); err != nil {
				return d.fail("preparing to remove", r.SessionID, err)
			}
			// Noon files it under the right day.
			if _, err := a.Garmin.AddHydration(d.uid, -ml, d.date+"T12:00:00", false); err != nil {
				return d.fail("removing", r.SessionID, err)
			}
			d.total -= ml
			log.Printf("hydration push: user %d removed %.0f ml on %s", d.uid, ml, d.date)
		}
		a.S.MarkRemoved(d.uid, r.SessionID, a.S.Now().Format(time.RFC3339))
	}
	return true
}

// syncHydration reads Garmin's water for the last `fresh` days, and for any of
// the last `fill` days never read before. Water logged on the watch or in
// Garmin Connect reaches the app only this way.
func (a *API) syncHydration(uid, fresh, fill int) {
	now := a.S.Now()
	known := a.S.GarminHydration(uid, now.AddDate(0, 0, -max(fresh, fill)).Format("2006-01-02"))
	for i := 0; i < max(fresh, fill); i++ {
		date := now.AddDate(0, 0, -i).Format("2006-01-02")
		if _, have := known[date]; have && i >= fresh {
			continue
		}
		// One failure means Garmin is not answering: stop rather than ask
		// for every other day too.
		if !a.refreshHydrationSnapshot(uid, date) {
			return
		}
	}
}

// refreshHydrationSnapshot reads one day's total from Garmin and stores it.
//
// Best-effort: the snapshot is a display convenience, and failing to refresh
// it must not fail the push that succeeded.
func (a *API) refreshHydrationSnapshot(uid int, date string) bool {
	if a.Garmin == nil {
		return false
	}
	total, err := a.Garmin.Hydration(uid, date)
	if err != nil {
		log.Printf("hydration snapshot: user %d %s: %v", uid, date, err)
		return false
	}
	a.S.SaveGarminHydration(uid, date, total, a.S.Now().Format(time.RFC3339))
	return true
}
