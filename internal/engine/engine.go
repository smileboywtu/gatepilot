package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/browser"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/mail"
	"github.com/smileboywtu/gatepilot/internal/mcp"
	"github.com/smileboywtu/gatepilot/internal/netfp"
	"github.com/smileboywtu/gatepilot/internal/netproxy"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

const (
	defaultWorkerCount           = 5
	defaultMaxRequests           = 0 // 0 = unlimited (no artificial request cap unless user sets one)
	defaultMaxQPS                = 8.0
	defaultWorkerTimeoutSeconds  = 0 // 0 = unlimited per-intent wall-clock duration
	defaultWorkerSettlementGrace = 30 * time.Second
	safetyMaxWorkerTurns         = 100
	safetyMaxPlannerRounds       = 100
	defaultGlobalProjectID       = "global"
	defaultPlannerDebounce       = 15 * time.Second
	defaultPlannerInterval       = 10 * time.Minute
	minPlannerIntervalSeconds    = 600 // minimum 10 minutes for periodic_check
)

var (
	ErrTaskNotFound       = errors.New("engine: task not found")
	ErrFindingNotFound    = errors.New("engine: finding not found")
	ErrGoalNotFound       = errors.New("engine: goal not found")
	ErrConstraintNotFound = errors.New("engine: constraint not found")
	ErrInvalidTarget      = errors.New("engine: valid http/https target_url is required")
	ErrTaskRunning        = errors.New("engine: task is already running")
	ErrTaskNotRunning     = errors.New("engine: task is not running")
	ErrTaskNotPaused      = errors.New("engine: task is not paused")
)

// ManagerConfig configures an exploration engine Manager.
type ManagerConfig struct {
	LLMConfig        agent.LLMConfig
	LLMPool          *agent.LLMPool
	LLMClient        agent.LLMClient // Optional override (e.g. mock LLMClient in tests)
	MCPManager       *mcp.Manager
	Settings         *SystemSettings
	Store            db.Store
	GraphStore       graph.GraphStore
	FrontierStore    FrontierStore
	MailChannel      mail.VerificationChannel
	BaseTransport    http.RoundTripper
	BrowserConfig    browser.Config
	MaxWorkerTurns   int
	MaxPlannerRounds int
	PlannerDebounce        time.Duration
	PlannerInterval        time.Duration
	TaskDeleteDrainTimeout time.Duration
	DataDir                string
}

// Manager coordinates autonomous exploration tasks, dual-graph persistence, LLM pool, catalogs, MCP servers, and SSE event streams.
type Manager struct {
	mu               sync.RWMutex
	llmPool          *agent.LLMPool
	llmOverride      agent.LLMClient
	mcpManager       *mcp.Manager
	settings         SystemSettings
	interceptCfg     InterceptConfig
	agents           *agent.AgentRegistry
	tools            *agent.ToolRegistry
	skills           *agent.SkillRegistry
	store            db.Store
	graphStore       graph.GraphStore
	frontierStore    FrontierStore
	mailChannel      mail.VerificationChannel
	baseTransport    http.RoundTripper
	browserManager   *browser.Manager
	maxWorkerTurns   int
	maxPlannerRounds int
	plannerDebounce  time.Duration
	plannerInterval  time.Duration

	tasks      map[string]*TaskRunner
	taskOrder  []string
	broadcasts []BroadcastItem

	subMu       sync.RWMutex
	subscribers map[string]map[chan ActivityEvent]struct{}

	approvalMu       sync.RWMutex
	pendingApprovals map[string]*pendingApproval
	approvalRecords  map[string]ApprovalRecord
	approvalOrder    []string

	deleteMu           sync.RWMutex
	deleting           map[string]bool
	inflight           map[string]int
	deleteDrainTimeout time.Duration

	dataDir           string
	persistMu         sync.Mutex
	lastSavedBytes    []byte
	persistStop       chan struct{}
	persistDone       chan struct{}
	persistCloseOnce  sync.Once
	lastBackfillStats BackfillStats
}

// NewManager creates a new autonomous exploration engine Manager.
func NewManager(cfg ManagerConfig) *Manager {
	store := cfg.Store
	if store == nil {
		store = db.NewMemStore()
	}
	gStore := cfg.GraphStore
	if gStore == nil {
		gStore = graph.NewMemGraphStore()
	}
	fStore := cfg.FrontierStore
	if fStore == nil {
		fStore = NewMemFrontierStore()
	}
	pool := cfg.LLMPool
	if pool == nil {
		pool = agent.NewLLMPoolFromConfig(cfg.LLMConfig)
	}
	mcpMgr := cfg.MCPManager
	if mcpMgr == nil {
		mcpMgr = mcp.NewManager(nil)
	}
	settings := DefaultSystemSettings()
	if cfg.Settings != nil {
		settings = cfg.Settings.Normalize()
	}
	debounce := cfg.PlannerDebounce
	if debounce <= 0 {
		debounce = defaultPlannerDebounce
	}
	interval := cfg.PlannerInterval
	if interval <= 0 {
		interval = defaultPlannerInterval
	}
	pool.SetNoProxy(settings.NoProxy)
	m := &Manager{
		llmPool:          pool,
		llmOverride:      cfg.LLMClient,
		mcpManager:       mcpMgr,
		settings:         settings,
		interceptCfg:     DefaultInterceptConfig(),
		agents:           agent.NewAgentRegistry(),
		tools:            agent.NewToolRegistry(),
		skills:           agent.NewSkillRegistry(),
		store:            store,
		graphStore:       gStore,
		frontierStore:    fStore,
		mailChannel:      cfg.MailChannel,
		baseTransport:    cfg.BaseTransport,
		browserManager:   browser.NewManager(cfg.BrowserConfig),
		maxWorkerTurns:   cfg.MaxWorkerTurns,
		maxPlannerRounds: cfg.MaxPlannerRounds,
		plannerDebounce:  debounce,
		plannerInterval:  interval,
		dataDir:          strings.TrimSpace(cfg.DataDir),
		tasks:            make(map[string]*TaskRunner),
		broadcasts:       make([]BroadcastItem, 0),
		subscribers:      make(map[string]map[chan ActivityEvent]struct{}),
		pendingApprovals:   make(map[string]*pendingApproval),
		approvalRecords:    make(map[string]ApprovalRecord),
		approvalOrder:      make([]string, 0),
		deleting:           make(map[string]bool),
		inflight:           make(map[string]int),
		deleteDrainTimeout: func() time.Duration {
			if cfg.TaskDeleteDrainTimeout > 0 {
				return cfg.TaskDeleteDrainTimeout
			}
			return defaultTaskDeleteDrainTimeout
		}(),
	}
	m.loadPersistedState()
	if m.persistenceEnabled() || len(m.tasks) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = m.RunTargetCentricBackfill(ctx, BackfillOptions{DryRun: true})
		_, _ = m.RunTargetCentricBackfill(ctx, BackfillOptions{DryRun: false})
		cancel()
	}
	m.startAutoPersist()
	return m
}

// LLMPool returns the manager's multi-profile LLM pool.
func (m *Manager) LLMPool() *agent.LLMPool {
	return m.llmPool
}

// MCP returns the manager's remote MCP server registry and dispatcher.
func (m *Manager) MCP() *mcp.Manager {
	return m.mcpManager
}

// Agents returns the built-in agent registry.
func (m *Manager) Agents() *agent.AgentRegistry {
	return m.agents
}

// Tools returns the built-in tool catalog registry.
func (m *Manager) Tools() *agent.ToolRegistry {
	return m.tools
}

// Skills returns the built-in and custom skill registry.
func (m *Manager) Skills() *agent.SkillRegistry {
	return m.skills
}

// BrowserManager returns the shared Chromium CDP runtime and read-only live observer hub.
func (m *Manager) BrowserManager() *browser.Manager {
	return m.browserManager
}

// HasConfiguredLLM reports whether an override client or at least one enabled profile with an API key exists.
func (m *Manager) HasConfiguredLLM() bool {
	m.mu.RLock()
	override := m.llmOverride
	m.mu.RUnlock()
	if override != nil {
		return true
	}
	return m.llmPool.HasConfiguredProfile()
}

// GetSettings returns the current normalized SystemSettings.
func (m *Manager) GetSettings() SystemSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

// SetSettings updates and normalizes SystemSettings, preserving existing WebSearch.APIKey when omitted
// and propagating NoProxy to LLMPool.
func (m *Manager) SetSettings(in SystemSettings) SystemSettings {
	m.mu.Lock()
	if strings.TrimSpace(in.WebSearch.APIKey) == "" && m.settings.WebSearch.APIKey != "" {
		in.WebSearch.APIKey = m.settings.WebSearch.APIKey
	}
	norm := in.Normalize()
	m.settings = norm
	m.mu.Unlock()

	m.llmPool.SetNoProxy(norm.NoProxy)
	return norm
}

// SyncRoutingFromAgent updates LLMRouting when an agent's llm_profile_id is edited.
func (m *Manager) SyncRoutingFromAgent(agentID, profileID string) {
	routing := m.llmPool.GetRouting()
	switch strings.ToLower(strings.TrimSpace(agentID)) {
	case agent.RolePlanner:
		routing.PlannerProfileID = strings.TrimSpace(profileID)
	case agent.RoleWorker:
		routing.WorkerProfileID = strings.TrimSpace(profileID)
	case agent.RoleRetester:
		routing.RetesterProfileID = strings.TrimSpace(profileID)
	default:
		return
	}
	m.llmPool.SetRouting(routing)
}

// SyncAgentsFromRouting updates AgentRegistry role bindings when LLMRouting is edited.
func (m *Manager) SyncAgentsFromRouting(r agent.LLMRouting) {
	m.agents.SetAgentLLMProfile(agent.RolePlanner, r.PlannerProfileID)
	m.agents.SetAgentLLMProfile(agent.RoleWorker, r.WorkerProfileID)
	m.agents.SetAgentLLMProfile(agent.RoleRetester, r.RetesterProfileID)
}

// ListBroadcasts returns up to limit recent global broadcasts across all tasks (newest first).
func (m *Manager) ListBroadcasts(limit int) []BroadcastItem {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	n := len(m.broadcasts)
	out := make([]BroadcastItem, 0, min(limit, n))
	for i := n - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, m.broadcasts[i])
	}
	return out
}

// GetTaskBroadcasts returns broadcasts recorded for a single task (oldest first).
func (m *Manager) GetTaskBroadcasts(taskID string) ([]BroadcastItem, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotBroadcasts(), nil
}

func (m *Manager) appendGlobalBroadcast(item BroadcastItem) {
	m.mu.Lock()
	m.broadcasts = append(m.broadcasts, item)
	if len(m.broadcasts) > 500 {
		m.broadcasts = m.broadcasts[len(m.broadcasts)-500:]
	}
	m.mu.Unlock()
}

// GetLLMConfig returns the normalized default LLM configuration (APIKey is excluded from JSON).
func (m *Manager) GetLLMConfig() agent.LLMConfig {
	return m.llmPool.GetDefaultConfig()
}

// SetLLMConfig updates the active default LLM configuration in LLMPool.
func (m *Manager) SetLLMConfig(cfg agent.LLMConfig) {
	m.llmPool.SetDefaultConfig(cfg)
}

// SetMailChannel updates the optional email verification channel for future tasks.
func (m *Manager) SetMailChannel(ch mail.VerificationChannel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mailChannel = ch
}

// TestLLMConnection validates the currently configured default LLM endpoint and API key.
func (m *Manager) TestLLMConnection(ctx context.Context) error {
	client, err := m.resolveLLMClient()
	if err != nil {
		return err
	}
	return client.TestConnection(ctx)
}

func (m *Manager) resolveLLMClient() (agent.LLMClient, error) {
	m.mu.RLock()
	override := m.llmOverride
	m.mu.RUnlock()

	if override != nil {
		return override, nil
	}
	cfg := m.llmPool.GetDefaultConfig()
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, agent.ErrLLMNotConfigured
	}
	settings := m.GetSettings()
	return agent.NewLLMClientWithProxy(cfg, cfg.ProxyURL, settings.NoProxy)
}

// CreateTask initializes a new autonomous exploration task from templates and a target URL.
func (m *Manager) CreateTask(_ context.Context, req CreateTaskRequest) (Task, error) {
	targetURL := strings.TrimSpace(req.TargetURL)
	parsed, err := url.Parse(targetURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return Task{}, ErrInvalidTarget
	}

	templateIDs := slices.Clone(req.TemplateIDs)
	if len(templateIDs) == 0 && strings.TrimSpace(req.PresetID) != "" {
		if preset, ok := agent.GetPreset(req.PresetID); ok {
			templateIDs = preset.TemplateIDs
		}
	}

	goals, constraints := agent.BuildInitialGoals(targetURL, templateIDs, req.Note)
	resolvedTemplateIDs := make([]string, 0, len(goals))
	for _, g := range goals {
		resolvedTemplateIDs = append(resolvedTemplateIDs, g.TemplateID)
	}

	taskID := newID("task")
	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" {
		projectID = defaultGlobalProjectID
	}

	allowedHosts := slices.Clone(req.AllowedHosts)
	if len(allowedHosts) == 0 {
		allowedHosts = []string{parsed.Host}
	}
	maxReq := req.MaxRequests
	if maxReq < 0 {
		maxReq = 0
	}
	maxQPS := req.MaxQPS
	if maxQPS <= 0 {
		maxQPS = defaultMaxQPS
	}
	settings := m.GetSettings()
	workers := req.WorkerConcurrency
	if workers <= 0 {
		workers = req.WorkerCount
	}
	if workers <= 0 {
		workers = settings.DefaultWorkerConcurrency
	}
	if workers < 1 {
		workers = 1
	}
	if workers > 8 {
		workers = 8
	}

	timeoutMin := req.TimeoutMinutes
	if timeoutMin == 0 {
		timeoutMin = settings.DefaultTimeoutMinutes
	}
	if timeoutMin < 0 {
		timeoutMin = 0
	}
	if timeoutMin > 240 {
		timeoutMin = 240
	}

	wrapupGraceSec := req.WrapupGraceSeconds
	if wrapupGraceSec <= 0 {
		wrapupGraceSec = settings.WrapupGraceSeconds
	}
	if wrapupGraceSec < 3 {
		wrapupGraceSec = 3
	}
	if wrapupGraceSec > 120 {
		wrapupGraceSec = 120
	}

	workerTimeoutSec := req.WorkerTimeoutSeconds
	if workerTimeoutSec < 0 {
		workerTimeoutSec = 0
	}
	if workerTimeoutSec > 0 && workerTimeoutSec < 10 {
		workerTimeoutSec = 10
	}
	if workerTimeoutSec > 3600 {
		workerTimeoutSec = 3600
	}

	company := strings.TrimSpace(req.Company)
	if company == "" {
		company = graph.InferCompanyFromDomain(parsed.Host)
	}

	dye := req.Dye
	if !dye.Enabled && strings.TrimSpace(dye.HeaderName) == "" {
		dye.Enabled = true
	}
	if dye.Enabled {
		if strings.TrimSpace(dye.HeaderName) == "" {
			dye.HeaderName = guardrails.DefaultDyeHeader
		}
		if strings.TrimSpace(dye.HeaderValue) == "" {
			dye.HeaderValue = "authorized-eval"
		}
		if strings.TrimSpace(dye.RunID) == "" {
			dye.RunID = taskID
		}
	}

	now := time.Now().UTC()
	primaryObj := strings.TrimSpace(req.PrimaryObjective)
	if primaryObj == "" {
		primaryObj = agent.DefaultPrimaryObjective
	}
	var interceptMode InterceptMode
	if strings.TrimSpace(string(req.InterceptMode)) == "" {
		interceptMode = m.GetInterceptConfig().DefaultMode
	} else {
		interceptMode = NormalizeInterceptMode(string(req.InterceptMode))
	}

	primaryGoal := agent.GoalSpec{
		ID:          "goal_primary",
		TemplateID:  "primary",
		Title:       "核心红队主目标",
		Description: primaryObj,
		Priority:    "high",
		IsPrimary:   true,
		Category:    "primary",
		Status:      "pending",
	}

	allGoals := make([]agent.GoalSpec, 0, len(goals)+1)
	allGoals = append(allGoals, primaryGoal)

	todos := make([]TodoItem, 0, len(goals))
	nodes := make([]ExplorationNode, 0, len(goals)+1)
	edges := make([]ExplorationEdge, 0, len(goals))
	goalProven := make(map[string]bool, len(goals)+1)

	goalProven[primaryGoal.ID] = false
	nodes = append(nodes, ExplorationNode{
		ID:       primaryGoal.ID,
		TaskID:   taskID,
		NodeType: NodeTypeGoal,
		Label:    primaryGoal.Title,
		Summary:  primaryGoal.Description,
		Status:   "pending",
		Metadata: map[string]any{
			"is_primary": true,
			"category":   "primary",
			"priority":   "high",
		},
		CreatedAt: now,
	})

	for i, g := range goals {
		g.IsPrimary = false
		g.ParentGoalID = primaryGoal.ID
		g.Category = g.TemplateID
		g.Status = "pending"
		allGoals = append(allGoals, g)

		goalProven[g.ID] = false
		nodes = append(nodes, ExplorationNode{
			ID:       g.ID,
			TaskID:   taskID,
			NodeType: NodeTypeGoal,
			Label:    g.Title,
			Summary:  g.Description,
			Status:   "pending",
			Metadata: map[string]any{
				"template_id":    g.TemplateID,
				"priority":       g.Priority,
				"is_primary":     false,
				"parent_goal_id": primaryGoal.ID,
			},
			CreatedAt: now,
		})
		edges = append(edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   primaryGoal.ID,
			Target:   g.ID,
			Relation: EdgeSpawns,
		})
		todos = append(todos, TodoItem{
			ID:        fmt.Sprintf("todo_%d", i+1),
			GoalID:    g.ID,
			Title:     g.Title,
			Status:    "pending",
			Priority:  g.Priority,
			UpdatedAt: now,
		})
	}

	mainDomain, primaryHost := db.ExtractMainDomain(targetURL)
	targetID := ""
	if mainDomain != "" {
		targetID = db.DeterministicTargetID(mainDomain)
	}

	task := Task{
		ID:                 taskID,
		ProjectID:          projectID,
		TargetID:           targetID,
		MainDomain:         mainDomain,
		Company:            company,
		TargetURL:          targetURL,
		PrimaryObjective:   primaryObj,
		InterceptMode:      interceptMode,
		TemplateIDs:        resolvedTemplateIDs,
		Note:               strings.TrimSpace(req.Note),
		Status:             TaskStatusPending,
		Authorized:         req.Authorized,
		AllowedHosts:       allowedHosts,
		AllowedPaths:       slices.Clone(req.AllowedPaths),
		MaxRequests:        maxReq,
		MaxQPS:             maxQPS,
		WorkerCount:          workers,
		WorkerConcurrency:    workers,
		TimeoutMinutes:       timeoutMin,
		WorkerTimeoutSeconds: workerTimeoutSec,
		WrapupGraceSeconds:   wrapupGraceSec,
		LLMChain:           slices.Clone(req.LLMChain),
		PlannerProfileID:   strings.TrimSpace(req.PlannerProfileID),
		WorkerProfileID:    strings.TrimSpace(req.WorkerProfileID),
		RetesterProfileID:  strings.TrimSpace(req.RetesterProfileID),
		Score:              100,
		Goals:              allGoals,
		Constraints:        constraints,
		TodoList:           todos,
		HumanHints:         make([]string, 0),
		Broadcasts:         make([]BroadcastItem, 0),
		CreatedAt:          now,
		Dye:                dye,
	}

	plannerIntervalSec := req.PlannerIntervalSeconds
	if plannerIntervalSec > 0 && plannerIntervalSec < minPlannerIntervalSeconds {
		plannerIntervalSec = minPlannerIntervalSeconds
	}
	if plannerIntervalSec <= 0 {
		plannerIntervalSec = minPlannerIntervalSeconds
	}

	debounceDur := req.PlannerDebounceOverride
	if debounceDur <= 0 {
		debounceDur = m.plannerDebounce
	}
	intervalDur := req.PlannerIntervalOverride
	if intervalDur <= 0 {
		if req.PlannerIntervalSeconds > 0 {
			intervalDur = time.Duration(plannerIntervalSec) * time.Second
		} else {
			intervalDur = m.plannerInterval
		}
	}
	task.PlannerIntervalSeconds = plannerIntervalSec

	runner := &TaskRunner{
		manager:              m,
		task:                 task,
		nodes:                nodes,
		edges:                edges,
		anchors:              make([]Anchor, 0),
		assetNodes:           make(map[string]graph.AssetNode),
		assetOrder:           make([]string, 0),
		assetEdges:           make([]graph.AssetEdge, 0),
		taskTestedAssets:     make(map[string]bool),
		findings:             make([]Finding, 0),
		frontier:             m.frontierStore,
		activeWorks:          make(map[string]*activeWorkHandle),
		goalProven:           goalProven,
		traces:               make([]agent.TraceEntry, 0),
		intentStepSeq:        make(map[string]int),
		broadcasts:           make([]BroadcastItem, 0),
		approvedSimilarRules: make(map[string]bool),
		timeoutOverride:               req.TimeoutOverride,
		workerTimeoutOverride:         req.WorkerTimeoutOverride,
		workerSettlementGraceOverride: req.WorkerSettlementGraceOverride,
		wrapupGraceOverride:           req.WrapupGraceOverride,
		plannerDebounce:      debounceDur,
		plannerInterval:      intervalDur,
		triggerIn:            make(chan TriggerEvent, 64),
		plannerTriggers:      make(chan []TriggerEvent, 1),
		frontierWake:         make(chan struct{}, 16),
		compactor:            NewGraphCompactor(DefaultColdParams()),
	}

	// Persist Target, TaskTarget, and AssessmentRun records synchronously so findings FK never breaks.
	if m.store != nil {
		pCtx, pCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if mainDomain != "" {
			hosts := collectHostsForMainDomain(mainDomain, primaryHost, allowedHosts)
			if _, _, err := m.store.UpsertTarget(pCtx, db.TargetRecord{
				ID:          targetID,
				MainDomain:  mainDomain,
				Company:     company,
				Hosts:       hosts,
				FirstSeenAt: now,
				LastSeenAt:  now,
				LastTaskID:  taskID,
				LastScore:   100,
				CreatedAt:   now,
			}); err != nil {
				log.Printf("store: UpsertTarget(%s) failed: %v", mainDomain, err)
			}
			if _, err := m.store.UpsertTaskTarget(pCtx, db.TaskTargetRecord{
				TaskID:     taskID,
				TargetID:   targetID,
				MainDomain: mainDomain,
				Host:       primaryHost,
				TargetURL:  targetURL,
				CoveredAt:  now,
			}); err != nil {
				log.Printf("store: UpsertTaskTarget(%s) failed: %v", taskID, err)
			}
		}
		if _, err := m.store.UpsertAssessmentRun(pCtx, db.AssessmentRunRecord{
			ID:           taskID,
			ProjectID:    projectID,
			Status:       string(TaskStatusPending),
			Score:        100,
			RequestsUsed: 0,
			StartedAt:    now,
		}); err != nil {
			log.Printf("store: UpsertAssessmentRun(%s) failed: %v", taskID, err)
		}
		pCancel()
	}

	// Seed 3-tier Asset Graph hierarchy (company -> domain -> url) for the target URL.
	seedNodes, seedEdges, seedURLID := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: projectID,
		Company:   company,
		RawURL:    targetURL,
		Method:    http.MethodGet,
		Name:      "GET " + nonEmptyPath(parsed.Path),
		EntryType: "web",
		Tested:    false,
		TaskID:    taskID,
		Now:       now,
	})
	runner.upsertAssetBatch(context.Background(), seedNodes, seedEdges)
	if m.store != nil && seedURLID != "" {
		_, _ = m.store.UpsertTaskAsset(context.Background(), db.TaskAssetRecord{
			TaskID:   taskID,
			AssetID:  seedURLID,
			TargetID: targetID,
			Tested:   false,
		})
	}

	m.mu.Lock()
	m.tasks[taskID] = runner
	m.taskOrder = append(m.taskOrder, taskID)
	m.mu.Unlock()

	return runner.snapshotTask(), nil
}

