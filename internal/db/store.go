package db

import (
	"context"
	"errors"
	"strings"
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
	ProbeMeta    map[string]string   `json:"probe_meta,omitempty"`
	ErrorMessage string              `json:"error_message,omitempty"`
	CreatedAt    time.Time           `json:"created_at"`
}

// TrafficQuery defines server-side filtering and pagination parameters for traffic records.
type TrafficQuery struct {
	RunID  string
	Search string
	Method string
	Limit  int
	Offset int
}

// Store abstracts persistence across PostgreSQL and in-memory backends.
type Store interface {
	CreateProject(ctx context.Context, p Project) error
	ListProjects(ctx context.Context) ([]Project, error)
	GetProject(ctx context.Context, id string) (Project, error)

	SaveTraffic(ctx context.Context, rec TrafficRecord) error
	ListTraffic(ctx context.Context, runID string, limit int) ([]TrafficRecord, error)
	QueryTraffic(ctx context.Context, q TrafficQuery) ([]TrafficRecord, int, error)

	SaveState(ctx context.Context, key string, data []byte) error
	LoadState(ctx context.Context, key string) ([]byte, error)

	// Target-centric & centralized finding persistence (Plan B)
	UpsertTarget(ctx context.Context, t TargetRecord) (TargetRecord, bool, error)
	GetTargetByMainDomain(ctx context.Context, mainDomain string) (TargetRecord, error)
	GetTargetByID(ctx context.Context, id string) (TargetRecord, error)
	ListTargets(ctx context.Context) ([]TargetRecord, error)

	UpsertTaskTarget(ctx context.Context, tt TaskTargetRecord) (bool, error)
	ListTaskTargetsByTarget(ctx context.Context, targetID string) ([]TaskTargetRecord, error)
	ListTaskTargetsByTask(ctx context.Context, taskID string) ([]TaskTargetRecord, error)

	UpsertAssessmentRun(ctx context.Context, run AssessmentRunRecord) (bool, error)

	UpsertTaskAsset(ctx context.Context, ta TaskAssetRecord) (bool, error)
	ListTaskTestedAssets(ctx context.Context, taskID string) (map[string]bool, error)

	UpsertCentralFinding(ctx context.Context, f CentralFinding) (CentralFinding, bool, error)
	GetCentralFindingByID(ctx context.Context, id string) (CentralFinding, error)
	ListCentralFindings(ctx context.Context, q FindingQuery) ([]CentralFinding, error)
	UpdateCentralFindingStatus(ctx context.Context, findingID, taskID, toStatus, reason, changedBy string) error
	UpdateCentralFindingTriage(ctx context.Context, findingID string, patch FindingTriagePatch) (CentralFinding, FindingStatusHistoryRecord, error)
	RecordFindingStatusHistory(ctx context.Context, rec FindingStatusHistoryRecord) (bool, error)
	ListFindingStatusHistory(ctx context.Context, findingID string) ([]FindingStatusHistoryRecord, error)

	// Persistent worker process traces (dual summary + detail)
	AppendWorkerTrace(ctx context.Context, rec WorkerTraceRecord) error
	ListWorkerTraces(ctx context.Context, taskID, intentID string, limit int) ([]WorkerTraceRecord, error)
	SearchWorkerTraces(ctx context.Context, taskID, intentID, excludeIntentID, query string, limit int) ([]WorkerTraceRecord, error)
	GetWorkerTraceDetails(ctx context.Context, taskID, intentID string, stepIDs []string) ([]WorkerTraceRecord, error)
	GetWorkerTraceOutput(ctx context.Context, taskID, intentID string) (*WorkerTraceRecord, error)
	CountWorkerTracesByTask(ctx context.Context, taskID string) (map[string]WorkerTraceStats, error)

	// Persistent non-worker agent traces (planner, main_agent, goals, retester)
	AppendAgentTrace(ctx context.Context, rec AgentTraceRecord) error
	ListAgentTraces(ctx context.Context, q AgentTraceQuery) ([]AgentTraceRecord, error)

	// Decoupled MainAgent conversations (survive task deletion unless explicitly deleted)
	SaveConversationMessage(ctx context.Context, rec ConversationMessageRecord) error
	ListConversationMessages(ctx context.Context, q ConversationQuery) ([]ConversationMessageRecord, error)

	// Task deletion preview, transactional cascade delete, and audit log
	PreviewTaskDeleteDB(ctx context.Context, taskID string) (TaskDeletePreviewDBCounts, error)
	DeleteTaskDB(ctx context.Context, taskID string, opts TaskDeleteDBOptions) (TaskDeleteDBResult, error)
	RecordTaskDeleteAudit(ctx context.Context, rec TaskDeleteAuditRecord) error
	ListTaskDeleteAudits(ctx context.Context, taskID string, limit int) ([]TaskDeleteAuditRecord, error)

	Close()
}

