package db

import (
	"database/sql"
	"fmt"

	"github.com/lib/pq"
)

// syncRow is one row a Set* call wants stored: its id, the values in the
// upsert's column order, and a comparable rendering of those values.
type syncRow struct {
	ID          int
	Args        []any
	Fingerprint string
}

// syncResult reports what a sync wrote. Tests read it.
type syncResult struct{ Inserted, Updated, Deleted, Unchanged int }

// fingerprint renders written values comparably. Callers normalise anything
// the database stores at lower precision (timestamps) before calling.
func fingerprint(args []any) string { return fmt.Sprintf("%#v", args) }

// syncByID saves want into a user's rows in table, writing only the
// difference, and deletes the rows named in gone. current maps each stored id
// to the fingerprint of its values as they would be written back, read inside
// the same transaction.
//
// A stored row that is in neither list is left alone. Taking it for deleted
// would turn every incomplete list into lost history.
//
// Deletes run first: a unique index other than the primary key (activities'
// Garmin id) would otherwise reject a new row taking over a removed row's
// value. Unchanged rows are not rewritten, which the hourly Garmin poll did
// about a thousand times an hour.
func syncByID(t *sql.Tx, table string, uid int, current map[int]string, want []syncRow, gone []int, upsertSQL string) (syncResult, error) {
	var res syncResult
	seen := make(map[int]bool, len(want))
	for _, r := range want {
		if seen[r.ID] {
			return res, fmt.Errorf("duplicate id %d in the list", r.ID)
		}
		seen[r.ID] = true
	}

	var drop []int64
	for _, id := range gone {
		if _, stored := current[id]; stored && !seen[id] {
			drop = append(drop, int64(id))
		}
	}
	if len(drop) > 0 {
		// table is a constant from this package, never user input.
		if _, err := t.Exec(`DELETE FROM `+table+` WHERE user_id=$1 AND id = ANY($2)`,
			uid, pq.Array(drop)); err != nil {
			return res, fmt.Errorf("deleting: %w", err)
		}
		res.Deleted = len(drop)
	}

	var stmt *sql.Stmt
	for _, r := range want {
		old, exists := current[r.ID]
		if exists && old == r.Fingerprint {
			res.Unchanged++
			continue
		}
		if stmt == nil {
			var err error
			if stmt, err = t.Prepare(upsertSQL); err != nil {
				return res, fmt.Errorf("preparing upsert: %w", err)
			}
			defer stmt.Close()
		}
		if _, err := stmt.Exec(r.Args...); err != nil {
			return res, fmt.Errorf("upsert id=%d: %w", r.ID, err)
		}
		if exists {
			res.Updated++
		} else {
			res.Inserted++
		}
	}
	return res, nil
}
