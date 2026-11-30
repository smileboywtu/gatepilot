package engine

import (
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
)

// TaskStatus represents the lifecycle state of an autonomous exploration task.
type TaskStatus string

const (
	TaskStatusPending    TaskStatus = "pending"
	TaskStatusRunning    TaskStatus = "running"
	TaskStatusPaused     TaskStatus = "paused"
	TaskStatusWrappingUp TaskStatus = "wrapping_up"
	TaskStatusCompleted  TaskStatus = "completed"
	TaskStatusStopped    TaskStatus = "stopped"
	TaskStatusFailed     TaskStatus = "failed"

	// StatusWrappingUp is an exported alias for TaskStatusWrappingUp.
	StatusWrappingUp = TaskStatusWrappingUp
)

// Terminal reasons explaining why an exploration task ended.
const (
	TerminalReasonGoalProven      = "goal_proven"
	TerminalReasonTimeoutWrapup   = "timeout_wrapup"
	TerminalReasonBudgetExhausted = "budget_exhausted"
	TerminalReasonManualStop      = "manual_stop"
	TerminalReasonError           = "error"
)

// Exploration node types in the ARTEX-style exploration graph.
const (
	NodeTypeGoal    = "goal"
	NodeTypeIntent  = "intent"
	NodeTypeFact    = "fact"
	NodeTypeFinding = "finding"
	NodeTypeHint    = "hint"
	NodeTypeDigest  = "digest"
)

// Exploration edge relation types.
const (
	EdgeSpawns      = "spawns"
	EdgeYields      = "yields"
	EdgeDerivedFrom = "derived_from"
	EdgeProves      = "proves"
	EdgeCovers      = "covers"
)

// ActivityEvent types emitted over the real-time SSE stream.
const (
	EventPlannerThink     = "planner_think"
	EventIntentDispatched = "intent_dispatched"
	EventWorkerToolCall   = "worker_tool_call"
	EventWorkerToolResult = "worker_tool_result"
	EventWorkerSteered    = "worker_steered"
	EventWorkerKilled     = "worker_killed"
	EventGraphUpdated     = "graph_updated"
	EventFindingCreated   = "finding_created"
	EventHumanHint        = "human_hint"
	EventTaskStatus       = "task_status"
	EventBroadcast        = "broadcast"
	EventApprovalRequired = "approval_required"
	EventApprovalDecided  = "approval_decided"
	EventMainAgentChat    = "mainagent_chat"
)

// TriggerEvent kinds for the Planner's dual wake-up scheduler (event-driven debounce + periodic ticker).
const (
	TriggerInit              = "init"
	TriggerIntentDone        = "intent_done"
	TriggerFinding           = "finding"
	TriggerAsset             = "asset"
	TriggerHumanHint         = "human_hint"
	TriggerPeriodicCheck     = "periodic_check"
	TriggerGoalAdded         = "goal_added"
	TriggerGoalEdited        = "goal_edited"
	TriggerGoalDeleted       = "goal_deleted"
	TriggerConstraintChanged = "constraint_changed"
)

// InterceptMode controls how high-risk Worker tool calls are gated.
type InterceptMode string

const (
	InterceptModeOff     InterceptMode = "off"
	InterceptModeManual  InterceptMode = "manual"
	InterceptModeCustody InterceptMode = "custody"
)

// NormalizeInterceptMode returns a valid InterceptMode, defaulting to "off".
func NormalizeInterceptMode(raw string) InterceptMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(InterceptModeManual):
		return InterceptModeManual
	case string(InterceptModeCustody):
		return InterceptModeCustody
	default:
		return InterceptModeOff
	}
}