// StartTask starts the autonomous Planner + Worker Pool loop for taskID.
// If LLM is not configured, it fails gracefully with a clear Chinese error rather than faking results.
func (m *Manager) StartTask(_ context.Context, taskID string) error {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}

	m.mu.RLock()
	override := m.llmOverride
	m.mu.RUnlock()

	if override == nil && !m.llmPool.HasConfiguredProfile() {
		err := agent.ErrLLMNotConfigured
		runner.mu.Lock()
		runner.task.Status = TaskStatusFailed
		runner.task.Error = err.Error()
		runner.task.TerminalReason = TerminalReasonError
		now := time.Now().UTC()
		runner.task.FinishedAt = &now
		runner.mu.Unlock()
		m.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventTaskStatus,
			Actor:     "engine",
			Message:   err.Error(),
			Data:      map[string]any{"status": TaskStatusFailed, "error": err.Error()},
			Timestamp: now,
		})
		return err
	}

	return runner.start(override)
}

// PauseTask pauses a running task without cancelling in-progress state.
func (m *Manager) PauseTask(taskID string) error {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.pause()
}

// ResumeTask resumes a paused task.
// ResumeTask resumes a previously paused task.
// If the task was restored from persistence in paused state with no active goroutines,
// ResumeTask cold-starts its Planner and Worker loops while preserving all historical state.
func (m *Manager) ResumeTask(taskID string) error {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	runner.mu.RLock()
	needsColdStart := runner.task.Status == TaskStatusPaused && runner.plannerCancel == nil
	runner.mu.RUnlock()
	if needsColdStart {
		client, err := m.resolveLLMClient()
		if err != nil {
			return err
		}
		return runner.start(client)
	}
	return runner.resume()
}

// StopTask cancels a running or paused task immediately.
func (m *Manager) StopTask(taskID string) error {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.stop()
}

// AddHumanHint injects a human guidance hint into the exploration graph and wakes the Planner.
func (m *Manager) AddHumanHint(taskID, hint string) (ExplorationNode, error) {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return ExplorationNode{}, err
	}
	defer release()

	hint = strings.TrimSpace(hint)
	if hint == "" {
		return ExplorationNode{}, errors.New("hint cannot be empty")
	}
	runner, err := m.getRunner(taskID)
	if err != nil {
		return ExplorationNode{}, err
	}
	return runner.addHumanHint(hint), nil
}

// --- Live Goal & Constraint CRUD ---

// GetTaskGoalsAndConstraints returns the current goals and constraints of a task.
func (m *Manager) GetTaskGoalsAndConstraints(taskID string) ([]agent.GoalSpec, []agent.Constraint, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, nil, err
	}
	runner.mu.RLock()
	goals := slices.Clone(runner.task.Goals)
	constraints := slices.Clone(runner.task.Constraints)
	for i := range goals {
		if goals[i].Status == "" {
			if runner.goalProven[goals[i].ID] {
				goals[i].Status = "proven"
			} else {
				goals[i].Status = "pending"
			}
		} else if runner.goalProven[goals[i].ID] && goals[i].Status != "cancelled" {
			goals[i].Status = "proven"
		}
	}
	runner.mu.RUnlock()
	if goals == nil {
		goals = []agent.GoalSpec{}
	}
	if constraints == nil {
		constraints = []agent.Constraint{}
	}
	return goals, constraints, nil
}

// AddTaskGoal dynamically creates a new goal node (primary or tactical sub-goal) and wakes the Planner.
func (m *Manager) AddTaskGoal(taskID, text string, isPrimary bool, category string) (agent.GoalSpec, error) {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return agent.GoalSpec{}, err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return agent.GoalSpec{}, err
	}
	return runner.addGoalInternal(text, isPrimary, category, "operator")
}

// EditTaskGoal edits an existing goal's text and/or status and wakes the Planner.
func (m *Manager) EditTaskGoal(taskID, goalID, text, status string) (agent.GoalSpec, error) {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return agent.GoalSpec{}, err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return agent.GoalSpec{}, err
	}
	return runner.editGoalInternal(goalID, text, status, "operator")
}

// DeleteTaskGoal removes/cancels a goal from the task and wakes the Planner.
func (m *Manager) DeleteTaskGoal(taskID, goalID string) error {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.deleteGoalInternal(goalID, "operator")
}

// AddTaskConstraint adds a live allow/deny constraint to the task and wakes the Planner.
func (m *Manager) AddTaskConstraint(taskID, ctype, description string) (agent.Constraint, error) {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return agent.Constraint{}, err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return agent.Constraint{}, err
	}
	return runner.addConstraintInternal(ctype, description, "operator", true)
}

// DeleteTaskConstraint removes a constraint from the task and wakes the Planner.
func (m *Manager) DeleteTaskConstraint(taskID, constraintID string) error {
	release, err := m.beginTaskOp(taskID)
	if err != nil {
		return err
	}
	defer release()

	runner, err := m.getRunner(taskID)
	if err != nil {
		return err
	}
	return runner.deleteConstraintInternal(constraintID, "operator")
}

func (r *TaskRunner) addGoalInternal(text string, isPrimary bool, category, actor string) (agent.GoalSpec, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return agent.GoalSpec{}, errors.New("goal text cannot be empty")
	}
	cat := strings.TrimSpace(category)
	if cat == "" {
		if isPrimary {
			cat = "primary"
		} else {
			cat = "custom"
		}
	}
	now := time.Now().UTC()
	goalID := newID("goal")
	title := truncateSnippet(text, 64)
	if isPrimary {
		title = "核心红队主目标"
	}

	r.mu.Lock()
	taskID := r.task.ID
	primaryID := ""
	for _, existing := range r.task.Goals {
		if existing.IsPrimary {
			primaryID = existing.ID
			break
		}
	}
	parentID := ""
	if !isPrimary && primaryID != "" {
		parentID = primaryID
	}
	if isPrimary {
		r.task.PrimaryObjective = text
	}
	g := agent.GoalSpec{
		ID:           goalID,
		TemplateID:   cat,
		Title:        title,
		Description:  text,
		Priority:     "high",
		IsPrimary:    isPrimary,
		ParentGoalID: parentID,
		Category:     cat,
		Status:       "pending",
	}
	r.task.Goals = append(r.task.Goals, g)
	r.goalProven[goalID] = false

	meta := map[string]any{
		"is_primary": isPrimary,
		"category":   cat,
		"priority":   "high",
		"dynamic":    true,
	}
	if parentID != "" {
		meta["parent_goal_id"] = parentID
	}
	r.nodes = append(r.nodes, ExplorationNode{
		ID:        goalID,
		TaskID:    taskID,
		NodeType:  NodeTypeGoal,
		Label:     title,
		Summary:   text,
		Status:    "pending",
		Metadata:  meta,
		CreatedAt: now,
	})
	if parentID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   parentID,
			Target:   goalID,
			Relation: EdgeSpawns,
		})
	}
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     actor,
		Message:   fmt.Sprintf("新增测试目标：%s", title),
		Data:      map[string]any{"goal_id": goalID, "is_primary": isPrimary, "category": cat},
		Timestamp: now,
	})
	r.emitTrigger(TriggerEvent{
		Kind:   TriggerGoalAdded,
		Detail: fmt.Sprintf("新增目标 [%s]: %s", goalID, text),
		At:     now,
	})
	if actor != "decomposer" && actor != "engine" {
		r.reviveTask(fmt.Sprintf("新增目标 [%s]: %s", goalID, title))
	}
	return g, nil
}

func (r *TaskRunner) editGoalInternal(goalID, text, status, actor string) (agent.GoalSpec, error) {
	goalID = strings.TrimSpace(goalID)
	text = strings.TrimSpace(text)
	status = strings.ToLower(strings.TrimSpace(status))
	if goalID == "" {
		return agent.GoalSpec{}, ErrGoalNotFound
	}
	if status != "" && status != "pending" && status != "proven" && status != "cancelled" {
		return agent.GoalSpec{}, fmt.Errorf("invalid goal status %q", status)
	}

	now := time.Now().UTC()
	var updated agent.GoalSpec
	found := false

	r.mu.Lock()
	taskID := r.task.ID
	for i := range r.task.Goals {
		if r.task.Goals[i].ID == goalID {
			found = true
			if text != "" {
				r.task.Goals[i].Description = text
				if !r.task.Goals[i].IsPrimary {
					r.task.Goals[i].Title = truncateSnippet(text, 64)
				} else {
					r.task.PrimaryObjective = text
				}
			}
			if status != "" {
				r.task.Goals[i].Status = status
				switch status {
				case "proven":
					r.goalProven[goalID] = true
				case "pending":
					r.goalProven[goalID] = false
				case "cancelled":
					delete(r.goalProven, goalID)
				}
			}
			updated = r.task.Goals[i]
			break
		}
	}
	if found {
		for i := range r.nodes {
			if r.nodes[i].ID == goalID && r.nodes[i].NodeType == NodeTypeGoal {
				if text != "" {
					r.nodes[i].Summary = text
					if !updated.IsPrimary {
						r.nodes[i].Label = updated.Title
					}
				}
				if status != "" {
					r.nodes[i].Status = status
				}
				break
			}
		}
	}
	r.mu.Unlock()

	if !found {
		return agent.GoalSpec{}, ErrGoalNotFound
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     actor,
		Message:   fmt.Sprintf("编辑测试目标：%s", updated.ID),
		Data:      map[string]any{"goal_id": updated.ID, "status": updated.Status},
		Timestamp: now,
	})
	r.emitTrigger(TriggerEvent{
		Kind:   TriggerGoalEdited,
		Detail: fmt.Sprintf("目标已更新 [%s]: %s", updated.ID, updated.Description),
		At:     now,
	})
	if updated.Status != "proven" && updated.Status != "cancelled" {
		r.reviveTask(fmt.Sprintf("目标已更新 [%s]: %s", updated.ID, updated.Title))
	}
	return updated, nil
}

func (r *TaskRunner) deleteGoalInternal(goalID, actor string) error {
	goalID = strings.TrimSpace(goalID)
	if goalID == "" {
		return ErrGoalNotFound
	}
	now := time.Now().UTC()
	found := false

	r.mu.Lock()
	taskID := r.task.ID
	for i := range r.task.Goals {
		if r.task.Goals[i].ID == goalID {
			found = true
			r.task.Goals = append(r.task.Goals[:i], r.task.Goals[i+1:]...)
			delete(r.goalProven, goalID)
			break
		}
	}
	if found {
		for i := range r.nodes {
			if r.nodes[i].ID == goalID && r.nodes[i].NodeType == NodeTypeGoal {
				r.nodes[i].Status = "cancelled"
				break
			}
		}
	}
	r.mu.Unlock()

	if !found {
		return ErrGoalNotFound
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     actor,
		Message:   fmt.Sprintf("移除测试目标：%s", goalID),
		Data:      map[string]any{"goal_id": goalID, "status": "cancelled"},
		Timestamp: now,
	})
	r.emitTrigger(TriggerEvent{
		Kind:   TriggerGoalDeleted,
		Detail: fmt.Sprintf("已删除目标 [%s]", goalID),
		At:     now,
	})
	return nil
}

func (r *TaskRunner) addConstraintInternal(ctype, description, actor string, wakePlanner bool) (agent.Constraint, error) {
	desc := strings.TrimSpace(description)
	if desc == "" {
		return agent.Constraint{}, errors.New("constraint description cannot be empty")
	}
	typ := strings.ToLower(strings.TrimSpace(ctype))
	if typ != "allow" && typ != "deny" {
		typ = "deny"
	}
	now := time.Now().UTC()
	c := agent.Constraint{
		ID:       newID("c"),
		Type:     typ,
		Rule:     desc,
		Severity: "runtime",
	}

	r.mu.Lock()
	taskID := r.task.ID
	r.task.Constraints = append(r.task.Constraints, c)
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     actor,
		Message:   fmt.Sprintf("新增运行约束 [%s]：%s", strings.ToUpper(typ), desc),
		Data:      map[string]any{"constraint_id": c.ID, "type": typ},
		Timestamp: now,
	})
	if wakePlanner {
		r.emitTrigger(TriggerEvent{
			Kind:   TriggerConstraintChanged,
			Detail: fmt.Sprintf("新增约束 [%s]: %s", strings.ToUpper(typ), desc),
			At:     now,
		})
	}
	return c, nil
}

func (r *TaskRunner) deleteConstraintInternal(constraintID, actor string) error {
	constraintID = strings.TrimSpace(constraintID)
	if constraintID == "" {
		return ErrConstraintNotFound
	}
	now := time.Now().UTC()
	found := false

	r.mu.Lock()
	taskID := r.task.ID
	for i := range r.task.Constraints {
		if r.task.Constraints[i].ID == constraintID {
			found = true
			r.task.Constraints = append(r.task.Constraints[:i], r.task.Constraints[i+1:]...)
			break
		}
	}
	r.mu.Unlock()

	if !found {
		return ErrConstraintNotFound
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     actor,
		Message:   fmt.Sprintf("删除运行约束：%s", constraintID),
		Data:      map[string]any{"constraint_id": constraintID},
		Timestamp: now,
	})
	r.emitTrigger(TriggerEvent{
		Kind:   TriggerConstraintChanged,
		Detail: fmt.Sprintf("已删除约束 [%s]", constraintID),
		At:     now,
	})
	return nil
}

// RetestFinding replays recorded evidence traffic for a finding through guardrails+recorder to verify if it is fixed.
func (m *Manager) RetestFinding(ctx context.Context, taskID, findingID string) (RetestResult, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return RetestResult{}, err
	}
	return runner.retestFinding(ctx, findingID)
}

// UpdateFindingTriage applies manual triage changes (status and/or severity) to a centralized finding,
// appends an immutable audit record to finding_status_history, and synchronizes any matching in-memory task finding.
func (m *Manager) UpdateFindingTriage(ctx context.Context, findingID string, patch db.FindingTriagePatch) (db.CentralFinding, db.FindingStatusHistoryRecord, error) {
	id := strings.TrimSpace(findingID)
	if id == "" {
		return db.CentralFinding{}, db.FindingStatusHistoryRecord{}, ErrFindingNotFound
	}
	if m.store == nil {
		return db.CentralFinding{}, db.FindingStatusHistoryRecord{}, errors.New("store is unavailable")
	}

	updated, hist, err := m.store.UpdateCentralFindingTriage(ctx, id, patch)
	if errors.Is(err, db.ErrNotFound) {
		return db.CentralFinding{}, db.FindingStatusHistoryRecord{}, ErrFindingNotFound
	}
	if err != nil {
		return db.CentralFinding{}, db.FindingStatusHistoryRecord{}, err
	}

	// Synchronize matching in-memory TaskRunner finding so task detail views & KV snapshots stay consistent.
	taskID := updated.SourceTaskID
	if foundTaskID, ok := m.FindFindingTaskID(id); ok {
		taskID = foundTaskID
	}
	if taskID != "" {
		if runner, rErr := m.getRunner(taskID); rErr == nil {
			now := time.Now().UTC()
			runner.mu.Lock()
			changed := false
			for i := range runner.findings {
				if runner.findings[i].ID == id {
					runner.findings[i].RetestStatus = updated.Status
					runner.findings[i].Severity = updated.Severity
					if strings.TrimSpace(updated.RetestNote) != "" {
						runner.findings[i].RetestNote = updated.RetestNote
					}
					runner.findings[i].RetestedAt = &now
					changed = true
					break
				}
			}
			if changed {
				runner.task.Score = computeDefenseScore(runner.findings)
			}
			runner.mu.Unlock()
			if changed && m.persistenceEnabled() {
				_ = m.SavePersistedState()
			}
		}
	}

	if _, isPG := m.store.(*db.PostgresStore); !isPG && m.graphStore != nil {
		_ = m.graphStore.UpdateFindingRetestStatus(ctx, id, updated.Status)
	}
	return updated, hist, nil
}

// SubscribeEvents returns a buffered channel receiving real-time ActivityEvents for taskID and an unsubscribe func.
func (m *Manager) SubscribeEvents(taskID string) (<-chan ActivityEvent, func()) {
	if m.IsTaskDeleting(taskID) {
		closed := make(chan ActivityEvent)
		close(closed)
		return closed, func() {}
	}
	ch := make(chan ActivityEvent, 128)
	m.subMu.Lock()
	if m.subscribers[taskID] == nil {
		m.subscribers[taskID] = make(map[chan ActivityEvent]struct{})
	}
	m.subscribers[taskID][ch] = struct{}{}
	m.subMu.Unlock()

	unsubscribe := func() {
		m.subMu.Lock()
		if subs, ok := m.subscribers[taskID]; ok {
			if _, exists := subs[ch]; exists {
				delete(subs, ch)
				close(ch)
			}
			if len(subs) == 0 {
				delete(m.subscribers, taskID)
			}
		}
		m.subMu.Unlock()
	}
	return ch, unsubscribe
}

func (m *Manager) publish(evt ActivityEvent) {
	if evt.ID == "" {
		evt.ID = newID("evt")
	}
	if evt.Timestamp.IsZero() {
		evt.Timestamp = time.Now().UTC()
	}
	if r, err := m.getRunner(evt.TaskID); err == nil {
		r.appendActivity(evt)
	}
	m.subMu.RLock()
	subs := m.subscribers[evt.TaskID]
	for ch := range subs {
		select {
		case ch <- evt:
		default:
			// Drop if subscriber buffer is full so engine execution never stalls.
		}
	}
	m.subMu.RUnlock()
}

// GetTask returns a snapshot of a task by ID.
func (m *Manager) GetTask(taskID string) (Task, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return Task{}, err
	}
	return runner.snapshotTask(), nil
}

// ListTasks returns snapshots of all tasks, newest first.
func (m *Manager) ListTasks() []Task {
	m.mu.RLock()
	order := slices.Clone(m.taskOrder)
	runners := make([]*TaskRunner, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		if r, ok := m.tasks[order[i]]; ok {
			runners = append(runners, r)
		}
	}
	m.mu.RUnlock()

	out := make([]Task, 0, len(runners))
	for _, r := range runners {
		out = append(out, r.snapshotTask())
	}
	return out
}

// GetTaskGraph returns the dual-graph snapshot (Exploration Graph + Asset Graph + Anchors) for a task.
func (m *Manager) GetTaskGraph(taskID string) (TaskGraph, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return TaskGraph{}, err
	}
	return runner.snapshotGraph(), nil
}

// GetGlobalAssetGraph returns the persisted Asset Graph for projectID (defaults to "global").
func (m *Manager) GetGlobalAssetGraph(ctx context.Context, projectID string) (graph.AssetGraph, error) {
	if strings.TrimSpace(projectID) == "" {
		projectID = defaultGlobalProjectID
	}
	return m.graphStore.GetAssetGraph(ctx, projectID)
}

// GetTaskFindings returns all findings recorded for a task.
func (m *Manager) GetTaskFindings(taskID string) ([]Finding, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotFindings(), nil
}

// GetTaskIntents returns all exploration intents dispatched for a task.
func (m *Manager) GetTaskIntents(taskID string) ([]Intent, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotIntents(), nil
}

// GetTaskActivities returns recent activity events recorded for a task.
func (m *Manager) GetTaskActivities(taskID string) ([]ActivityEvent, error) {
	runner, err := m.getRunner(taskID)
	if err != nil {
		return nil, err
	}
	return runner.snapshotActivities(), nil
}

// FindFindingTaskID locates the task ID owning findingID.
func (m *Manager) FindFindingTaskID(findingID string) (string, bool) {
	m.mu.RLock()
	runners := make([]*TaskRunner, 0, len(m.tasks))
	for _, r := range m.tasks {
		runners = append(runners, r)
	}
	m.mu.RUnlock()

	for _, r := range runners {
		r.mu.RLock()
		for _, f := range r.findings {
			if f.ID == findingID {
				taskID := r.task.ID
				r.mu.RUnlock()
				return taskID, true
			}
		}
		r.mu.RUnlock()
	}
	return "", false
}

// ListTaskTraffic returns recorded HTTP traffic for a task.
func (m *Manager) ListTaskTraffic(ctx context.Context, taskID string, limit int) ([]db.TrafficRecord, error) {
	return m.store.ListTraffic(ctx, taskID, limit)
}

func (m *Manager) getRunner(taskID string) (*TaskRunner, error) {
	m.mu.RLock()
	r, ok := m.tasks[taskID]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrTaskNotFound
	}
	return r, nil
}

// --- TaskRunner: ARTEX-style Event-Driven Planner + Concurrent Worker Pool ---

// activeWorkHandle tracks a single running Worker intent for mid-run steering and cancellation.
type activeWorkHandle struct {
	mu           sync.RWMutex
	intentID     string
	workerID     string
	title        string
	assetIDs     []string
	startedAt    time.Time
	turnCount    int
	lastToolCall string
	steerCh      chan string
	cancel       context.CancelFunc
}

func (h *activeWorkHandle) setTurn(turn int) {
	h.mu.Lock()
	h.turnCount = turn
	h.mu.Unlock()
}

func (h *activeWorkHandle) setLastToolCall(summary string) {
	h.mu.Lock()
	h.lastToolCall = summary
	h.mu.Unlock()
}

func (h *activeWorkHandle) snapshot(now time.Time) ActiveWorkInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	elapsed := now.Sub(h.startedAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return ActiveWorkInfo{
		IntentID:       h.intentID,
		WorkerName:     h.workerID,
		Title:          h.title,
		AssetIDs:       slices.Clone(h.assetIDs),
		ElapsedSeconds: float64(int(elapsed*10)) / 10,
		TurnCount:      h.turnCount,
		LastToolCall:   h.lastToolCall,
	}
}