// MemStore is a thread-safe in-memory Store for unit tests and zero-DB local runs.
type MemStore struct {
	mu                sync.RWMutex
	projects          map[string]Project
	projOrd           []string
	traffic           []TrafficRecord
	kvState           map[string][]byte
	targets           map[string]TargetRecord
	targetByDomain    map[string]string
	taskTargets       map[string]TaskTargetRecord
	runs              map[string]AssessmentRunRecord
	taskAssets        map[string]TaskAssetRecord
	findings          map[string]CentralFinding
	findingHist       map[string]FindingStatusHistoryRecord
	findingHistOrder  []string
	workerTraces      []WorkerTraceRecord
	workerTraceKeys   map[string]struct{}
	workerTraceSeq    int64
	agentTraces       []AgentTraceRecord
	agentTraceKeys    map[string]struct{}
	agentTraceSeq     int64
	conversations     map[string]ConversationMessageRecord
	conversationOrder []string
	deleteAudits      []TaskDeleteAuditRecord
}

func NewMemStore() *MemStore {
	return &MemStore{
		projects:        make(map[string]Project),
		kvState:         make(map[string][]byte),
		targets:         make(map[string]TargetRecord),
		targetByDomain:  make(map[string]string),
		taskTargets:     make(map[string]TaskTargetRecord),
		runs:            make(map[string]AssessmentRunRecord),
		taskAssets:      make(map[string]TaskAssetRecord),
		findings:        make(map[string]CentralFinding),
		findingHist:     make(map[string]FindingStatusHistoryRecord),
		workerTraceKeys: make(map[string]struct{}),
		agentTraceKeys:  make(map[string]struct{}),
		conversations:   make(map[string]ConversationMessageRecord),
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
	recs, _, err := m.QueryTraffic(context.Background(), TrafficQuery{RunID: runID, Limit: limit})
	return recs, err
}

func (m *MemStore) QueryTraffic(_ context.Context, q TrafficQuery) ([]TrafficRecord, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	runID := strings.TrimSpace(q.RunID)
	method := strings.ToUpper(strings.TrimSpace(q.Method))
	search := strings.ToLower(strings.TrimSpace(q.Search))

	matched := make([]TrafficRecord, 0, len(m.traffic))
	for i := len(m.traffic) - 1; i >= 0; i-- {
		rec := m.traffic[i]
		if runID != "" && rec.RunID != runID {
			continue
		}
		if method != "" && method != "ALL" && strings.ToUpper(rec.Method) != method {
			continue
		}
		if search != "" {
			if !strings.Contains(strings.ToLower(rec.URL), search) &&
				!strings.Contains(strings.ToLower(rec.ID), search) &&
				!strings.Contains(strings.ToLower(rec.Method), search) {
				continue
			}
		}
		matched = append(matched, rec)
	}
	total := len(matched)
	if offset >= total {
		return []TrafficRecord{}, total, nil
	}
	end := min(offset+limit, total)
	out := make([]TrafficRecord, end-offset)
	copy(out, matched[offset:end])
	return out, total, nil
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
