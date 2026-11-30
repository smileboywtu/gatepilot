package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) UpsertTarget(ctx context.Context, t TargetRecord) (TargetRecord, bool, error) {
	mainDomain := strings.ToLower(strings.TrimSpace(t.MainDomain))
	if mainDomain == "" {
		return TargetRecord{}, false, errors.New("main_domain is required")
	}
	if strings.TrimSpace(t.ID) == "" {
		t.ID = DeterministicTargetID(mainDomain)
	}
	t.MainDomain = mainDomain
	now := time.Now().UTC()
	if t.FirstSeenAt.IsZero() {
		t.FirstSeenAt = now
	}
	if t.LastSeenAt.IsZero() {
		t.LastSeenAt = t.FirstSeenAt
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = t.FirstSeenAt
	}
	t.UpdatedAt = now
	t.Hosts = MergeUniqueStrings(nil, t.Hosts)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return TargetRecord{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existing TargetRecord
	var hostsRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT id, main_domain, company, hosts, first_seen_at, last_seen_at,
		       last_task_id, last_score, last_summary, created_at, updated_at
		FROM targets
		WHERE main_domain = $1
		FOR UPDATE
	`, mainDomain).Scan(
		&existing.ID, &existing.MainDomain, &existing.Company, &hostsRaw,
		&existing.FirstSeenAt, &existing.LastSeenAt, &existing.LastTaskID,
		&existing.LastScore, &existing.LastSummary, &existing.CreatedAt, &existing.UpdatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		hj, mErr := json.Marshal(t.Hosts)
		if mErr != nil {
			return TargetRecord{}, false, mErr
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO targets (
				id, main_domain, company, hosts, first_seen_at, last_seen_at,
				last_task_id, last_score, last_summary, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		`, t.ID, t.MainDomain, t.Company, hj, t.FirstSeenAt, t.LastSeenAt,
			t.LastTaskID, t.LastScore, t.LastSummary, t.CreatedAt, t.UpdatedAt)
		if err != nil {
			return TargetRecord{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return TargetRecord{}, false, err
		}
		return t, true, nil
	}
	if err != nil {
		return TargetRecord{}, false, err
	}

	_ = json.Unmarshal(hostsRaw, &existing.Hosts)
	merged := existing
	merged.Hosts = MergeUniqueStrings(existing.Hosts, t.Hosts)
	if strings.TrimSpace(t.Company) != "" && (merged.Company == "" || merged.Company == merged.MainDomain) {
		merged.Company = strings.TrimSpace(t.Company)
	}
	if !t.FirstSeenAt.IsZero() && t.FirstSeenAt.Before(merged.FirstSeenAt) {
		merged.FirstSeenAt = t.FirstSeenAt
	}
	if !t.LastSeenAt.IsZero() && !t.LastSeenAt.Before(merged.LastSeenAt) {
		merged.LastSeenAt = t.LastSeenAt
		if strings.TrimSpace(t.LastTaskID) != "" {
			merged.LastTaskID = strings.TrimSpace(t.LastTaskID)
		}
		if t.LastScore >= 0 && t.LastTaskID != "" {
			merged.LastScore = t.LastScore
		}
		if strings.TrimSpace(t.LastSummary) != "" {
			merged.LastSummary = strings.TrimSpace(t.LastSummary)
		}
	} else if merged.LastSummary == "" && strings.TrimSpace(t.LastSummary) != "" {
		merged.LastSummary = strings.TrimSpace(t.LastSummary)
	}
	merged.UpdatedAt = now

	hj, mErr := json.Marshal(merged.Hosts)
	if mErr != nil {
		return TargetRecord{}, false, mErr
	}
	_, err = tx.Exec(ctx, `
		UPDATE targets
		SET company = $2, hosts = $3, first_seen_at = $4, last_seen_at = $5,
		    last_task_id = $6, last_score = $7, last_summary = $8, updated_at = $9
		WHERE id = $1
	`, merged.ID, merged.Company, hj, merged.FirstSeenAt, merged.LastSeenAt,
		merged.LastTaskID, merged.LastScore, merged.LastSummary, merged.UpdatedAt)
	if err != nil {
		return TargetRecord{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return TargetRecord{}, false, err
	}
	return merged, false, nil
}

func (s *PostgresStore) GetTargetByMainDomain(ctx context.Context, mainDomain string) (TargetRecord, error) {
	norm := strings.ToLower(strings.TrimSpace(mainDomain))
	var t TargetRecord
	var hostsRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, main_domain, company, hosts, first_seen_at, last_seen_at,
		       last_task_id, last_score, last_summary, created_at, updated_at
		FROM targets WHERE main_domain = $1
	`, norm).Scan(
		&t.ID, &t.MainDomain, &t.Company, &hostsRaw,
		&t.FirstSeenAt, &t.LastSeenAt, &t.LastTaskID,
		&t.LastScore, &t.LastSummary, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return TargetRecord{}, ErrNotFound
	}
	if err != nil {
		return TargetRecord{}, err
	}
	_ = json.Unmarshal(hostsRaw, &t.Hosts)
	if t.Hosts == nil {
		t.Hosts = []string{}
	}
	return t, nil
}

func (s *PostgresStore) GetTargetByID(ctx context.Context, id string) (TargetRecord, error) {
	var t TargetRecord
	var hostsRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, main_domain, company, hosts, first_seen_at, last_seen_at,
		       last_task_id, last_score, last_summary, created_at, updated_at
		FROM targets WHERE id = $1
	`, strings.TrimSpace(id)).Scan(
		&t.ID, &t.MainDomain, &t.Company, &hostsRaw,
		&t.FirstSeenAt, &t.LastSeenAt, &t.LastTaskID,
		&t.LastScore, &t.LastSummary, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return TargetRecord{}, ErrNotFound
	}
	if err != nil {
		return TargetRecord{}, err
	}
	_ = json.Unmarshal(hostsRaw, &t.Hosts)
	if t.Hosts == nil {
		t.Hosts = []string{}
	}
	return t, nil
}

