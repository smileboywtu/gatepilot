package db

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func (s *PostgresStore) AppendAgentTrace(ctx context.Context, rec AgentTraceRecord) error {
	rec.TaskID = strings.TrimSpace(rec.TaskID)
	rec.ActorRole = strings.TrimSpace(rec.ActorRole)
	rec.RunRef = strings.TrimSpace(rec.RunRef)
	rec.StepID = strings.TrimSpace(rec.StepID)
	if rec.TaskID == "" || rec.ActorRole == "" || rec.StepID == "" {
		return nil
	}
	if strings.TrimSpace(rec.Kind) == "" {
		rec.Kind = "tool_result"
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO agent_traces (
			task_id, actor_role, run_ref, step_id, kind, tool_name,
			is_error, arguments, summary, detail, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (task_id, actor_role, run_ref, step_id) DO NOTHING
	`,
		rec.TaskID, rec.ActorRole, rec.RunRef, rec.StepID, rec.Kind, rec.ToolName,
		rec.IsError, rec.Arguments, rec.Summary, rec.Detail, rec.CreatedAt,
	)
	return err
}

func (s *PostgresStore) ListAgentTraces(ctx context.Context, q AgentTraceQuery) ([]AgentTraceRecord, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}

	conds := make([]string, 0, 4)
	args := make([]any, 0, 5)
	addCond := func(expr string, val any) {
		args = append(args, val)
		conds = append(conds, fmt.Sprintf(expr, len(args)))
	}

	if tid := strings.TrimSpace(q.TaskID); tid != "" {
		addCond("task_id = $%d", tid)
	}
	if role := strings.TrimSpace(q.ActorRole); role != "" {
		addCond("actor_role = $%d", role)
	}
	if ref := strings.TrimSpace(q.RunRef); ref != "" {
		addCond("run_ref = $%d", ref)
	}
	if kw := strings.TrimSpace(q.Query); kw != "" {
		args = append(args, "%"+kw+"%")
		p := len(args)
		conds = append(conds, fmt.Sprintf("(tool_name ILIKE $%d OR summary ILIKE $%d OR detail ILIKE $%d OR arguments ILIKE $%d)", p, p, p, p))
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit)
	limitParam := len(args)

	selectCols := `id, task_id, actor_role, run_ref, step_id, kind, tool_name, is_error, summary, created_at`
	if q.IncludeDetail {
		selectCols = `id, task_id, actor_role, run_ref, step_id, kind, tool_name, is_error, arguments, summary, detail, created_at`
	}

	sqlQuery := fmt.Sprintf(`
		SELECT %s FROM (
			SELECT %s
			FROM agent_traces
			%s
			ORDER BY id DESC
			LIMIT $%d
		) sub
		ORDER BY id ASC
	`, selectCols, selectCols, whereClause, limitParam)

	rows, err := s.pool.Query(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AgentTraceRecord, 0, min(limit, 64))
	for rows.Next() {
		var r AgentTraceRecord
		if q.IncludeDetail {
			if err := rows.Scan(
				&r.ID, &r.TaskID, &r.ActorRole, &r.RunRef, &r.StepID,
				&r.Kind, &r.ToolName, &r.IsError, &r.Arguments, &r.Summary, &r.Detail, &r.CreatedAt,
			); err != nil {
				return nil, err
			}
		} else {
			if err := rows.Scan(
				&r.ID, &r.TaskID, &r.ActorRole, &r.RunRef, &r.StepID,
				&r.Kind, &r.ToolName, &r.IsError, &r.Summary, &r.CreatedAt,
			); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
