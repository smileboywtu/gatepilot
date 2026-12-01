package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/mcp"
)

const persistedStateKey = "engine_state_v1"

type persistedLLMProfile struct {
	agent.LLMProfile
	RawAPIKey string `json:"api_key,omitempty"`
}

type persistedSettings struct {
	SystemSettings
	WebSearchAPIKey string `json:"web_search_api_key,omitempty"`
}

type persistedTask struct {
	Task        Task              `json:"task"`
	Todos       []TodoItem        `json:"todos,omitempty"`
	Findings    []Finding         `json:"findings,omitempty"`
	Nodes       []ExplorationNode `json:"nodes,omitempty"`
	Edges       []ExplorationEdge `json:"edges,omitempty"`
	Anchors     []Anchor          `json:"anchors,omitempty"`
	Broadcasts  []BroadcastItem   `json:"broadcasts,omitempty"`
	ChatHistory []ChatMessage     `json:"chat_history,omitempty"`
	Approvals   []ApprovalRecord  `json:"approvals,omitempty"`
	Activities  []ActivityEvent   `json:"activities,omitempty"`
}

type persistedState struct {
	Version          int                   `json:"version"`
	SavedAt          time.Time             `json:"saved_at"`
	LLMProfiles      []persistedLLMProfile  `json:"llm_profiles,omitempty"`
	LLMRouting       agent.LLMRouting       `json:"llm_routing"`
	LLMUsage         agent.LLMUsageSnapshot `json:"llm_usage"`
	Settings         persistedSettings      `json:"settings"`
	InterceptConfig  InterceptConfig       `json:"intercept_config"`
	Agents           []agent.AgentSpec     `json:"agents,omitempty"`
	KnownTools       []string              `json:"known_tools,omitempty"`
	Skills           []agent.SkillSpec     `json:"skills,omitempty"`
	MCPServers       []mcp.ServerConfig    `json:"mcp_servers,omitempty"`
	Tasks            []persistedTask       `json:"tasks,omitempty"`
	GlobalBroadcasts []BroadcastItem       `json:"global_broadcasts,omitempty"`
	AssetNodes       []graph.AssetNode     `json:"asset_nodes,omitempty"`
	AssetEdges       []graph.AssetEdge     `json:"asset_edges,omitempty"`
}

// SavePersistedState captures a consistent snapshot of all Manager state and writes it
// to PostgreSQL (when configured) and/or <DataDir>/state.json (atomic write, 0600).
func (m *Manager) SavePersistedState() error {
	if !m.persistenceEnabled() {
		return nil
	}
	raw, err := m.marshalPersistedState()
	if err != nil {
		return err
	}

	m.persistMu.Lock()
	defer m.persistMu.Unlock()

	if bytes.Equal(raw, m.lastSavedBytes) {
		return nil
	}

	var firstErr error
	if m.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := m.store.SaveState(ctx, persistedStateKey, raw); err != nil {
			firstErr = err
		}
		cancel()
	}

	if m.dataDir != "" {
		if err := writeFileAtomic(filepath.Join(m.dataDir, "state.json"), raw, 0o600); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if firstErr == nil {
		m.lastSavedBytes = raw
	}
	return firstErr
}

func (m *Manager) persistenceEnabled() bool {
	if m.dataDir != "" {
		return true
	}
	if _, ok := m.store.(*db.PostgresStore); ok {
		return true
	}
	return false
}

func (m *Manager) startAutoPersist() {
	if !m.persistenceEnabled() {
		return
	}
	m.persistStop = make(chan struct{})
	m.persistDone = make(chan struct{})
	go func() {
		defer close(m.persistDone)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-m.persistStop:
				return
			case <-ticker.C:
				if err := m.SavePersistedState(); err != nil {
					log.Printf("persistence: auto-save failed: %v", err)
				}
			}
		}
	}()
}