func (s *PostgresStore) ListTargets(ctx context.Context) ([]TargetRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, main_domain, company, hosts, first_seen_at, last_seen_at,
		       last_task_id, last_score, last_summary, created_at, updated_at
		FROM targets
		ORDER BY last_seen_at DESC, main_domain ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TargetRecord, 0)
	for rows.Next() {
		var t TargetRecord
		var hostsRaw []byte
		if err := rows.Scan(
			&t.ID, &t.MainDomain, &t.Company, &hostsRaw,
			&t.FirstSeenAt, &t.LastSeenAt, &t.LastTaskID,
			&t.LastScore, &t.LastSummary, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(hostsRaw, &t.Hosts)
		if t.Hosts == nil {
			t.Hosts = []string{}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertTaskTarget(ctx context.Context, tt TaskTargetRecord) (bool, error) {
	if tt.CoveredAt.IsZero() {
		tt.CoveredAt = time.Now().UTC()
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO task_targets (task_id, target_id, main_domain, host, target_url, covered_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (task_id, target_id) DO NOTHING
	`, tt.TaskID, tt.TargetID, strings.ToLower(strings.TrimSpace(tt.MainDomain)),
		strings.ToLower(strings.TrimSpace(tt.Host)), strings.TrimSpace(tt.TargetURL), tt.CoveredAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *PostgresStore) ListTaskTargetsByTarget(ctx context.Context, targetID string) ([]TaskTargetRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT task_id, target_id, main_domain, host, target_url, covered_at
		FROM task_targets
		WHERE target_id = $1
		ORDER BY covered_at DESC
	`, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TaskTargetRecord, 0)
	for rows.Next() {
		var r TaskTargetRecord
		if err := rows.Scan(&r.TaskID, &r.TargetID, &r.MainDomain, &r.Host, &r.TargetURL, &r.CoveredAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListTaskTargetsByTask(ctx context.Context, taskID string) ([]TaskTargetRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT task_id, target_id, main_domain, host, target_url, covered_at
		FROM task_targets
		WHERE task_id = $1
		ORDER BY covered_at DESC
	`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TaskTargetRecord, 0)
	for rows.Next() {
		var r TaskTargetRecord
		if err := rows.Scan(&r.TaskID, &r.TargetID, &r.MainDomain, &r.Host, &r.TargetURL, &r.CoveredAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertAssessmentRun(ctx context.Context, run AssessmentRunRecord) (bool, error) {
	projectID := strings.TrimSpace(run.ProjectID)
	if projectID == "" {
		projectID = "global"
	}
	if run.Status == "" {
		run.Status = "pending"
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}

	// Ensure referenced project exists so FK never fails.
	if projectID != "global" {
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO projects (id, name, description, authorized, allowed_hosts, allowed_paths)
			VALUES ($1, $1, '自动创建项目', TRUE, '[]'::jsonb, '[]'::jsonb)
			ON CONFLICT (id) DO NOTHING
		`, projectID)
	}

	var existed bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assessment_runs WHERE id = $1)`, run.ID).Scan(&existed)

	_, err := s.pool.Exec(ctx, `
		INSERT INTO assessment_runs (id, project_id, status, score, requests_used, started_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET
			status = EXCLUDED.status,
			score = EXCLUDED.score,
			requests_used = EXCLUDED.requests_used,
			finished_at = COALESCE(EXCLUDED.finished_at, assessment_runs.finished_at)
	`, run.ID, projectID, run.Status, run.Score, run.RequestsUsed, run.StartedAt, run.FinishedAt)
	if err != nil {
		return false, err
	}
	return !existed, nil
}

func (s *PostgresStore) UpsertTaskAsset(ctx context.Context, ta TaskAssetRecord) (bool, error) {
	if strings.TrimSpace(ta.TaskID) == "" || strings.TrimSpace(ta.AssetID) == "" {
		return false, nil
	}
	var existed bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM task_assets WHERE task_id = $1 AND asset_id = $2)`, ta.TaskID, ta.AssetID).Scan(&existed)

	_, err := s.pool.Exec(ctx, `
		INSERT INTO task_assets (task_id, asset_id, target_id, tested, tested_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (task_id, asset_id) DO UPDATE SET
			target_id = CASE WHEN EXCLUDED.target_id <> '' THEN EXCLUDED.target_id ELSE task_assets.target_id END,
			tested = task_assets.tested OR EXCLUDED.tested,
			tested_at = COALESCE(EXCLUDED.tested_at, task_assets.tested_at)
	`, ta.TaskID, ta.AssetID, ta.TargetID, ta.Tested, ta.TestedAt)
	if err != nil {
		return false, err
	}
	return !existed, nil
}

func (s *PostgresStore) ListTaskTestedAssets(ctx context.Context, taskID string) (map[string]bool, error) {
	out := make(map[string]bool)
	rows, err := s.pool.Query(ctx, `
		SELECT asset_id FROM task_assets WHERE task_id = $1 AND tested = TRUE
	`, taskID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return out, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertCentralFinding(ctx context.Context, f CentralFinding) (CentralFinding, bool, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(f.ProjectID) == "" {
		f.ProjectID = "global"
	}
	if strings.TrimSpace(f.RunID) == "" {
		f.RunID = f.SourceTaskID
	}
	if strings.TrimSpace(f.SourceTaskID) == "" {
		f.SourceTaskID = f.RunID
	}
	if strings.TrimSpace(f.LastTaskID) == "" {
		f.LastTaskID = f.SourceTaskID
	}
	f.Status = NormalizeFindingStatus(f.Status)
	f.RetestStatus = f.Status
	f.Severity = NormalizeFindingSeverity(f.Severity)
	if f.CreatedAt.IsZero() {
		f.CreatedAt = now
	}
	if f.FirstSeenAt.IsZero() {
		f.FirstSeenAt = f.CreatedAt
	}
	if f.LastSeenAt.IsZero() {
		f.LastSeenAt = f.CreatedAt
	}
	if f.VerifyCount <= 0 {
		f.VerifyCount = 1
	}
	if f.Fingerprint == "" {
		f.Fingerprint = ComputeFindingFingerprint(f.Host, f.Path, f.ParamName, f.VulnType)
	}
	f.EvidenceIDs = MergeUniqueStrings(nil, f.EvidenceIDs)
	if f.Evidence == nil {
		f.Evidence = []FindingEvidenceItem{}
	}

	// Ensure referenced assessment_run exists so FK constraint never fails silently.
	if f.RunID != "" {
		if _, err := s.UpsertAssessmentRun(ctx, AssessmentRunRecord{
			ID:        f.RunID,
			ProjectID: f.ProjectID,
			Status:    "completed",
			StartedAt: f.FirstSeenAt,
		}); err != nil {
			return CentralFinding{}, false, err
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CentralFinding{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existing CentralFinding
	var evIDsRaw, evRaw []byte
	var targetIDPtr *string
	err = tx.QueryRow(ctx, `
		SELECT id, project_id, run_id, target_id, main_domain, host, path, param_name, vuln_type,
		       fingerprint, status, retest_status, severity, title, entry_point, auth_method,
		       summary, remediation, asset_id, source_task_id, last_task_id, verify_count,
		       evidence_ids, evidence, retest_note, first_seen_at, last_seen_at, retested_at, created_at
		FROM findings
		WHERE fingerprint = $1
		FOR UPDATE
	`, f.Fingerprint).Scan(
		&existing.ID, &existing.ProjectID, &existing.RunID, &targetIDPtr,
		&existing.MainDomain, &existing.Host, &existing.Path, &existing.ParamName, &existing.VulnType,
		&existing.Fingerprint, &existing.Status, &existing.RetestStatus, &existing.Severity,
		&existing.Title, &existing.EntryPoint, &existing.AuthMethod, &existing.Summary,
		&existing.Remediation, &existing.AssetID, &existing.SourceTaskID, &existing.LastTaskID,
		&existing.VerifyCount, &evIDsRaw, &evRaw, &existing.RetestNote,
		&existing.FirstSeenAt, &existing.LastSeenAt, &existing.RetestedAt, &existing.CreatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		evIDsJSON, _ := json.Marshal(f.EvidenceIDs)
		evJSON, _ := json.Marshal(f.Evidence)
		var tgtArg any
		if strings.TrimSpace(f.TargetID) != "" {
			tgtArg = strings.TrimSpace(f.TargetID)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO findings (
				id, project_id, run_id, playbook_id, entry_point, auth_method,
				severity, title, remediation, evidence_ids, retest_status, created_at,
				target_id, main_domain, host, path, param_name, vuln_type, fingerprint,
				status, summary, first_seen_at, last_seen_at, verify_count,
				source_task_id, last_task_id, evidence, asset_id, retest_note, retested_at
			) VALUES (
				$1,$2,$3,$4,$5,$6,
				$7,$8,$9,$10,$11,$12,
				$13,$14,$15,$16,$17,$18,$19,
				$20,$21,$22,$23,$24,
				$25,$26,$27,$28,$29,$30
			)
		`, f.ID, f.ProjectID, f.RunID, f.VulnType, f.EntryPoint, f.AuthMethod,
			f.Severity, f.Title, f.Remediation, evIDsJSON, f.RetestStatus, f.CreatedAt,
			tgtArg, f.MainDomain, f.Host, f.Path, f.ParamName, f.VulnType, f.Fingerprint,
			f.Status, f.Summary, f.FirstSeenAt, f.LastSeenAt, f.VerifyCount,
			f.SourceTaskID, f.LastTaskID, evJSON, f.AssetID, f.RetestNote, f.RetestedAt)
		if err != nil {
			return CentralFinding{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return CentralFinding{}, false, err
		}
		return f, true, nil
	}
	if err != nil {
		return CentralFinding{}, false, err
	}

	if targetIDPtr != nil {
		existing.TargetID = *targetIDPtr
	}
	_ = json.Unmarshal(evIDsRaw, &existing.EvidenceIDs)
	_ = json.Unmarshal(evRaw, &existing.Evidence)

	merged := mergeCentralFinding(existing, f)
	evIDsJSON, _ := json.Marshal(merged.EvidenceIDs)
	evJSON, _ := json.Marshal(merged.Evidence)
	var tgtArg any
	if strings.TrimSpace(merged.TargetID) != "" {
		tgtArg = strings.TrimSpace(merged.TargetID)
	}
	_, err = tx.Exec(ctx, `
		UPDATE findings
		SET target_id = $2, main_domain = $3, severity = $4, title = $5,
		    summary = $6, remediation = $7, evidence_ids = $8, evidence = $9,
		    first_seen_at = $10, last_seen_at = $11, verify_count = $12,
		    last_task_id = $13, status = $14, retest_status = $15,
		    retest_note = $16, retested_at = $17, asset_id = $18
		WHERE id = $1
	`, merged.ID, tgtArg, merged.MainDomain, merged.Severity, merged.Title,
		merged.Summary, merged.Remediation, evIDsJSON, evJSON,
		merged.FirstSeenAt, merged.LastSeenAt, merged.VerifyCount,
		merged.LastTaskID, merged.Status, merged.RetestStatus,
		merged.RetestNote, merged.RetestedAt, merged.AssetID)
	if err != nil {
		return CentralFinding{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CentralFinding{}, false, err
	}
	return merged, false, nil
}

func (s *PostgresStore) GetCentralFindingByID(ctx context.Context, id string) (CentralFinding, error) {
	var f CentralFinding
	var evIDsRaw, evRaw []byte
	var targetIDPtr *string
	err := s.pool.QueryRow(ctx, `
		SELECT id, project_id, run_id, target_id, main_domain, host, path, param_name, vuln_type,
		       fingerprint, status, retest_status, severity, title, entry_point, auth_method,
		       summary, remediation, asset_id, source_task_id, last_task_id, verify_count,
		       evidence_ids, evidence, retest_note, first_seen_at, last_seen_at, retested_at, created_at
		FROM findings
		WHERE id = $1
	`, strings.TrimSpace(id)).Scan(
		&f.ID, &f.ProjectID, &f.RunID, &targetIDPtr,
		&f.MainDomain, &f.Host, &f.Path, &f.ParamName, &f.VulnType,
		&f.Fingerprint, &f.Status, &f.RetestStatus, &f.Severity,
		&f.Title, &f.EntryPoint, &f.AuthMethod, &f.Summary,
		&f.Remediation, &f.AssetID, &f.SourceTaskID, &f.LastTaskID,
		&f.VerifyCount, &evIDsRaw, &evRaw, &f.RetestNote,
		&f.FirstSeenAt, &f.LastSeenAt, &f.RetestedAt, &f.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return CentralFinding{}, ErrNotFound
	}
	if err != nil {
		return CentralFinding{}, err
	}
	if targetIDPtr != nil {
		f.TargetID = *targetIDPtr
	}
	_ = json.Unmarshal(evIDsRaw, &f.EvidenceIDs)
	_ = json.Unmarshal(evRaw, &f.Evidence)
	if f.EvidenceIDs == nil {
		f.EvidenceIDs = []string{}
	}
	if f.Evidence == nil {
		f.Evidence = []FindingEvidenceItem{}
	}
	return f, nil
}

func (s *PostgresStore) ListCentralFindings(ctx context.Context, q FindingQuery) ([]CentralFinding, error) {
	conds := make([]string, 0, 5)
	args := make([]any, 0, 6)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if v := strings.TrimSpace(q.TargetID); v != "" {
		conds = append(conds, fmt.Sprintf("target_id = %s", addArg(v)))
	}
	if v := strings.ToLower(strings.TrimSpace(q.MainDomain)); v != "" {
		conds = append(conds, fmt.Sprintf("main_domain = %s", addArg(v)))
	}
	if v := strings.TrimSpace(q.TaskID); v != "" {
		ph := addArg(v)
		conds = append(conds, fmt.Sprintf("(source_task_id = %s OR last_task_id = %s OR run_id = %s)", ph, ph, ph))
	}
	if v := strings.ToLower(strings.TrimSpace(q.Status)); v != "" && v != "all" {
		conds = append(conds, fmt.Sprintf("LOWER(status) = %s", addArg(v)))
	}
	if v := strings.ToLower(strings.TrimSpace(q.Severity)); v != "" && v != "all" {
		conds = append(conds, fmt.Sprintf("LOWER(severity) = %s", addArg(v)))
	}

	whereSQL := ""
	if len(conds) > 0 {
		whereSQL = "WHERE " + strings.Join(conds, " AND ")
	}
	limitSQL := ""
	if q.Limit > 0 {
		limitSQL = fmt.Sprintf("LIMIT %s", addArg(q.Limit))
	}

	querySQL := fmt.Sprintf(`
		SELECT id, project_id, run_id, target_id, main_domain, host, path, param_name, vuln_type,
		       fingerprint, status, retest_status, severity, title, entry_point, auth_method,
		       summary, remediation, asset_id, source_task_id, last_task_id, verify_count,
		       evidence_ids, evidence, retest_note, first_seen_at, last_seen_at, retested_at, created_at
		FROM findings
		%s
		ORDER BY
			CASE LOWER(severity)
				WHEN 'critical' THEN 5
				WHEN 'high' THEN 4
				WHEN 'medium' THEN 3
				WHEN 'low' THEN 2
				ELSE 1
			END DESC,
			last_seen_at DESC
		%s
	`, whereSQL, limitSQL)

	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]CentralFinding, 0)
	for rows.Next() {
		var f CentralFinding
		var evIDsRaw, evRaw []byte
		var targetIDPtr *string
		if err := rows.Scan(
			&f.ID, &f.ProjectID, &f.RunID, &targetIDPtr,
			&f.MainDomain, &f.Host, &f.Path, &f.ParamName, &f.VulnType,
			&f.Fingerprint, &f.Status, &f.RetestStatus, &f.Severity,
			&f.Title, &f.EntryPoint, &f.AuthMethod, &f.Summary,
			&f.Remediation, &f.AssetID, &f.SourceTaskID, &f.LastTaskID,
			&f.VerifyCount, &evIDsRaw, &evRaw, &f.RetestNote,
			&f.FirstSeenAt, &f.LastSeenAt, &f.RetestedAt, &f.CreatedAt,
		); err != nil {
			return nil, err
		}
		if targetIDPtr != nil {
			f.TargetID = *targetIDPtr
		}
		_ = json.Unmarshal(evIDsRaw, &f.EvidenceIDs)
		_ = json.Unmarshal(evRaw, &f.Evidence)
		if f.EvidenceIDs == nil {
			f.EvidenceIDs = []string{}
		}
		if f.Evidence == nil {
			f.Evidence = []FindingEvidenceItem{}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpdateCentralFindingStatus(ctx context.Context, findingID, taskID, toStatus, reason, changedBy string) error {
	normTo := NormalizeFindingStatus(toStatus)
	now := time.Now().UTC()
	if strings.TrimSpace(changedBy) == "" {
		changedBy = "system"
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM findings WHERE id = $1 FOR UPDATE`, findingID).Scan(&prevStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
		UPDATE findings
		SET status = $2, retest_status = $2, retest_note = $3, retested_at = $4, last_seen_at = GREATEST(last_seen_at, $4)
		WHERE id = $1
	`, findingID, normTo, strings.TrimSpace(reason), now)
	if err != nil {
		return err
	}

	histID := DeterministicHistoryID(findingID, taskID, prevStatus, normTo, fmt.Sprintf("%d", now.UnixNano()))
	_, err = tx.Exec(ctx, `
		INSERT INTO finding_status_history (id, finding_id, task_id, from_status, to_status, reason, changed_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO NOTHING
	`, histID, findingID, taskID, prevStatus, normTo, strings.TrimSpace(reason), changedBy, now)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) RecordFindingStatusHistory(ctx context.Context, rec FindingStatusHistoryRecord) (bool, error) {
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = DeterministicHistoryID(rec.FindingID, rec.TaskID, rec.FromStatus, rec.ToStatus)
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(rec.ChangedBy) == "" {
		rec.ChangedBy = "system"
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO finding_status_history (id, finding_id, task_id, from_status, to_status, reason, changed_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO NOTHING
	`, rec.ID, rec.FindingID, rec.TaskID, rec.FromStatus, NormalizeFindingStatus(rec.ToStatus),
		strings.TrimSpace(rec.Reason), rec.ChangedBy, rec.CreatedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *PostgresStore) ListFindingStatusHistory(ctx context.Context, findingID string) ([]FindingStatusHistoryRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, finding_id, task_id, from_status, to_status, reason, changed_by, created_at
		FROM finding_status_history
		WHERE finding_id = $1
		ORDER BY created_at DESC
	`, strings.TrimSpace(findingID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]FindingStatusHistoryRecord, 0)
	for rows.Next() {
		var r FindingStatusHistoryRecord
		if err := rows.Scan(&r.ID, &r.FindingID, &r.TaskID, &r.FromStatus, &r.ToStatus, &r.Reason, &r.ChangedBy, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// mergeCentralFinding merges an incoming observation into an existing fingerprinted finding idempotently.
func mergeCentralFinding(existing, incoming CentralFinding) CentralFinding {
	merged := existing
	if merged.TargetID == "" && incoming.TargetID != "" {
		merged.TargetID = incoming.TargetID
	}
	if merged.MainDomain == "" && incoming.MainDomain != "" {
		merged.MainDomain = incoming.MainDomain
	}
	if merged.AssetID == "" && incoming.AssetID != "" {
		merged.AssetID = incoming.AssetID
	}
	if SeverityRank(incoming.Severity) > SeverityRank(merged.Severity) {
		merged.Severity = incoming.Severity
	}
	if len(strings.TrimSpace(incoming.Summary)) > len(strings.TrimSpace(merged.Summary)) {
		merged.Summary = strings.TrimSpace(incoming.Summary)
	}
	if len(strings.TrimSpace(incoming.Remediation)) > len(strings.TrimSpace(merged.Remediation)) {
		merged.Remediation = strings.TrimSpace(incoming.Remediation)
	}
	if !incoming.FirstSeenAt.IsZero() && incoming.FirstSeenAt.Before(merged.FirstSeenAt) {
		merged.FirstSeenAt = incoming.FirstSeenAt
	}
	if !incoming.LastSeenAt.IsZero() && incoming.LastSeenAt.After(merged.LastSeenAt) {
		merged.LastSeenAt = incoming.LastSeenAt
	}
	merged.EvidenceIDs = MergeUniqueStrings(merged.EvidenceIDs, incoming.EvidenceIDs)
	merged.Evidence = mergeFindingEvidence(merged.Evidence, incoming.Evidence)

	// Only increment verify_count when observed by a distinct task (keeps backfill strictly idempotent).
	incomingTask := strings.TrimSpace(incoming.LastTaskID)
	if incomingTask != "" && incomingTask != merged.LastTaskID && incomingTask != merged.SourceTaskID {
		alreadyRecorded := false
		for _, ev := range existing.Evidence {
			if ev.TaskID == incomingTask {
				alreadyRecorded = true
				break
			}
		}
		if !alreadyRecorded {
			merged.VerifyCount++
		}
		if !incoming.LastSeenAt.Before(existing.LastSeenAt) {
			merged.LastTaskID = incomingTask
		}
	}
	// Preserve explicit retest status updates if newer.
	if incoming.RetestedAt != nil && (merged.RetestedAt == nil || incoming.RetestedAt.After(*merged.RetestedAt)) {
		merged.Status = incoming.Status
		merged.RetestStatus = incoming.Status
		merged.RetestNote = incoming.RetestNote
		merged.RetestedAt = incoming.RetestedAt
	}
	return merged
}

func mergeFindingEvidence(existing, incoming []FindingEvidenceItem) []FindingEvidenceItem {
	byTask := make(map[string]FindingEvidenceItem, len(existing)+len(incoming))
	order := make([]string, 0, len(existing)+len(incoming))
	add := func(item FindingEvidenceItem) {
		key := strings.TrimSpace(item.TaskID)
		if key == "" {
			key = "default"
		}
		if cur, ok := byTask[key]; ok {
			cur.TrafficIDs = MergeUniqueStrings(cur.TrafficIDs, item.TrafficIDs)
			if len(item.Summary) > len(cur.Summary) {
				cur.Summary = item.Summary
			}
			if item.RecordedAt.After(cur.RecordedAt) {
				cur.RecordedAt = item.RecordedAt
			}
			byTask[key] = cur
			return
		}
		item.TrafficIDs = MergeUniqueStrings(nil, item.TrafficIDs)
		byTask[key] = item
		order = append(order, key)
	}
	for _, it := range existing {
		add(it)
	}
	for _, it := range incoming {
		add(it)
	}
	out := make([]FindingEvidenceItem, 0, len(order))
	for _, k := range order {
		out = append(out, byTask[k])
	}
	return out
}
