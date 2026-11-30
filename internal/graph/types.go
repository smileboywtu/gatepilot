package graph

import "time"

// Asset node types matching internal/db/migrations/001_init.sql and 3-tier asset hierarchy.
const (
	NodeTypeCompany        = "company"
	NodeTypeDomain         = "domain"
	NodeTypeURL            = "url"
	NodeTypeEntryPoint     = "entry_point"
	NodeTypeAuthMethod     = "auth_method"
	NodeTypeEndpoint       = "endpoint"
	NodeTypeDefenseControl = "defense_control"
)

// Asset edge relation types.
const (
	RelOwns        = "owns"
	RelSupports    = "supports"
	RelExposes     = "exposes"
	RelProtectedBy = "protected_by"
)

// Exploration edge relation types.
const (
	RelNextStep     = "next_step"
	RelTargetsAsset = "targets_asset"
)

// Assessment run statuses matching internal/db/migrations/001_init.sql.
const (
	RunStatusPending   = "pending"
	RunStatusRunning   = "running"
	RunStatusCompleted = "completed"
	RunStatusStopped   = "stopped"
	RunStatusFailed    = "failed"
)

// Exploration step outcomes matching internal/db/migrations/001_init.sql.
const (
	OutcomePending  = "pending"
	OutcomeBlocked  = "blocked"
	OutcomeBypassed = "bypassed"
	OutcomeWeak     = "weak"
	OutcomeError    = "error"
)

// Finding severities and retest statuses.
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
	SeverityInfo     = "info"

	RetestStatusOpen      = "open"
	RetestStatusFixed     = "fixed"
	RetestStatusRegressed = "regressed"
)

// AssetNode represents a node in the target's registration/auth Asset Graph.
// JSON tags are aligned with REST APIs and Vue Flow rendering.
type AssetNode struct {
	ID          string         `json:"id"`
	ProjectID   string         `json:"project_id"`
	NodeType    string         `json:"node_type"`
	Name        string         `json:"name"`
	Metadata    map[string]any `json:"metadata"`
	CreatedAt   time.Time      `json:"created_at"`
	FirstSeenAt time.Time      `json:"first_seen_at,omitempty"`
	LastSeenAt  time.Time      `json:"last_seen_at,omitempty"`
}

// AssetEdge represents a directed relationship between two AssetNodes.
type AssetEdge struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"project_id"`
	SourceNodeID string    `json:"source_node_id"`
	TargetNodeID string    `json:"target_node_id"`
	Relation     string    `json:"relation"`
	CreatedAt    time.Time `json:"created_at"`
}

// AssetGraph is the static/observed attack surface topology for a project.
type AssetGraph struct {
	ProjectID string      `json:"project_id"`
	Nodes     []AssetNode `json:"nodes"`
	Edges     []AssetEdge `json:"edges"`
}

// AssessmentRun tracks a single execution of GatePilot playbooks against a project.
type AssessmentRun struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	Status       string     `json:"status"`
	Score        int        `json:"score"`
	RequestsUsed int        `json:"requests_used"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

// ExplorationStep represents a single playbook evaluation step in an AssessmentRun.
type ExplorationStep struct {
	ID          string    `json:"id"`
	RunID       string    `json:"run_id"`
	AssetNodeID string    `json:"asset_node_id"`
	PlaybookID  string    `json:"playbook_id"`
	Intent      string    `json:"intent"`
	Outcome     string    `json:"outcome"`
	Summary     string    `json:"summary"`
	CreatedAt   time.Time `json:"created_at"`
}

// ExplorationEdge links sequential exploration steps or connects a step to an asset node for Vue Flow.
type ExplorationEdge struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation"`
}

// ExplorationGraph captures the dynamic evaluation path and outcomes for an AssessmentRun.
type ExplorationGraph struct {
	RunID     string            `json:"run_id"`
	ProjectID string            `json:"project_id,omitempty"`
	Steps     []ExplorationStep `json:"steps"`
	Edges     []ExplorationEdge `json:"edges"`
}

// Finding records a security weakness or bypass discovered during an AssessmentRun.
type Finding struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"project_id"`
	RunID        string    `json:"run_id"`
	PlaybookID   string    `json:"playbook_id"`
	EntryPoint   string    `json:"entry_point"`
	AuthMethod   string    `json:"auth_method"`
	Severity     string    `json:"severity"`
	Title        string    `json:"title"`
	Remediation  string    `json:"remediation"`
	EvidenceIDs  []string  `json:"evidence_ids"`
	RetestStatus string    `json:"retest_status"`
	CreatedAt    time.Time `json:"created_at"`
}
