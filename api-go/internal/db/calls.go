package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"workout-tracker/internal"
)

// Calls is the model call log (internal/call_log.go).
type Calls struct{ DB *sql.DB }

var _ internal.CallStore = (*Calls)(nil)

func (s *Calls) SaveCalls(ctx context.Context, calls []internal.ModelCall) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	clean := internal.CleanText
	for _, c := range calls {
		if c.PromptHash != "" {
			// The update takes the row's lock, so a prune running now cannot
			// remove the prompt before this call refers to it.
			if _, err := tx.ExecContext(ctx, `INSERT INTO model_prompts (hash, system) VALUES ($1, $2)
				ON CONFLICT (hash) DO UPDATE SET last_used_at = now()`, c.PromptHash, clean(c.System)); err != nil {
				return err
			}
		}
		var uid any
		if c.UserID != 0 {
			uid = c.UserID
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO model_calls (user_id, trace_id, route, attempt, status,
			error, provider, model, effort, max_tokens, prompt_hash, prompt, schema, response,
			input_tokens, output_tokens, latency_ms)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
			uid, c.Trace, c.Route, c.Attempt, c.Status, clean(c.Error), c.Provider, clean(c.Model),
			c.Effort, c.MaxTokens, ns(c.PromptHash), clean(c.Prompt), clean(c.Schema), clean(c.Response),
			c.InputTokens, c.OutputTokens, c.LatencyMs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const callColumns = `c.id, to_char(c.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
	COALESCE(c.user_id, 0), c.trace_id, c.route, c.attempt, c.status, c.error, c.provider, c.model,
	c.effort, c.max_tokens, COALESCE(c.prompt_hash, ''), c.input_tokens, c.output_tokens, c.latency_ms, c.pinned`

func callFields(c *internal.ModelCall) []any {
	return []any{&c.ID, &c.CreatedAt, &c.UserID, &c.Trace, &c.Route, &c.Attempt, &c.Status, &c.Error,
		&c.Provider, &c.Model, &c.Effort, &c.MaxTokens, &c.PromptHash, &c.InputTokens, &c.OutputTokens,
		&c.LatencyMs, &c.Pinned}
}

func (s *Calls) Calls(ctx context.Context, f internal.CallFilter) ([]internal.ModelCall, error) {
	where, args := []string{"TRUE"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.UserID != 0 {
		add("c.user_id = $%d", f.UserID)
	}
	if f.Route != "" {
		add("c.route = $%d", f.Route)
	}
	if f.Status != "" {
		add("c.status = $%d", f.Status)
	}
	if f.Trace != "" {
		add("c.trace_id = $%d", f.Trace)
	}
	if f.Before != 0 {
		add("c.id < $%d", f.Before)
	}
	args = append(args, f.Limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+callColumns+` FROM model_calls c WHERE `+
		strings.Join(where, ` AND `)+fmt.Sprintf(` ORDER BY c.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []internal.ModelCall{}
	for rows.Next() {
		var c internal.ModelCall
		if err := rows.Scan(callFields(&c)...); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Calls) Call(ctx context.Context, id int64) (internal.ModelCall, bool, error) {
	var c internal.ModelCall
	err := s.DB.QueryRowContext(ctx, `SELECT `+callColumns+`, COALESCE(p.system, ''), c.prompt, c.schema, c.response
		FROM model_calls c LEFT JOIN model_prompts p ON p.hash = c.prompt_hash WHERE c.id = $1`, id).
		Scan(append(callFields(&c), &c.System, &c.Prompt, &c.Schema, &c.Response)...)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (s *Calls) PinCall(ctx context.Context, id int64, pinned bool) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE model_calls SET pinned = $2 WHERE id = $1`, id, pinned)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// PruneCalls deletes unpinned calls from before the cutoff, then the system
// prompts nothing refers to any more.
func (s *Calls) PruneCalls(ctx context.Context, before time.Time) (int, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM model_calls WHERE created_at < $1 AND NOT pinned`, before)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, err = s.DB.ExecContext(ctx, `DELETE FROM model_prompts p WHERE p.last_used_at < $1
		AND NOT EXISTS (SELECT 1 FROM model_calls c WHERE c.prompt_hash = p.hash)`, before)
	return int(n), err
}