// Close stops background persistence and performs a final synchronous flush of all state.
func (m *Manager) Close() {
	if m.persistStop != nil {
		m.persistCloseOnce.Do(func() {
			close(m.persistStop)
		})
		if m.persistDone != nil {
			<-m.persistDone
		}
	}
	if m.browserManager != nil {
		m.browserManager.Close()
	}
	if err := m.SavePersistedState(); err != nil {
		log.Printf("persistence: final save failed: %v", err)
	}
}

func (m *Manager) marshalPersistedState() ([]byte, error) {
	profiles := m.llmPool.ListProfiles()
	pProfiles := make([]persistedLLMProfile, 0, len(profiles))
	for _, p := range profiles {
		pProfiles = append(pProfiles, persistedLLMProfile{
			LLMProfile: p,
			RawAPIKey:  p.APIKey,
		})
	}

	settings := m.GetSettings()
	pSettings := persistedSettings{
		SystemSettings:  settings,
		WebSearchAPIKey: settings.WebSearch.APIKey,
	}

	m.mu.RLock()
	order := slices.Clone(m.taskOrder)
	runners := make([]*TaskRunner, 0, len(order))
	for _, id := range order {
		if r, ok := m.tasks[id]; ok {
			runners = append(runners, r)
		}
	}
	globalBC := slices.Clone(m.broadcasts)
	m.mu.RUnlock()

	pTasks := make([]persistedTask, 0, len(runners))
	for _, r := range runners {
		tCopy := r.snapshotTask()
		r.mu.RLock()
		pt := persistedTask{
			Task:       tCopy,
			Findings:   slices.Clone(r.findings),
			Nodes:      slices.Clone(r.nodes),
			Edges:      slices.Clone(r.edges),
			Anchors:    slices.Clone(r.anchors),
			Broadcasts: slices.Clone(r.broadcasts),
			Activities: slices.Clone(r.activities),
		}
		r.mu.RUnlock()

		r.chatMu.RLock()
		pt.ChatHistory = slices.Clone(r.chatHistory)
		r.chatMu.RUnlock()

		r.approvalMu.RLock()
		pt.Approvals = slices.Clone(r.approvals)
		r.approvalMu.RUnlock()

		pTasks = append(pTasks, pt)
	}

	var assetNodes []graph.AssetNode
	var assetEdges []graph.AssetEdge
	if m.graphStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if ag, err := m.graphStore.GetAssetGraph(ctx, ""); err == nil {
			assetNodes = ag.Nodes
			assetEdges = ag.Edges
		}
		cancel()
	}

	listedTools := m.tools.ListTools()
	knownTools := make([]string, 0, len(listedTools))
	for _, t := range listedTools {
		knownTools = append(knownTools, t.Name)
	}

	state := persistedState{
		Version:          1,
		SavedAt:          time.Now().UTC(),
		LLMProfiles:      pProfiles,
		LLMRouting:       m.llmPool.GetRouting(),
		LLMUsage:         m.llmPool.GetUsage(),
		Settings:         pSettings,
		InterceptConfig:  m.GetInterceptConfig(),
		Agents:           m.agents.ListAgents(),
		KnownTools:       knownTools,
		Skills:           m.skills.ListSkills(),
		MCPServers:       m.mcpManager.ListServers(),
		Tasks:            pTasks,
		GlobalBroadcasts: globalBC,
		AssetNodes:       assetNodes,
		AssetEdges:       assetEdges,
	}

	return json.Marshal(state)
}