// TriggerEvent describes why the Planner was woken up for a planning round.
type TriggerEvent struct {
	Kind     string    `json:"kind"` // "init" | "intent_done" | "finding" | "asset" | "human_hint" | "periodic_check"
	IntentID string    `json:"intent_id,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	At       time.Time `json:"at"`
}

// ActiveWorkInfo summarizes a currently running Worker intent for Planner inspection (list_active_works).
type ActiveWorkInfo struct {
	IntentID       string   `json:"intent_id"`
	WorkerName     string   `json:"worker_name"`
	Title          string   `json:"title"`
	AssetIDs       []string `json:"asset_ids,omitempty"`
	ElapsedSeconds float64  `json:"elapsed_seconds"`
	TurnCount      int      `json:"turn_count"`
	LastToolCall   string   `json:"last_tool_call,omitempty"`
}

// SystemSettings holds runtime-configurable engine defaults, traffic proxy routing, and web search settings.
type SystemSettings struct {
	DefaultWorkerConcurrency int                   `json:"default_worker_concurrency"` // default 5, clamped 1..8
	DefaultTimeoutMinutes    int                   `json:"default_timeout_minutes"`    // default 0 (unlimited), clamped 0..240
	WrapupGraceSeconds       int                   `json:"wrapup_grace_seconds"`       // default 15, clamped 3..120
	RequestProxyURL          string                `json:"request_proxy_url"`
	NoProxy                  string                `json:"no_proxy"`
	ProbeInsecureSkipVerify  bool                  `json:"probe_insecure_skip_verify"`
	ProbeAllowLegacyTLS      bool                  `json:"probe_allow_legacy_tls"`
	ProbeCustomCAPEM         string                `json:"probe_custom_ca_pem,omitempty"`
	WebSearch                agent.WebSearchConfig `json:"web_search"`
}

// DefaultSystemSettings returns recommended engine defaults.
func DefaultSystemSettings() SystemSettings {
	return SystemSettings{
		DefaultWorkerConcurrency: 5,
		DefaultTimeoutMinutes:    0,
		WrapupGraceSeconds:       15,
		NoProxy:                  "127.0.0.1,localhost",
		ProbeInsecureSkipVerify:  true,
		ProbeAllowLegacyTLS:      true,
		WebSearch: agent.WebSearchConfig{
			Enabled:    false,
			Provider:   agent.SearchProviderDuckDuckGo,
			MaxResults: agent.DefaultSearchMaxResults,
		}.Normalize(),
	}
}

// Normalize clamps SystemSettings fields to safe bounds.
func (s SystemSettings) Normalize() SystemSettings {
	out := s
	if out.DefaultWorkerConcurrency <= 0 {
		out.DefaultWorkerConcurrency = 5
	}
	if out.DefaultWorkerConcurrency < 1 {
		out.DefaultWorkerConcurrency = 1
	}
	if out.DefaultWorkerConcurrency > 8 {
		out.DefaultWorkerConcurrency = 8
	}

	if out.DefaultTimeoutMinutes < 0 {
		out.DefaultTimeoutMinutes = 0
	}
	if out.DefaultTimeoutMinutes > 240 {
		out.DefaultTimeoutMinutes = 240
	}

	if out.WrapupGraceSeconds <= 0 {
		out.WrapupGraceSeconds = 15
	}
	if out.WrapupGraceSeconds < 3 {
		out.WrapupGraceSeconds = 3
	}
	if out.WrapupGraceSeconds > 120 {
		out.WrapupGraceSeconds = 120
	}

	out.RequestProxyURL = strings.TrimSpace(out.RequestProxyURL)
	out.NoProxy = strings.TrimSpace(out.NoProxy)
	if out.NoProxy == "" {
		out.NoProxy = "127.0.0.1,localhost"
	}
	out.ProbeCustomCAPEM = strings.TrimSpace(out.ProbeCustomCAPEM)
	out.WebSearch = out.WebSearch.Normalize()
	return out
}

// BroadcastItem is a structured real-time operational announcement for a task and the global Dashboard board.
type BroadcastItem struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"task_id"`
	Level     string    `json:"level"`    // "info" | "success" | "warn" | "critical"
	Category  string    `json:"category"` // "lifecycle" | "planner" | "asset" | "finding" | "llm_failover" | "wrapup" | "human"
	Title     string    `json:"title"`
	Detail    string    `json:"detail,omitempty"`
	Worker    string    `json:"worker,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// TodoItem is a cross-round shared task item maintained by the Planner.
type TodoItem struct {
	ID        string    `json:"id"`
	GoalID    string    `json:"goal_id,omitempty"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`   // pending | in_progress | done | blocked | skipped
	Priority  string    `json:"priority"` // high | medium | low
	Notes     string    `json:"notes,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Intent is a unit of autonomous exploration dispatched by the Planner to the Frontier queue.
type Intent struct {
	ID           string     `json:"id"`
	TaskID       string     `json:"task_id"`
	GoalID       string     `json:"goal_id,omitempty"`
	TodoID       string     `json:"todo_id,omitempty"`
	ParentNodeID string     `json:"parent_node_id,omitempty"`
	AssetIDs     []string   `json:"asset_ids,omitempty"`
	Title        string     `json:"title"`
	Instruction  string     `json:"instruction"`
	TargetHint   string     `json:"target_hint,omitempty"`
	Priority     string     `json:"priority"` // high | medium | low
	Status       string     `json:"status"`   // queued | running | done | failed | cancelled
	WorkerID     string     `json:"worker_id,omitempty"`
	Summary      string     `json:"summary,omitempty"`
	Error        string     `json:"error,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

// ExplorationNode is a node in a task's Exploration Graph.
type ExplorationNode struct {
	ID        string         `json:"id"`
	TaskID    string         `json:"task_id"`
	NodeType  string         `json:"node_type"` // goal | intent | fact | finding | hint
	Label     string         `json:"label"`
	Summary   string         `json:"summary,omitempty"`
	Status    string         `json:"status,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// ExplorationEdge connects two nodes in a task's Exploration Graph.
type ExplorationEdge struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation"` // spawns | yields | derived_from | proves
}

// Anchor links an ExplorationNode to an AssetNode in the Asset Graph.
type Anchor struct {
	ID       string `json:"id"`
	NodeID   string `json:"node_id"`
	AssetID  string `json:"asset_id"`
	Relation string `json:"relation"`
}

// TaskGraph is the dual-graph snapshot (Exploration Graph + Asset Graph + Anchors) for a task.
type TaskGraph struct {
	TaskID  string            `json:"task_id"`
	Nodes   []ExplorationNode `json:"nodes"`
	Edges   []ExplorationEdge `json:"edges"`
	Anchors []Anchor          `json:"anchors"`
	Assets  graph.AssetGraph  `json:"assets"`
}

// ActivityEvent represents a real-time engine event delivered to SSE subscribers.
type ActivityEvent struct {
	ID        string         `json:"id"`
	TaskID    string         `json:"task_id"`
	Type      string         `json:"type"`
	Actor     string         `json:"actor"`
	IntentID  string         `json:"intent_id,omitempty"`
	Message   string         `json:"message"`
	Data      map[string]any `json:"data,omitempty"`
	Timestamp time.Time      `json:"timestamp"`
}

// Finding represents a confirmed vulnerability or registration defense weakness discovered during a task.
type Finding struct {
	ID           string     `json:"id"`
	TaskID       string     `json:"task_id"`
	ProjectID    string     `json:"project_id"`
	TargetID     string     `json:"target_id,omitempty"`
	MainDomain   string     `json:"main_domain,omitempty"`
	Fingerprint  string     `json:"fingerprint,omitempty"`
	VulnType     string     `json:"vuln_type,omitempty"`
	IntentID     string     `json:"intent_id,omitempty"`
	AssetID      string     `json:"asset_id,omitempty"`
	Severity     string     `json:"severity"` // critical | high | medium | low | info
	Title        string     `json:"title"`
	EntryPoint   string     `json:"entry_point"`
	AuthMethod   string     `json:"auth_method"`
	Summary      string     `json:"summary"`
	Remediation  string     `json:"remediation"`
	EvidenceIDs  []string   `json:"evidence_ids"`
	RetestStatus string     `json:"retest_status"` // open | fixed | regressed
	RetestNote   string     `json:"retest_note,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	RetestedAt   *time.Time `json:"retested_at,omitempty"`
}

// Task holds the configuration, runtime state, goals, shared todo list, broadcasts, and metrics of an exploration run.
type Task struct {
	ID                string               `json:"id"`
	ProjectID         string               `json:"project_id"`
	TargetID          string               `json:"target_id,omitempty"`
	MainDomain        string               `json:"main_domain,omitempty"`
	Company           string               `json:"company,omitempty"`
	TargetURL         string               `json:"target_url"`
	PrimaryObjective  string               `json:"primary_objective,omitempty"`
	InterceptMode     InterceptMode        `json:"intercept_mode,omitempty"`
	TemplateIDs       []string             `json:"template_ids"`
	Note              string               `json:"note,omitempty"`
	Status            TaskStatus           `json:"status"`
	Error             string               `json:"error,omitempty"`
	TerminalReason    string               `json:"terminal_reason,omitempty"`
	WrapupSummary     string               `json:"wrapup_summary,omitempty"`
	Authorized        bool                 `json:"authorized"`
	AllowedHosts      []string             `json:"allowed_hosts"`
	AllowedPaths      []string             `json:"allowed_paths,omitempty"`
	MaxRequests       int                  `json:"max_requests"`
	MaxQPS            float64              `json:"max_qps"`
	WorkerCount          int                  `json:"worker_count"`
	WorkerConcurrency    int                  `json:"worker_concurrency"`
	TimeoutMinutes         int                  `json:"timeout_minutes"`
	WorkerTimeoutSeconds   int                  `json:"worker_timeout_seconds"`
	WrapupGraceSeconds     int                  `json:"wrapup_grace_seconds,omitempty"`
	PlannerIntervalSeconds int                  `json:"planner_interval_seconds,omitempty"`
	LLMChain           []string             `json:"llm_chain,omitempty"`
	PlannerProfileID   string               `json:"planner_profile_id,omitempty"`
	WorkerProfileID    string               `json:"worker_profile_id,omitempty"`
	RetesterProfileID  string               `json:"retester_profile_id,omitempty"`
	RequestsUsed        int                  `json:"requests_used"`
	LLMTotalTokens      int64                `json:"llm_total_tokens,omitempty"`
	LLMPromptTokens     int64                `json:"llm_prompt_tokens,omitempty"`
	LLMCompletionTokens int64                `json:"llm_completion_tokens,omitempty"`
	LLMRequests         int64                `json:"llm_requests,omitempty"`
	LLMFailedRequests   int64                `json:"llm_failed_requests,omitempty"`
	Score               int                  `json:"score"`
	Goals             []agent.GoalSpec     `json:"goals"`
	Constraints       []agent.Constraint   `json:"constraints"`
	TodoList          []TodoItem           `json:"todo_list"`
	HumanHints        []string             `json:"human_hints"`
	Broadcasts        []BroadcastItem      `json:"broadcasts,omitempty"`
	CreatedAt         time.Time            `json:"created_at"`
	StartedAt         *time.Time           `json:"started_at,omitempty"`
	DeadlineAt        *time.Time           `json:"deadline_at,omitempty"`
	FinishedAt        *time.Time           `json:"finished_at,omitempty"`
	Dye               guardrails.DyeConfig `json:"dye"`
}

// CreateTaskRequest specifies parameters for creating a new autonomous exploration task.
type CreateTaskRequest struct {
	ProjectID         string               `json:"project_id,omitempty"`
	Company           string               `json:"company,omitempty"`
	TargetURL         string               `json:"target_url"`
	PrimaryObjective  string               `json:"primary_objective,omitempty"`
	InterceptMode     InterceptMode        `json:"intercept_mode,omitempty"`
	TemplateIDs       []string             `json:"template_ids,omitempty"`
	PresetID          string               `json:"preset_id,omitempty"`
	Note              string               `json:"note,omitempty"`
	Authorized        bool                 `json:"authorized"`
	AllowedHosts      []string             `json:"allowed_hosts,omitempty"`
	AllowedPaths      []string             `json:"allowed_paths,omitempty"`
	MaxRequests       int                  `json:"max_requests,omitempty"`
	MaxQPS            float64              `json:"max_qps,omitempty"`
	WorkerCount          int                  `json:"worker_count,omitempty"`
	WorkerConcurrency    int                  `json:"worker_concurrency,omitempty"`
	TimeoutMinutes         int                  `json:"timeout_minutes,omitempty"`
	WorkerTimeoutSeconds   int                  `json:"worker_timeout_seconds,omitempty"`
	WrapupGraceSeconds     int                  `json:"wrapup_grace_seconds,omitempty"`
	PlannerIntervalSeconds int                  `json:"planner_interval_seconds,omitempty"`
	LLMChain           []string             `json:"llm_chain,omitempty"`
	PlannerProfileID   string               `json:"planner_profile_id,omitempty"`
	WorkerProfileID    string               `json:"worker_profile_id,omitempty"`
	RetesterProfileID  string               `json:"retester_profile_id,omitempty"`
	Dye                guardrails.DyeConfig `json:"dye,omitempty"`

	// Optional test overrides (ignored in JSON).
	TimeoutOverride               time.Duration `json:"-"`
	WorkerTimeoutOverride         time.Duration `json:"-"`
	WorkerSettlementGraceOverride time.Duration `json:"-"`
	WrapupGraceOverride           time.Duration `json:"-"`
	PlannerDebounceOverride       time.Duration `json:"-"`
	PlannerIntervalOverride       time.Duration `json:"-"`
}

// ChatMessage represents a single turn in the interactive MainAgent command conversation.
type ChatMessage struct {
	ID           string    `json:"id"`
	TaskID       string    `json:"task_id"`
	Role         string    `json:"role"` // "user" | "assistant"
	Content      string    `json:"content"`
	ActionsTaken []string  `json:"actions_taken,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// ApprovalRecord tracks a high-risk Worker tool call intercepted by manual approval or Agent Custody.
type ApprovalRecord struct {
	ID           string     `json:"id"`
	TaskID       string     `json:"task_id"`
	IntentID     string     `json:"intent_id,omitempty"`
	Worker       string     `json:"worker,omitempty"`
	ToolName     string     `json:"tool_name"`
	Arguments    string     `json:"arguments"`
	RiskReason   string     `json:"risk_reason"`
	RuleKey      string     `json:"rule_key"`
	Mode         string     `json:"mode"`   // "manual" | "custody"
	Status       string     `json:"status"` // "pending" | "approved" | "rejected" | "auto_approved" | "auto_rejected" | "timeout_rejected"
	DecisionBy   string     `json:"decision_by,omitempty"`
	DecisionNote string     `json:"decision_note,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
}

// SideQAItem represents a read-only side-channel Q&A record for an autonomous exploration task.
type SideQAItem struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"task_id"`
	Question  string    `json:"question"`
	Answer    string    `json:"answer"`
	Model     string    `json:"model,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// RetestResult reports the outcome of re-verifying a previously recorded Finding.
type RetestResult struct {
	FindingID      string    `json:"finding_id"`
	PreviousStatus string    `json:"previous_status"`
	NewStatus      string    `json:"new_status"`
	Summary        string    `json:"summary"`
	EvidenceIDs    []string  `json:"evidence_ids,omitempty"`
	CheckedAt      time.Time `json:"checked_at"`
}
