package engine

import (
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
)

// TaskStatus represents the lifecycle state of an autonomous exploration task.
type TaskStatus string

const (
	TaskStatusPending   TaskStatus = "pending"
	TaskStatusRunning   TaskStatus = "running"
	TaskStatusPaused    TaskStatus = "paused"
	TaskStatusCompleted TaskStatus = "completed"
	TaskStatusStopped   TaskStatus = "stopped"
	TaskStatusFailed    TaskStatus = "failed"
)

// Exploration node types in the ARTEX-style exploration graph.
const (
	NodeTypeGoal    = "goal"
	NodeTypeIntent  = "intent"
	NodeTypeFact    = "fact"
	NodeTypeFinding = "finding"
	NodeTypeHint    = "hint"
)

// Exploration edge relation types.
const (
	EdgeSpawns      = "spawns"
	EdgeYields      = "yields"
	EdgeDerivedFrom = "derived_from"
	EdgeProves      = "proves"
)

// ActivityEvent types emitted over the real-time SSE stream.
const (
	EventPlannerThink     = "planner_think"
	EventIntentDispatched = "intent_dispatched"
	EventWorkerToolCall   = "worker_tool_call"
	EventWorkerToolResult = "worker_tool_result"
	EventGraphUpdated     = "graph_updated"
	EventFindingCreated   = "finding_created"
	EventHumanHint        = "human_hint"
	EventTaskStatus       = "task_status"
)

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
	ID          string     `json:"id"`
	TaskID      string     `json:"task_id"`
	GoalID      string     `json:"goal_id,omitempty"`
	TodoID      string     `json:"todo_id,omitempty"`
	Title       string     `json:"title"`
	Instruction string     `json:"instruction"`
	TargetHint  string     `json:"target_hint,omitempty"`
	Priority    string     `json:"priority"` // high | medium | low
	Status      string     `json:"status"`   // queued | running | done | failed
	WorkerID    string     `json:"worker_id,omitempty"`
	Summary     string     `json:"summary,omitempty"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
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

// Task holds the configuration, runtime state, goals, shared todo list, and metrics of an exploration run.
type Task struct {
	ID           string               `json:"id"`
	ProjectID    string               `json:"project_id"`
	TargetURL    string               `json:"target_url"`
	TemplateIDs  []string             `json:"template_ids"`
	Note         string               `json:"note,omitempty"`
	Status       TaskStatus           `json:"status"`
	Error        string               `json:"error,omitempty"`
	Authorized   bool                 `json:"authorized"`
	AllowedHosts []string             `json:"allowed_hosts"`
	AllowedPaths []string             `json:"allowed_paths,omitempty"`
	MaxRequests  int                  `json:"max_requests"`
	MaxQPS       float64              `json:"max_qps"`
	WorkerCount  int                  `json:"worker_count"`
	RequestsUsed int                  `json:"requests_used"`
	Score        int                  `json:"score"`
	Goals        []agent.GoalSpec     `json:"goals"`
	Constraints  []agent.Constraint   `json:"constraints"`
	TodoList     []TodoItem           `json:"todo_list"`
	HumanHints   []string             `json:"human_hints"`
	CreatedAt    time.Time            `json:"created_at"`
	StartedAt    *time.Time           `json:"started_at,omitempty"`
	FinishedAt   *time.Time           `json:"finished_at,omitempty"`
	Dye          guardrails.DyeConfig `json:"dye"`
}

// CreateTaskRequest specifies parameters for creating a new autonomous exploration task.
type CreateTaskRequest struct {
	ProjectID    string               `json:"project_id,omitempty"`
	TargetURL    string               `json:"target_url"`
	TemplateIDs  []string             `json:"template_ids,omitempty"`
	PresetID     string               `json:"preset_id,omitempty"`
	Note         string               `json:"note,omitempty"`
	Authorized   bool                 `json:"authorized"`
	AllowedHosts []string             `json:"allowed_hosts,omitempty"`
	AllowedPaths []string             `json:"allowed_paths,omitempty"`
	MaxRequests  int                  `json:"max_requests,omitempty"`
	MaxQPS       float64              `json:"max_qps,omitempty"`
	WorkerCount  int                  `json:"worker_count,omitempty"`
	Dye          guardrails.DyeConfig `json:"dye,omitempty"`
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
