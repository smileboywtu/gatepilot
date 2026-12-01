package graph

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGSQLQueries defines parameterized PostgreSQL statements matching internal/db/migrations/001_init.sql.
var PGSQLQueries = struct {
	UpsertAssetNode           string
	ListAssetNodesByProject   string
	DeleteAssetNodesByProject string
	UpsertAssetEdge           string
	ListAssetEdgesByProject   string
	DeleteAssetEdgesByProject string

	InsertAssessmentRun       string
	UpdateAssessmentRun       string
	SelectAssessmentRunByID   string
	ListAssessmentRuns        string
	ListAssessmentRunsByProj  string

	InsertExplorationStep     string
	ListExplorationStepsByRun string

	InsertFinding             string
	ListFindings              string
	ListFindingsByRun         string
	UpdateFindingRetestStatus string
}{
	UpsertAssetNode: `
		INSERT INTO asset_nodes (id, project_id, node_type, name, metadata, created_at, first_seen_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6, $6)
		ON CONFLICT (id) DO UPDATE SET
			node_type = COALESCE(NULLIF(EXCLUDED.node_type, ''), asset_nodes.node_type),
			name = COALESCE(NULLIF(EXCLUDED.name, ''), asset_nodes.name),
			metadata = (
				COALESCE(asset_nodes.metadata, '{}'::jsonb)
				|| COALESCE(
					(SELECT jsonb_object_agg(k, v)
					 FROM jsonb_each(COALESCE(EXCLUDED.metadata, '{}'::jsonb)) AS e(k, v)
					 WHERE v IS NOT NULL
					   AND v <> '""'::jsonb
					   AND v <> '[]'::jsonb
					   AND v <> '{}'::jsonb
					   AND NOT (k = 'auth_method' AND v = '"unknown"'::jsonb)),
					'{}'::jsonb
				)
				|| CASE
					WHEN jsonb_typeof(asset_nodes.metadata->'observed_defenses') = 'array'
					  OR jsonb_typeof(EXCLUDED.metadata->'observed_defenses') = 'array'
					THEN jsonb_build_object(
						'observed_defenses',
						COALESCE((
							SELECT jsonb_agg(val ORDER BY val)
							FROM (
								SELECT DISTINCT val
								FROM (
									SELECT jsonb_array_elements_text(
										CASE WHEN jsonb_typeof(asset_nodes.metadata->'observed_defenses') = 'array'
										     THEN asset_nodes.metadata->'observed_defenses'
										     ELSE '[]'::jsonb END
									) AS val
									UNION
									SELECT jsonb_array_elements_text(
										CASE WHEN jsonb_typeof(EXCLUDED.metadata->'observed_defenses') = 'array'
										     THEN EXCLUDED.metadata->'observed_defenses'
										     ELSE '[]'::jsonb END
									) AS val
								) raw_vals
								WHERE btrim(val) <> ''
							) dedup_vals
						), '[]'::jsonb)
					)
					ELSE '{}'::jsonb
				END
			),
			first_seen_at = LEAST(COALESCE(asset_nodes.first_seen_at, asset_nodes.created_at), EXCLUDED.first_seen_at),
			last_seen_at = GREATEST(COALESCE(asset_nodes.last_seen_at, asset_nodes.created_at), EXCLUDED.last_seen_at)
	`,
	ListAssetNodesByProject: `
		SELECT id, project_id, node_type, name, metadata, created_at,
		       COALESCE(first_seen_at, created_at), COALESCE(last_seen_at, created_at)
		FROM asset_nodes
		WHERE project_id = $1
		ORDER BY created_at ASC, id ASC
	`,
	DeleteAssetNodesByProject: `
		DELETE FROM asset_nodes WHERE project_id = $1
	`,
	UpsertAssetEdge: `
		INSERT INTO asset_edges (id, project_id, source_node_id, target_node_id, relation, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET
			source_node_id = EXCLUDED.source_node_id,
			target_node_id = EXCLUDED.target_node_id,
			relation = EXCLUDED.relation
	`,
	ListAssetEdgesByProject: `
		SELECT id, project_id, source_node_id, target_node_id, relation, created_at
		FROM asset_edges
		WHERE project_id = $1
		ORDER BY created_at ASC, id ASC
	`,
	DeleteAssetEdgesByProject: `
		DELETE FROM asset_edges WHERE project_id = $1
	`,
	InsertAssessmentRun: `
		INSERT INTO assessment_runs (id, project_id, status, score, requests_used, started_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET
			status = EXCLUDED.status,
			score = EXCLUDED.score,
			requests_used = EXCLUDED.requests_used,
			finished_at = EXCLUDED.finished_at
	`,
	UpdateAssessmentRun: `
		UPDATE assessment_runs
		SET status = $2, score = $3, requests_used = $4, finished_at = $5
		WHERE id = $1
	`,
	SelectAssessmentRunByID: `
		SELECT id, project_id, status, score, requests_used, started_at, finished_at
		FROM assessment_runs
		WHERE id = $1
	`,
	ListAssessmentRuns: `
		SELECT id, project_id, status, score, requests_used, started_at, finished_at
		FROM assessment_runs
		ORDER BY started_at DESC
	`,
	ListAssessmentRunsByProj: `
		SELECT id, project_id, status, score, requests_used, started_at, finished_at
		FROM assessment_runs
		WHERE project_id = $1
		ORDER BY started_at DESC
	`,
	InsertExplorationStep: `
		INSERT INTO exploration_steps (id, run_id, asset_node_id, playbook_id, intent, outcome, summary, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET
			outcome = EXCLUDED.outcome,
			summary = EXCLUDED.summary
	`,
	ListExplorationStepsByRun: `
		SELECT id, run_id, asset_node_id, playbook_id, intent, outcome, summary, created_at
		FROM exploration_steps
		WHERE run_id = $1
		ORDER BY created_at ASC, id ASC
	`,
	InsertFinding: `
		INSERT INTO findings (
			id, project_id, run_id, playbook_id, entry_point, auth_method,
			severity, title, remediation, evidence_ids, retest_status, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (id) DO UPDATE SET
			severity = EXCLUDED.severity,
			title = EXCLUDED.title,
			remediation = EXCLUDED.remediation,
			evidence_ids = EXCLUDED.evidence_ids,
			retest_status = EXCLUDED.retest_status
	`,
	ListFindings: `
		SELECT id, project_id, COALESCE(run_id, ''), playbook_id, entry_point, auth_method,
		       severity, title, remediation, evidence_ids, retest_status, created_at
		FROM findings
		ORDER BY created_at ASC, id ASC
	`,
	ListFindingsByRun: `
		SELECT id, project_id, COALESCE(run_id, ''), playbook_id, entry_point, auth_method,
		       severity, title, remediation, evidence_ids, retest_status, created_at
		FROM findings
		WHERE run_id = $1
		ORDER BY created_at ASC, id ASC
	`,
	UpdateFindingRetestStatus: `
		UPDATE findings SET retest_status = $2 WHERE id = $1
	`,
}

