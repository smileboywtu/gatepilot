package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) AppendWorkerTrace(ctx context.Context, rec WorkerTraceRecord) error {
	if strings.TrimSpace(rec.TaskID) == "" || strings.TrimSpace(rec.IntentID) == "" || strings.TrimSpace(rec.StepID) == "" {
		return nil
	}
	if strings.TrimSpace(rec.Kind) == "" {
		rec.Kind = "tool_result"
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO worker_traces (
			task_id, intent_id, step_id, worker_id, kind, tool_name,
			is_error, arguments, summary, detail, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (task_id, intent_id, step_id) DO NOTHING
	`, rec.TaskID, rec.IntentID, rec.StepID, rec.WorkerID, rec.Kind, rec.ToolName,
		rec.IsError, rec.Arguments, rec.Summary, rec.Detail, rec.CreatedAt)
	return err
}

func (s *PostgresStore) ListWorkerTraces(ctx context.Context, taskID, intentID string, limit int) ([]WorkerTraceRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, task_id, intent_id, step_id, worker_id, kind, tool_name, is_error, summary, created_at
		FROM worker_traces
		WHERE task_id = $1 AND intent_id = $2
		  AND LOWER(kind) NOT IN ('thinking', 'usage')
		ORDER BY id ASC
		LIMIT $3
	`, taskID, intentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkerTraceRecord, 0)
	for rows.Next() {
		var r WorkerTraceRecord
		if err := rows.Scan(&r.ID, &r.TaskID, &r.IntentID, &r.StepID, &r.WorkerID, &r.Kind, &r.ToolName, &r.IsError, &r.Summary, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) SearchWorkerTraces(ctx context.Context, taskID, intentID, excludeIntentID, query string, limit int) ([]WorkerTraceRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	conds := []string{
		"task_id = $1",
		"LOWER(kind) NOT IN ('thinking', 'usage')",
	}
	args := []any{taskID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	scoped := strings.TrimSpace(intentID)
	if scoped != "" {
		conds = append(conds, fmt.Sprintf("intent_id = %s", addArg(scoped)))
	}
	if excl := strings.TrimSpace(excludeIntentID); excl != "" {
		conds = append(conds, fmt.Sprintf("intent_id <> %s", addArg(excl)))
	}
	if q := strings.TrimSpace(query); q != "" {
		ph := addArg("%" + q + "%")
		conds = append(conds, fmt.Sprintf("(summary ILIKE %s OR detail ILIKE %s OR tool_name ILIKE %s OR arguments ILIKE %s OR worker_id ILIKE %s)", ph, ph, ph, ph, ph))
	}
	limitPH := addArg(limit)
	orderDir := "DESC"
	if scoped != "" {
		orderDir = "ASC"
	}

	sqlStr := fmt.Sprintf(`
		SELECT id, task_id, intent_id, step_id, worker_id, kind, tool_name, is_error, summary, created_at
		FROM worker_traces
		WHERE %s
		ORDER BY id %s
		LIMIT %s
	`, strings.Join(conds, " AND "), orderDir, limitPH)

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkerTraceRecord, 0)
	for rows.Next() {
		var r WorkerTraceRecord
		if err := rows.Scan(&r.ID, &r.TaskID, &r.IntentID, &r.StepID, &r.WorkerID, &r.Kind, &r.ToolName, &r.IsError, &r.Summary, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetWorkerTraceDetails(ctx context.Context, taskID, intentID string, stepIDs []string) ([]WorkerTraceRecord, error) {
	if len(stepIDs) == 0 {
		return []WorkerTraceRecord{}, nil
	}
	normIDs := make([]string, 0, len(stepIDs))
	for _, sid := range stepIDs {
		if v := strings.ToLower(strings.TrimSpace(sid)); v != "" {
			normIDs = append(normIDs, v)
		}
	}
	if len(normIDs) == 0 {
		return []WorkerTraceRecord{}, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, task_id, intent_id, step_id, worker_id, kind, tool_name, is_error, arguments, summary, detail, created_at
		FROM worker_traces
		WHERE task_id = $1 AND intent_id = $2
		  AND LOWER(kind) NOT IN ('thinking', 'usage')
		  AND LOWER(step_id) = ANY($3)
		ORDER BY id ASC
	`, taskID, intentID, normIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]WorkerTraceRecord, 0, len(normIDs))
	for rows.Next() {
		var r WorkerTraceRecord
		if err := rows.Scan(&r.ID, &r.TaskID, &r.IntentID, &r.StepID, &r.WorkerID, &r.Kind, &r.ToolName, &r.IsError, &r.Arguments, &r.Summary, &r.Detail, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetWorkerTraceOutput(ctx context.Context, taskID, intentID string) (*WorkerTraceRecord, error) {
	var r WorkerTraceRecord
	err := s.pool.QueryRow(ctx, `
		SELECT id, task_id, intent_id, step_id, worker_id, kind, tool_name, is_error, arguments, summary, detail, created_at
		FROM worker_traces
		WHERE task_id = $1 AND intent_id = $2
		  AND LOWER(kind) IN ('result', 'text')
		ORDER BY CASE LOWER(kind) WHEN 'result' THEN 0 ELSE 1 END ASC, id DESC
		LIMIT 1
	`, taskID, intentID).Scan(
		&r.ID, &r.TaskID, &r.IntentID, &r.StepID, &r.WorkerID, &r.Kind, &r.ToolName,
		&r.IsError, &r.Arguments, &r.Summary, &r.Detail, &r.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *PostgresStore) CountWorkerTracesByTask(ctx context.Context, taskID string) (map[string]WorkerTraceStats, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT intent_id, COUNT(*), BOOL_OR(is_error)
		FROM worker_traces
		WHERE task_id = $1
		  AND LOWER(kind) NOT IN ('thinking', 'usage')
		GROUP BY intent_id
	`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]WorkerTraceStats)
	for rows.Next() {
		var intentID string
		var cnt int
		var hasErr bool
		if err := rows.Scan(&intentID, &cnt, &hasErr); err != nil {
			return nil, err
		}
		out[intentID] = WorkerTraceStats{StepCount: cnt, HasError: hasErr}
	}
	return out, rows.Err()
}