// TaskRunner owns the runtime execution state of a single autonomous exploration task.
type TaskRunner struct {
	manager *Manager

	mu         sync.RWMutex
	task       Task
	nodes      []ExplorationNode
	edges      []ExplorationEdge
	anchors    []Anchor
	assetNodes       map[string]graph.AssetNode
	assetOrder       []string
	assetEdges       []graph.AssetEdge
	taskTestedAssets map[string]bool
	findings         []Finding
	frontier   FrontierStore
	goalProven    map[string]bool
	traces        []agent.TraceEntry
	intentStepSeq map[string]int
	agentStepSeq  map[string]int
	activities    []ActivityEvent
	broadcasts []BroadcastItem

	activeMu    sync.RWMutex
	activeWorks map[string]*activeWorkHandle

	sideQAMu sync.RWMutex
	sideQA   []SideQAItem

	chatMu      sync.RWMutex
	chatHistory []ChatMessage

	approvalMu             sync.RWMutex
	approvals              []ApprovalRecord
	approvedSimilarRules   map[string]bool
	custodyTimeoutOverride time.Duration
	manualTimeoutOverride  time.Duration

	activeWorkers       int
	paused              bool
	pausedAt            time.Time
	wrappingUp          bool
	resumeCh            chan struct{}
	pauseStateCh        chan struct{}
	deadlineCancel      context.CancelFunc
	plannerCancel       context.CancelFunc
	workerCancel        context.CancelFunc
	guard               *guardrails.Guard
	llmClient           agent.LLMClient
	toolbox             *agent.ToolBox
	timeoutOverride               time.Duration
	workerTimeoutOverride         time.Duration
	workerSettlementGraceOverride time.Duration
	wrapupGraceOverride           time.Duration
	wrapupGraceDur      time.Duration
	wrapupOnce          sync.Once

	plannerDebounce time.Duration
	plannerInterval time.Duration
	triggerIn       chan TriggerEvent
	plannerTriggers chan []TriggerEvent
	frontierWake    chan struct{}
	compactor       *GraphCompactor

	breakerMu          sync.Mutex
	compactionBreakers map[string]*agent.CompactionBreaker

	workersWG sync.WaitGroup
	wg        sync.WaitGroup
}

func (r *TaskRunner) start(llmClient agent.LLMClient) error {
	r.mu.Lock()
	// Allow cold-starting a task restored from persistence in paused state (plannerCancel == nil).
	if r.task.Status == TaskStatusRunning || r.task.Status == TaskStatusWrappingUp ||
		(r.task.Status == TaskStatusPaused && r.plannerCancel != nil) {
		r.mu.Unlock()
		return ErrTaskRunning
	}
	prevStatus := r.task.Status
	isResumeColdStart := prevStatus == TaskStatusPaused && r.plannerCancel == nil
	isRevive := prevStatus == TaskStatusCompleted || prevStatus == TaskStatusStopped || prevStatus == TaskStatusFailed

	settings := r.manager.GetSettings()
	timeoutDur := r.timeoutOverride
	if timeoutDur <= 0 && r.task.TimeoutMinutes > 0 {
		timeoutDur = time.Duration(r.task.TimeoutMinutes) * time.Minute
	}
	if timeoutDur <= 0 && r.task.TimeoutMinutes == 0 && settings.DefaultTimeoutMinutes > 0 {
		timeoutDur = time.Duration(settings.DefaultTimeoutMinutes) * time.Minute
	}
	graceDur := r.wrapupGraceOverride
	if graceDur <= 0 && r.task.WrapupGraceSeconds > 0 {
		graceDur = time.Duration(r.task.WrapupGraceSeconds) * time.Second
	}
	if graceDur <= 0 {
		graceDur = time.Duration(settings.WrapupGraceSeconds) * time.Second
	}

	now := time.Now().UTC()
	r.task.Status = TaskStatusRunning
	r.task.Error = ""
	r.task.TerminalReason = ""
	r.task.WrapupSummary = ""
	r.task.StartedAt = &now
	if timeoutDur > 0 {
		deadline := now.Add(timeoutDur)
		r.task.DeadlineAt = &deadline
	} else {
		r.task.DeadlineAt = nil
	}
	r.task.FinishedAt = nil
	r.paused = false
	r.pausedAt = time.Time{}
	r.wrappingUp = false
	r.wrapupOnce = sync.Once{}
	r.wrapupGraceDur = graceDur
	r.resumeCh = nil
	r.pauseStateCh = make(chan struct{}, 4)
	r.llmClient = llmClient

	r.guard = guardrails.New(guardrails.Policy{
		Authorized:   r.task.Authorized,
		AllowedHosts: r.task.AllowedHosts,
		AllowedPaths: r.task.AllowedPaths,
		MaxRequests:  r.task.MaxRequests,
		MaxQPS:       r.task.MaxQPS,
		Dye:          r.task.Dye,
	})

	r.manager.mu.RLock()
	mailCh := r.manager.mailChannel
	baseTransport := r.manager.baseTransport
	r.manager.mu.RUnlock()

	if baseTransport == nil {
		if tr, trErr := netproxy.NewProbeHTTPTransport(settings.RequestProxyURL, settings.NoProxy, netproxy.TLSOptions{
			InsecureSkipVerify: settings.ProbeInsecureSkipVerify,
			AllowLegacyTLS:     settings.ProbeAllowLegacyTLS,
			CustomCAPEM:        settings.ProbeCustomCAPEM,
		}); trErr == nil {
			baseTransport = netfp.NewDispatcherTransport(netfp.DispatcherConfig{
				Fallback:           tr,
				ProxyURL:           settings.RequestProxyURL,
				NoProxy:            settings.NoProxy,
				InsecureSkipVerify: settings.ProbeInsecureSkipVerify,
			})
		}
	}

	var webSearcher *agent.WebSearcher
	if settings.WebSearch.Enabled {
		if ws, wsErr := agent.NewWebSearcher(settings.WebSearch, settings.NoProxy); wsErr == nil {
			webSearcher = ws
		}
	}

	var workerAllowedTools []string
	var workerAllowedMCPServers []string
	if wa, ok := r.manager.agents.GetAgent(agent.RoleWorker); ok {
		if len(wa.EnabledTools) > 0 {
			workerAllowedTools = wa.EnabledTools
		}
		workerAllowedMCPServers = wa.EnabledMCPServers
	}

	r.toolbox = agent.NewToolBox(agent.ToolBoxConfig{
		Guard:         r.guard,
		Store:         r.manager.store,
		BaseTransport: baseTransport,
		Meta: recorder.Meta{
			ProjectID: r.task.ProjectID,
			RunID:     r.task.ID,
		},
		MailChannel:       mailCh,
		WebSearch:         webSearcher,
		MCPManager:        r.manager.mcpManager,
		BrowserManager:    r.manager.browserManager,
		Sink:              r,
		ToolRegistry:      r.manager.tools,
		AllowedTools:      workerAllowedTools,
		AllowedMCPServers: workerAllowedMCPServers,
		PreExecuteHook:    r.interceptToolCall,
	})

	deadlineCtx, deadlineCancel := context.WithCancel(context.Background())
	plannerCtx, plannerCancel := context.WithCancel(context.Background())
	workerCtx, workerCancel := context.WithCancel(context.Background())
	r.deadlineCancel = deadlineCancel
	r.plannerCancel = plannerCancel
	r.workerCancel = workerCancel

	workerCount := r.task.WorkerConcurrency
	if workerCount <= 0 {
		workerCount = r.task.WorkerCount
	}
	if workerCount <= 0 {
		workerCount = settings.DefaultWorkerConcurrency
	}
	taskID := r.task.ID
	targetURL := r.task.TargetURL
	goalsCount := len(r.task.Goals)
	timeoutMin := r.task.TimeoutMinutes
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "自主探索任务已启动",
		Data:      map[string]any{"status": TaskStatusRunning},
		Timestamp: now,
	})
	timeoutLabel := "不限时"
	if timeoutMin > 0 {
		timeoutLabel = fmt.Sprintf("%d 分钟", timeoutMin)
	}
	if isResumeColdStart {
		r.emitBroadcast("info", "lifecycle", "任务已从重启暂停状态恢复运行", fmt.Sprintf("已重新拉起 Planner 与 %d 个并发 Worker，继续基于已有探索图推进", workerCount), "engine")
	} else if isRevive {
		r.emitBroadcast("info", "lifecycle", "任务已重新唤醒继续探索", fmt.Sprintf("保留已有资产、图谱与发现，已重新拉起 Planner 与 %d 个并发 Worker 继续推进新目标", workerCount), "engine")
	} else {
		r.emitBroadcast("info", "lifecycle", "自主探索任务已启动", fmt.Sprintf("目标：%s，并发 Worker：%d，超时上限：%s", targetURL, workerCount, timeoutLabel), "engine")
		// Round-0 Goal & Constraint Decomposer: runs before Round 1 Planner wakes when user provided
		// a custom PrimaryObjective or non-empty Note.
		_, _ = DecomposeGoalsAndConstraints(plannerCtx, r)
	}

	r.mu.RLock()
	goalsCount = len(r.task.Goals)
	r.mu.RUnlock()
	r.emitBroadcast("info", "goal", fmt.Sprintf("测试目标已就绪（共 %d 项）", goalsCount), "Planner 已开始基于双图谱制定探索计划", "planner")

	if timeoutDur > 0 {
		r.wg.Add(3 + workerCount)
		go r.deadlineWatcher(deadlineCtx, timeoutDur)
	} else {
		r.wg.Add(2 + workerCount)
	}
	r.workersWG.Add(workerCount)
	go r.plannerScheduler(plannerCtx)
	go r.plannerLoop(plannerCtx)
	for i := 1; i <= workerCount; i++ {
		workerID := fmt.Sprintf("worker-%d", i)
		go r.workerLoop(workerCtx, workerID)
	}

	r.emitTrigger(TriggerEvent{
		Kind:   TriggerInit,
		Detail: "task started",
		At:     now,
	})
	return nil
}

// reviveTask restarts a paused or terminal (completed / stopped / failed) task when a user
// or MainAgent adds/edits an unfinished goal, mirroring Artex's reviveTask semantics.
// Never auto-starts a brand-new pending task that the operator hasn't started yet.
func (r *TaskRunner) reviveTask(reason string) bool {
	if r == nil || r.manager == nil {
		return false
	}
	r.mu.RLock()
	st := r.task.Status
	client := r.llmClient
	r.mu.RUnlock()

	switch st {
	case TaskStatusPaused:
		if err := r.resume(); err != nil {
			log.Printf("reviveTask: resume failed: %v", err)
			return false
		}
		return true
	case TaskStatusCompleted, TaskStatusStopped, TaskStatusFailed:
		if client == nil {
			r.manager.mu.RLock()
			client = r.manager.llmOverride
			r.manager.mu.RUnlock()
		}
		if client == nil && !r.manager.llmPool.HasConfiguredProfile() {
			return false
		}
		if err := r.start(client); err != nil {
			log.Printf("reviveTask: start failed: %v", err)
			return false
		}
		if strings.TrimSpace(reason) != "" {
			r.emitTrigger(TriggerEvent{
				Kind:   TriggerGoalAdded,
				Detail: reason,
				At:     time.Now().UTC(),
			})
		}
		return true
	default:
		return false
	}
}

func (r *TaskRunner) deadlineWatcher(ctx context.Context, _ time.Duration) {
	defer r.wg.Done()
	for {
		r.mu.RLock()
		paused := r.paused
		resumeCh := r.resumeCh
		pauseStateCh := r.pauseStateCh
		var deadline time.Time
		if r.task.DeadlineAt != nil {
			deadline = *r.task.DeadlineAt
		}
		r.mu.RUnlock()

		if paused && resumeCh != nil {
			// Freeze total task timeout while paused; resume() shifts DeadlineAt forward by paused duration.
			select {
			case <-ctx.Done():
				return
			case <-resumeCh:
				continue
			}
		}
		if deadline.IsZero() {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			r.triggerGracefulWrapup(
				TerminalReasonTimeoutWrapup,
				"任务到达超时上限，进入优雅收尾阶段",
				fmt.Sprintf("已停止派发新意图，等待在途 Worker 完成当前步骤（最长宽限 %d 秒）", int(r.wrapupGraceDur.Seconds())),
			)
			return
		}

		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-pauseStateCh:
			timer.Stop()
			continue
		case <-timer.C:
			// Re-check pause state under lock before triggering wrap-up to avoid race with concurrent pause().
			r.mu.RLock()
			stillPaused := r.paused
			r.mu.RUnlock()
			if stillPaused {
				continue
			}
			r.triggerGracefulWrapup(
				TerminalReasonTimeoutWrapup,
				"任务到达超时上限，进入优雅收尾阶段",
				fmt.Sprintf("已停止派发新意图，等待在途 Worker 完成当前步骤（最长宽限 %d 秒）", int(r.wrapupGraceDur.Seconds())),
			)
			return
		}
	}
}

func (r *TaskRunner) triggerGracefulWrapup(reason, title, detail string) {
	r.wrapupOnce.Do(func() {
		r.mu.Lock()
		if r.task.Status == TaskStatusCompleted || r.task.Status == TaskStatusStopped || r.task.Status == TaskStatusFailed {
			r.mu.Unlock()
			return
		}
		if r.paused && r.resumeCh != nil {
			close(r.resumeCh)
			r.resumeCh = nil
			r.paused = false
		}
		r.wrappingUp = true
		r.task.Status = TaskStatusWrappingUp
		plannerCancel := r.plannerCancel
		workerCancel := r.workerCancel
		deadlineCancel := r.deadlineCancel
		graceDur := r.wrapupGraceDur
		taskID := r.task.ID
		r.mu.Unlock()

		now := time.Now().UTC()
		r.manager.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventTaskStatus,
			Actor:     "engine",
			Message:   title,
			Data:      map[string]any{"status": TaskStatusWrappingUp, "reason": reason},
			Timestamp: now,
		})
		r.emitBroadcast("warn", "wrapup", title, detail, "engine")

		if deadlineCancel != nil {
			deadlineCancel()
		}
		if plannerCancel != nil {
			plannerCancel()
		}
		// Wake idle workers so they see wrappingUp and exit immediately.
		for i := 0; i < 16; i++ {
			r.wakeWorkers()
		}

		// Wait up to graceDur for in-flight workers to finish their current step cleanly.
		workersDone := make(chan struct{})
		go func() {
			r.workersWG.Wait()
			close(workersDone)
		}()

		if graceDur <= 0 {
			graceDur = 5 * time.Second
		}
		select {
		case <-workersDone:
		case <-time.After(graceDur):
			if workerCancel != nil {
				workerCancel()
			}
			<-workersDone
		}

		if workerCancel != nil {
			workerCancel()
		}

		summary := r.buildWrapupSummary(reason)
		finNow := time.Now().UTC()

		r.mu.Lock()
		if r.task.Status == TaskStatusStopped {
			r.mu.Unlock()
			return
		}
		r.task.Status = TaskStatusCompleted
		r.task.TerminalReason = reason
		r.task.WrapupSummary = summary
		r.task.FinishedAt = &finNow
		r.settleTerminalStateLocked(finNow)
		if r.guard != nil {
			r.task.RequestsUsed = r.guard.Used()
		}
		r.task.Score = computeDefenseScore(r.findings)
		taskSnapWrapup := r.task
		r.mu.Unlock()

		r.cancelAllPendingApprovals("任务已优雅收尾结束，系统自动关闭挂起审批")
		r.persistTerminalRun(taskSnapWrapup, finNow)

		r.emitBroadcast("success", "wrapup", "任务优雅收尾完成", summary, "engine")
		r.manager.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventTaskStatus,
			Actor:     "engine",
			Message:   "任务已优雅收尾并完成",
			Data:      map[string]any{"status": TaskStatusCompleted, "terminal_reason": reason, "wrapup_summary": summary},
			Timestamp: finNow,
		})
	})
}

func (r *TaskRunner) isWrappingUp() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.wrappingUp
}

func (r *TaskRunner) buildWrapupSummary(reason string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	assetCount := 0
	for _, id := range r.assetOrder {
		if a, ok := r.assetNodes[id]; ok && (a.NodeType == graph.NodeTypeURL || a.NodeType == graph.NodeTypeEndpoint) {
			assetCount++
		}
	}
	if assetCount == 0 {
		assetCount = len(r.assetOrder)
	}

	todoDone := 0
	for _, td := range r.task.TodoList {
		if td.Status == "done" {
			todoDone++
		}
	}

	crit, high, med, low := 0, 0, 0, 0
	for _, f := range r.findings {
		switch strings.ToLower(f.Severity) {
		case graph.SeverityCritical:
			crit++
		case graph.SeverityHigh:
			high++
		case graph.SeverityMedium:
			med++
		case graph.SeverityLow:
			low++
		}
	}

	reasonText := "全部目标已验证完成"
	recommend := "建议针对已发现的高危缺陷逐项加固并通过「一键复测」验证修复效果。"
	switch reason {
	case TerminalReasonTimeoutWrapup:
		reasonText = "任务到达超时上限并已完成优雅收尾"
		recommend = "仍有部分探索目标未完全穷举，可适当调大超时时间或增加并发 Worker 后复跑未完成项。"
	case TerminalReasonBudgetExhausted:
		reasonText = "已达到请求预算上限并完成优雅收尾"
		recommend = "可结合已发现的高风险入口，在下一轮适当提高请求预算做定向深挖。"
	case TerminalReasonManualStop:
		reasonText = "任务由人工手动停止"
	}

	return fmt.Sprintf(
		"%s。共测绘资产节点 %d 个，确认安全缺陷 %d 项（严重 %d / 高危 %d / 中危 %d / 低危 %d），Todo 完成度 %d/%d，当前防御评分 %d/100。%s",
		reasonText, assetCount, len(r.findings), crit, high, med, low, todoDone, len(r.task.TodoList), computeDefenseScore(r.findings), recommend,
	)
}

func (r *TaskRunner) emitBroadcast(level, category, title, detail, worker string) {
	now := time.Now().UTC()
	r.mu.Lock()
	item := BroadcastItem{
		ID:        newID("bc"),
		TaskID:    r.task.ID,
		Level:     level,
		Category:  category,
		Title:     title,
		Detail:    detail,
		Worker:    worker,
		CreatedAt: now,
	}
	r.broadcasts = append(r.broadcasts, item)
	if len(r.broadcasts) > 200 {
		r.broadcasts = r.broadcasts[len(r.broadcasts)-200:]
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.appendGlobalBroadcast(item)
	r.manager.publish(ActivityEvent{
		ID:      newID("evt"),
		TaskID:  taskID,
		Type:    EventBroadcast,
		Actor:   nonEmptyWorker(worker),
		Message: title,
		Data: map[string]any{
			"broadcast_id": item.ID,
			"level":        item.Level,
			"category":     item.Category,
			"title":        item.Title,
			"detail":       item.Detail,
			"worker":       item.Worker,
		},
		Timestamp: now,
	})
}

func (r *TaskRunner) maxContextTokensForChain(taskChain []string, overrides ...string) int {
	if r == nil || r.manager == nil || r.manager.llmPool == nil {
		return agent.DefaultMaxContextTokens
	}
	minWin := r.manager.llmPool.MinContextWindow(taskChain, overrides...)
	if minWin <= 0 {
		return agent.DefaultMaxContextTokens
	}
	// Reserve 25% headroom for system prompt, tool definitions, and completion tokens (e.g. 128000 -> 96000).
	budget := (minWin * 3) / 4
	if budget < 1024 {
		budget = minWin
	}
	return budget
}

func (r *TaskRunner) compactionBreakerFor(role string) *agent.CompactionBreaker {
	if r == nil {
		return agent.NewCompactionBreaker(agent.DefaultMaxConsecutiveCompactions)
	}
	key := strings.TrimSpace(role)
	if key == "" {
		key = "default"
	}
	r.breakerMu.Lock()
	defer r.breakerMu.Unlock()
	if r.compactionBreakers == nil {
		r.compactionBreakers = make(map[string]*agent.CompactionBreaker)
	}
	b, ok := r.compactionBreakers[key]
	if !ok {
		b = agent.NewCompactionBreaker(agent.DefaultMaxConsecutiveCompactions)
		r.compactionBreakers[key] = b
	}
	return b
}

func (r *TaskRunner) skillsPromptForRole(role string) string {
	if r == nil || r.manager == nil || r.manager.skills == nil {
		return ""
	}
	if r.manager.agents != nil {
		if ag, ok := r.manager.agents.GetAgent(role); ok {
			return r.manager.skills.BuildPromptAppendixFor(ag.EnabledSkills)
		}
	}
	return r.manager.skills.BuildPromptAppendix()
}

func (r *TaskRunner) standingSkillPrompt() string {
	return r.skillsPromptForRole(agent.RoleWorker)
}

func (r *TaskRunner) isToolReadOnly(tc agent.ToolCall) bool {
	if r == nil || r.manager == nil || r.manager.tools == nil {
		return false
	}
	return r.manager.tools.IsReadOnly(tc.Name)
}

func (r *TaskRunner) chatForRole(ctx context.Context, role string, req agent.ChatRequest) (agent.ChatResponse, error) {
	// Block autonomous Planner/Worker/Goals LLM calls immediately while the task is paused.
	if role != agent.RoleMainAgent && !r.waitIfPaused(ctx) {
		return agent.ChatResponse{}, context.Canceled
	}
	r.mu.RLock()
	override := r.llmClient
	taskChain := slices.Clone(r.task.LLMChain)
	var roleOverride string
	switch role {
	case agent.RolePlanner:
		roleOverride = r.task.PlannerProfileID
	case agent.RoleWorker:
		roleOverride = r.task.WorkerProfileID
	case agent.RoleRetester:
		roleOverride = r.task.RetesterProfileID
	}
	r.mu.RUnlock()

	req.Messages = agent.EnsureToolCallPairing(req.Messages)

	maxContextTokens := r.maxContextTokensForChain(taskChain, roleOverride)
	breaker := r.compactionBreakerFor(role)
	skillPrompt := r.standingSkillPrompt()
	didCompact := false
	if breaker.Allow() {
		if compacted, ok := agent.CompactMessagesWithSkills(req.Messages, maxContextTokens, skillPrompt); ok {
			req.Messages = agent.EnsureToolCallPairing(compacted)
			didCompact = true
			breaker.RecordCompaction()
		}
	}

	invoke := func(chatReq agent.ChatRequest) (agent.ChatResponse, error) {
		chatReq.Messages = agent.EnsureToolCallPairing(chatReq.Messages)
		if override != nil {
			return override.ChatWithTools(ctx, chatReq)
		}
		resp, _, err := r.manager.llmPool.ChatForRole(ctx, role, taskChain, roleOverride, chatReq, func(from, to agent.LLMProfile, failErr error) {
			r.emitBroadcast(
				"warn",
				"llm_failover",
				fmt.Sprintf("模型自动切换：%s -> %s", from.Name, to.Name),
				fmt.Sprintf("角色 %s 调用 %s 失败（%v），已自动降级切换至 %s", role, from.Model, failErr, to.Model),
				role,
			)
		})
		return resp, err
	}

	recordTaskUsage := func(u agent.TokenUsage, failed bool) {
		prompt := int64(u.PromptTokens)
		comp := int64(u.CompletionTokens)
		tot := int64(u.TotalTokens)
		if sum := prompt + comp; sum > tot {
			tot = sum
		}
		r.mu.Lock()
		r.task.LLMRequests++
		if failed {
			r.task.LLMFailedRequests++
		} else {
			if prompt > 0 {
				r.task.LLMPromptTokens += prompt
			}
			if comp > 0 {
				r.task.LLMCompletionTokens += comp
			}
			if tot > 0 {
				r.task.LLMTotalTokens += tot
			}
		}
		r.mu.Unlock()
	}

	resp, err := invoke(req)
	if err == nil {
		recordTaskUsage(resp.Usage, false)
		if !didCompact {
			breaker.RecordSuccess()
		}
		return resp, nil
	}

	if agent.IsContextLengthError(err) && breaker.Allow() {
		emergencyBudget := maxContextTokens / 2
		if est := agent.EstimateMessagesTokens(req.Messages) / 2; est > 0 && est < emergencyBudget {
			emergencyBudget = est
		}
		if emergencyBudget < 256 {
			emergencyBudget = 256
		}
		compacted, _ := agent.CompactMessagesWithSkills(req.Messages, emergencyBudget, skillPrompt)
		req.Messages = agent.EnsureToolCallPairing(compacted)
		breaker.RecordCompaction()
		retryResp, retryErr := invoke(req)
		recordTaskUsage(retryResp.Usage, retryErr != nil)
		return retryResp, retryErr
	}

	recordTaskUsage(agent.TokenUsage{}, true)
	return resp, err
}

func (r *TaskRunner) pause() error {
	r.mu.Lock()
	if r.task.Status != TaskStatusRunning {
		r.mu.Unlock()
		return ErrTaskNotRunning
	}
	r.paused = true
	r.pausedAt = time.Now().UTC()
	r.resumeCh = make(chan struct{})
	r.task.Status = TaskStatusPaused
	pauseStateCh := r.pauseStateCh
	taskID := r.task.ID
	r.mu.Unlock()
	if pauseStateCh != nil {
		select {
		case pauseStateCh <- struct{}{}:
		default:
		}
	}

	r.emitBroadcast("warn", "lifecycle", "任务已暂停", "已挂起全部 Planner 与 Worker 调度及工具执行，点击恢复后继续", "engine")
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已暂停",
		Data:      map[string]any{"status": TaskStatusPaused},
		Timestamp: time.Now().UTC(),
	})
	return nil
}

