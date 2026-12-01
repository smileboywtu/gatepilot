package db

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// PostgresStore implements Store backed by PostgreSQL via pgxpool.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore connects to PostgreSQL and applies embedded SQL migrations.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	s := &PostgresStore{pool: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}
	return s, nil
}

func (s *PostgresStore) migrate(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	for _, file := range []string{
		"migrations/001_init.sql",
		"migrations/002_target_centric.sql",
		"migrations/003_append_findings_asset_merge.sql",
		"migrations/004_worker_traces.sql",
		"migrations/005_agent_traces.sql",
		"migrations/006_traffic_probe_meta.sql",
		"migrations/007_findings_run_id_nullable.sql",
		"migrations/008_conversations_and_delete_audit.sql",
	} {
		var alreadyApplied bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, file).Scan(&alreadyApplied); err != nil {
			return fmt.Errorf("check migration %s: %w", file, err)
		}
		if alreadyApplied {
			continue
		}
		// Legacy bootstrap safety: if 003 was already applied before schema_migrations existed,
		// 002 has already run and its unique fingerprint index was intentionally replaced by 003.
		if file == "migrations/002_target_centric.sql" {
			var superseded bool
			if err := s.pool.QueryRow(ctx, `
				SELECT to_regclass('public.targets') IS NOT NULL
				   AND to_regclass('public.finding_status_history') IS NOT NULL
				   AND to_regclass('public.idx_findings_fingerprint') IS NOT NULL
			`).Scan(&superseded); err == nil && superseded {
				if _, err := s.pool.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT (version) DO NOTHING`, file); err != nil {
					return fmt.Errorf("record superseded migration %s: %w", file, err)
				}
				continue
			}
		}

		sqlBytes, err := migrationsFS.ReadFile(file)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, string(sqlBytes)); err != nil {
			return fmt.Errorf("apply %s: %w", file, err)
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT (version) DO NOTHING`, file); err != nil {
			return fmt.Errorf("record migration %s: %w", file, err)
		}
	}
	if _, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS gatepilot_kv_state (
			key TEXT PRIMARY KEY,
			value BYTEA NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return err
	}
	// Ensure the default "global" project row exists so asset_nodes/asset_edges FK constraints always succeed.
	_, err := s.pool.Exec(ctx, `
		INSERT INTO projects (id, name, description, authorized, allowed_hosts, allowed_paths)
		VALUES ('global', '全局资产库', 'GatePilot 默认全局项目', TRUE, '[]'::jsonb, '[]'::jsonb)
		ON CONFLICT (id) DO NOTHING
	`)
	return err
}

func (s *PostgresStore) CreateProject(ctx context.Context, p Project) error {
	hostsJSON, err := json.Marshal(p.AllowedHosts)
	if err != nil {
		return err
	}
	pathsJSON, err := json.Marshal(p.AllowedPaths)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now

	_, err = s.pool.Exec(ctx, `
		INSERT INTO projects (
			id, name, description, authorized, allowed_hosts, allowed_paths,
			max_qps, max_requests, dye_header, dye_value, credential_pref, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			description = EXCLUDED.description,
			authorized = EXCLUDED.authorized,
			allowed_hosts = EXCLUDED.allowed_hosts,
			allowed_paths = EXCLUDED.allowed_paths,
			max_qps = EXCLUDED.max_qps,
			max_requests = EXCLUDED.max_requests,
			dye_header = EXCLUDED.dye_header,
			dye_value = EXCLUDED.dye_value,
			credential_pref = EXCLUDED.credential_pref,
			updated_at = EXCLUDED.updated_at
	`, p.ID, p.Name, p.Description, p.Authorized, hostsJSON, pathsJSON,
		p.MaxQPS, p.MaxRequests, p.DyeHeader, p.DyeValue, p.CredentialPref, p.CreatedAt, p.UpdatedAt)
	return err
}

