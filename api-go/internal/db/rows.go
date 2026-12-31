package db

import (
	"database/sql"
	"errors"
	"log"
)

// readAll scans every row. rows.Next stops the same way when the connection
// drops as at the end of the list, so a list is whole only when the error is
// nil. The rows that could be read come back either way, for pages that would
// rather show part than nothing.
func readAll[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	out := []T{}
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var bad error
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			if bad == nil {
				bad = err
			}
			continue
		}
		out = append(out, v)
	}
	return out, errors.Join(bad, rows.Err())
}

// logCut says so when a list that is only shown ended early.
func logCut(what string, uid int, rows *sql.Rows) {
	if err := rows.Err(); err != nil {
		log.Printf("db: %s(%d): cut short: %v", what, uid, err)
	}
}