func (r *TaskRunner) resume() error {
	r.mu.Lock()
	if r.task.Status != TaskStatusPaused {
		r.mu.Unlock()
		return ErrTaskNotPaused
	}
	now := time.Now().UTC()
	if !r.pausedAt.IsZero() && r.task.DeadlineAt != nil {
		pausedDur := now.Sub(r.pausedAt)
		if pausedDur > 0 {
			shifted := r.task.DeadlineAt.Add(pausedDur)
			r.task.DeadlineAt = &shifted
		}
	}
	r.paused = false
	r.pausedAt = time.Time{}
	if r.resumeCh != nil {
		close(r.resumeCh)
		r.resumeCh = nil
	}
	r.task.Status = TaskStatusRunning
	pauseStateCh := r.pauseStateCh
	taskID := r.task.ID
	r.mu.Unlock()
	if pauseStateCh != nil {
		select {
		case pauseStateCh <- struct{}{}:
		default:
		}
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已恢复执行",
		Data:      map[string]any{"status": TaskStatusRunning},
		Timestamp: time.Now().UTC(),
	})
	r.emitTrigger(TriggerEvent{
		Kind:   TriggerInit,
		Detail: "task resumed",
		At:     time.Now().UTC(),
	})
	r.wakeWorkers()
	return nil
}

func (r *TaskRunner) stop() error {
	r.mu.Lock()
	deadlineCancel := r.deadlineCancel
	plannerCancel := r.plannerCancel
	workerCancel := r.workerCancel
	if r.paused && r.resumeCh != nil {
		close(r.resumeCh)
		r.resumeCh = nil
		r.paused = false
	}
	now := time.Now().UTC()
	var taskSnapStop Task
	didStop := false
	if r.task.Status == TaskStatusRunning || r.task.Status == TaskStatusPaused || r.task.Status == TaskStatusWrappingUp {
		r.task.Status = TaskStatusStopped
		r.task.TerminalReason = TerminalReasonManualStop
		r.task.FinishedAt = &now
		if r.guard != nil {
			r.task.RequestsUsed = r.guard.Used()
		}
		r.task.Score = computeDefenseScore(r.findings)
		r.settleTerminalStateLocked(now)
		taskSnapStop = r.task
		didStop = true
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.cancelAllPendingApprovals("任务已手动停止，系统自动关闭挂起审批")
	if deadlineCancel != nil {
		deadlineCancel()
	}
	if plannerCancel != nil {
		plannerCancel()
	}
	if workerCancel != nil {
		workerCancel()
	}
	r.wg.Wait()

	if didStop {
		r.mu.Lock()
		r.settleTerminalStateLocked(now)
		taskSnapStop = r.task
		r.mu.Unlock()
		r.persistTerminalRun(taskSnapStop, now)
	}

	r.emitBroadcast("warn", "lifecycle", "任务已手动停止", "人工触发停止操作，全部 Worker 已安全退出", "engine")
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   "任务已手动停止",
		Data:      map[string]any{"status": TaskStatusStopped, "terminal_reason": TerminalReasonManualStop},
		Timestamp: time.Now().UTC(),
	})
	return nil
}

func (r *TaskRunner) waitIfPaused(ctx context.Context) bool {
	for {
		r.mu.RLock()
		paused := r.paused
		ch := r.resumeCh
		r.mu.RUnlock()
		if !paused || ch == nil {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-ch:
		}
	}
}

func (r *TaskRunner) emitTrigger(ev TriggerEvent) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	select {
	case r.triggerIn <- ev:
	default:
		// If triggerIn is saturated, drop oldest and enqueue newest so scheduler never blocks.
		select {
		case <-r.triggerIn:
		default:
		}
		select {
		case r.triggerIn <- ev:
		default:
		}
	}
}

func (r *TaskRunner) pushPlannerBatch(batch []TriggerEvent) {
	if len(batch) == 0 {
		return
	}
	select {
	case r.plannerTriggers <- batch:
		return
	default:
	}
	// Merge with any unread pending batch so no TriggerEvents are lost while Planner is busy.
	var merged []TriggerEvent
	select {
	case existing := <-r.plannerTriggers:
		merged = append(existing, batch...)
	default:
		merged = batch
	}
	if len(merged) > 32 {
		merged = merged[len(merged)-32:]
	}
	select {
	case r.plannerTriggers <- merged:
	default:
	}
}

func (r *TaskRunner) plannerScheduler(ctx context.Context) {
	defer r.wg.Done()

	debounceDur := r.plannerDebounce
	if debounceDur <= 0 {
		debounceDur = defaultPlannerDebounce
	}
	intervalDur := r.plannerInterval
	if intervalDur <= 0 {
		intervalDur = defaultPlannerInterval
	}

	ticker := time.NewTicker(intervalDur)
	defer ticker.Stop()

	var (
		pending     []TriggerEvent
		debounceTmr *time.Timer
		debounceCh  <-chan time.Time
	)

	stopDebounce := func() {
		if debounceTmr != nil {
			if !debounceTmr.Stop() {
				select {
				case <-debounceTmr.C:
				default:
				}
			}
			debounceTmr = nil
			debounceCh = nil
		}
	}
	defer stopDebounce()

	flush := func() {
		stopDebounce()
		if len(pending) == 0 {
			return
		}
		batch := pending
		pending = nil
		// Reset periodic idle timer whenever Planner is woken so periodic_check
		// only fires after a full idle interval with active workers (aligned with ARTEX).
		ticker.Reset(intervalDur)
		r.pushPlannerBatch(batch)
	}

	for {
		select {
		case <-ctx.Done():
			return

		case ev := <-r.triggerIn:
			pending = append(pending, ev)
			switch ev.Kind {
			case TriggerInit,
				TriggerHumanHint,
				TriggerGoalAdded,
				TriggerGoalEdited,
				TriggerGoalDeleted,
				TriggerConstraintChanged:
				// Startup, resume, and interactive operator commands wake Planner immediately.
				flush()
				continue
			case TriggerIntentDone:
				r.mu.RLock()
				active := r.activeWorkers
				r.mu.RUnlock()
				if active == 0 {
					// All workers are idle; no concurrent sibling to coalesce with, wake Planner immediately.
					flush()
					continue
				}
			}
			if debounceTmr == nil {
				debounceTmr = time.NewTimer(debounceDur)
				debounceCh = debounceTmr.C
			}

		case <-debounceCh:
			debounceTmr = nil
			debounceCh = nil
			flush()

		case <-ticker.C:
			r.mu.RLock()
			active := r.activeWorkers
			wrapping := r.wrappingUp
			paused := r.paused
			r.mu.RUnlock()
			if active > 0 && !wrapping && !paused {
				pending = append(pending, TriggerEvent{
					Kind:   TriggerPeriodicCheck,
					Detail: fmt.Sprintf("周期巡检：当前有 %d 个活跃 Worker，请检查进度并决定是否纠偏或中止", active),
					At:     time.Now().UTC(),
				})
				flush()
			}
		}
	}
}

func (r *TaskRunner) wakeWorkers() {
	select {
	case r.frontierWake <- struct{}{}:
	default:
	}
}

func (r *TaskRunner) addHumanHint(hint string) ExplorationNode {
	now := time.Now().UTC()
	r.mu.Lock()
	node := ExplorationNode{
		ID:        newID("hint"),
		TaskID:    r.task.ID,
		NodeType:  NodeTypeHint,
		Label:     "人工提示",
		Summary:   hint,
		Status:    "active",
		CreatedAt: now,
	}
	r.nodes = append(r.nodes, node)
	r.task.HumanHints = append(r.task.HumanHints, hint)
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventHumanHint,
		Actor:     "human",
		Message:   hint,
		Data:      map[string]any{"node_id": node.ID},
		Timestamp: now,
	})
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "human",
		Message:   "新增人工提示节点",
		Data:      map[string]any{"node_id": node.ID, "node_type": NodeTypeHint},
		Timestamp: now,
	})
	r.emitBroadcast("info", "human", "收到人工引导提示", hint, "human")
	r.emitTrigger(TriggerEvent{
		Kind:   TriggerHumanHint,
		Detail: hint,
		At:     now,
	})
	return node
}

// --- GraphSink implementation (called by Worker ToolBox) ---

func (r *TaskRunner) upsertAssetBatch(ctx context.Context, nodes []graph.AssetNode, edges []graph.AssetEdge) {
	r.mu.Lock()
	edgeSeen := make(map[string]struct{}, len(r.assetEdges))
	for _, e := range r.assetEdges {
		edgeSeen[e.ID] = struct{}{}
	}
	for _, n := range nodes {
		if existing, ok := r.assetNodes[n.ID]; ok {
			if existing.Metadata == nil {
				existing.Metadata = make(map[string]any)
			}
			maps.Copy(existing.Metadata, n.Metadata)
			r.assetNodes[n.ID] = existing
		} else {
			r.assetNodes[n.ID] = n
			r.assetOrder = append(r.assetOrder, n.ID)
		}
	}
	for _, e := range edges {
		if _, ok := edgeSeen[e.ID]; !ok {
			r.assetEdges = append(r.assetEdges, e)
			edgeSeen[e.ID] = struct{}{}
		}
	}
	r.mu.Unlock()

	for _, n := range nodes {
		if err := r.manager.graphStore.UpsertAssetNode(ctx, n); err != nil {
			log.Printf("graphStore: UpsertAssetNode(%s) failed: %v", n.ID, err)
		}
	}
	for _, e := range edges {
		if err := r.manager.graphStore.UpsertAssetEdge(ctx, e); err != nil {
			log.Printf("graphStore: UpsertAssetEdge(%s) failed: %v", e.ID, err)
		}
	}
}

func (r *TaskRunner) RecordAsset(ctx context.Context, input agent.AssetInput) (string, error) {
	now := time.Now().UTC()
	r.mu.RLock()
	projectID := r.task.ProjectID
	taskID := r.task.ID
	targetURL := r.task.TargetURL
	company := r.task.Company
	r.mu.RUnlock()

	nt := strings.ToLower(strings.TrimSpace(input.NodeType))
	if nt == graph.NodeTypeDefenseControl {
		// Attach defense_control as a leaf node under ParentID (or target URL node).
		defID := graph.DeterministicAssetID("def", projectID+"|"+strings.ToLower(strings.TrimSpace(input.Name)))
		meta := make(map[string]any)
		maps.Copy(meta, input.Metadata)
		meta["company"] = company
		meta["domain"] = graph.NormalizeDomain(targetURL)
		if _, ok := meta["control_type"]; !ok {
			meta["control_type"] = strings.ToLower(strings.TrimSpace(input.Name))
		}
		node := graph.AssetNode{
			ID:        defID,
			ProjectID: projectID,
			NodeType:  graph.NodeTypeDefenseControl,
			Name:      input.Name,
			Metadata:  meta,
			CreatedAt: now,
		}
		var edges []graph.AssetEdge
		parentID := strings.TrimSpace(input.ParentID)
		if parentID != "" {
			rel := strings.TrimSpace(input.Relation)
			if rel == "" {
				rel = graph.RelProtectedBy
			}
			edges = append(edges, graph.AssetEdge{
				ID:           graph.DeterministicAssetID("aedge", projectID+"|"+parentID+"|"+defID+"|"+rel),
				ProjectID:    projectID,
				SourceNodeID: parentID,
				TargetNodeID: defID,
				Relation:     rel,
				CreatedAt:    now,
			})
		}
		r.upsertAssetBatch(ctx, []graph.AssetNode{node}, edges)
		r.manager.publish(ActivityEvent{
			ID:        newID("evt"),
			TaskID:    taskID,
			Type:      EventGraphUpdated,
			Actor:     "worker",
			Message:   fmt.Sprintf("发现防御控件 %s", input.Name),
			Data:      map[string]any{"asset_id": defID, "node_type": graph.NodeTypeDefenseControl, "name": input.Name},
			Timestamp: now,
		})
		r.emitBroadcast("info", "asset", "发现防御控件", input.Name, "worker")
		// Aligned with ARTEX: mid-intent asset discoveries silently update the Asset Graph;
		// Planner sees the full batch on IntentDone / Finding instead of waking mid-flight.
		return defID, nil
	}

	// Resolve URL for 3-tier hierarchy (company -> domain -> url).
	rawURL := ""
	method := ""
	if input.Metadata != nil {
		if u, ok := input.Metadata["url"].(string); ok {
			rawURL = strings.TrimSpace(u)
		}
		if m, ok := input.Metadata["method"].(string); ok {
			method = strings.TrimSpace(m)
		}
		if c, ok := input.Metadata["company"].(string); ok && strings.TrimSpace(c) != "" {
			company = strings.TrimSpace(c)
		}
	}
	if rawURL == "" {
		// Extract path/URL from input.Name (e.g. "POST /custom-signup/v9/create" or "/custom-signup/v9/create")
		parts := strings.Fields(strings.TrimSpace(input.Name))
		candidate := strings.TrimSpace(input.Name)
		if len(parts) >= 2 && isHTTPMethod(parts[0]) {
			if method == "" {
				method = strings.ToUpper(parts[0])
			}
			candidate = parts[1]
		}
		rawURL = resolveRetestURL(targetURL, candidate)
	} else {
		rawURL = resolveRetestURL(targetURL, rawURL)
	}

	nodes, edges, urlNodeID := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: projectID,
		Company:   company,
		RawURL:    rawURL,
		Method:    method,
		Name:      input.Name,
		Tested:    false, // Per-task coverage is tracked in task_assets, never globally on asset_nodes.
		TaskID:    taskID,
		Metadata:  input.Metadata,
		Now:       now,
	})

	r.mu.Lock()
	_, existed := r.assetNodes[urlNodeID]
	if r.taskTestedAssets == nil {
		r.taskTestedAssets = make(map[string]bool)
	}
	r.taskTestedAssets[urlNodeID] = true
	targetID := r.task.TargetID
	mainDomain := r.task.MainDomain
	r.mu.Unlock()

	r.upsertAssetBatch(ctx, nodes, edges)

	if r.manager.store != nil {
		testedAt := now
		if _, err := r.manager.store.UpsertTaskAsset(ctx, db.TaskAssetRecord{
			TaskID:   taskID,
			AssetID:  urlNodeID,
			TargetID: targetID,
			Tested:   true,
			TestedAt: &testedAt,
		}); err != nil {
			log.Printf("store: UpsertTaskAsset(%s/%s) failed: %v", taskID, urlNodeID, err)
		}
		// Record any newly observed subdomain/host under this target's main_domain.
		if md, h := db.ExtractMainDomain(rawURL); md != "" && h != "" && (mainDomain == "" || md == mainDomain) {
			tid := targetID
			if tid == "" {
				tid = db.DeterministicTargetID(md)
			}
			_, _, _ = r.manager.store.UpsertTarget(ctx, db.TargetRecord{
				ID:         tid,
				MainDomain: md,
				Company:    company,
				Hosts:      []string{h},
				LastSeenAt: now,
			})
		}
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		Message:   fmt.Sprintf("发现新资产 [%s] %s", graph.NodeTypeURL, input.Name),
		Data:      map[string]any{"asset_id": urlNodeID, "node_type": graph.NodeTypeURL, "name": input.Name, "url": rawURL},
		Timestamp: now,
	})
	if !existed {
		r.emitBroadcast("info", "asset", fmt.Sprintf("发现新资产：%s", input.Name), rawURL, "worker")
	}
	return urlNodeID, nil
}

func confidenceRank(c string) int {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func normalizeFactKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', ':', '：', ',', '，', '.', '。', ';', '；',
			'(', ')', '（', '）', '[', ']', '【', '】', '-', '_', '/', '、':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func factBigramSimilarity(a, b string) float64 {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) < 4 || len(rb) < 4 {
		return 0
	}
	setA := make(map[string]struct{}, len(ra)-1)
	for i := 0; i < len(ra)-1; i++ {
		setA[string(ra[i:i+2])] = struct{}{}
	}
	setB := make(map[string]struct{}, len(rb)-1)
	for i := 0; i < len(rb)-1; i++ {
		setB[string(rb[i:i+2])] = struct{}{}
	}
	inter := 0
	for k := range setA {
		if _, ok := setB[k]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func metadataString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	if v, ok := meta[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func metadataStringSlice(meta map[string]any, key string) []string {
	if meta == nil {
		return nil
	}
	switch v := meta[key].(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func appendUniqueString(list []string, val string) ([]string, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return list, false
	}
	for _, item := range list {
		if item == val {
			return list, false
		}
	}
	return append(list, val), true
}

// matchConsolidatableFact checks whether a newly observed Fact should be strategically merged
// into an existing Fact node under the same intent (no hard count cap; merges by explicit topic,
// shared asset anchor, or high lexical similarity).
func matchConsolidatableFact(existing ExplorationNode, input agent.FactInput) (bool, string) {
	if existing.NodeType != NodeTypeFact {
		return false, ""
	}
	if existing.Metadata != nil {
		if to, ok := existing.Metadata["timed_out"].(bool); ok && to {
			return false, ""
		}
	}
	existIntent := metadataString(existing.Metadata, "intent_id")
	newIntent := strings.TrimSpace(input.IntentID)
	if newIntent != "" && existIntent != newIntent {
		return false, ""
	}

	existTopic := normalizeFactKey(metadataString(existing.Metadata, "topic"))
	newTopic := normalizeFactKey(input.Topic)
	if existTopic != "" && newTopic != "" {
		if existTopic == newTopic {
			return true, "topic"
		}
		// Explicitly distinct topics under the same intent stay separate.
		return false, ""
	}

	if aid := strings.TrimSpace(input.AssetID); aid != "" {
		if metadataString(existing.Metadata, "asset_id") == aid {
			return true, "asset"
		}
		for _, id := range metadataStringSlice(existing.Metadata, "asset_ids") {
			if id == aid {
				return true, "asset"
			}
		}
	}

	normExist := normalizeFactKey(existing.Label)
	normNew := normalizeFactKey(input.Summary)
	if normExist != "" && normNew != "" {
		if normExist == normNew {
			return true, "summary_exact"
		}
		shorter := normExist
		longer := normNew
		if len([]rune(normNew)) < len([]rune(normExist)) {
			shorter, longer = normNew, normExist
		}
		if len([]rune(shorter)) >= 10 && strings.Contains(longer, shorter) {
			return true, "summary_contains"
		}
		if factBigramSimilarity(normExist, normNew) >= 0.72 {
			return true, "summary_similar"
		}
	}
	return false, ""
}

func (r *TaskRunner) RecordFact(_ context.Context, input agent.FactInput) (string, error) {
	now := time.Now().UTC()
	conf := strings.TrimSpace(input.Confidence)
	if conf == "" {
		conf = "medium"
	}
	summary := strings.TrimSpace(input.Summary)
	detail := strings.TrimSpace(input.Detail)
	topic := strings.TrimSpace(input.Topic)
	assetID := strings.TrimSpace(input.AssetID)
	trafficID := strings.TrimSpace(input.TrafficID)

	r.mu.Lock()
	taskID := r.task.ID

	// Strategic consolidation (no hard count limit): merge related observations under the same intent.
	matchIdx := -1
	mergeReason := ""
	for i := len(r.nodes) - 1; i >= 0; i-- {
		if ok, reason := matchConsolidatableFact(r.nodes[i], input); ok {
			matchIdx = i
			mergeReason = reason
			break
		}
	}

	if matchIdx >= 0 {
		existing := &r.nodes[matchIdx]
		if existing.Metadata == nil {
			existing.Metadata = map[string]any{}
		}
		if confidenceRank(conf) > confidenceRank(existing.Status) {
			existing.Status = conf
			existing.Metadata["confidence"] = conf
		}
		if topic != "" && metadataString(existing.Metadata, "topic") == "" {
			existing.Metadata["topic"] = topic
		}

		// Merge observation text cleanly without duplicating identical lines.
		incoming := detail
		if summary != "" && normalizeFactKey(summary) != normalizeFactKey(existing.Label) {
			if incoming != "" {
				incoming = summary + "：" + incoming
			} else {
				incoming = summary
			}
		}
		if incoming != "" && !strings.Contains(existing.Summary, incoming) && incoming != existing.Label {
			if strings.TrimSpace(existing.Summary) == "" {
				existing.Summary = incoming
			} else {
				existing.Summary = strings.TrimRight(existing.Summary, "\n") + "\n• " + incoming
			}
		}

		// Accumulate traffic_ids & asset_ids.
		if trafficID != "" {
			if metadataString(existing.Metadata, "traffic_id") == "" {
				existing.Metadata["traffic_id"] = trafficID
			}
			tids := metadataStringSlice(existing.Metadata, "traffic_ids")
			if prev := metadataString(existing.Metadata, "traffic_id"); prev != "" {
				tids, _ = appendUniqueString(tids, prev)
			}
			tids, _ = appendUniqueString(tids, trafficID)
			existing.Metadata["traffic_ids"] = tids
		}
		if assetID != "" {
			if metadataString(existing.Metadata, "asset_id") == "" {
				existing.Metadata["asset_id"] = assetID
			}
			aids := metadataStringSlice(existing.Metadata, "asset_ids")
			if prev := metadataString(existing.Metadata, "asset_id"); prev != "" {
				aids, _ = appendUniqueString(aids, prev)
			}
			var addedAsset bool
			aids, addedAsset = appendUniqueString(aids, assetID)
			existing.Metadata["asset_ids"] = aids
			if addedAsset {
				r.anchors = append(r.anchors, Anchor{
					ID:       newID("anc"),
					NodeID:   existing.ID,
					AssetID:  assetID,
					Relation: "anchors",
				})
			}
		}

		mergedCount := 1
		switch v := existing.Metadata["merged_count"].(type) {
		case int:
			mergedCount = v
		case float64:
			mergedCount = int(v)
		}
		existing.Metadata["merged_count"] = mergedCount + 1
		existing.Metadata["last_merge_reason"] = mergeReason

		factID := existing.ID
		r.mu.Unlock()

		r.manager.publish(ActivityEvent{
			ID:       newID("evt"),
			TaskID:   taskID,
			Type:     EventGraphUpdated,
			Actor:    "worker",
			IntentID: input.IntentID,
			Message:  fmt.Sprintf("归并事实（%s）：%s", mergeReason, summary),
			Data: map[string]any{
				"node_id":      factID,
				"node_type":    NodeTypeFact,
				"traffic_id":   trafficID,
				"merged":       true,
				"merge_reason": mergeReason,
			},
			Timestamp: now,
		})
		return factID, nil
	}

	factID := newID("fact")
	meta := map[string]any{
		"intent_id":    input.IntentID,
		"asset_id":     assetID,
		"traffic_id":   trafficID,
		"confidence":   conf,
		"merged_count": 1,
	}
	if topic != "" {
		meta["topic"] = topic
	}
	if trafficID != "" {
		meta["traffic_ids"] = []string{trafficID}
	}
	if assetID != "" {
		meta["asset_ids"] = []string{assetID}
	}

	node := ExplorationNode{
		ID:        factID,
		TaskID:    taskID,
		NodeType:  NodeTypeFact,
		Label:     summary,
		Summary:   detail,
		Status:    conf,
		Metadata:  meta,
		CreatedAt: now,
	}
	r.nodes = append(r.nodes, node)
	if input.IntentID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   input.IntentID,
			Target:   factID,
			Relation: EdgeYields,
		})
	}
	if assetID != "" {
		r.anchors = append(r.anchors, Anchor{
			ID:       newID("anc"),
			NodeID:   factID,
			AssetID:  assetID,
			Relation: "anchors",
		})
	}
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		IntentID:  input.IntentID,
		Message:   fmt.Sprintf("记录事实：%s", summary),
		Data:      map[string]any{"node_id": factID, "node_type": NodeTypeFact, "traffic_id": trafficID},
		Timestamp: now,
	})
	r.emitBroadcast("info", "fact", fmt.Sprintf("关键事实：%s", summary), detail, "worker")
	// Aligned with ARTEX: mid-intent facts persist silently into the Exploration Graph;
	// Planner reviews consolidated facts when the intent finishes or a Finding is recorded.
	return factID, nil
}