func (s *PostgresStore) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, description, authorized, allowed_hosts, allowed_paths,
		       max_qps, max_requests, dye_header, dye_value, credential_pref, created_at, updated_at
		FROM projects
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Project
	for rows.Next() {
		var p Project
		var hostsRaw, pathsRaw []byte
		if err := rows.Scan(
			&p.ID, &p.Name, &p.Description, &p.Authorized, &hostsRaw, &pathsRaw,
			&p.MaxQPS, &p.MaxRequests, &p.DyeHeader, &p.DyeValue, &p.CredentialPref, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(hostsRaw, &p.AllowedHosts)
		_ = json.Unmarshal(pathsRaw, &p.AllowedPaths)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetProject(ctx context.Context, id string) (Project, error) {
	var p Project
	var hostsRaw, pathsRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, description, authorized, allowed_hosts, allowed_paths,
		       max_qps, max_requests, dye_header, dye_value, credential_pref, created_at, updated_at
		FROM projects
		WHERE id = $1
	`, id).Scan(
		&p.ID, &p.Name, &p.Description, &p.Authorized, &hostsRaw, &pathsRaw,
		&p.MaxQPS, &p.MaxRequests, &p.DyeHeader, &p.DyeValue, &p.CredentialPref, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, err
	}
	_ = json.Unmarshal(hostsRaw, &p.AllowedHosts)
	_ = json.Unmarshal(pathsRaw, &p.AllowedPaths)
	return p, nil
}

func (s *PostgresStore) SaveTraffic(ctx context.Context, rec TrafficRecord) error {
	reqH, err := json.Marshal(rec.ReqHeaders)
	if err != nil {
		return err
	}
	respH, err := json.Marshal(rec.RespHeaders)
	if err != nil {
		return err
	}
	probeMeta := rec.ProbeMeta
	if probeMeta == nil {
		probeMeta = map[string]string{}
	}
	probeMetaJSON, err := json.Marshal(probeMeta)
	if err != nil {
		return err
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO traffic_records (
			id, project_id, run_id, step_id, asset_node_id, method, url,
			req_headers, req_body, status_code, resp_headers, resp_body,
			duration_ms, dyed, probe_meta, error_message, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
	`, rec.ID, rec.ProjectID, rec.RunID, rec.StepID, rec.AssetNodeID, rec.Method, rec.URL,
		reqH, rec.ReqBody, rec.StatusCode, respH, rec.RespBody,
		rec.DurationMs, rec.Dyed, probeMetaJSON, rec.ErrorMessage, rec.CreatedAt)
	return err
}

func (s *PostgresStore) ListTraffic(ctx context.Context, runID string, limit int) ([]TrafficRecord, error) {
	recs, _, err := s.QueryTraffic(ctx, TrafficQuery{RunID: runID, Limit: limit})
	return recs, err
}

func (s *PostgresStore) QueryTraffic(ctx context.Context, q TrafficQuery) ([]TrafficRecord, int, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	conds := make([]string, 0, 3)
	args := make([]any, 0, 5)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if runID := strings.TrimSpace(q.RunID); runID != "" {
		conds = append(conds, fmt.Sprintf("run_id = %s", addArg(runID)))
	}
	if method := strings.ToUpper(strings.TrimSpace(q.Method)); method != "" && method != "ALL" {
		conds = append(conds, fmt.Sprintf("UPPER(method) = %s", addArg(method)))
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		ph := addArg("%" + search + "%")
		conds = append(conds, fmt.Sprintf("(url ILIKE %s OR id ILIKE %s)", ph, ph))
	}

	whereSQL := ""
	if len(conds) > 0 {
		whereSQL = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	countSQL := "SELECT COUNT(*) FROM traffic_records " + whereSQL
	if err := s.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limitPH := addArg(limit)
	offsetPH := addArg(offset)
	querySQL := fmt.Sprintf(`
		SELECT id, project_id, run_id, step_id, asset_node_id, method, url,
		       req_headers, req_body, status_code, resp_headers, resp_body,
		       duration_ms, dyed, probe_meta, error_message, created_at
		FROM traffic_records
		%s
		ORDER BY created_at DESC
		LIMIT %s OFFSET %s
	`, whereSQL, limitPH, offsetPH)

	rows, err := s.pool.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []TrafficRecord
	for rows.Next() {
		var rec TrafficRecord
		var reqH, respH, probeMetaRaw []byte
		if err := rows.Scan(
			&rec.ID, &rec.ProjectID, &rec.RunID, &rec.StepID, &rec.AssetNodeID, &rec.Method, &rec.URL,
			&reqH, &rec.ReqBody, &rec.StatusCode, &respH, &rec.RespBody,
			&rec.DurationMs, &rec.Dyed, &probeMetaRaw, &rec.ErrorMessage, &rec.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		_ = json.Unmarshal(reqH, &rec.ReqHeaders)
		_ = json.Unmarshal(respH, &rec.RespHeaders)
		if len(probeMetaRaw) > 0 {
			_ = json.Unmarshal(probeMetaRaw, &rec.ProbeMeta)
			if len(rec.ProbeMeta) == 0 {
				rec.ProbeMeta = nil
			}
		}
		out = append(out, rec)
	}
	return out, total, rows.Err()
}

func (s *PostgresStore) SaveState(ctx context.Context, key string, data []byte) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO gatepilot_kv_state (key, value, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET
			value = EXCLUDED.value,
			updated_at = NOW()
	`, key, data)
	return err
}

func (s *PostgresStore) LoadState(ctx context.Context, key string) ([]byte, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM gatepilot_kv_state WHERE key = $1`, key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return raw, err
}

func (s *PostgresStore) Pool() *pgxpool.Pool {
	return s.pool
}

func (s *PostgresStore) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}
