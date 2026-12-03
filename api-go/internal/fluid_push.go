package internal

import (
	"fmt"
	"log"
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
//   - before writing, the day's total is read back and compared against what
//     we believe we have already sent. A write whose response was lost is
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

	pending := a.S.PendingGarminPush(uid)
	res.Pending = len(pending)
	if len(pending) == 0 {
		return res
	}

	now := a.S.Now()

	// Group by the day each drink belongs to. Reconciliation is per day
	// because that is the only granularity Garmin reports back.
	byDate := map[string][]FluidIntake{}
	var dates []string
	for _, f := range pending {
		if _, seen := byDate[f.LocalDate]; !seen {
			dates = append(dates, f.LocalDate)
		}
		byDate[f.LocalDate] = append(byDate[f.LocalDate], f)
	}

	for _, date := range dates {
		rows := byDate[date]

		// What Garmin holds for this day, and what we believe we have
		// already contributed to it.
		garminTotal, err := a.Garmin.Hydration(uid, date)
		if err != nil {
			// Without the read-back there is no safe way to write: pushing
			// blind is how a lost response becomes a doubled day. Leave the
			// rows pending and try again next tick.
			res.Err = fmt.Sprintf("reading %s: %v", date, err)
			log.Printf("hydration push: user %d cannot read %s, skipping: %v",
				uid, date, err)
			continue
		}
		ourPushed := a.pushedTotalFor(uid, date)

		for i := range rows {
			f := rows[i]

			// If Garmin already holds this drink, a previous write landed and
			// only its response was lost. Mark it rather than sending again.
			if garminTotal >= ourPushed+f.VolumeML-pushToleranceML {
				if !dryRun {
					a.S.MarkGarminPushed(f.ID, now.Format(time.RFC3339))
				}
				ourPushed += f.VolumeML
				res.Reconciled++
				log.Printf("hydration push: user %d session %s already in Garmin "+
					"(%.0f ml on %s) — marking without rewriting",
					uid, f.SessionID, f.VolumeML, date)
				continue
			}

			// ended_at is stored with a zone; Garmin wants a local wall-clock
			// stamp and files the entry under that timestamp's own date.
			ts := f.EndedAt
			if t, perr := time.Parse(time.RFC3339, f.EndedAt); perr == nil {
				ts = t.In(time.Local).Format("2006-01-02T15:04:05")
			}

			if _, err := a.Garmin.AddHydration(uid, f.VolumeML, ts, dryRun); err != nil {
				// Stop this day rather than press on: the next row's
				// reconciliation compares against a total this failure has
				// left uncertain.
				res.Err = fmt.Sprintf("pushing %s: %v", f.SessionID, err)
				log.Printf("hydration push: user %d session %s failed: %v",
					uid, f.SessionID, err)
				break
			}
			if !dryRun {
				a.S.MarkGarminPushed(f.ID, now.Format(time.RFC3339))
			}
			ourPushed += f.VolumeML
			res.Pushed++
			res.TotalML += f.VolumeML
		}

		// Refresh the snapshot for the day we just changed, so the page shows
		// Garmin's own number rather than our arithmetic on it.
		if !dryRun {
			a.refreshHydrationSnapshot(uid, date)
		}
	}

	return res
}

// pushedTotalFor sums the water we have already marked as pushed for a day.
//
// This is what Garmin's total is compared against. It counts only rows we
// know landed, so water logged by hand in the Garmin app is excluded — that
// is what makes the comparison meaningful.
func (a *API) pushedTotalFor(uid int, date string) float64 {
	var total float64
	for _, f := range a.S.FluidIntake(uid, date) {
		if f.LocalDate == date && f.Kind == "water" && f.GarminPushedAt != "" {
			total += f.VolumeML
		}
	}
	return total
}

// refreshHydrationSnapshot reads one day's total from Garmin and stores it.
//
// Best-effort: the snapshot is a display convenience, and failing to refresh
// it must not fail the push that succeeded.
func (a *API) refreshHydrationSnapshot(uid int, date string) {
	if a.Garmin == nil {
		return
	}
	total, err := a.Garmin.Hydration(uid, date)
	if err != nil {
		log.Printf("hydration snapshot: user %d %s: %v", uid, date, err)
		return
	}
	a.S.SaveGarminHydration(uid, date, total, a.S.Now().Format(time.RFC3339))
}