func (r *TaskRunner) RecordFinding(ctx context.Context, input agent.FindingInput) (string, error) {
	now := time.Now().UTC()
	findingID := newID("find")
	sev := strings.ToLower(strings.TrimSpace(input.Severity))
	if sev == "" {
		sev = graph.SeverityMedium
	}

	r.mu.Lock()
	taskSnapForFinding := r.task
	targetID := r.task.TargetID
	mainDomain := r.task.MainDomain
	if mainDomain == "" {
		mainDomain, _ = db.ExtractMainDomain(r.task.TargetURL)
		if mainDomain != "" {
			targetID = db.DeterministicTargetID(mainDomain)
		}
	}
	finding := Finding{
		ID:           findingID,
		TaskID:       r.task.ID,
		ProjectID:    r.task.ProjectID,
		TargetID:     targetID,
		MainDomain:   mainDomain,
		IntentID:     input.IntentID,
		AssetID:      input.AssetID,
		Severity:     sev,
		Title:        input.Title,
		EntryPoint:   input.EntryPoint,
		AuthMethod:   input.AuthMethod,
		Summary:      input.Summary,
		Remediation:  input.Remediation,
		EvidenceIDs:  slices.Clone(input.EvidenceIDs),
		RetestStatus: graph.RetestStatusOpen,
		CreatedAt:    now,
	}
	if finding.EvidenceIDs == nil {
		finding.EvidenceIDs = make([]string, 0)
	}
	centralFinding := buildCentralFindingFromTask(taskSnapForFinding, targetID, mainDomain, finding)
	finding.Fingerprint = centralFinding.Fingerprint
	finding.VulnType = centralFinding.VulnType
	r.findings = append(r.findings, finding)
	r.task.Score = computeDefenseScore(r.findings)

	node := ExplorationNode{
		ID:       findingID,
		TaskID:   r.task.ID,
		NodeType: NodeTypeFinding,
		Label:    input.Title,
		Summary:  input.Summary,
		Status:   sev,
		Metadata: map[string]any{
			"severity":     sev,
			"entry_point":  input.EntryPoint,
			"auth_method":  input.AuthMethod,
			"evidence_ids": finding.EvidenceIDs,
		},
		CreatedAt: now,
	}
	r.nodes = append(r.nodes, node)
	if input.IntentID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   input.IntentID,
			Target:   findingID,
			Relation: EdgeYields,
		})
	}
	if input.AssetID != "" {
		r.anchors = append(r.anchors, Anchor{
			ID:       newID("anc"),
			NodeID:   findingID,
			AssetID:  input.AssetID,
			Relation: "anchors",
		})
	}
	taskID := r.task.ID
	r.mu.Unlock()

	if r.manager.store != nil {
		if storedCF, created, err := r.manager.store.UpsertCentralFinding(ctx, centralFinding); err != nil {
			log.Printf("store: UpsertCentralFinding(%s) failed: %v", finding.ID, err)
		} else if created {
			_, _ = r.manager.store.RecordFindingStatusHistory(ctx, db.FindingStatusHistoryRecord{
				ID:         db.DeterministicHistoryID(storedCF.ID, taskID, "init", storedCF.Status),
				FindingID:  storedCF.ID,
				TaskID:     taskID,
				FromStatus: "",
				ToStatus:   storedCF.Status,
				Reason:     "任务探索首次发现",
				ChangedBy:  "worker",
				CreatedAt:  now,
			})
		}
	}
	// Mirror to in-memory GraphStore for tests/legacy readers (PostgresStore already persisted into findings table above).
	if _, isPG := r.manager.store.(*db.PostgresStore); !isPG && r.manager.graphStore != nil {
		_ = r.manager.graphStore.SaveFinding(ctx, graph.Finding{
			ID:           finding.ID,
			ProjectID:    finding.ProjectID,
			RunID:        finding.TaskID,
			EntryPoint:   finding.EntryPoint,
			AuthMethod:   finding.AuthMethod,
			Severity:     finding.Severity,
			Title:        finding.Title,
			Remediation:  finding.Remediation,
			EvidenceIDs:  finding.EvidenceIDs,
			RetestStatus: finding.RetestStatus,
			CreatedAt:    finding.CreatedAt,
		})
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventFindingCreated,
		Actor:     "worker",
		IntentID:  input.IntentID,
		Message:   fmt.Sprintf("发现 [%s] %s", strings.ToUpper(sev), input.Title),
		Data:      map[string]any{"finding_id": findingID, "severity": sev, "title": input.Title},
		Timestamp: now,
	})
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "worker",
		IntentID:  input.IntentID,
		Message:   fmt.Sprintf("新增缺陷节点：%s", input.Title),
		Data:      map[string]any{"node_id": findingID, "node_type": NodeTypeFinding},
		Timestamp: now,
	})
	bcLevel := "warn"
	if sev == graph.SeverityCritical || sev == graph.SeverityHigh {
		bcLevel = "critical"
	}
	r.emitBroadcast(bcLevel, "finding", fmt.Sprintf("确认 [%s] 缺陷：%s", strings.ToUpper(sev), input.Title), input.Summary, "worker")
	// Only critical findings wake Planner early; high/medium/low findings persist silently
	// into the dual-graph and are reviewed by Planner on IntentDone or periodic_check.
	if sev == graph.SeverityCritical {
		r.emitTrigger(TriggerEvent{
			Kind:     TriggerFinding,
			IntentID: input.IntentID,
			Detail:   fmt.Sprintf("[%s] %s", strings.ToUpper(sev), input.Title),
			At:       now,
		})
	}
	return findingID, nil
}

const (
	maxTraceEntriesInMemory = 2000
	maxTraceDetailBytes     = 16 * 1024
	traceStoredSummaryRunes = 200
	traceViewSummaryRunes   = 100
)

func isIgnoredTraceKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "thinking", "usage":
		return true
	default:
		return false
	}
}

func traceRecordToEntry(rec db.WorkerTraceRecord) agent.TraceEntry {
	return agent.TraceEntry{
		StepID:    rec.StepID,
		WorkerID:  rec.WorkerID,
		IntentID:  rec.IntentID,
		Kind:      rec.Kind,
		ToolName:  rec.ToolName,
		IsError:   rec.IsError,
		Arguments: rec.Arguments,
		Summary:   rec.Summary,
		Detail:    rec.Detail,
		Timestamp: rec.CreatedAt,
	}
}

func (r *TaskRunner) SearchTraces(excludeIntentID, keyword string, limit int) []agent.TraceEntry {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	excl := strings.TrimSpace(excludeIntentID)
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	if r.manager != nil && r.manager.store != nil {
		r.mu.RLock()
		taskID := r.task.ID
		r.mu.RUnlock()
		if recs, err := r.manager.store.SearchWorkerTraces(context.Background(), taskID, "", excl, keyword, limit); err == nil {
			out := make([]agent.TraceEntry, 0, len(recs))
			for _, rec := range recs {
				out = append(out, projectTraceSummary(traceRecordToEntry(rec)))
			}
			return out
		}
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]agent.TraceEntry, 0, min(limit, len(r.traces)))
	for i := len(r.traces) - 1; i >= 0 && len(out) < limit; i-- {
		tr := r.traces[i]
		if excl != "" && tr.IntentID == excl {
			continue
		}
		if isIgnoredTraceKind(tr.Kind) {
			continue
		}
		if kw == "" ||
			strings.Contains(strings.ToLower(tr.Summary), kw) ||
			strings.Contains(strings.ToLower(tr.Detail), kw) ||
			strings.Contains(strings.ToLower(tr.ToolName), kw) ||
			strings.Contains(strings.ToLower(tr.Arguments), kw) ||
			strings.Contains(strings.ToLower(tr.WorkerID), kw) {
			out = append(out, projectTraceSummary(tr))
		}
	}
	return out
}

func projectTraceSummary(tr agent.TraceEntry) agent.TraceEntry {
	kind := strings.TrimSpace(tr.Kind)
	if kind == "" {
		kind = "tool_result"
	}
	sum := tr.Summary
	if strings.TrimSpace(sum) == "" {
		sum = tr.Detail
	}
	return agent.TraceEntry{
		StepID:    tr.StepID,
		WorkerID:  tr.WorkerID,
		IntentID:  tr.IntentID,
		Kind:      kind,
		ToolName:  tr.ToolName,
		IsError:   tr.IsError,
		Summary:   firstLineRunes(sum, traceViewSummaryRunes),
		Timestamp: tr.Timestamp,
	}
}

func (r *TaskRunner) appendTrace(entry agent.TraceEntry) {
	r.mu.Lock()
	taskID := r.task.ID
	if r.intentStepSeq == nil {
		r.intentStepSeq = make(map[string]int)
	}
	if strings.TrimSpace(entry.StepID) == "" {
		r.intentStepSeq[entry.IntentID]++
		entry.StepID = fmt.Sprintf("step_%d", r.intentStepSeq[entry.IntentID])
	}
	if strings.TrimSpace(entry.Kind) == "" {
		entry.Kind = "tool_result"
	}
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}
	if entry.Detail != "" {
		entry.Detail = boundUTF8Bytes(entry.Detail, maxTraceDetailBytes)
	}
	r.traces = append(r.traces, entry)
	if len(r.traces) > maxTraceEntriesInMemory {
		r.traces = r.traces[len(r.traces)-maxTraceEntriesInMemory:]
	}
	r.mu.Unlock()

	if r.manager != nil && r.manager.store != nil && taskID != "" && entry.IntentID != "" {
		if err := r.manager.store.AppendWorkerTrace(context.Background(), db.WorkerTraceRecord{
			TaskID:    taskID,
			IntentID:  entry.IntentID,
			StepID:    entry.StepID,
			WorkerID:  entry.WorkerID,
			Kind:      entry.Kind,
			ToolName:  entry.ToolName,
			IsError:   entry.IsError,
			Arguments: entry.Arguments,
			Summary:   entry.Summary,
			Detail:    entry.Detail,
			CreatedAt: entry.Timestamp,
		}); err != nil {
			log.Printf("store: AppendWorkerTrace(%s/%s/%s) failed: %v", taskID, entry.IntentID, entry.StepID, err)
		}
	}
}

func (r *TaskRunner) appendAgentTrace(actorRole, runRef, stepID, kind, toolName string, isError bool, arguments, summary, detail string) {
	actorRole = strings.TrimSpace(actorRole)
	runRef = strings.TrimSpace(runRef)
	stepID = strings.TrimSpace(stepID)
	kind = strings.TrimSpace(kind)
	if actorRole == "" {
		return
	}
	if kind == "" {
		kind = "tool_result"
	}

	r.mu.Lock()
	taskID := r.task.ID
	if r.agentStepSeq == nil {
		r.agentStepSeq = make(map[string]int)
	}
	if stepID == "" {
		seqKey := actorRole + "\x00" + runRef
		r.agentStepSeq[seqKey]++
		stepID = fmt.Sprintf("step_%d", r.agentStepSeq[seqKey])
	}
	r.mu.Unlock()

	if r.manager == nil || r.manager.store == nil || taskID == "" {
		return
	}
	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = detail
	}
	sum = firstLineRunes(sum, traceViewSummaryRunes)
	if arguments != "" {
		arguments = boundUTF8Bytes(arguments, maxTraceDetailBytes)
	}
	if detail != "" {
		detail = boundUTF8Bytes(detail, maxTraceDetailBytes)
	}

	if err := r.manager.store.AppendAgentTrace(context.Background(), db.AgentTraceRecord{
		TaskID:    taskID,
		ActorRole: actorRole,
		RunRef:    runRef,
		StepID:    stepID,
		Kind:      kind,
		ToolName:  strings.TrimSpace(toolName),
		IsError:   isError,
		Arguments: arguments,
		Summary:   sum,
		Detail:    detail,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		log.Printf("store: AppendAgentTrace(%s/%s/%s/%s) failed: %v", taskID, actorRole, runRef, stepID, err)
	}
}

// ListTaskAgentTraces queries persistent non-worker agent execution traces (planner/main_agent/goals/retester)
// directly from the database store so historical steps remain available across restarts.
func (m *Manager) ListTaskAgentTraces(ctx context.Context, q db.AgentTraceQuery) ([]db.AgentTraceRecord, error) {
	if m == nil || m.store == nil {
		return []db.AgentTraceRecord{}, nil
	}
	return m.store.ListAgentTraces(ctx, q)
}

// --- Planner Loop ---

func (r *TaskRunner) plannerToolDefinitions() []agent.ToolDefinition {
	all := agent.PlannerToolDefinitions()
	var allowed map[string]struct{}
	if pa, ok := r.manager.agents.GetAgent(agent.RolePlanner); ok && len(pa.EnabledTools) > 0 {
		allowed = make(map[string]struct{}, len(pa.EnabledTools))
		for _, name := range pa.EnabledTools {
			allowed[strings.TrimSpace(name)] = struct{}{}
		}
	}
	out := make([]agent.ToolDefinition, 0, len(all))
	for _, d := range all {
		if r.manager.tools != nil && !r.manager.tools.IsEnabled(d.Name) {
			continue
		}
		if len(allowed) > 0 {
			if _, ok := allowed[d.Name]; !ok {
				continue
			}
		}
		out = append(out, d)
	}
	return out
}

func (r *TaskRunner) plannerLoop(ctx context.Context) {
	defer r.wg.Done()

	maxRounds := r.manager.maxPlannerRounds
	if maxRounds <= 0 {
		if pa, ok := r.manager.agents.GetAgent(agent.RolePlanner); ok && pa.MaxTurns > 0 {
			maxRounds = pa.MaxTurns
		} else {
			maxRounds = safetyMaxPlannerRounds
		}
	}

	// Continue round numbering monotonically if this task was restarted after prior planner rounds.
	baseRound := 0
	r.mu.RLock()
	for _, act := range r.activities {
		if act.Type == EventPlannerThink && act.Data != nil {
			switch v := act.Data["round"].(type) {
			case int:
				if v > baseRound {
					baseRound = v
				}
			case float64:
				if int(v) > baseRound {
					baseRound = int(v)
				}
			}
		}
	}
	r.mu.RUnlock()

	idleRounds := 0
	for iter := 1; iter <= maxRounds; iter++ {
		round := baseRound + iter
		var triggers []TriggerEvent
		select {
		case <-ctx.Done():
			return
		case triggers = <-r.plannerTriggers:
		}

		if !r.waitIfPaused(ctx) || r.isWrappingUp() {
			return
		}

		if r.isDoneByState() {
			r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "所有测试目标已验证完成")
			return
		}

		// Sync request count from guard.
		r.syncRequestsUsed()
		if r.task.MaxRequests > 0 && r.guard != nil && r.guard.Used() >= r.task.MaxRequests {
			go r.triggerGracefulWrapup(
				TerminalReasonBudgetExhausted,
				"请求预算已耗尽，进入优雅收尾阶段",
				fmt.Sprintf("已消耗 %d/%d 次染色请求，等待在途 Worker 收尾汇总", r.guard.Used(), r.task.MaxRequests),
			)
			return
		}

		sysPrompt := plannerSystemPrompt
		if pa, ok := r.manager.agents.GetAgent(agent.RolePlanner); ok && strings.TrimSpace(pa.SystemPrompt) != "" {
			sysPrompt = pa.SystemPrompt
		}
		sysPrompt += r.skillsPromptForRole(agent.RolePlanner)

		if r.compactor != nil {
			r.compactor.OnPlannerRound(ctx, r)
		}

		digest := r.buildDualGraphDigestWithRound(ctx, round, triggers)
		if pendingIDs := r.pendingSubGoalIDs(); len(pendingIDs) > 0 {
			digest += fmt.Sprintf(
				"\n\n【收官与防停摆硬规则】当前仍有 %d 个未证成的战术子目标（%s）。"+
					"严禁因为主目标已达成而跳过剩余子目标或提前调用 finish_exploration；请逐个验证并通过 prove_goal 核销全部子目标。"+
					"硬底线：若当前在途 Worker 与队列均为空且仍有未证成子目标，本轮必须至少派发一个推进剩余子目标的新意图。",
				len(pendingIDs),
				strings.Join(pendingIDs, ", "),
			)
		}
		_, triggerSummary := r.formatPlannerWakeupReasons(triggers)
		messages := []agent.Message{
			{Role: "user", Content: digest},
		}
		toolDefs := r.plannerToolDefinitions()

		dispatched := 0
		finishedRequested := false
		finishSummary := ""
		plannerRunRef := fmt.Sprintf("round_%d", round)

		// Allow multi-turn tool calls within a Planner round when inspection tools are invoked.
		for subTurn := 1; subTurn <= 6; subTurn++ {
			if !r.waitIfPaused(ctx) || r.isWrappingUp() {
				return
			}
			resp, err := r.chatForRole(ctx, agent.RolePlanner, agent.ChatRequest{
				SystemPrompt: sysPrompt,
				Messages:     messages,
				Tools:        toolDefs,
				Temperature:  0.2,
			})
			if err != nil {
				if ctx.Err() != nil || r.isWrappingUp() {
					return
				}
				r.appendAgentTrace(agent.RolePlanner, plannerRunRef, "", "error", "", true, "", fmt.Sprintf("Planner 调用模型失败：%v", err), err.Error())
				r.finishTask(TaskStatusFailed, TerminalReasonError, err.Error(), fmt.Sprintf("Planner 调用模型失败：%v", err))
				return
			}

			if strings.TrimSpace(resp.Content) != "" {
				thinkMsg := resp.Content
				if subTurn == 1 && triggerSummary != "" {
					thinkMsg = fmt.Sprintf("【唤醒：%s】%s", triggerSummary, resp.Content)
				}
				r.appendAgentTrace(agent.RolePlanner, plannerRunRef, "", "thinking", "", false, "", thinkMsg, thinkMsg)
				r.manager.publish(ActivityEvent{
					ID:        newID("evt"),
					TaskID:    r.task.ID,
					Type:      EventPlannerThink,
					Actor:     "planner",
					Message:   thinkMsg,
					Data:      map[string]any{"round": round, "sub_turn": subTurn, "trigger_reason": triggerSummary},
					Timestamp: time.Now().UTC(),
				})
			}

			if len(resp.ToolCalls) == 0 {
				break
			}

			messages = append(messages, agent.Message{
				Role:      "assistant",
				Content:   resp.Content,
				ToolCalls: resp.ToolCalls,
			})

			type plannerToolOutcome struct {
				toolOut           string
				dispatched        int
				needsFollowUp     bool
				finishedRequested bool
				finishSummary     string
			}

			outcomes := agent.ExecuteToolCallsBatch(ctx, resp.ToolCalls, r.isToolReadOnly, func(callCtx context.Context, tc agent.ToolCall) plannerToolOutcome {
				var out plannerToolOutcome
				if !r.waitIfPaused(callCtx) {
					out.toolOut = `{"ok":false,"error":"task paused or cancelled"}`
					return out
				}
				switch tc.Name {
				case "update_todos", "update_todo_list":
					r.manager.tools.IncrementCallCount("update_todos")
					out.toolOut = r.applyTodoUpdates(tc.Arguments)
				case "dispatch_intent":
					r.manager.tools.IncrementCallCount("dispatch_intent")
					if !r.isWrappingUp() {
						ok, res := r.applyDispatchIntent(callCtx, tc.Arguments)
						out.toolOut = res
						if ok {
							out.dispatched = 1
						}
					} else {
						out.toolOut = `{"ok":false,"error":"task is wrapping up"}`
					}
				case "list_active_works":
					r.manager.tools.IncrementCallCount("list_active_works")
					out.toolOut = r.applyListActiveWorks()
					out.needsFollowUp = true
				case "steer_work":
					r.manager.tools.IncrementCallCount("steer_work")
					out.toolOut = r.applySteerWork(tc.Arguments)
				case "kill_work":
					r.manager.tools.IncrementCallCount("kill_work")
					out.toolOut = r.applyKillWork(callCtx, tc.Arguments)
				case "prove_goal", "mark_goal_proven":
					r.manager.tools.IncrementCallCount("prove_goal")
					out.toolOut = r.applyProveGoal(tc.Arguments)
				case "set_goals":
					r.manager.tools.IncrementCallCount("set_goals")
					out.toolOut = r.applySetGoals(tc.Arguments)
				case "get_target_context",
					"list_untested_assets",
					"list_assets",
					"list_companies",
					"list_facts",
					"list_findings",
					"node_detail",
					"list_worker_traces",
					"get_worker_trace",
					"get_worker_output",
					"query_traffic",
					"get_traffic_detail",
					"bind_finding_traffic",
					"expand_digest":
					r.manager.tools.IncrementCallCount(tc.Name)
					res, domErr := r.ExecuteDomainTool(callCtx, tc.Name, tc.Arguments)
					if domErr != nil {
						out.toolOut = fmt.Sprintf(`{"ok":false,"error":%q}`, domErr.Error())
					} else {
						out.toolOut = res
					}
					if isReadOnlyDomainTool(tc.Name) {
						out.needsFollowUp = true
					}
				case "finish_exploration":
					var args struct {
						Summary string `json:"summary"`
					}
					_ = json.Unmarshal([]byte(tc.Arguments), &args)
					out.finishedRequested = true
					out.finishSummary = args.Summary
					out.toolOut = `{"ok":true}`
				default:
					out.toolOut = fmt.Sprintf(`{"ok":false,"error":"unknown planner tool %q"}`, tc.Name)
				}
				return out
			})

			needsFollowUp := false
			for i, tc := range resp.ToolCalls {
				outcome := outcomes[i]
				dispatched += outcome.dispatched
				if outcome.needsFollowUp {
					needsFollowUp = true
				}
				if outcome.finishedRequested {
					finishedRequested = true
					finishSummary = outcome.finishSummary
				}
				r.appendAgentTrace(
					agent.RolePlanner,
					plannerRunRef,
					"",
					"tool_result",
					tc.Name,
					strings.Contains(outcome.toolOut, `"ok":false`),
					tc.Arguments,
					fmt.Sprintf("%s: %s", tc.Name, outcome.toolOut),
					outcome.toolOut,
				)
				messages = append(messages, agent.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Content:    outcome.toolOut,
				})
			}

			if !needsFollowUp {
				break
			}
		}

		if dispatched > 0 {
			idleRounds = 0
			for i := 0; i < dispatched; i++ {
				r.wakeWorkers()
			}
		}

		r.mu.RLock()
		allProven := r.allGoalsProvenLocked()
		activeCount := r.activeWorkers
		r.mu.RUnlock()
		queuedCount := r.frontier.QueuedCount(ctx, r.task.ID)
		pendingWork := activeCount + queuedCount

		if (allProven || finishedRequested) && pendingWork == 0 {
			msg := finishSummary
			if msg == "" {
				msg = "所有测试目标已验证完成"
			}
			r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", msg)
			return
		}

		if pendingWork > 0 {
			idleRounds = 0
			continue
		}

		if dispatched == 0 && pendingWork == 0 {
			idleRounds++
			if idleRounds >= 2 {
				r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "探索队列已清空，任务完成")
				return
			}
			r.emitTrigger(TriggerEvent{
				Kind:   TriggerInit,
				Detail: "idle check",
				At:     time.Now().UTC(),
			})
		}
	}

	r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "已达到最大规划轮次，任务完成")
}

