package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) SaveConversationMessage(ctx context.Context, rec ConversationMessageRecord) error {
	rec.ID = strings.TrimSpace(rec.ID)
	rec.TaskID = strings.TrimSpace(rec.TaskID)
	rec.SourceTaskID = strings.TrimSpace(rec.SourceTaskID)
	if rec.SourceTaskID == "" {
		rec.SourceTaskID = rec.TaskID
	}
	if rec.ID == "" || rec.SourceTaskID == "" {
		return nil
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	actions := rec.ActionsTaken
	if actions == nil {
		actions = []string{}
	}
	actionsJSON, err := json.Marshal(actions)
	if err != nil {
		return err
	}

	var taskIDArg any
	if rec.TaskID != "" && rec.DetachedAt == nil {
		// Ensure referenced assessment_run exists so FK never fails for legacy migrated snapshots.
		if _, err := s.UpsertAssessmentRun(ctx, AssessmentRunRecord{
			ID:        rec.TaskID,
			ProjectID: "global",
			Status:    "pending",
			StartedAt: rec.CreatedAt,
		}); err != nil {
			return err
		}
		taskIDArg = rec.TaskID
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO task_conversations (
			id, task_id, source_task_id, target_url, role, content, actions_taken, detached_at, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (id) DO NOTHING
	`, rec.ID, taskIDArg, rec.SourceTaskID, strings.TrimSpace(rec.TargetURL),
		rec.Role, rec.Content, actionsJSON, rec.DetachedAt, rec.CreatedAt)
	return err
}

func (s *PostgresStore) ListConversationMessages(ctx context.Context, q ConversationQuery) ([]ConversationMessageRecord, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}

	conds := make([]string, 0, 3)
	args := make([]any, 0, 4)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if tid := strings.TrimSpace(q.TaskID); tid != "" {
		conds = append(conds, fmt.Sprintf("task_id = %s", addArg(tid)))
	}
	if stid := strings.TrimSpace(q.SourceTaskID); stid != "" {
		conds = append(conds, fmt.Sprintf("source_task_id = %s", addArg(stid)))
	}
	if q.DetachedOnly {
		conds = append(conds, "detached_at IS NOT NULL")
	}

	whereSQL := ""
	if len(conds) > 0 {
		whereSQL = "WHERE " + strings.Join(conds, " AND ")
	}
	limitPH := addArg(limit)

	querySQL := fmt.Sprintf(`
		SELECT id, COALESCE(task_id, ''), source_task_id, target_url, role, content, actions_taken, detached_at, created_at
		FROM task_conversations
		%s
		ORDER BY created_at ASC, id ASC
		LIMIT %s
	`, whereSQL, limitPH)

	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ConversationMessageRecord, 0)
	for rows.Next() {
		var r ConversationMessageRecord
		var actionsRaw []byte
		if err := rows.Scan(
			&r.ID, &r.TaskID, &r.SourceTaskID, &r.TargetURL,
			&r.Role, &r.Content, &actionsRaw, &r.DetachedAt, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(actionsRaw, &r.ActionsTaken)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) PreviewTaskDeleteDB(ctx context.Context, taskID string) (TaskDeletePreviewDBCounts, error) {
	taskID = strings.TrimSpace(taskID)
	var out TaskDeletePreviewDBCounts

	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assessment_runs WHERE id = $1)`, taskID).Scan(&out.RunExists); err != nil {
		return out, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM task_conversations WHERE task_id = $1 OR (task_id IS NULL AND source_task_id = $1)`, taskID).Scan(&out.ConversationsCount); err != nil {
		return out, err
	}
	var wtCnt, atCnt int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM worker_traces WHERE task_id = $1`, taskID).Scan(&wtCnt); err != nil {
		return out, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_traces WHERE task_id = $1`, taskID).Scan(&atCnt); err != nil {
		return out, err
	}
	out.TracesCount = wtCnt + atCnt

	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM traffic_records WHERE run_id = $1`, taskID).Scan(&out.TrafficCount); err != nil {
		return out, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM findings WHERE run_id = $1 OR (run_id IS NULL AND source_task_id = $1)`, taskID).Scan(&out.FindingsCount); err != nil {
		return out, err
	}

	// Partition task's assets into exclusive vs shared across other tasks.
	rows, err := s.pool.Query(ctx, `
		WITH task_scope_assets AS (
			SELECT asset_id AS id FROM task_assets WHERE task_id = $1
			UNION
			SELECT id FROM asset_nodes WHERE COALESCE(metadata->>'task_id', '') = $1
		)
		SELECT a.id,
		       EXISTS (
		           SELECT 1 FROM task_assets ta2
		           WHERE ta2.asset_id = a.id AND ta2.task_id <> $1
		       ) AS is_shared
		FROM task_scope_assets a
		ORDER BY a.id ASC
	`, taskID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id string
		var shared bool
		if err := rows.Scan(&id, &shared); err != nil {
			rows.Close()
			return out, err
		}
		if shared {
			out.SharedAssetIDs = append(out.SharedAssetIDs, id)
		} else {
			out.ExclusiveAssetIDs = append(out.ExclusiveAssetIDs, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	tRows, err := s.pool.Query(ctx, `
		WITH affected AS (
			SELECT target_id AS id FROM task_targets WHERE task_id = $1
			UNION
			SELECT id FROM targets WHERE last_task_id = $1
		)
		SELECT a.id,
		       NOT EXISTS (
		           SELECT 1 FROM task_targets tt2
		           WHERE tt2.target_id = a.id AND tt2.task_id <> $1
		       ) AS no_other_tasks
		FROM affected a
		ORDER BY a.id ASC
	`, taskID)
	if err != nil {
		return out, err
	}
	for tRows.Next() {
		var tid string
		var orphan bool
		if err := tRows.Scan(&tid, &orphan); err != nil {
			tRows.Close()
			return out, err
		}
		out.AffectedTargetIDs = append(out.AffectedTargetIDs, tid)
		if orphan {
			out.OrphanCandidateTgtID = append(out.OrphanCandidateTgtID, tid)
		}
	}
	tRows.Close()
	return out, tRows.Err()
}

func (s *PostgresStore) DeleteTaskDB(ctx context.Context, taskID string, opts TaskDeleteDBOptions) (TaskDeleteDBResult, error) {
	taskID = strings.TrimSpace(taskID)
	var res TaskDeleteDBResult

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock assessment_runs row if present to serialize concurrent mutations on this task.
	var lockedID string
	err = tx.QueryRow(ctx, `SELECT id FROM assessment_runs WHERE id = $1 FOR UPDATE`, taskID).Scan(&lockedID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return res, err
	}
	if err == nil {
		res.Existed = true
	}

	// Collect affected targets before removing task_targets.
	affectedTargets := make([]string, 0)
	tRows, err := tx.Query(ctx, `
		SELECT target_id FROM task_targets WHERE task_id = $1
		UNION
		SELECT id FROM targets WHERE last_task_id = $1
	`, taskID)
	if err != nil {
		return res, err
	}
	for tRows.Next() {
		var tid string
		if err := tRows.Scan(&tid); err != nil {
			tRows.Close()
			return res, err
		}
		affectedTargets = append(affectedTargets, tid)
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return res, err
	}

	// 1. Conversations: delete OR detach (task_id = NULL, detached_at = NOW()).
	if opts.DeleteConversations {
		tag, err := tx.Exec(ctx, `DELETE FROM task_conversations WHERE task_id = $1 OR source_task_id = $1`, taskID)
		if err != nil {
			return res, fmt.Errorf("delete task_conversations: %w", err)
		}
		res.ConversationsDeleted = tag.RowsAffected()
		if res.ConversationsDeleted > 0 {
			res.Existed = true
		}
	} else {
		tag, err := tx.Exec(ctx, `
			UPDATE task_conversations
			SET task_id = NULL, detached_at = COALESCE(detached_at, NOW())
			WHERE task_id = $1
		`, taskID)
		if err != nil {
			return res, fmt.Errorf("detach task_conversations: %w", err)
		}
		res.ConversationsDetached = tag.RowsAffected()
		if res.ConversationsDetached > 0 {
			res.Existed = true
		}
	}

	// 2. Worker & Agent traces.
	if opts.DeleteTraces {
		tagW, err := tx.Exec(ctx, `DELETE FROM worker_traces WHERE task_id = $1`, taskID)
		if err != nil {
			return res, fmt.Errorf("delete worker_traces: %w", err)
		}
		tagA, err := tx.Exec(ctx, `DELETE FROM agent_traces WHERE task_id = $1`, taskID)
		if err != nil {
			return res, fmt.Errorf("delete agent_traces: %w", err)
		}
		res.TracesDeleted = tagW.RowsAffected() + tagA.RowsAffected()
		if res.TracesDeleted > 0 {
			res.Existed = true
		}
	}

	// 3. Recorded HTTP & CDP traffic.
	if opts.DeleteTraffic {
		tag, err := tx.Exec(ctx, `DELETE FROM traffic_records WHERE run_id = $1`, taskID)
		if err != nil {
			return res, fmt.Errorf("delete traffic_records: %w", err)
		}
		res.TrafficDeleted = tag.RowsAffected()
		if res.TrafficDeleted > 0 {
			res.Existed = true
		}
	}

	// 4. Findings (ON DELETE SET NULL on assessment_runs preserves findings when DeleteFindings=false).
	if opts.DeleteFindings {
		tag, err := tx.Exec(ctx, `DELETE FROM findings WHERE run_id = $1 OR (run_id IS NULL AND source_task_id = $1)`, taskID)
		if err != nil {
			return res, fmt.Errorf("delete findings: %w", err)
		}
		res.FindingsDeleted = tag.RowsAffected()
		if res.FindingsDeleted > 0 {
			res.Existed = true
		}
	} else {
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM findings WHERE run_id = $1`, taskID).Scan(&res.FindingsDetached); err != nil {
			return res, fmt.Errorf("count detached findings: %w", err)
		}
	}

	// 5. Assets: lock asset tables to prevent concurrent phantoms when deleting exclusive nodes.
	if opts.DeleteAssets {
		if _, err := tx.Exec(ctx, `LOCK TABLE task_assets, asset_nodes IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return res, fmt.Errorf("lock asset tables: %w", err)
		}
	}

	var exclusiveAssetIDs []string
	var sharedAssetIDs []string
	aRows, err := tx.Query(ctx, `
		WITH task_scope_assets AS (
			SELECT asset_id AS id FROM task_assets WHERE task_id = $1
			UNION
			SELECT id FROM asset_nodes WHERE COALESCE(metadata->>'task_id', '') = $1
		)
		SELECT a.id,
		       EXISTS (
		           SELECT 1 FROM task_assets ta2
		           WHERE ta2.asset_id = a.id AND ta2.task_id <> $1
		       ) AS is_shared
		FROM task_scope_assets a
		ORDER BY a.id ASC
	`, taskID)
	if err != nil {
		return res, fmt.Errorf("query task assets: %w", err)
	}
	for aRows.Next() {
		var aid string
		var shared bool
		if err := aRows.Scan(&aid, &shared); err != nil {
			aRows.Close()
			return res, err
		}
		if shared {
			sharedAssetIDs = append(sharedAssetIDs, aid)
		} else {
			exclusiveAssetIDs = append(exclusiveAssetIDs, aid)
		}
	}
	aRows.Close()
	if err := aRows.Err(); err != nil {
		return res, err
	}

	tagTA, err := tx.Exec(ctx, `DELETE FROM task_assets WHERE task_id = $1`, taskID)
	if err != nil {
		return res, fmt.Errorf("delete task_assets: %w", err)
	}
	if tagTA.RowsAffected() > 0 {
		res.Existed = true
	}

	if opts.DeleteAssets {
		if len(exclusiveAssetIDs) > 0 {
			tagDel, err := tx.Exec(ctx, `DELETE FROM asset_nodes WHERE id = ANY($1)`, exclusiveAssetIDs)
			if err != nil {
				return res, fmt.Errorf("delete exclusive asset_nodes: %w", err)
			}
			res.AssetsDeleted = tagDel.RowsAffected()
			res.DeletedAssetIDs = exclusiveAssetIDs
		}
		res.AssetsDetached = int64(len(sharedAssetIDs))
	} else {
		res.AssetsDetached = int64(len(exclusiveAssetIDs) + len(sharedAssetIDs))
	}

	// 6. Core task tables.
	tagTT, err := tx.Exec(ctx, `DELETE FROM task_targets WHERE task_id = $1`, taskID)
	if err != nil {
		return res, fmt.Errorf("delete task_targets: %w", err)
	}
	if tagTT.RowsAffected() > 0 {
		res.Existed = true
	}

	if _, err := tx.Exec(ctx, `DELETE FROM assessment_runs WHERE id = $1`, taskID); err != nil {
		return res, fmt.Errorf("delete assessment_runs: %w", err)
	}

	// 7. Recalculate targets.last_task_id & optionally prune orphan targets.
	slices.Sort(affectedTargets)
	affectedTargets = slices.Compact(affectedTargets)
	for _, tid := range affectedTargets {
		var mainDomain string
		var curLastTaskID string
		if err := tx.QueryRow(ctx, `SELECT main_domain, last_task_id FROM targets WHERE id = $1 FOR UPDATE`, tid).Scan(&mainDomain, &curLastTaskID); err != nil {
			continue
		}
		var latestTaskID string
		_ = tx.QueryRow(ctx, `
			SELECT task_id FROM task_targets
			WHERE target_id = $1
			ORDER BY covered_at DESC, task_id DESC
			LIMIT 1
		`, tid).Scan(&latestTaskID)

		if opts.PruneOrphanTarget && latestTaskID == "" {
			var remFindings int64
			if err := tx.QueryRow(ctx, `
				SELECT COUNT(*) FROM findings
				WHERE target_id = $1 OR (main_domain <> '' AND LOWER(main_domain) = LOWER($2))
			`, tid, mainDomain).Scan(&remFindings); err != nil {
				return res, fmt.Errorf("count target remaining findings: %w", err)
			}

			var remAssets int64
			if mainDomain != "" {
				if err := tx.QueryRow(ctx, `
					SELECT COUNT(*) FROM asset_nodes
					WHERE LOWER(COALESCE(metadata->>'domain', '')) = LOWER($1)
					   OR LOWER(COALESCE(metadata->>'domain', '')) LIKE '%.' || LOWER($1)
					   OR LOWER(COALESCE(metadata->>'url', '')) LIKE '%' || LOWER($1) || '%'
					   OR (LOWER(node_type) = 'domain' AND (LOWER(name) = LOWER($1) OR LOWER(name) LIKE '%.' || LOWER($1)))
				`, mainDomain).Scan(&remAssets); err != nil {
					return res, fmt.Errorf("count target remaining assets: %w", err)
				}
			}

			if remFindings == 0 && remAssets == 0 {
				tagPrune, err := tx.Exec(ctx, `DELETE FROM targets WHERE id = $1`, tid)
				if err != nil {
					return res, fmt.Errorf("prune orphan target %s: %w", tid, err)
				}
				res.TargetsPruned += tagPrune.RowsAffected()
				continue
			}
		}

		if curLastTaskID == taskID {
			if _, err := tx.Exec(ctx, `
				UPDATE targets SET last_task_id = $2, updated_at = NOW() WHERE id = $1
			`, tid, latestTaskID); err != nil {
				return res, fmt.Errorf("update target last_task_id %s: %w", tid, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit task delete tx: %w", err)
	}
	return res, nil
}

func (s *PostgresStore) RecordTaskDeleteAudit(ctx context.Context, rec TaskDeleteAuditRecord) error {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	optJSON, err := json.Marshal(rec.Options)
	if err != nil {
		optJSON = []byte("{}")
	}
	cntJSON, err := json.Marshal(rec.Counts)
	if err != nil {
		cntJSON = []byte("{}")
	}
	warns := rec.Warnings
	if warns == nil {
		warns = []string{}
	}
	warnJSON, err := json.Marshal(warns)
	if err != nil {
		warnJSON = []byte("[]")
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO task_delete_audit (
			id, task_id, target_url, main_domain, previous_status,
			options, counts, warnings, status, error_message, duration_ms, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
	`, rec.ID, rec.TaskID, rec.TargetURL, rec.MainDomain, rec.PreviousStatus,
		optJSON, cntJSON, warnJSON, rec.Status, rec.ErrorMessage, rec.DurationMs, rec.CreatedAt)
	return err
}

func (s *PostgresStore) ListTaskDeleteAudits(ctx context.Context, taskID string, limit int) ([]TaskDeleteAuditRecord, error) {
	taskID = strings.TrimSpace(taskID)
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}

	var rows interface {
		Next() bool
		Scan(dest ...any) error
		Close()
		Err() error
	}
	var err error
	if taskID != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, task_id, target_url, main_domain, previous_status,
			       options, counts, warnings, status, error_message, duration_ms, created_at
			FROM task_delete_audit
			WHERE task_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		`, taskID, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, task_id, target_url, main_domain, previous_status,
			       options, counts, warnings, status, error_message, duration_ms, created_at
			FROM task_delete_audit
			ORDER BY created_at DESC
			LIMIT $1
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TaskDeleteAuditRecord, 0)
	for rows.Next() {
		var r TaskDeleteAuditRecord
		var optRaw, cntRaw, warnRaw []byte
		if err := rows.Scan(
			&r.ID, &r.TaskID, &r.TargetURL, &r.MainDomain, &r.PreviousStatus,
			&optRaw, &cntRaw, &warnRaw, &r.Status, &r.ErrorMessage, &r.DurationMs, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(optRaw, &r.Options)
		_ = json.Unmarshal(cntRaw, &r.Counts)
		_ = json.Unmarshal(warnRaw, &r.Warnings)
		if r.Warnings == nil {
			r.Warnings = []string{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
