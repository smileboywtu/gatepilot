package db

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrNotFound = errors.New("record not found")

// Project defines an authorized target application and its guardrail defaults.
type Project struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Authorized     bool      `json:"authorized"`
	AllowedHosts   []string  `json:"allowed_hosts"`
	AllowedPaths   []string  `json:"allowed_paths"`
	MaxQPS         float64   `json:"max_qps"`
	MaxRequests    int       `json:"max_requests"`
	DyeHeader      string    `json:"dye_header"`
	DyeValue       string    `json:"dye_value"`
	CredentialPref string    `json:"credential_prefix"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// TrafficRecord stores a single redacted HTTP request/response pair.
type TrafficRecord struct {
	ID           string              `json:"id"`
	ProjectID    string              `json:"project_id"`
	RunID        string              `json:"run_id"`
	StepID       string              `json:"step_id"`
	AssetNodeID  string              `json:"asset_node_id"`
	Method       string              `json:"method"`
	URL          string              `json:"url"`
	ReqHeaders   map[string][]string `json:"req_headers"`
	ReqBody      string              `json:"req_body"`
	StatusCode   int                 `json:"status_code"`
	RespHeaders  map[string][]string `json:"resp_headers"`
	RespBody     string              `json:"resp_body"`
	DurationMs   int64               `json:"duration_ms"`
	Dyed         bool                `json:"dyed"`
	ErrorMessage string              `json:"error_message,omitempty"`
	CreatedAt    time.Time           `json:"created_at"`
}

// Store abstracts persistence across PostgreSQL and in-memory backends.
type Store interface {
	CreateProject(ctx context.Context, p Project) error
	ListProjects(ctx context.Context) ([]Project, error)
	GetProject(ctx context.Context, id string) (Project, error)

	SaveTraffic(ctx context.Context, rec TrafficRecord) error
	ListTraffic(ctx context.Context, runID string, limit int) ([]TrafficRecord, error)

	SaveState(ctx context.Context, key string, data []byte) error
	LoadState(ctx context.Context, key string) ([]byte, error)

	Close()
}

// MemStore is a thread-safe in-memory Store for unit tests and zero-DB local runs.
type MemStore struct {
	mu       sync.RWMutex
	projects map[string]Project
	projOrd  []string
	traffic  []TrafficRecord
	kvState  map[string][]byte
}

func NewMemStore() *MemStore {
	return &MemStore{
		projects: make(map[string]Project),
		kvState:  make(map[string][]byte),
	}
}

func (m *MemStore) CreateProject(_ context.Context, p Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if _, exists := m.projects[p.ID]; !exists {
		m.projOrd = append(m.projOrd, p.ID)
	}
	m.projects[p.ID] = p
	return nil
}

func (m *MemStore) ListProjects(_ context.Context) ([]Project, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Project, 0, len(m.projOrd))
	for _, id := range m.projOrd {
		out = append(out, m.projects[id])
	}
	return out, nil
}

func (m *MemStore) GetProject(_ context.Context, id string) (Project, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.projects[id]
	if !ok {
		return Project{}, ErrNotFound
	}
	return p, nil
}

func (m *MemStore) SaveTraffic(_ context.Context, rec TrafficRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	m.traffic = append(m.traffic, rec)
	return nil
}

func (m *MemStore) ListTraffic(_ context.Context, runID string, limit int) ([]TrafficRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 100
	}
	out := make([]TrafficRecord, 0, min(limit, len(m.traffic)))
	for i := len(m.traffic) - 1; i >= 0 && len(out) < limit; i-- {
		rec := m.traffic[i]
		if runID != "" && rec.RunID != runID {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

func (m *MemStore) SaveState(_ context.Context, key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.kvState == nil {
		m.kvState = make(map[string][]byte)
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	m.kvState[key] = cp
	return nil
}

func (m *MemStore) LoadState(_ context.Context, key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	raw, ok := m.kvState[key]
	if !ok {
		return nil, ErrNotFound
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	return cp, nil
}

func (m *MemStore) Close() {}