func (r *TaskRunner) applyTodoUpdates(rawArgs string) string {
	var args struct {
		Items []TodoItem `json:"items"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || len(args.Items) == 0 {
		return `{"ok":false,"error":"items is required"}`
	}
	now := time.Now().UTC()
	r.mu.Lock()
	for _, item := range args.Items {
		item.UpdatedAt = now
		if item.Priority == "" {
			item.Priority = "medium"
		}
		updated := false
		for i := range r.task.TodoList {
			if (item.ID != "" && r.task.TodoList[i].ID == item.ID) ||
				(item.ID == "" && strings.EqualFold(r.task.TodoList[i].Title, item.Title)) {
				if item.Title != "" {
					r.task.TodoList[i].Title = item.Title
				}
				if item.Status != "" {
					r.task.TodoList[i].Status = item.Status
				}
				if item.Priority != "" {
					r.task.TodoList[i].Priority = item.Priority
				}
				if item.Notes != "" {
					r.task.TodoList[i].Notes = item.Notes
				}
				r.task.TodoList[i].UpdatedAt = now
				updated = true
				break
			}
		}
		if !updated {
			if item.ID == "" {
				item.ID = fmt.Sprintf("todo_%d", len(r.task.TodoList)+1)
			}
			if item.Status == "" {
				item.Status = "pending"
			}
			r.task.TodoList = append(r.task.TodoList, item)
		}
	}
	taskID := r.task.ID
	total := len(r.task.TodoList)
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "planner",
		Message:   "Planner 更新了共享 TodoList",
		Timestamp: now,
	})
	return mustJSONString(map[string]any{"ok": true, "total_todos": total})
}

func (r *TaskRunner) applyDispatchIntent(ctx context.Context, rawArgs string) (bool, string) {
	var args struct {
		GoalID       string   `json:"goal_id"`
		TodoID       string   `json:"todo_id"`
		ParentNodeID string   `json:"parent_node_id"`
		AssetIDs     []string `json:"asset_ids"`
		Title        string   `json:"title"`
		Description  string   `json:"description"`
		Instruction  string   `json:"instruction"`
		TargetHint   string   `json:"target_hint"`
		Priority     string   `json:"priority"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return false, fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())
	}
	desc := strings.TrimSpace(args.Description)
	if desc == "" {
		desc = strings.TrimSpace(args.Instruction)
	}
	if strings.TrimSpace(args.Title) == "" || desc == "" {
		return false, `{"ok":false,"error":"title and description are required"}`
	}
	prio := strings.ToLower(strings.TrimSpace(args.Priority))
	if prio != "high" && prio != "medium" && prio != "low" {
		prio = "medium"
	}

	cleanedAssets := make([]string, 0, len(args.AssetIDs))
	for _, aid := range args.AssetIDs {
		aid = strings.TrimSpace(aid)
		if aid != "" && !slices.Contains(cleanedAssets, aid) {
			cleanedAssets = append(cleanedAssets, aid)
		}
	}

	now := time.Now().UTC()
	intentID := newID("intent")
	parentID := strings.TrimSpace(args.ParentNodeID)
	goalID := strings.TrimSpace(args.GoalID)
	if parentID == "" {
		parentID = goalID
	}

	r.mu.Lock()
	taskID := r.task.ID
	intent := Intent{
		ID:           intentID,
		TaskID:       taskID,
		GoalID:       goalID,
		TodoID:       strings.TrimSpace(args.TodoID),
		ParentNodeID: parentID,
		AssetIDs:     cleanedAssets,
		Title:        strings.TrimSpace(args.Title),
		Instruction:  desc,
		TargetHint:   strings.TrimSpace(args.TargetHint),
		Priority:     prio,
		Status:       "queued",
		CreatedAt:    now,
	}

	r.nodes = append(r.nodes, ExplorationNode{
		ID:       intentID,
		TaskID:   taskID,
		NodeType: NodeTypeIntent,
		Label:    intent.Title,
		Summary:  intent.Instruction,
		Status:   "queued",
		Metadata: map[string]any{
			"goal_id":        intent.GoalID,
			"parent_node_id": intent.ParentNodeID,
			"asset_ids":      cleanedAssets,
			"target_hint":    intent.TargetHint,
			"priority":       intent.Priority,
		},
		CreatedAt: now,
	})
	if parentID != "" {
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   parentID,
			Target:   intentID,
			Relation: EdgeSpawns,
		})
	}
	for _, aid := range cleanedAssets {
		r.anchors = append(r.anchors, Anchor{
			ID:       newID("anc"),
			NodeID:   intentID,
			AssetID:  aid,
			Relation: "targets",
		})
	}
	r.mu.Unlock()

	if err := r.frontier.EnqueueIntent(ctx, intent); err != nil {
		return false, fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventIntentDispatched,
		Actor:     "planner",
		IntentID:  intentID,
		Message:   fmt.Sprintf("派发探索意图：%s", intent.Title),
		Data:      map[string]any{"intent_id": intentID, "goal_id": intent.GoalID, "parent_node_id": parentID, "asset_ids": cleanedAssets, "priority": intent.Priority},
		Timestamp: now,
	})
	r.emitBroadcast("info", "intent", fmt.Sprintf("派发意图：%s", intent.Title), intent.Instruction, "planner")
	return true, mustJSONString(map[string]any{
		"ok":        true,
		"intent_id": intentID,
		"status":    "queued",
		"asset_ids": cleanedAssets,
	})
}

func (r *TaskRunner) listActiveWorksSnapshot() []ActiveWorkInfo {
	now := time.Now().UTC()
	r.activeMu.RLock()
	defer r.activeMu.RUnlock()

	out := make([]ActiveWorkInfo, 0, len(r.activeWorks))
	for _, h := range r.activeWorks {
		out = append(out, h.snapshot(now))
	}
	return out
}

func (r *TaskRunner) applyListActiveWorks() string {
	works := r.listActiveWorksSnapshot()
	return mustJSONString(map[string]any{
		"ok":           true,
		"active_count": len(works),
		"active_works": works,
	})
}

func (r *TaskRunner) applySteerWork(rawArgs string) string {
	var args struct {
		IntentID string `json:"intent_id"`
		Message  string `json:"message"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())
	}
	intentID := strings.TrimSpace(args.IntentID)
	msg := strings.TrimSpace(args.Message)
	if intentID == "" || msg == "" {
		return `{"ok":false,"error":"intent_id and message are required"}`
	}

	r.activeMu.RLock()
	handle, ok := r.activeWorks[intentID]
	r.activeMu.RUnlock()
	if !ok || handle == nil {
		return mustJSONString(map[string]any{"ok": false, "intent_id": intentID, "error": "intent is not actively running"})
	}

	select {
	case handle.steerCh <- msg:
	default:
		// Drop oldest unread steering message to guarantee latest course correction is delivered.
		select {
		case <-handle.steerCh:
		default:
		}
		select {
		case handle.steerCh <- msg:
		default:
		}
	}

	now := time.Now().UTC()
	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()

	r.manager.publish(ActivityEvent{
		ID:       newID("evt"),
		TaskID:   taskID,
		Type:     EventWorkerSteered,
		Actor:    "planner",
		IntentID: intentID,
		Message:  fmt.Sprintf("Planner 纠偏 Worker (%s)：%s", handle.workerID, msg),
		Data: map[string]any{
			"intent_id": intentID,
			"worker":    handle.workerID,
			"message":   msg,
		},
		Timestamp: now,
	})
	r.emitBroadcast("warn", "planner", "Planner 纠偏 Worker", fmt.Sprintf("[%s / %s] %s", handle.workerID, handle.title, msg), handle.workerID)
	return mustJSONString(map[string]any{
		"ok":        true,
		"intent_id": intentID,
		"worker":    handle.workerID,
		"queued":    true,
	})
}

func (r *TaskRunner) applyKillWork(ctx context.Context, rawArgs string) string {
	var args struct {
		IntentID string `json:"intent_id"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())
	}
	intentID := strings.TrimSpace(args.IntentID)
	reason := strings.TrimSpace(args.Reason)
	if intentID == "" {
		return `{"ok":false,"error":"intent_id is required"}`
	}
	if reason == "" {
		reason = "Planner 判定当前探索方向低效，主动中止以释放 Worker 槽位"
	}

	r.activeMu.RLock()
	handle, active := r.activeWorks[intentID]
	r.activeMu.RUnlock()

	cancelledIntent, err := r.frontier.CancelIntent(ctx, intentID, reason)
	if err != nil {
		return mustJSONString(map[string]any{"ok": false, "intent_id": intentID, "error": err.Error()})
	}

	workerName := cancelledIntent.WorkerID
	if active && handle != nil {
		workerName = handle.workerID
		handle.cancel()
	}

	now := time.Now().UTC()
	factID := newID("fact")
	r.mu.Lock()
	taskID := r.task.ID
	for i := range r.nodes {
		if r.nodes[i].ID == intentID {
			r.nodes[i].Status = "cancelled"
			r.nodes[i].Summary = "已中止：" + reason
			break
		}
	}
	r.nodes = append(r.nodes, ExplorationNode{
		ID:       factID,
		TaskID:   taskID,
		NodeType: NodeTypeFact,
		Label:    fmt.Sprintf("意图已中止：%s", cancelledIntent.Title),
		Summary:  reason,
		Status:   "high",
		Metadata: map[string]any{
			"intent_id":  intentID,
			"cancelled":  true,
			"reason":     reason,
			"worker":     workerName,
			"confidence": "high",
		},
		CreatedAt: now,
	})
	r.edges = append(r.edges, ExplorationEdge{
		ID:       newID("edge"),
		Source:   intentID,
		Target:   factID,
		Relation: EdgeYields,
	})
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:       newID("evt"),
		TaskID:   taskID,
		Type:     EventWorkerKilled,
		Actor:    "planner",
		IntentID: intentID,
		Message:  fmt.Sprintf("Planner 中止低效意图 (%s)：%s", cancelledIntent.Title, reason),
		Data: map[string]any{
			"intent_id": intentID,
			"worker":    workerName,
			"reason":    reason,
			"fact_id":   factID,
			"status":    "cancelled",
		},
		Timestamp: now,
	})
	r.emitBroadcast("warn", "planner", "Planner 中止低效意图", fmt.Sprintf("[%s / %s] %s", nonEmptyWorker(workerName), cancelledIntent.Title, reason), nonEmptyWorker(workerName))
	return mustJSONString(map[string]any{
		"ok":        true,
		"intent_id": intentID,
		"worker":    workerName,
		"status":    "cancelled",
		"fact_id":   factID,
	})
}