// PostgresGraphStore implements GraphStore backed by PostgreSQL via pgxpool.
type PostgresGraphStore struct {
	pool *pgxpool.Pool
}

// NewPostgresGraphStore wraps an existing pgxpool.Pool as a GraphStore.
func NewPostgresGraphStore(pool *pgxpool.Pool) *PostgresGraphStore {
	return &PostgresGraphStore{pool: pool}
}

func (s *PostgresGraphStore) SaveAssetGraph(ctx context.Context, g AssetGraph) error {
	if g.ProjectID == "" {
		return errors.New("project_id is required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, PGSQLQueries.DeleteAssetEdgesByProject, g.ProjectID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, PGSQLQueries.DeleteAssetNodesByProject, g.ProjectID); err != nil {
		return err
	}

	now := time.Now().UTC()
	for _, n := range g.Nodes {
		if n.ProjectID == "" {
			n.ProjectID = g.ProjectID
		}
		if n.CreatedAt.IsZero() {
			n.CreatedAt = now
		}
		metaJSON, err := json.Marshal(nonNilMap(n.Metadata))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, PGSQLQueries.UpsertAssetNode,
			n.ID, n.ProjectID, n.NodeType, n.Name, metaJSON, n.CreatedAt,
		); err != nil {
			return err
		}
	}
	for _, e := range g.Edges {
		if e.ProjectID == "" {
			e.ProjectID = g.ProjectID
		}
		if e.CreatedAt.IsZero() {
			e.CreatedAt = now
		}
		if _, err := tx.Exec(ctx, PGSQLQueries.UpsertAssetEdge,
			e.ID, e.ProjectID, e.SourceNodeID, e.TargetNodeID, e.Relation, e.CreatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *PostgresGraphStore) GetAssetGraph(ctx context.Context, projectID string) (AssetGraph, error) {
	out := AssetGraph{
		ProjectID: projectID,
		Nodes:     make([]AssetNode, 0),
		Edges:     make([]AssetEdge, 0),
	}
	rows, err := s.pool.Query(ctx, PGSQLQueries.ListAssetNodesByProject, projectID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var n AssetNode
		var metaRaw []byte
		if err := rows.Scan(&n.ID, &n.ProjectID, &n.NodeType, &n.Name, &metaRaw, &n.CreatedAt, &n.FirstSeenAt, &n.LastSeenAt); err != nil {
			return out, err
		}
		n.Metadata = make(map[string]any)
		_ = json.Unmarshal(metaRaw, &n.Metadata)
		out.Nodes = append(out.Nodes, n)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	erows, err := s.pool.Query(ctx, PGSQLQueries.ListAssetEdgesByProject, projectID)
	if err != nil {
		return out, err
	}
	defer erows.Close()
	for erows.Next() {
		var e AssetEdge
		if err := erows.Scan(&e.ID, &e.ProjectID, &e.SourceNodeID, &e.TargetNodeID, &e.Relation, &e.CreatedAt); err != nil {
			return out, err
		}
		out.Edges = append(out.Edges, e)
	}
	return out, erows.Err()
}

func (s *PostgresGraphStore) UpsertAssetNode(ctx context.Context, node AssetNode) error {
	if node.CreatedAt.IsZero() {
		node.CreatedAt = time.Now().UTC()
	}
	metaJSON, err := json.Marshal(nonNilMap(node.Metadata))
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, PGSQLQueries.UpsertAssetNode,
		node.ID, node.ProjectID, node.NodeType, node.Name, metaJSON, node.CreatedAt)
	return err
}

func (s *PostgresGraphStore) UpsertAssetEdge(ctx context.Context, edge AssetEdge) error {
	if edge.CreatedAt.IsZero() {
		edge.CreatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, PGSQLQueries.UpsertAssetEdge,
		edge.ID, edge.ProjectID, edge.SourceNodeID, edge.TargetNodeID, edge.Relation, edge.CreatedAt)
	return err
}

func (s *PostgresGraphStore) CreateRun(ctx context.Context, run AssessmentRun) error {
	if run.Status == "" {
		run.Status = RunStatusPending
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, PGSQLQueries.InsertAssessmentRun,
		run.ID, run.ProjectID, run.Status, run.Score, run.RequestsUsed, run.StartedAt, run.FinishedAt)
	return err
}

func (s *PostgresGraphStore) UpdateRun(ctx context.Context, run AssessmentRun) error {
	tag, err := s.pool.Exec(ctx, PGSQLQueries.UpdateAssessmentRun,
		run.ID, run.Status, run.Score, run.RequestsUsed, run.FinishedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresGraphStore) GetRun(ctx context.Context, runID string) (AssessmentRun, error) {
	var r AssessmentRun
	err := s.pool.QueryRow(ctx, PGSQLQueries.SelectAssessmentRunByID, runID).Scan(
		&r.ID, &r.ProjectID, &r.Status, &r.Score, &r.RequestsUsed, &r.StartedAt, &r.FinishedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return AssessmentRun{}, ErrNotFound
	}
	return r, err
}

func (s *PostgresGraphStore) ListRuns(ctx context.Context, projectID string) ([]AssessmentRun, error) {
	var rows pgx.Rows
	var err error
	if projectID != "" {
		rows, err = s.pool.Query(ctx, PGSQLQueries.ListAssessmentRunsByProj, projectID)
	} else {
		rows, err = s.pool.Query(ctx, PGSQLQueries.ListAssessmentRuns)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AssessmentRun, 0)
	for rows.Next() {
		var r AssessmentRun
		if err := rows.Scan(&r.ID, &r.ProjectID, &r.Status, &r.Score, &r.RequestsUsed, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresGraphStore) AddExplorationStep(ctx context.Context, step ExplorationStep) error {
	if step.Outcome == "" {
		step.Outcome = OutcomePending
	}
	if step.CreatedAt.IsZero() {
		step.CreatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, PGSQLQueries.InsertExplorationStep,
		step.ID, step.RunID, step.AssetNodeID, step.PlaybookID, step.Intent, step.Outcome, step.Summary, step.CreatedAt)
	return err
}

func (s *PostgresGraphStore) GetExplorationGraph(ctx context.Context, runID string) (ExplorationGraph, error) {
	rows, err := s.pool.Query(ctx, PGSQLQueries.ListExplorationStepsByRun, runID)
	if err != nil {
		return ExplorationGraph{}, err
	}
	defer rows.Close()

	steps := make([]ExplorationStep, 0)
	for rows.Next() {
		var st ExplorationStep
		if err := rows.Scan(&st.ID, &st.RunID, &st.AssetNodeID, &st.PlaybookID, &st.Intent, &st.Outcome, &st.Summary, &st.CreatedAt); err != nil {
			return ExplorationGraph{}, err
		}
		steps = append(steps, st)
	}
	if err := rows.Err(); err != nil {
		return ExplorationGraph{}, err
	}
	return ExplorationGraph{
		RunID: runID,
		Steps: steps,
		Edges: BuildExplorationEdges(steps),
	}, nil
}

func (s *PostgresGraphStore) SaveFinding(ctx context.Context, f Finding) error {
	if f.RetestStatus == "" {
		f.RetestStatus = RetestStatusOpen
	}
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now().UTC()
	}
	ev := f.EvidenceIDs
	if ev == nil {
		ev = []string{}
	}
	evJSON, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, PGSQLQueries.InsertFinding,
		f.ID, f.ProjectID, f.RunID, f.PlaybookID, f.EntryPoint, f.AuthMethod,
		f.Severity, f.Title, f.Remediation, evJSON, f.RetestStatus, f.CreatedAt)
	return err
}

func (s *PostgresGraphStore) ListFindings(ctx context.Context, runID string) ([]Finding, error) {
	var rows pgx.Rows
	var err error
	if runID != "" {
		rows, err = s.pool.Query(ctx, PGSQLQueries.ListFindingsByRun, runID)
	} else {
		rows, err = s.pool.Query(ctx, PGSQLQueries.ListFindings)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Finding, 0)
	for rows.Next() {
		var f Finding
		var evRaw []byte
		if err := rows.Scan(
			&f.ID, &f.ProjectID, &f.RunID, &f.PlaybookID, &f.EntryPoint, &f.AuthMethod,
			&f.Severity, &f.Title, &f.Remediation, &evRaw, &f.RetestStatus, &f.CreatedAt,
		); err != nil {
			return nil, err
		}
		f.EvidenceIDs = make([]string, 0)
		_ = json.Unmarshal(evRaw, &f.EvidenceIDs)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *PostgresGraphStore) UpdateFindingRetestStatus(ctx context.Context, findingID, status string) error {
	tag, err := s.pool.Exec(ctx, PGSQLQueries.UpdateFindingRetestStatus, findingID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAssetNodes removes the specified asset nodes (asset_edges cascade via FK).
func (s *PostgresGraphStore) DeleteAssetNodes(ctx context.Context, nodeIDs []string) (int64, error) {
	if len(nodeIDs) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM asset_nodes WHERE id = ANY($1)`, nodeIDs)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
