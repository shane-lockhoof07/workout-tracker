package db

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"sort"
	"time"
)

// TableSummary is what Verify compares for one table: the exact row count and
// an md5 over every row's text form, in a fixed order.
type TableSummary struct {
	Rows     int64
	Checksum string
}

// Summarise reads every base table in the public schema.
//
// The checksum is md5 over the rows' text representations sorted by that
// text, so it does not depend on physical order, and any changed value, added
// or lost row changes it. Text output of every type this schema uses
// (integers, text, booleans, float8, jsonb, timestamptz in UTC) is identical
// between Postgres 14 and later releases, which is what makes a cross-version
// comparison meaningful. The session settings that shape that text (time
// zone, date style, float digits) are pinned for the same reason.
func Summarise(ctx context.Context, conn *sql.DB) (map[string]TableSummary, error) {
	c, err := conn.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	for _, set := range []string{`SET TIME ZONE 'UTC'`, `SET DateStyle = 'ISO, MDY'`,
		`SET IntervalStyle = 'postgres'`, `SET extra_float_digits = 1`} {
		if _, err := c.ExecContext(ctx, set); err != nil {
			return nil, err
		}
	}
	// One snapshot for every table, so a concurrent writer cannot make two
	// tables disagree with each other.
	tx, err := c.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	rows, err := tx.QueryContext(ctx, `
SELECT table_name FROM information_schema.tables
 WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	var tables []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		tables = append(tables, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make(map[string]TableSummary, len(tables))
	for _, t := range tables {
		var s TableSummary
		var sum sql.NullString
		// schema_migrations.applied_at is when each migration ran on *that*
		// server, so it is left out of the checksum; versions and names are
		// still compared.
		expr := `x::text`
		if t == "schema_migrations" {
			expr = `(x.version, x.name)::text`
		}
		q := fmt.Sprintf(`SELECT count(*), md5(string_agg(%s, E'\n' ORDER BY %s)) FROM public.%s x`,
			expr, expr, quoteIdent(t))
		if err := tx.QueryRowContext(ctx, q).Scan(&s.Rows, &sum); err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		s.Checksum = sum.String
		if !sum.Valid {
			s.Checksum = "(empty)"
		}
		out[t] = s
	}
	return out, nil
}

func quoteIdent(s string) string {
	out := `"`
	for _, r := range s {
		if r == '"' {
			out += `""`
		} else {
			out += string(r)
		}
	}
	return out + `"`
}

// Verify compares two databases table by table and writes a report. It
// returns an error when any table is missing on either side or differs.
func Verify(ctx context.Context, from, to *sql.DB, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	a, err := Summarise(ctx, from)
	if err != nil {
		return fmt.Errorf("reading source: %w", err)
	}
	b, err := Summarise(ctx, to)
	if err != nil {
		return fmt.Errorf("reading target: %w", err)
	}

	names := map[string]bool{}
	for t := range a {
		names[t] = true
	}
	for t := range b {
		names[t] = true
	}
	sorted := make([]string, 0, len(names))
	for t := range names {
		sorted = append(sorted, t)
	}
	sort.Strings(sorted)

	bad := 0
	var total int64
	fmt.Fprintf(w, "%-24s %10s %10s  %s\n", "table", "source", "target", "result")
	for _, t := range sorted {
		sa, okA := a[t]
		sb, okB := b[t]
		result := "identical"
		switch {
		case !okA:
			result, bad = "ONLY IN TARGET", bad+1
		case !okB:
			result, bad = "MISSING IN TARGET", bad+1
		case sa.Rows != sb.Rows:
			result, bad = "ROW COUNT DIFFERS", bad+1
		case sa.Checksum != sb.Checksum:
			result, bad = "CONTENT DIFFERS", bad+1
		}
		total += sa.Rows
		fmt.Fprintf(w, "%-24s %10d %10d  %s\n", t, sa.Rows, sb.Rows, result)
	}
	if bad > 0 {
		return fmt.Errorf("%d of %d tables differ", bad, len(sorted))
	}
	fmt.Fprintf(w, "all %d tables identical (%d rows)\n", len(sorted), total)
	return nil
}