func (r *TaskRunner) applyProveGoal(rawArgs string) string {
	var args struct {
		GoalID          string   `json:"goal_id"`
		EvidenceSummary string   `json:"evidence_summary"`
		Summary         string   `json:"summary"`
		EvidenceIDs     []string `json:"evidence_ids"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || strings.TrimSpace(args.GoalID) == "" {
		return `{"ok":false,"error":"goal_id is required"}`
	}
	summary := strings.TrimSpace(args.EvidenceSummary)
	if summary == "" {
		summary = strings.TrimSpace(args.Summary)
	}
	now := time.Now().UTC()

	r.mu.Lock()
	r.goalProven[args.GoalID] = true
	for i := range r.task.Goals {
		if r.task.Goals[i].ID == args.GoalID {
			r.task.Goals[i].Status = "proven"
			break
		}
	}
	for i := range r.nodes {
		if r.nodes[i].ID == args.GoalID && r.nodes[i].NodeType == NodeTypeGoal {
			r.nodes[i].Status = "proven"
			if summary != "" {
				r.nodes[i].Summary = summary
			}
			break
		}
	}
	// If all tactical sub-goals are now proven, auto-mark the primary objective proven as well.
	if r.allGoalsProvenLocked() {
		for i := range r.task.Goals {
			if r.task.Goals[i].IsPrimary {
				r.goalProven[r.task.Goals[i].ID] = true
				r.task.Goals[i].Status = "proven"
				for j := range r.nodes {
					if r.nodes[j].ID == r.task.Goals[i].ID {
						r.nodes[j].Status = "proven"
						break
					}
				}
			}
		}
	}
	for _, evID := range args.EvidenceIDs {
		if strings.TrimSpace(evID) != "" {
			r.edges = append(r.edges, ExplorationEdge{
				ID:       newID("edge"),
				Source:   evID,
				Target:   args.GoalID,
				Relation: EdgeProves,
			})
		}
	}
	for i := range r.task.TodoList {
		if r.task.TodoList[i].GoalID == args.GoalID {
			r.task.TodoList[i].Status = "done"
			r.task.TodoList[i].Notes = summary
			r.task.TodoList[i].UpdatedAt = now
		}
	}
	taskID := r.task.ID
	r.mu.Unlock()

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "planner",
		Message:   fmt.Sprintf("目标已验证完成：%s", args.GoalID),
		Data:      map[string]any{"goal_id": args.GoalID, "status": "proven", "summary": summary},
		Timestamp: now,
	})
	return mustJSONString(map[string]any{"ok": true, "goal_id": args.GoalID, "status": "proven"})
}

// --- TaskStateReader implementation (store-only context boundary for decoupled Workers) ---

func (r *TaskRunner) TaskProjectAndTarget() (projectID, taskID, targetURL string, constraints []agent.Constraint) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.task.ProjectID, r.task.ID, r.task.TargetURL, slices.Clone(r.task.Constraints)
}

func (r *TaskRunner) AnchoredFactsAndFindings(assetIDs []string) (facts []ExplorationNode, findings []Finding) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	assetSet := make(map[string]struct{}, len(assetIDs))
	for _, id := range assetIDs {
		if id = strings.TrimSpace(id); id != "" {
			assetSet[id] = struct{}{}
		}
	}

	anchoredNodeIDs := make(map[string]struct{})
	for _, anc := range r.anchors {
		if len(assetSet) == 0 {
			anchoredNodeIDs[anc.NodeID] = struct{}{}
			continue
		}
		if _, ok := assetSet[anc.AssetID]; ok {
			anchoredNodeIDs[anc.NodeID] = struct{}{}
		}
	}

	for _, n := range r.nodes {
		if n.NodeType != NodeTypeFact {
			continue
		}
		matched := len(assetSet) == 0
		if !matched {
			if _, ok := anchoredNodeIDs[n.ID]; ok {
				matched = true
			} else if aid, ok := n.Metadata["asset_id"].(string); ok {
				_, matched = assetSet[aid]
			}
		}
		if matched {
			cp := n
			cp.Metadata = maps.Clone(n.Metadata)
			facts = append(facts, cp)
		}
	}

	for _, f := range r.findings {
		matched := len(assetSet) == 0
		if !matched {
			if _, ok := assetSet[f.AssetID]; ok {
				matched = true
			} else if _, ok := anchoredNodeIDs[f.ID]; ok {
				matched = true
			}
		}
		if matched {
			cp := f
			cp.EvidenceIDs = slices.Clone(f.EvidenceIDs)
			findings = append(findings, cp)
		}
	}
	return facts, findings
}

// --- Decoupled Worker Pool ---

func (r *TaskRunner) workerLoop(ctx context.Context, workerID string) {
	defer r.workersWG.Done()
	defer r.wg.Done()

	for {
		if !r.waitIfPaused(ctx) {
			return
		}
		if r.isWrappingUp() {
			return
		}

		intent := r.claimNextIntent(ctx, workerID)
		if intent == nil {
			if r.isWrappingUp() {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-r.frontierWake:
				continue
			}
		}

		r.executeIntent(ctx, workerID, intent)
	}
}

func (r *TaskRunner) claimNextIntent(ctx context.Context, workerID string) *Intent {
	r.mu.Lock()
	if r.wrappingUp {
		r.mu.Unlock()
		return nil
	}
	taskID := r.task.ID
	r.mu.Unlock()

	it, err := r.frontier.ClaimNextIntent(ctx, taskID, workerID)
	if err != nil || it == nil {
		return nil
	}

	r.mu.Lock()
	r.activeWorkers++
	for i := range r.nodes {
		if r.nodes[i].ID == it.ID {
			r.nodes[i].Status = "running"
			break
		}
	}
	r.mu.Unlock()
	return it
}

func drainSteerMessages(ch chan string) []string {
	var msgs []string
	for {
		select {
		case m := <-ch:
			if strings.TrimSpace(m) != "" {
				msgs = append(msgs, strings.TrimSpace(m))
			}
		default:
			return msgs
		}
	}
}

func isSettlementToolName(name string) bool {
	switch name {
	case "record_asset", "record_fact", "record_finding":
		return true
	default:
		return false
	}
}

func filterSettlementTools(defs []agent.ToolDefinition) []agent.ToolDefinition {
	out := make([]agent.ToolDefinition, 0, 3)
	for _, d := range defs {
		if isSettlementToolName(d.Name) {
			out = append(out, d)
		}
	}
	return out
}

func (r *TaskRunner) computeIntentBudget() time.Duration {
	workerTimeout := r.workerTimeoutOverride
	if workerTimeout <= 0 {
		r.mu.RLock()
		sec := r.task.WorkerTimeoutSeconds
		r.mu.RUnlock()
		if sec > 0 {
			workerTimeout = time.Duration(sec) * time.Second
		}
	}

	effectiveBudget := workerTimeout
	r.mu.RLock()
	deadlineAt := r.task.DeadlineAt
	r.mu.RUnlock()
	if deadlineAt != nil {
		remaining := time.Until(*deadlineAt)
		if remaining <= 0 {
			effectiveBudget = time.Millisecond
		} else if effectiveBudget <= 0 || remaining < effectiveBudget {
			effectiveBudget = remaining
		}
	}
	return effectiveBudget
}

func (r *TaskRunner) executeIntent(poolCtx context.Context, workerID string, intent *Intent) {
	effectiveBudget := r.computeIntentBudget()

	// killCtx is cancelled only by pool shutdown or Planner kill_work.
	killCtx, killCancel := context.WithCancel(poolCtx)
	// intentCtx enforces the per-intent effective wall-clock budget only when configured (> 0).
	var (
		intentCtx    context.Context
		intentCancel context.CancelFunc
	)
	if effectiveBudget > 0 {
		intentCtx, intentCancel = context.WithTimeout(killCtx, effectiveBudget)
	} else {
		intentCtx, intentCancel = context.WithCancel(killCtx)
	}
	handle := &activeWorkHandle{
		intentID:  intent.ID,
		workerID:  workerID,
		title:     intent.Title,
		assetIDs:  slices.Clone(intent.AssetIDs),
		startedAt: time.Now().UTC(),
		steerCh:   make(chan string, 16),
		cancel:    killCancel,
	}

	r.activeMu.Lock()
	r.activeWorks[intent.ID] = handle
	r.activeMu.Unlock()

	defer func() {
		r.activeMu.Lock()
		delete(r.activeWorks, intent.ID)
		r.activeMu.Unlock()
		intentCancel()
		killCancel()

		r.mu.Lock()
		r.activeWorkers--
		r.mu.Unlock()

		r.syncRequestsUsed()
		r.emitTrigger(TriggerEvent{
			Kind:     TriggerIntentDone,
			IntentID: intent.ID,
			Detail:   fmt.Sprintf("worker %s finished intent %s", workerID, intent.Title),
			At:       time.Now().UTC(),
		})
		r.wakeWorkers()
	}()

	// Decoupled Store/DB-only context injection: query FrontierStore + GraphStore + TaskStateReader.
	intentCtxData, ctxErr := r.frontier.GetIntentContextFromStore(intentCtx, intent.ID, r.manager.graphStore, r)
	var initialPrompt string
	if ctxErr == nil {
		initialPrompt = intentCtxData.FormatWorkerPrompt()
	} else {
		initialPrompt = r.buildWorkerPromptFallback(intent)
	}

	messages := []agent.Message{
		{
			Role:    "user",
			Content: initialPrompt,
		},
	}

	var finalSummary string
	var execErr error
	toolDefs := r.toolbox.Definitions()

	// max_turns == 0 means unlimited turns (governed by effectiveBudget, task deadline,
	// Guardrails request budget, and Planner steer/kill), with a high internal safety ceiling.
	explicitMaxTurns := 0
	if r.manager.maxWorkerTurns > 0 {
		explicitMaxTurns = r.manager.maxWorkerTurns
	} else if wa, ok := r.manager.agents.GetAgent(agent.RoleWorker); ok && wa.MaxTurns > 0 {
		explicitMaxTurns = wa.MaxTurns
	}
	loopLimit := explicitMaxTurns
	if loopLimit <= 0 {
		loopLimit = safetyMaxWorkerTurns
	}

	sysPrompt := workerSystemPrompt
	if wa, ok := r.manager.agents.GetAgent(agent.RoleWorker); ok && strings.TrimSpace(wa.SystemPrompt) != "" {
		sysPrompt = wa.SystemPrompt
	}
	sysPrompt += r.skillsPromptForRole(agent.RoleWorker)

	naturalDone := false
	hitTurnLimit := false

	for turn := 1; turn <= loopLimit; turn++ {
		if !r.waitIfPaused(intentCtx) {
			break
		}
		if intentCtx.Err() != nil {
			break
		}

		// Inject any mid-run Planner steering messages before the next LLM turn.
		for _, steerMsg := range drainSteerMessages(handle.steerCh) {
			messages = append(messages, agent.Message{
				Role:    "user",
				Content: fmt.Sprintf("[Planner 实时纠偏指令] %s\n请立即按上述纠偏要求调整当前探测方向。", steerMsg),
			})
		}

		handle.setTurn(turn)
		resp, err := r.chatForRole(intentCtx, agent.RoleWorker, agent.ChatRequest{
			SystemPrompt: sysPrompt,
			Messages:     messages,
			Tools:        toolDefs,
			Temperature:  0.1,
		})
		if err != nil {
			if intentCtx.Err() != nil {
				break
			}
			execErr = err
			break
		}

		if strings.TrimSpace(resp.Content) != "" {
			finalSummary = resp.Content
		}

		if len(resp.ToolCalls) == 0 {
			// Check once more if a steering message arrived during the LLM call; if so, continue for another turn!
			if steered := drainSteerMessages(handle.steerCh); len(steered) > 0 && turn < loopLimit {
				messages = append(messages, agent.Message{
					Role:    "assistant",
					Content: resp.Content,
				})
				for _, steerMsg := range steered {
					messages = append(messages, agent.Message{
						Role:    "user",
						Content: fmt.Sprintf("[Planner 实时纠偏指令] %s\n请立即按上述纠偏要求调整当前探测方向。", steerMsg),
					})
				}
				continue
			}
			naturalDone = true
			break
		}

		messages = append(messages, agent.Message{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		toolResults := agent.ExecuteToolCallsBatch(intentCtx, resp.ToolCalls, r.isToolReadOnly, func(callCtx context.Context, tc agent.ToolCall) string {
			if !r.waitIfPaused(callCtx) || callCtx.Err() != nil {
				return `{"status":"aborted","error":"工具执行已暂停、中止或被拒绝"}`
			}
			handle.setLastToolCall(fmt.Sprintf("%s(%s)", tc.Name, truncateSnippet(tc.Arguments, 120)))

			r.manager.publish(ActivityEvent{
				ID:        newID("evt"),
				TaskID:    r.task.ID,
				Type:      EventWorkerToolCall,
				Actor:     workerID,
				IntentID:  intent.ID,
				Message:   fmt.Sprintf("调用工具 %s", tc.Name),
				Data:      map[string]any{"tool": tc.Name, "arguments": tc.Arguments},
				Timestamp: time.Now().UTC(),
			})

			callStarted := time.Now()
			toolResult, toolErr := r.toolbox.Execute(withWorkerID(callCtx, workerID), intent.ID, tc.Name, tc.Arguments)
			durationMs := time.Since(callStarted).Milliseconds()
			okFlag := toolErr == nil
			if toolErr != nil {
				toolResult = fmt.Sprintf(`{"error":%q}`, toolErr.Error())
			}

			r.appendTrace(agent.TraceEntry{
				WorkerID:  workerID,
				IntentID:  intent.ID,
				Kind:      "tool_result",
				ToolName:  tc.Name,
				IsError:   !okFlag,
				Arguments: truncateSnippet(tc.Arguments, 1200),
				Summary:   firstLineRunes(toolResult, traceStoredSummaryRunes),
				Detail:    boundUTF8Bytes(toolResult, maxTraceDetailBytes),
				Timestamp: time.Now().UTC(),
			})

			r.manager.publish(ActivityEvent{
				ID:       newID("evt"),
				TaskID:   r.task.ID,
				Type:     EventWorkerToolResult,
				Actor:    workerID,
				IntentID: intent.ID,
				Message:  fmt.Sprintf("执行工具 %s", tc.Name),
				Data: map[string]any{
					"tool":           tc.Name,
					"arguments":      truncateSnippet(tc.Arguments, 1200),
					"result_preview": truncateSnippet(toolResult, 1200),
					"duration_ms":    durationMs,
					"ok":             okFlag,
				},
				Timestamp: time.Now().UTC(),
			})

			return toolResult
		})

		for i, tc := range resp.ToolCalls {
			messages = append(messages, agent.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    toolResults[i],
			})
		}

		// If wrap-up was triggered during this turn, finish cleanly after completing in-flight tool calls.
		if r.isWrappingUp() {
			if finalSummary == "" {
				finalSummary = "收到优雅收尾指令，已完成当前探测步骤并保存证据"
			}
			naturalDone = true
			break
		}

		if turn == loopLimit && intentCtx.Err() == nil {
			hitTurnLimit = true
		}
	}

	// If killed by Planner, keep "cancelled" status intact in FrontierStore and Exploration Graph.
	if stored, ok := r.frontier.GetIntent(context.Background(), intent.ID); ok && stored.Status == "cancelled" {
		return
	}

	timedOut := errors.Is(intentCtx.Err(), context.DeadlineExceeded) && killCtx.Err() == nil && poolCtx.Err() == nil

	// Settlement / Wrap-up Turn: when reaching effective wall-clock budget or explicit max_turns,
	// run 1 final turn restricted to record_asset / record_fact / record_finding so discoveries are never lost.
	if (timedOut || (!naturalDone && hitTurnLimit)) && killCtx.Err() == nil && poolCtx.Err() == nil && !r.isWrappingUp() {
		settlementGrace := r.workerSettlementGraceOverride
		if settlementGrace <= 0 {
			settlementGrace = defaultWorkerSettlementGrace
		}
		settleCtx, settleCancel := context.WithTimeout(killCtx, settlementGrace)
		settlementTools := filterSettlementTools(toolDefs)
		messages = append(messages, agent.Message{
			Role:    "user",
			Content: "已到达本意图的时间/轮数预算：请立即停止新的外部探测，仅调用 `record_asset` / `record_fact` / `record_finding` 将已发现的线索写回双图并输出简洁结论结束。",
		})

		settleResp, settleErr := r.chatForRole(settleCtx, agent.RoleWorker, agent.ChatRequest{
			SystemPrompt: sysPrompt,
			Messages:     messages,
			Tools:        settlementTools,
			Temperature:  0.1,
		})
		if settleErr == nil {
			if strings.TrimSpace(settleResp.Content) != "" {
				finalSummary = settleResp.Content
			}
			if len(settleResp.ToolCalls) > 0 {
				allowedCalls := make([]agent.ToolCall, 0, len(settleResp.ToolCalls))
				for _, tc := range settleResp.ToolCalls {
					if isSettlementToolName(tc.Name) {
						allowedCalls = append(allowedCalls, tc)
					}
				}
				if len(allowedCalls) > 0 {
					agent.ExecuteToolCallsBatch(settleCtx, allowedCalls, r.isToolReadOnly, func(callCtx context.Context, tc agent.ToolCall) string {
						if callCtx.Err() != nil {
							return `{"status":"aborted","error":"结算工具执行已中止"}`
						}
						handle.setLastToolCall(fmt.Sprintf("%s(%s)", tc.Name, truncateSnippet(tc.Arguments, 120)))

						r.manager.publish(ActivityEvent{
							ID:        newID("evt"),
							TaskID:    r.task.ID,
							Type:      EventWorkerToolCall,
							Actor:     workerID,
							IntentID:  intent.ID,
							Message:   fmt.Sprintf("结算调用工具 %s", tc.Name),
							Data:      map[string]any{"tool": tc.Name, "arguments": tc.Arguments, "settlement": true},
							Timestamp: time.Now().UTC(),
						})

						toolResult, toolErr := r.toolbox.Execute(withWorkerID(callCtx, workerID), intent.ID, tc.Name, tc.Arguments)
						if toolErr != nil {
							toolResult = fmt.Sprintf(`{"error":%q}`, toolErr.Error())
						}

						r.appendTrace(agent.TraceEntry{
							WorkerID:  workerID,
							IntentID:  intent.ID,
							Kind:      "tool_result",
							ToolName:  tc.Name,
							IsError:   toolErr != nil,
							Arguments: truncateSnippet(tc.Arguments, 1200),
							Summary:   firstLineRunes(toolResult, traceStoredSummaryRunes),
							Detail:    boundUTF8Bytes(toolResult, maxTraceDetailBytes),
							Timestamp: time.Now().UTC(),
						})

						r.manager.publish(ActivityEvent{
							ID:        newID("evt"),
							TaskID:    r.task.ID,
							Type:      EventWorkerToolResult,
							Actor:     workerID,
							IntentID:  intent.ID,
							Message:   fmt.Sprintf("结算工具 %s 执行完成", tc.Name),
							Data:      map[string]any{"tool": tc.Name, "result_preview": truncateSnippet(toolResult, 400), "settlement": true},
							Timestamp: time.Now().UTC(),
						})
						return toolResult
					})
				}
			}
		}
		settleCancel()
	}

	// Re-check cancellation in case kill_work fired during the Settlement Turn.
	if stored, ok := r.frontier.GetIntent(context.Background(), intent.ID); ok && stored.Status == "cancelled" {
		return
	}

	status := "done"
	errMsg := ""
	if execErr != nil {
		status = "failed"
		errMsg = execErr.Error()
	} else if timedOut {
		status = "timed_out"
		budgetStr := effectiveBudget.Round(time.Millisecond).String()
		if strings.TrimSpace(finalSummary) == "" {
			finalSummary = fmt.Sprintf("意图达到时间预算（%s），已完成结算收尾", budgetStr)
		}
		now := time.Now().UTC()
		factID := newID("fact")
		r.mu.Lock()
		taskID := r.task.ID
		r.nodes = append(r.nodes, ExplorationNode{
			ID:       factID,
			TaskID:   taskID,
			NodeType: NodeTypeFact,
			Label:    fmt.Sprintf("意图执行超时收尾：%s", intent.Title),
			Summary:  fmt.Sprintf("单意图达到时间预算（%s），已执行结算轮次写回线索并释放 Worker 槽位。结论：%s", budgetStr, truncateSnippet(finalSummary, 240)),
			Status:   "medium",
			Metadata: map[string]any{
				"intent_id":        intent.ID,
				"timed_out":        true,
				"worker":           workerID,
				"effective_budget": budgetStr,
				"confidence":       "high",
			},
			CreatedAt: now,
		})
		r.edges = append(r.edges, ExplorationEdge{
			ID:       newID("edge"),
			Source:   intent.ID,
			Target:   factID,
			Relation: EdgeYields,
		})
		r.mu.Unlock()

		r.emitBroadcast("warn", "lifecycle", "Worker 意图达到时间预算", fmt.Sprintf("[%s / %s] 达到单意图时间预算（%s），已完成结算收尾并释放槽位", workerID, intent.Title, budgetStr), workerID)
	}
	resultText := strings.TrimSpace(finalSummary)
	if resultText == "" && errMsg != "" {
		resultText = "执行出错: " + errMsg
	}
	if resultText != "" {
		r.appendTrace(agent.TraceEntry{
			WorkerID:  workerID,
			IntentID:  intent.ID,
			Kind:      "result",
			IsError:   execErr != nil,
			Summary:   firstLineRunes(resultText, 400),
			Detail:    boundUTF8Bytes(resultText, maxTraceDetailBytes),
			Timestamp: time.Now().UTC(),
		})
	}
	_ = r.frontier.CompleteIntent(context.Background(), intent.ID, status, finalSummary, errMsg)

	r.mu.Lock()
	for i := range r.nodes {
		if r.nodes[i].ID == intent.ID {
			if r.nodes[i].Status != "cancelled" {
				r.nodes[i].Status = status
				if finalSummary != "" {
					r.nodes[i].Summary = finalSummary
				}
			}
			break
		}
	}
	r.mu.Unlock()
}

// --- RetestFinding ---

func (r *TaskRunner) retestFinding(ctx context.Context, findingID string) (RetestResult, error) {
	r.mu.RLock()
	var target *Finding
	targetIdx := -1
	for i := range r.findings {
		if r.findings[i].ID == findingID {
			cp := r.findings[i]
			target = &cp
			targetIdx = i
			break
		}
	}
	taskSnap := r.task
	r.mu.RUnlock()

	if target == nil {
		return RetestResult{}, ErrFindingNotFound
	}

	// Look up original recorded traffic records matching EvidenceIDs.
	records, err := r.manager.store.ListTraffic(ctx, taskSnap.ID, 500)
	if err != nil {
		return RetestResult{}, err
	}
	evidenceSet := make(map[string]struct{}, len(target.EvidenceIDs))
	for _, id := range target.EvidenceIDs {
		evidenceSet[id] = struct{}{}
	}
	matched := make([]db.TrafficRecord, 0, len(target.EvidenceIDs))
	for _, rec := range records {
		if _, ok := evidenceSet[rec.ID]; ok {
			matched = append(matched, rec)
		}
	}

	// Build a dedicated guarded+recorded HTTP client for retesting.
	retestGuard := guardrails.New(guardrails.Policy{
		Authorized:   taskSnap.Authorized,
		AllowedHosts: taskSnap.AllowedHosts,
		AllowedPaths: taskSnap.AllowedPaths,
		MaxRequests:  max(10, len(matched)*2),
		MaxQPS:       taskSnap.MaxQPS,
		Dye:          taskSnap.Dye,
	})
	r.manager.mu.RLock()
	baseTransport := r.manager.baseTransport
	r.manager.mu.RUnlock()

	if baseTransport == nil {
		settings := r.manager.GetSettings()
		if tr, trErr := netproxy.NewProbeHTTPTransport(settings.RequestProxyURL, settings.NoProxy, netproxy.TLSOptions{
			InsecureSkipVerify: settings.ProbeInsecureSkipVerify,
			AllowLegacyTLS:     settings.ProbeAllowLegacyTLS,
			CustomCAPEM:        settings.ProbeCustomCAPEM,
		}); trErr == nil {
			baseTransport = netfp.NewDispatcherTransport(netfp.DispatcherConfig{
				Fallback:           tr,
				ProxyURL:           settings.RequestProxyURL,
				NoProxy:            settings.NoProxy,
				InsecureSkipVerify: settings.ProbeInsecureSkipVerify,
			})
		}
	}

	retestToolBox := agent.NewToolBox(agent.ToolBoxConfig{
		Guard:         retestGuard,
		Store:         r.manager.store,
		BaseTransport: baseTransport,
		Meta: recorder.Meta{
			ProjectID: taskSnap.ProjectID,
			RunID:     taskSnap.ID,
			StepID:    "retest_" + findingID,
		},
	})

	newEvidence := make([]string, 0)
	newStatus := graph.RetestStatusOpen
	var summary string

	if len(matched) == 0 {
		// Fall back to probing EntryPoint if it's a full URL or relative path under TargetURL.
		probeURL := resolveRetestURL(taskSnap.TargetURL, target.EntryPoint)
		rawOut, probeErr := retestToolBox.Execute(ctx, target.IntentID, "http_probe", mustJSONString(map[string]any{
			"method": http.MethodGet,
			"url":    probeURL,
			"repeat": 1,
		}))
		if probeErr != nil {
			return RetestResult{}, probeErr
		}
		var parsed struct {
			Attempts []struct {
				StatusCode int    `json:"status_code"`
				TrafficID  string `json:"traffic_id"`
			} `json:"attempts"`
		}
		_ = json.Unmarshal([]byte(rawOut), &parsed)
		if len(parsed.Attempts) > 0 {
			if parsed.Attempts[0].TrafficID != "" {
				newEvidence = append(newEvidence, parsed.Attempts[0].TrafficID)
			}
			sc := parsed.Attempts[0].StatusCode
			if sc == http.StatusTooManyRequests || sc == http.StatusForbidden || sc == http.StatusUnauthorized || sc == http.StatusBadRequest {
				newStatus = graph.RetestStatusFixed
				summary = fmt.Sprintf("复测请求被拦截（HTTP %d），判定为已修复", sc)
			} else {
				newStatus = graph.RetestStatusRegressed
				summary = fmt.Sprintf("复测请求仍返回 HTTP %d，风险尚未消除", sc)
			}
		}
	} else {
		allBlocked := true
		statusNotes := make([]string, 0, len(matched))
		for _, rec := range matched {
			hdrs := make(map[string]string, len(rec.ReqHeaders))
			for k, vals := range rec.ReqHeaders {
				if strings.HasPrefix(strings.ToLower(k), "x-gatepilot-") || len(vals) == 0 || vals[0] == "[REDACTED]" {
					continue
				}
				hdrs[k] = vals[0]
			}
			rawOut, probeErr := retestToolBox.Execute(ctx, target.IntentID, "http_probe", mustJSONString(map[string]any{
				"method":  rec.Method,
				"url":     rec.URL,
				"headers": hdrs,
				"body":    rec.ReqBody,
				"repeat":  1,
			}))
			if probeErr != nil {
				allBlocked = false
				statusNotes = append(statusNotes, fmt.Sprintf("%s %s 复测失败: %v", rec.Method, rec.URL, probeErr))
				continue
			}
			var parsed struct {
				Attempts []struct {
					StatusCode int    `json:"status_code"`
					TrafficID  string `json:"traffic_id"`
				} `json:"attempts"`
			}
			_ = json.Unmarshal([]byte(rawOut), &parsed)
			if len(parsed.Attempts) > 0 {
				att := parsed.Attempts[0]
				if att.TrafficID != "" {
					newEvidence = append(newEvidence, att.TrafficID)
				}
				statusNotes = append(statusNotes, fmt.Sprintf("%s %s -> HTTP %d (原 %d)", rec.Method, rec.URL, att.StatusCode, rec.StatusCode))
				if att.StatusCode >= 200 && att.StatusCode < 300 {
					allBlocked = false
				}
			}
		}
		if allBlocked {
			newStatus = graph.RetestStatusFixed
			summary = "复测已拦截：" + strings.Join(statusNotes, "; ")
		} else {
			newStatus = graph.RetestStatusRegressed
			summary = "复测仍可复现：" + strings.Join(statusNotes, "; ")
		}
	}

	if allBlockedText := summary; taskSnap.RetesterProfileID != "" && r.llmClient == nil && r.manager.llmPool.HasConfiguredProfile() {
		retestPrompt := agent.DefaultRetesterSystemPrompt
		if spec, ok := r.manager.agents.GetAgent(agent.RoleRetester); ok && strings.TrimSpace(spec.SystemPrompt) != "" {
			retestPrompt = spec.SystemPrompt
		}
		llmCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		resp, llmErr := r.chatForRole(llmCtx, agent.RoleRetester, agent.ChatRequest{
			SystemPrompt: retestPrompt,
			Messages: []agent.Message{
				{
					Role: "user",
					Content: fmt.Sprintf("缺陷标题：%s\n入口：%s\n初步复测判定：%s\n重放摘要：%s\n请用一句简短中文总结复测结论与建议。",
						target.Title, target.EntryPoint, newStatus, allBlockedText),
				},
			},
			Temperature: 0.1,
			MaxTokens:   256,
		})
		cancel()
		if llmErr == nil && strings.TrimSpace(resp.Content) != "" {
			summary = allBlockedText + " | AI复测结论：" + strings.TrimSpace(resp.Content)
		}
	}

	now := time.Now().UTC()
	prevStatus := target.RetestStatus

	r.mu.Lock()
	if targetIdx >= 0 && targetIdx < len(r.findings) {
		r.findings[targetIdx].RetestStatus = newStatus
		r.findings[targetIdx].RetestNote = summary
		r.findings[targetIdx].RetestedAt = &now
		r.task.Score = computeDefenseScore(r.findings)
	}
	r.mu.Unlock()

	if r.manager.store != nil {
		if err := r.manager.store.UpdateCentralFindingStatus(ctx, findingID, taskSnap.ID, newStatus, summary, "retester"); err != nil && !errors.Is(err, db.ErrNotFound) {
			log.Printf("store: UpdateCentralFindingStatus(%s) failed: %v", findingID, err)
		}
	}
	if _, isPG := r.manager.store.(*db.PostgresStore); !isPG && r.manager.graphStore != nil {
		_ = r.manager.graphStore.UpdateFindingRetestStatus(ctx, findingID, newStatus)
	}
	r.appendAgentTrace(
		agent.RoleRetester,
		fmt.Sprintf("finding_%s_%d", findingID, now.UnixNano()),
		"",
		"result",
		"retest_finding",
		newStatus == "still_vulnerable",
		fmt.Sprintf(`{"finding_id":%q,"evidence_count":%d}`, findingID, len(newEvidence)),
		fmt.Sprintf("缺陷 %s 复测：%s -> %s（%s）", findingID, prevStatus, newStatus, summary),
		summary,
	)
	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskSnap.ID,
		Type:      EventGraphUpdated,
		Actor:     "engine",
		Message:   fmt.Sprintf("缺陷 %s 复测完成：%s -> %s", findingID, prevStatus, newStatus),
		Data:      map[string]any{"finding_id": findingID, "retest_status": newStatus, "summary": summary},
		Timestamp: now,
	})

	return RetestResult{
		FindingID:      findingID,
		PreviousStatus: prevStatus,
		NewStatus:      newStatus,
		Summary:        summary,
		EvidenceIDs:    newEvidence,
		CheckedAt:      now,
	}, nil
}

// --- Helpers & Digest Builders ---

func (r *TaskRunner) finishTask(status TaskStatus, terminalReason, errMsg, message string) {
	now := time.Now().UTC()
	var summary string
	if status == TaskStatusCompleted {
		summary = r.buildWrapupSummary(terminalReason)
	}

	r.mu.Lock()
	if r.task.Status == TaskStatusStopped || r.task.Status == TaskStatusCompleted {
		r.mu.Unlock()
		return
	}
	r.task.Status = status
	r.task.TerminalReason = terminalReason
	r.task.Error = errMsg
	if summary != "" {
		r.task.WrapupSummary = summary
	}
	r.task.FinishedAt = &now
	r.settleTerminalStateLocked(now)
	if r.guard != nil {
		r.task.RequestsUsed = r.guard.Used()
	}
	r.task.Score = computeDefenseScore(r.findings)
	deadlineCancel := r.deadlineCancel
	plannerCancel := r.plannerCancel
	workerCancel := r.workerCancel
	taskID := r.task.ID
	taskSnapFinish := r.task
	r.mu.Unlock()

	r.cancelAllPendingApprovals("任务已结束，系统自动关闭挂起审批")
	r.persistTerminalRun(taskSnapFinish, now)

	if deadlineCancel != nil {
		deadlineCancel()
	}
	if plannerCancel != nil {
		plannerCancel()
	}
	if workerCancel != nil {
		workerCancel()
	}

	bcLevel := "success"
	if status == TaskStatusFailed {
		bcLevel = "critical"
	}
	bcDetail := summary
	if bcDetail == "" {
		bcDetail = message
	}
	r.emitBroadcast(bcLevel, "lifecycle", message, bcDetail, "engine")

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventTaskStatus,
		Actor:     "engine",
		Message:   message,
		Data:      map[string]any{"status": status, "error": errMsg, "terminal_reason": terminalReason},
		Timestamp: now,
	})
}

// settleTerminalStateLocked cleans up all in-memory transient task artifacts
// whenever a task reaches any terminal status (completed / stopped / failed).
// Must be called with r.mu held.
func (r *TaskRunner) settleTerminalStateLocked(now time.Time) {
	// 1. Settle any leftover in-flight intent nodes so finished tasks never retain zombie "running" edges.
	for i := range r.nodes {
		if r.nodes[i].NodeType == NodeTypeIntent &&
			(r.nodes[i].Status == "running" || r.nodes[i].Status == "in_progress" || r.nodes[i].Status == "queued") {
			r.nodes[i].Status = "cancelled"
		}
	}

	// 2. Settle unfinished Planner todos (pending / in_progress -> skipped) so no stale active items remain.
	for i := range r.task.TodoList {
		st := strings.ToLower(strings.TrimSpace(r.task.TodoList[i].Status))
		if st == "pending" || st == "in_progress" || st == "" {
			r.task.TodoList[i].Status = "skipped"
			if strings.TrimSpace(r.task.TodoList[i].Notes) == "" {
				r.task.TodoList[i].Notes = "任务已结束，未执行项自动收口"
			} else if !strings.Contains(r.task.TodoList[i].Notes, "自动收口") {
				r.task.TodoList[i].Notes += "（任务已结束，自动收口）"
			}
			r.task.TodoList[i].UpdatedAt = now
		}
	}

	// 3. Clear active worker handles and counters.
	for k := range r.activeWorks {
		delete(r.activeWorks, k)
	}
	r.activeWorkers = 0

	// 4. Settle any leftover pending approval records mirrored on the runner.
	for i := range r.approvals {
		if r.approvals[i].Status == "pending" {
			r.approvals[i].Status = "rejected"
			r.approvals[i].DecisionBy = "engine"
			r.approvals[i].DecisionNote = "任务已结束，系统自动关闭挂起审批"
			t := now
			r.approvals[i].DecidedAt = &t
		}
	}
}

// persistTerminalRun writes the final assessment run & target summary to the store
// and triggers a persisted state snapshot so terminal state survives restarts.
func (r *TaskRunner) persistTerminalRun(taskSnap Task, now time.Time) {
	if r == nil || r.manager == nil {
		return
	}
	if r.manager.store != nil {
		fCtx, fCancel := context.WithTimeout(context.Background(), 5*time.Second)
		startedAt := taskSnap.CreatedAt
		if taskSnap.StartedAt != nil && !taskSnap.StartedAt.IsZero() {
			startedAt = *taskSnap.StartedAt
		}
		_, _ = r.manager.store.UpsertAssessmentRun(fCtx, db.AssessmentRunRecord{
			ID:           taskSnap.ID,
			ProjectID:    nonEmptyStr(taskSnap.ProjectID, defaultGlobalProjectID),
			Status:       string(taskSnap.Status),
			Score:        taskSnap.Score,
			RequestsUsed: taskSnap.RequestsUsed,
			StartedAt:    startedAt,
			FinishedAt:   &now,
		})
		if md := taskSnap.MainDomain; md != "" {
			tid := taskSnap.TargetID
			if tid == "" {
				tid = db.DeterministicTargetID(md)
			}
			_, host := db.ExtractMainDomain(taskSnap.TargetURL)
			_, _, _ = r.manager.store.UpsertTarget(fCtx, db.TargetRecord{
				ID:          tid,
				MainDomain:  md,
				Company:     taskSnap.Company,
				Hosts:       collectHostsForMainDomain(md, host, taskSnap.AllowedHosts),
				LastSeenAt:  now,
				LastTaskID:  taskSnap.ID,
				LastScore:   taskSnap.Score,
				LastSummary: taskSnap.WrapupSummary,
			})
		}
		fCancel()
	}
	if r.manager.persistenceEnabled() {
		go func() {
			_ = r.manager.SavePersistedState()
		}()
	}
}

func (r *TaskRunner) syncRequestsUsed() {
	r.mu.Lock()
	if r.guard != nil {
		r.task.RequestsUsed = r.guard.Used()
	}
	r.mu.Unlock()
}

func (r *TaskRunner) isDoneByState() bool {
	r.mu.RLock()
	allProven := r.allGoalsProvenLocked()
	active := r.activeWorkers
	taskID := r.task.ID
	r.mu.RUnlock()
	return allProven && active == 0 && r.frontier.QueuedCount(context.Background(), taskID) == 0
}

func (r *TaskRunner) allGoalsProvenLocked() bool {
	if len(r.task.Goals) == 0 {
		if len(r.goalProven) == 0 {
			return false
		}
		for _, proven := range r.goalProven {
			if !proven {
				return false
			}
		}
		return true
	}

	hasSubGoals := false
	allSubProven := true
	hasPrimary := false
	primaryProven := false
	for _, g := range r.task.Goals {
		if g.Status == "cancelled" {
			continue
		}
		proven := r.goalProven[g.ID] || g.Status == "proven"
		if g.IsPrimary {
			hasPrimary = true
			if proven {
				primaryProven = true
			}
			continue
		}
		hasSubGoals = true
		if !proven {
			allSubProven = false
		}
	}
	if hasSubGoals {
		return allSubProven
	}
	return hasPrimary && primaryProven
}

func (r *TaskRunner) pendingSubGoalIDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0)
	for _, g := range r.task.Goals {
		if g.IsPrimary || g.Status == "cancelled" {
			continue
		}
		if r.goalProven[g.ID] || g.Status == "proven" {
			continue
		}
		out = append(out, g.ID)
	}
	return out
}

func (r *TaskRunner) formatPlannerWakeupReasons(triggers []TriggerEvent) (string, string) {
	if len(triggers) == 0 {
		return "", ""
	}
	var lines []string
	var shortTags []string
	seen := make(map[string]struct{}, len(triggers))
	seenShort := make(map[string]struct{}, len(triggers))

	addShort := func(tag string) {
		if tag == "" {
			return
		}
		if _, ok := seenShort[tag]; !ok {
			seenShort[tag] = struct{}{}
			shortTags = append(shortTags, tag)
		}
	}

	for _, tr := range triggers {
		detail := strings.TrimSpace(truncateSnippet(tr.Detail, 160))
		dedupKey := tr.Kind + "|" + tr.IntentID + "|" + detail
		if tr.Kind == TriggerPeriodicCheck || tr.Kind == TriggerInit {
			dedupKey = tr.Kind
		}
		if _, ok := seen[dedupKey]; ok {
			continue
		}
		seen[dedupKey] = struct{}{}

		switch tr.Kind {
		case TriggerInit:
			lines = append(lines, "- [init] 首次规划：拆解 TodoList 并派发首批意图")
			addShort("首次规划")
		case TriggerIntentDone:
			summary := detail
			if tr.IntentID != "" && r.frontier != nil {
				if it, ok := r.frontier.GetIntent(context.Background(), tr.IntentID); ok && strings.TrimSpace(it.Summary) != "" {
					summary = truncateSnippet(it.Summary, 160)
				}
			}
			if summary != "" {
				lines = append(lines, fmt.Sprintf("- [intent_done] 意图 `%s` 已完成（%s）：优先评估新事实并推进下一步", tr.IntentID, summary))
			} else {
				lines = append(lines, fmt.Sprintf("- [intent_done] 意图 `%s` 已完成：优先评估新事实并推进下一步", tr.IntentID))
			}
			addShort("意图完成(" + tr.IntentID + ")")
		case TriggerFinding:
			if detail != "" {
				lines = append(lines, fmt.Sprintf("- [finding] 刚确认新短板（%s）：评估是否可组合打穿顶层目标或转向未测入口", detail))
			} else {
				lines = append(lines, "- [finding] 刚确认新短板：评估是否可组合打穿顶层目标或转向未测入口")
			}
			addShort("新短板")
		case TriggerAsset:
			if detail != "" {
				lines = append(lines, fmt.Sprintf("- [asset] 刚发现新资产（%s）：决定是否纳入覆盖", detail))
			} else {
				lines = append(lines, "- [asset] 刚发现新资产：决定是否纳入覆盖")
			}
			addShort("新资产")
		case TriggerHumanHint, TriggerGoalAdded, TriggerGoalEdited, TriggerGoalDeleted, TriggerConstraintChanged:
			if detail != "" {
				lines = append(lines, fmt.Sprintf("- [%s] 操作员刚更新目标/红线/提示（%s）：优先按最新人工要求重规划，必要时对跑偏 Worker 调 `steer_work`/`kill_work`", tr.Kind, detail))
			} else {
				lines = append(lines, fmt.Sprintf("- [%s] 操作员刚更新目标/红线/提示：优先按最新人工要求重规划，必要时对跑偏 Worker 调 `steer_work`/`kill_work`", tr.Kind))
			}
			addShort("人工指令更新")
		case TriggerPeriodicCheck:
			lines = append(lines, "- [periodic_check] 定时巡检唤醒：优先调 `list_active_works` 检查是否有卡死/跑偏 Worker，无异常则直接结束本轮、勿重复派发意图")
			addShort("定时巡检")
		default:
			if detail != "" {
				lines = append(lines, fmt.Sprintf("- [%s] %s", tr.Kind, detail))
			} else {
				lines = append(lines, fmt.Sprintf("- [%s]", tr.Kind))
			}
			addShort(tr.Kind)
		}
	}

	if len(lines) == 0 {
		return "", ""
	}
	var b strings.Builder
	b.WriteString("【本次唤醒原因（请优先关注以下变化，避免重扫全图）】\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return b.String(), strings.Join(shortTags, " / ")
}

func (r *TaskRunner) buildDualGraphDigest(triggers []TriggerEvent) string {
	return r.buildDualGraphDigestWithRound(context.Background(), 0, triggers)
}

func (r *TaskRunner) buildDualGraphDigestWithRound(ctx context.Context, round int, triggers []TriggerEvent) string {
	activeWorks := r.listActiveWorksSnapshot()
	wakeupHeader, _ := r.formatPlannerWakeupReasons(triggers)

	// Inject bounded historical target context on Round 1 or TriggerInit only.
	shouldInjectTargetHistory := round == 1
	if !shouldInjectTargetHistory {
		for _, tr := range triggers {
			if tr.Kind == TriggerInit {
				shouldInjectTargetHistory = true
				break
			}
		}
	}
	var targetHistorySection string
	if shouldInjectTargetHistory && r.manager != nil {
		r.mu.RLock()
		mainDomain := r.task.MainDomain
		targetURL := r.task.TargetURL
		taskID := r.task.ID
		r.mu.RUnlock()
		if mainDomain == "" {
			mainDomain, _ = db.ExtractMainDomain(targetURL)
		}
		if mainDomain != "" {
			hctx := r.manager.BuildTargetHistoryContext(ctx, mainDomain, taskID, defaultTopOpenFindings)
			targetHistorySection = FormatPlannerTargetContextDigest(hctx)
		}
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	var b strings.Builder
	if wakeupHeader != "" {
		b.WriteString(wakeupHeader)
	}
	if targetHistorySection != "" {
		b.WriteString(targetHistorySection)
	}
	fmt.Fprintf(&b, "目标 URL: %s\n", r.task.TargetURL)
	if r.task.PrimaryObjective != "" {
		fmt.Fprintf(&b, "核心红队主目标 (Primary Objective): %s\n", r.task.PrimaryObjective)
	}
	if r.task.Note != "" {
		fmt.Fprintf(&b, "用户备注/线索: %s\n", r.task.Note)
	}
	used := 0
	if r.guard != nil {
		used = r.guard.Used()
	}
	queued := r.frontier.QueuedCount(context.Background(), r.task.ID)
	budgetLabel := "不限"
	if r.task.MaxRequests > 0 {
		budgetLabel = fmt.Sprintf("%d", r.task.MaxRequests)
	}
	fmt.Fprintf(&b, "已发请求: %d / %s，活跃 Worker: %d，队列中 Intent: %d\n\n", used, budgetLabel, r.activeWorkers, queued)

	if len(triggers) > 0 {
		b.WriteString("## 本轮唤醒触发事件 (Wake-up Triggers)\n")
		for _, tr := range triggers {
			fmt.Fprintf(&b, "- [%s]", tr.Kind)
			if tr.IntentID != "" {
				fmt.Fprintf(&b, " intent=%s", tr.IntentID)
			}
			if tr.Detail != "" {
				fmt.Fprintf(&b, " %s", truncateSnippet(tr.Detail, 180))
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}

	if len(activeWorks) > 0 {
		b.WriteString("## 当前在途 Worker (Active Works)\n")
		for _, aw := range activeWorks {
			fmt.Fprintf(&b, "- [%s] %s (%s): 已运行 %.1fs, 第 %d 轮", aw.IntentID, aw.WorkerName, aw.Title, aw.ElapsedSeconds, aw.TurnCount)
			if aw.LastToolCall != "" {
				fmt.Fprintf(&b, ", 最近工具: %s", aw.LastToolCall)
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}

	b.WriteString("## 两级红队测试目标 (Primary Objective & Tactical Sub-Goals)\n")
	for _, g := range r.task.Goals {
		st := g.Status
		if st == "" {
			if r.goalProven[g.ID] {
				st = "proven"
			} else {
				st = "pending"
			}
		} else if r.goalProven[g.ID] {
			st = "proven"
		}
		tier := "SUB-GOAL"
		if g.IsPrimary {
			tier = "PRIMARY"
		}
		fmt.Fprintf(&b, "- [%s] (%s/%s) %s: %s\n", g.ID, tier, st, g.Title, g.Description)
	}

	b.WriteString("\n## 共享 TodoList\n")
	for _, td := range r.task.TodoList {
		fmt.Fprintf(&b, "- [%s] (%s/%s) %s", td.ID, td.Status, td.Priority, td.Title)
		if td.Notes != "" {
			fmt.Fprintf(&b, " — %s", td.Notes)
		}
		b.WriteByte('\n')
	}

	b.WriteString("\n## 已发现资产 (Asset Graph)\n")
	if len(r.assetOrder) == 0 {
		b.WriteString("- 暂无（请先派发注册面测绘 Intent，使用 fetch_page_and_js 发现动态入口）\n")
	} else {
		for _, id := range r.assetOrder {
			a := r.assetNodes[id]
			fmt.Fprintf(&b, "- [%s] %s: %s\n", a.ID, a.NodeType, a.Name)
		}
	}

	activeDigests, coveredByDigest := ComputeDigestCoverage(r.nodes, r.edges)
	hotSet := ComputeHotSet(r.nodes, r.edges)

	b.WriteString("\n## 近期事实与发现 (Facts & Findings)\n")
	factCount := 0
	for _, n := range r.nodes {
		if n.NodeType == NodeTypeFact || n.NodeType == NodeTypeFinding {
			// Omit raw cold nodes already covered by an active digest; always show hot nodes.
			if !hotSet[n.ID] {
				if _, covered := coveredByDigest[n.ID]; covered {
					continue
				}
			}
			fmt.Fprintf(&b, "- [%s] (%s) %s: %s\n", n.ID, n.NodeType, n.Label, truncateSnippet(n.Summary, 200))
			factCount++
		}
	}
	if factCount == 0 {
		b.WriteString("- 暂无\n")
	}

	if len(activeDigests) > 0 {
		b.WriteString("\n## 已折叠历史摘要 (Folded Graph Digests，可按需调用 expand_digest 展开)\n")
		for _, d := range activeDigests {
			memberCount := len(metaStringSlice(d.Metadata, "member_ids"))
			fmt.Fprintf(&b, "- [%s] (%d 个冷节点) %s\n", d.ID, memberCount, truncateSnippet(d.Summary, 260))
		}
	}

	if len(r.task.Constraints) > 0 {
		b.WriteString("\n## 安全与运行约束 (Constraints)\n")
		for _, c := range r.task.Constraints {
			fmt.Fprintf(&b, "- %s\n", formatConstraintLine(c))
		}
	}

	if len(r.task.HumanHints) > 0 {
		b.WriteString("\n## 人工提示 (Human Hints)\n")
		for _, h := range r.task.HumanHints {
			fmt.Fprintf(&b, "- %s\n", h)
		}
	}

	return b.String()
}

func (r *TaskRunner) buildWorkerPromptFallback(intent *Intent) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var b strings.Builder
	fmt.Fprintf(&b, "目标 URL: %s\n", r.task.TargetURL)
	fmt.Fprintf(&b, "当前探索意图 [%s]: %s\n", intent.ID, intent.Title)
	fmt.Fprintf(&b, "执行指令: %s\n", intent.Instruction)
	if intent.TargetHint != "" {
		fmt.Fprintf(&b, "目标提示: %s\n", intent.TargetHint)
	}
	b.WriteString("\n安全约束:\n")
	for _, c := range r.task.Constraints {
		fmt.Fprintf(&b, "- %s\n", formatConstraintLine(c))
	}
	return b.String()
}

func (r *TaskRunner) snapshotTask() Task {
	r.mu.RLock()
	defer r.mu.RUnlock()

	cp := r.task
	cp.TemplateIDs = slices.Clone(r.task.TemplateIDs)
	cp.AllowedHosts = slices.Clone(r.task.AllowedHosts)
	cp.AllowedPaths = slices.Clone(r.task.AllowedPaths)
	cp.LLMChain = slices.Clone(r.task.LLMChain)
	cp.Goals = slices.Clone(r.task.Goals)
	cp.Constraints = slices.Clone(r.task.Constraints)
	cp.TodoList = slices.Clone(r.task.TodoList)
	cp.HumanHints = slices.Clone(r.task.HumanHints)
	cp.Broadcasts = slices.Clone(r.broadcasts)
	if r.task.StartedAt != nil {
		t := *r.task.StartedAt
		cp.StartedAt = &t
	}
	if r.task.DeadlineAt != nil {
		t := *r.task.DeadlineAt
		cp.DeadlineAt = &t
	}
	if r.task.FinishedAt != nil {
		t := *r.task.FinishedAt
		cp.FinishedAt = &t
	}
	if r.guard != nil {
		cp.RequestsUsed = r.guard.Used()
	}
	return cp
}

func (r *TaskRunner) snapshotBroadcasts() []BroadcastItem {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.broadcasts) == 0 {
		return make([]BroadcastItem, 0)
	}
	return slices.Clone(r.broadcasts)
}

func (r *TaskRunner) snapshotGraph() TaskGraph {
	r.mu.RLock()
	defer r.mu.RUnlock()

	nodes := make([]ExplorationNode, len(r.nodes))
	for i, n := range r.nodes {
		cp := n
		cp.Metadata = maps.Clone(n.Metadata)
		nodes[i] = cp
	}
	assets := make([]graph.AssetNode, 0, len(r.assetOrder))
	for _, id := range r.assetOrder {
		a := r.assetNodes[id]
		a.Metadata = maps.Clone(a.Metadata)
		assets = append(assets, a)
	}
	return TaskGraph{
		TaskID:  r.task.ID,
		Nodes:   nodes,
		Edges:   slices.Clone(r.edges),
		Anchors: slices.Clone(r.anchors),
		Assets: graph.AssetGraph{
			ProjectID: r.task.ProjectID,
			Nodes:     assets,
			Edges:     slices.Clone(r.assetEdges),
		},
	}
}

func (r *TaskRunner) appendActivity(evt ActivityEvent) {
	r.mu.Lock()
	r.activities = append(r.activities, evt)
	if len(r.activities) > 500 {
		r.activities = r.activities[len(r.activities)-500:]
	}
	r.mu.Unlock()
}

func (r *TaskRunner) snapshotIntents() []Intent {
	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()
	return r.frontier.ListIntents(context.Background(), taskID)
}

func (r *TaskRunner) snapshotActivities() []ActivityEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]ActivityEvent, len(r.activities))
	for i, evt := range r.activities {
		cp := evt
		cp.Data = maps.Clone(evt.Data)
		out[i] = cp
	}
	return out
}

func (r *TaskRunner) snapshotFindings() []Finding {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]Finding, len(r.findings))
	for i, f := range r.findings {
		cp := f
		cp.EvidenceIDs = slices.Clone(f.EvidenceIDs)
		if f.RetestedAt != nil {
			t := *f.RetestedAt
			cp.RetestedAt = &t
		}
		out[i] = cp
	}
	return out
}

func computeDefenseScore(findings []Finding) int {
	score := 100
	for _, f := range findings {
		st := db.NormalizeFindingStatus(f.RetestStatus)
		if st == graph.RetestStatusFixed || db.IsExcludedFindingStatus(st) {
			continue
		}
		switch strings.ToLower(f.Severity) {
		case graph.SeverityCritical:
			score -= 30
		case graph.SeverityHigh:
			score -= 20
		case graph.SeverityMedium:
			score -= 10
		case graph.SeverityLow:
			score -= 5
		}
	}
	if score < 0 {
		return 0
	}
	return score
}

func priorityRank(p string) int {
	switch strings.ToLower(p) {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 2
	}
}

func resolveRetestURL(targetURL, entryPoint string) string {
	ep := strings.TrimSpace(entryPoint)
	if strings.HasPrefix(ep, "http://") || strings.HasPrefix(ep, "https://") {
		return ep
	}
	base, err := url.Parse(targetURL)
	if err != nil || ep == "" {
		return targetURL
	}
	ref, err := url.Parse(ep)
	if err != nil {
		return targetURL
	}
	return base.ResolveReference(ref).String()
}

func truncateSnippet(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}

// firstLineRunes returns a single-line, UTF-8 rune-safe preview for trace summaries.
func firstLineRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if before, _, found := strings.Cut(s, "\n"); found {
		s = strings.TrimRight(before, "\r")
	}
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

// boundUTF8Bytes truncates s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func boundUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "\n…(truncated)"
}

func mustJSONString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func nonEmptyPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return "/"
	}
	return p
}

func nonEmptyWorker(w string) string {
	if strings.TrimSpace(w) == "" {
		return "engine"
	}
	return w
}

func isHTTPMethod(s string) bool {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

const plannerSystemPrompt = agent.DefaultPlannerSystemPrompt

const workerSystemPrompt = `你是 GatePilot 注册防线自主红队测试引擎的 Worker（执行代理）。
你必须通过提供的工具完成当前探索意图：
1. 先调用 fetch_page_and_js 抓取页面和同源 JS，动态发现注册/发码/校验端点与风控线索，严禁凭空猜测固定路径。
2. 使用 http_probe 发送受护栏和流量染色保护的 HTTP 探测请求，严格记录每次请求返回的 traffic_id。
3. 发现入口、接口、认证方式或风控控件后，立即调用 record_asset 写入资产图谱。
4. 记录事实时遵循「按主题归并、高信噪比」原则：不要每发一次 http_probe 或遇到单次 404/超时就零散调用 record_fact；应将同一入口或同一验证主题的多步观测汇总后（传入清晰的 topic，如「注册入口测绘」「短信频控机制」）写入一条结构化 Fact，已通过 record_finding 记录的确认短板无需再重复写同义 Fact。
5. 确认存在真实注册防线缺陷时，调用 record_finding 并附上 traffic_id 列表与可落地修复建议。
6. 如有需要，可调用 search_worker_traces 查看同任务其他 Worker 的近期操作。`