func (m *Manager) loadPersistedState() {
	if !m.persistenceEnabled() {
		return
	}

	var raw []byte
	var source string

	// 1. Prefer PostgreSQL state when connected.
	if _, ok := m.store.(*db.PostgresStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		data, err := m.store.LoadState(ctx, persistedStateKey)
		cancel()
		if err == nil && len(data) > 0 {
			raw = data
			source = "postgresql"
		} else if err != nil && !errors.Is(err, db.ErrNotFound) {
			log.Printf("persistence: load from postgres failed: %v", err)
		}
	}

	// 2. Fallback to <DataDir>/state.json.
	if len(raw) == 0 && m.dataDir != "" {
		path := filepath.Join(m.dataDir, "state.json")
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			raw = data
			source = path
		}
	}

	if len(raw) == 0 {
		return
	}

	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		log.Printf("persistence: unmarshal state from %s failed: %v", source, err)
		return
	}

	// Restore settings first (so NoProxy is applied to LLMPool).
	if st.Settings.DefaultWorkerConcurrency > 0 || st.Settings.WrapupGraceSeconds > 0 || st.Settings.RequestProxyURL != "" || st.Settings.WebSearch.Provider != "" {
		s := st.Settings.SystemSettings
		if st.Settings.WebSearchAPIKey != "" {
			s.WebSearch.APIKey = st.Settings.WebSearchAPIKey
		}
		m.SetSettings(s)
	}

	// Restore intercept config.
	if len(st.InterceptConfig.BuiltinRules) > 0 || len(st.InterceptConfig.CustomRules) > 0 || st.InterceptConfig.DefaultMode != "" {
		m.SetInterceptConfig(st.InterceptConfig)
	}

	// Restore LLM profiles & routing.
	for _, pp := range st.LLMProfiles {
		prof := pp.LLMProfile
		if pp.RawAPIKey != "" {
			prof.APIKey = pp.RawAPIKey
		}
		_, _ = m.llmPool.UpsertProfile(prof)
	}
	if len(st.LLMRouting.DefaultChain) > 0 || st.LLMRouting.ActiveProfileID != "" ||
		st.LLMRouting.PlannerProfileID != "" || st.LLMRouting.WorkerProfileID != "" || st.LLMRouting.RetesterProfileID != "" {
		m.llmPool.SetRouting(st.LLMRouting)
	}
	if st.LLMUsage.Total.Requests > 0 || st.LLMUsage.Total.TotalTokens > 0 || len(st.LLMUsage.ByModel) > 0 {
		m.llmPool.RestoreUsage(st.LLMUsage)
	}

	// Restore Agents (preserving any newly introduced built-in tools that did not exist in the old snapshot).
	knownPersistedTools := make(map[string]struct{}, len(st.KnownTools))
	for _, name := range st.KnownTools {
		knownPersistedTools[strings.TrimSpace(name)] = struct{}{}
	}
	for _, ag := range st.Agents {
		toolsCopy := slices.Clone(ag.EnabledTools)
		if seeded, ok := m.agents.GetAgent(ag.ID); ok && len(toolsCopy) > 0 {
			for _, stTool := range seeded.EnabledTools {
				if _, existedBefore := knownPersistedTools[stTool]; !existedBefore && !slices.Contains(toolsCopy, stTool) {
					toolsCopy = append(toolsCopy, stTool)
				}
			}
		}
		patch := agent.AgentUpdatePatch{
			Name:         &ag.Name,
			Description:  &ag.Description,
			SystemPrompt: &ag.SystemPrompt,
			LLMProfileID: &ag.LLMProfileID,
			MaxTurns:     &ag.MaxTurns,
			EnabledTools: &toolsCopy,
		}
		if ag.EnabledMCPServers != nil {
			mcpCopy := slices.Clone(ag.EnabledMCPServers)
			patch.EnabledMCPServers = &mcpCopy
		}
		if ag.EnabledSkills != nil {
			skillsCopy := slices.Clone(ag.EnabledSkills)
			patch.EnabledSkills = &skillsCopy
		}
		m.agents.UpdateAgent(ag.ID, patch)
	}

	// Restore Skills.
	for _, sk := range st.Skills {
		if _, ok := m.skills.GetSkill(sk.ID); ok {
			_, _ = m.skills.UpdateSkill(sk.ID, sk)
		} else {
			_, _ = m.skills.CreateSkill(sk)
		}
	}

	// Restore MCP servers.
	for _, srv := range st.MCPServers {
		_, _ = m.mcpManager.UpsertServer(srv)
	}

	// Restore Asset Graph nodes/edges if graphStore is currently empty (e.g., MemGraphStore + DataDir).
	if m.graphStore != nil && (len(st.AssetNodes) > 0 || len(st.AssetEdges) > 0) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		existing, _ := m.graphStore.GetAssetGraph(ctx, "")
		if len(existing.Nodes) == 0 {
			for _, n := range st.AssetNodes {
				_ = m.graphStore.UpsertAssetNode(ctx, n)
			}
			for _, e := range st.AssetEdges {
				_ = m.graphStore.UpsertAssetEdge(ctx, e)
			}
		}
		cancel()
	}

	// Restore Tasks (any task that was running/wrapping_up before restart becomes paused).
	m.mu.Lock()
	m.broadcasts = slices.Clone(st.GlobalBroadcasts)
	for _, pt := range st.Tasks {
		t := pt.Task
		if strings.TrimSpace(t.ID) == "" {
			continue
		}
		if t.Status == TaskStatusRunning || t.Status == TaskStatusWrappingUp {
			t.Status = TaskStatusPaused
			if t.Error == "" {
				t.Error = "服务重启后已自动暂停，可点击继续或重新启动"
			}
		}
		runner := &TaskRunner{
			manager:              m,
			task:                 t,
			frontier:             m.frontierStore,
			findings:             slices.Clone(pt.Findings),
			nodes:                slices.Clone(pt.Nodes),
			edges:                slices.Clone(pt.Edges),
			anchors:              slices.Clone(pt.Anchors),
			broadcasts:           slices.Clone(pt.Broadcasts),
			activities:           slices.Clone(pt.Activities),
			chatHistory:          slices.Clone(pt.ChatHistory),
			approvals:            slices.Clone(pt.Approvals),
			approvedSimilarRules: make(map[string]bool),
			assetNodes:           make(map[string]graph.AssetNode),
			taskTestedAssets:     make(map[string]bool),
			goalProven:           make(map[string]bool),
			activeWorks:          make(map[string]*activeWorkHandle),
			plannerDebounce:      m.plannerDebounce,
			plannerInterval: func() time.Duration {
				if t.PlannerIntervalSeconds >= minPlannerIntervalSeconds {
					return time.Duration(t.PlannerIntervalSeconds) * time.Second
				}
				return m.plannerInterval
			}(),
			triggerIn:            make(chan TriggerEvent, 256),
			plannerTriggers:      make(chan []TriggerEvent, 16),
			frontierWake:         make(chan struct{}, 32),
		}
		for _, g := range t.Goals {
			if strings.EqualFold(g.Status, "proven") {
				runner.goalProven[g.ID] = true
			}
		}
		m.tasks[t.ID] = runner
		m.taskOrder = append(m.taskOrder, t.ID)

		// Dual-write migration: backfill legacy snapshot chat_history into task_conversations
		// (idempotent via ON CONFLICT DO NOTHING), or hydrate from task_conversations if empty.
		if m.store != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if len(pt.ChatHistory) > 0 {
				for _, cm := range pt.ChatHistory {
					if strings.TrimSpace(cm.ID) == "" {
						continue
					}
					tid := strings.TrimSpace(cm.TaskID)
					if tid == "" {
						tid = t.ID
					}
					_ = m.store.SaveConversationMessage(ctx, db.ConversationMessageRecord{
						ID:           cm.ID,
						TaskID:       tid,
						SourceTaskID: tid,
						TargetURL:    t.TargetURL,
						Role:         cm.Role,
						Content:      cm.Content,
						ActionsTaken: slices.Clone(cm.ActionsTaken),
						CreatedAt:    cm.CreatedAt,
					})
				}
			} else if storedMsgs, err := m.store.ListConversationMessages(ctx, db.ConversationQuery{TaskID: t.ID, Limit: 200}); err == nil && len(storedMsgs) > 0 {
				hydrated := make([]ChatMessage, 0, len(storedMsgs))
				for _, sm := range storedMsgs {
					hydrated = append(hydrated, ChatMessage{
						ID:           sm.ID,
						TaskID:       t.ID,
						Role:         sm.Role,
						Content:      sm.Content,
						ActionsTaken: slices.Clone(sm.ActionsTaken),
						CreatedAt:    sm.CreatedAt,
					})
				}
				runner.chatHistory = hydrated
			}
			cancel()
		}
	}

	// Rebuild global approval index (m.approvalRecords / m.approvalOrder) from restored tasks
	// so GET /api/v1/approvals and global interception statistics survive restarts.
	restoredApprovals := make([]ApprovalRecord, 0)
	for _, pt := range st.Tasks {
		for _, rec := range pt.Approvals {
			if strings.TrimSpace(rec.ID) == "" {
				continue
			}
			restoredApprovals = append(restoredApprovals, rec)
		}
	}
	slices.SortFunc(restoredApprovals, func(a, b ApprovalRecord) int {
		if a.CreatedAt.Before(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	m.approvalMu.Lock()
	m.approvalRecords = make(map[string]ApprovalRecord, len(restoredApprovals))
	m.approvalOrder = make([]string, 0, len(restoredApprovals))
	for _, rec := range restoredApprovals {
		if _, exists := m.approvalRecords[rec.ID]; !exists {
			m.approvalOrder = append(m.approvalOrder, rec.ID)
		}
		m.approvalRecords[rec.ID] = rec
	}
	m.approvalMu.Unlock()

	restoredRunners := make([]*TaskRunner, 0, len(m.taskOrder))
	anyTaskHasBreakdown := false
	for _, id := range m.taskOrder {
		if r, ok := m.tasks[id]; ok {
			restoredRunners = append(restoredRunners, r)
			if r.task.LLMPromptTokens > 0 || r.task.LLMCompletionTokens > 0 {
				anyTaskHasBreakdown = true
			}
		}
	}
	// Backfill historical task LLM token usage proportionally by RequestsUsed when upgrading
	// from an older persisted state that only recorded global LLMPool totals.
	if !anyTaskHasBreakdown && st.LLMUsage.Total.TotalTokens > 0 && len(restoredRunners) > 0 {
		var weighted []*TaskRunner
		var weightSum int64
		for _, r := range restoredRunners {
			if r.task.RequestsUsed > 0 {
				weighted = append(weighted, r)
				weightSum += int64(r.task.RequestsUsed)
			}
		}
		if len(weighted) == 0 {
			weighted = restoredRunners[:1]
			weightSum = 1
		}
		var assignedTotal, assignedPrompt, assignedComp, assignedReqs, assignedFailed int64
		for i, r := range weighted {
			w := int64(r.task.RequestsUsed)
			if w <= 0 {
				w = 1
			}
			if i == len(weighted)-1 {
				r.task.LLMTotalTokens = max(0, st.LLMUsage.Total.TotalTokens-assignedTotal)
				r.task.LLMPromptTokens = max(0, st.LLMUsage.Total.PromptTokens-assignedPrompt)
				r.task.LLMCompletionTokens = max(0, st.LLMUsage.Total.CompletionTokens-assignedComp)
				r.task.LLMRequests = max(0, st.LLMUsage.Total.Requests-assignedReqs)
				r.task.LLMFailedRequests = max(0, st.LLMUsage.Total.FailedRequests-assignedFailed)
			} else {
				r.task.LLMTotalTokens = st.LLMUsage.Total.TotalTokens * w / weightSum
				r.task.LLMPromptTokens = st.LLMUsage.Total.PromptTokens * w / weightSum
				r.task.LLMCompletionTokens = st.LLMUsage.Total.CompletionTokens * w / weightSum
				r.task.LLMRequests = st.LLMUsage.Total.Requests * w / weightSum
				r.task.LLMFailedRequests = st.LLMUsage.Total.FailedRequests * w / weightSum
				assignedTotal += r.task.LLMTotalTokens
				assignedPrompt += r.task.LLMPromptTokens
				assignedComp += r.task.LLMCompletionTokens
				assignedReqs += r.task.LLMRequests
				assignedFailed += r.task.LLMFailedRequests
			}
		}
	}
	m.mu.Unlock()

	// Backfill historical daily LLM usage when upgrading from an older persisted snapshot without ByDay.
	hasNonZeroDay := false
	for _, d := range st.LLMUsage.ByDay {
		if d.TotalTokens > 0 || d.Requests > 0 {
			hasNonZeroDay = true
			break
		}
	}
	if !hasNonZeroDay && st.LLMUsage.Total.TotalTokens > 0 {
		byDayMap := make(map[string]*agent.DailyUsageStat)
		var summedTotal int64
		for _, r := range restoredRunners {
			r.mu.RLock()
			t := r.task
			r.mu.RUnlock()
			if t.LLMTotalTokens <= 0 && t.LLMRequests <= 0 {
				continue
			}
			ts := t.CreatedAt
			if t.FinishedAt != nil && !t.FinishedAt.IsZero() {
				ts = *t.FinishedAt
			}
			if ts.IsZero() {
				ts = time.Now()
			}
			dayKey := ts.Local().Format("2006-01-02")
			cur, ok := byDayMap[dayKey]
			if !ok {
				cur = &agent.DailyUsageStat{Date: dayKey}
				byDayMap[dayKey] = cur
			}
			cur.Requests += t.LLMRequests
			cur.FailedRequests += t.LLMFailedRequests
			cur.PromptTokens += t.LLMPromptTokens
			cur.CompletionTokens += t.LLMCompletionTokens
			cur.TotalTokens += t.LLMTotalTokens
			summedTotal += t.LLMTotalTokens
		}
		if summedTotal == 0 {
			todayKey := time.Now().Local().Format("2006-01-02")
			byDayMap[todayKey] = &agent.DailyUsageStat{
				Date:             todayKey,
				Requests:         st.LLMUsage.Total.Requests,
				FailedRequests:   st.LLMUsage.Total.FailedRequests,
				PromptTokens:     st.LLMUsage.Total.PromptTokens,
				CompletionTokens: st.LLMUsage.Total.CompletionTokens,
				TotalTokens:      st.LLMUsage.Total.TotalTokens,
			}
		}
		backfilledDays := make([]agent.DailyUsageStat, 0, len(byDayMap))
		for _, stat := range byDayMap {
			backfilledDays = append(backfilledDays, *stat)
		}
		st.LLMUsage.ByDay = backfilledDays
		m.llmPool.RestoreUsage(st.LLMUsage)
	}

	// Backfill seed assets (company -> domain -> target_url) for restored tasks if missing in graphStore.
	if m.graphStore != nil && len(restoredRunners) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		for _, r := range restoredRunners {
			r.mu.RLock()
			t := r.task
			r.mu.RUnlock()
			if strings.TrimSpace(t.TargetURL) == "" {
				continue
			}
			nodes, edges, _ := graph.BuildThreeTierAssets(graph.HierarchyInput{
				ProjectID: t.ProjectID,
				Company:   t.Company,
				RawURL:    t.TargetURL,
			})
			r.upsertAssetBatch(ctx, nodes, edges)
		}
		cancel()
	}

	m.persistMu.Lock()
	m.lastSavedBytes = raw
	m.persistMu.Unlock()

	log.Printf("persistence: restored state from %s (%d llm profiles, %d tasks)", source, len(st.LLMProfiles), len(st.Tasks))
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
