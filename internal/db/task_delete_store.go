package db

import (
	"context"
	"slices"
	"strings"
	"time"
)

// ConversationMessageRecord is a decoupled MainAgent conversation message stored in task_conversations.
// When a task is deleted with delete_conversations=false, task_id is cleared and detached_at is set
// while source_task_id and content remain intact.
type ConversationMessageRecord struct {
	ID           string     `json:"id"`
	TaskID       string     `json:"task_id,omitempty"`
	SourceTaskID string     `json:"source_task_id"`
	TargetURL    string     `json:"target_url,omitempty"`
	Role         string     `json:"role"`
	Content      string     `json:"content"`
	ActionsTaken []string   `json:"actions_taken,omitempty"`
	DetachedAt   *time.Time `json:"detached_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// ConversationQuery filters persisted conversation messages.
type ConversationQuery struct {
	TaskID       string
	SourceTaskID string
	DetachedOnly bool
	Limit        int
}

// TaskDeleteDBOptions specifies which database-layer entities to delete vs preserve/detach.
type TaskDeleteDBOptions struct {
	DeleteConversations bool `json:"delete_conversations"`
	DeleteTraces        bool `json:"delete_traces"`
	DeleteTraffic       bool `json:"delete_traffic"`
	DeleteFindings      bool `json:"delete_findings"`
	DeleteAssets        bool `json:"delete_assets"`
	PruneOrphanTarget   bool `json:"prune_orphan_target"`
}

// TaskDeletePreviewDBCounts summarizes database-side impact before executing task deletion.
type TaskDeletePreviewDBCounts struct {
	RunExists            bool     `json:"run_exists"`
	ConversationsCount   int64    `json:"conversations_count"`
	TracesCount          int64    `json:"traces_count"`
	TrafficCount         int64    `json:"traffic_count"`
	FindingsCount        int64    `json:"findings_count"`
	ExclusiveAssetIDs    []string `json:"exclusive_asset_ids,omitempty"`
	SharedAssetIDs       []string `json:"shared_asset_ids,omitempty"`
	AffectedTargetIDs    []string `json:"affected_target_ids,omitempty"`
	OrphanCandidateTgtID []string `json:"orphan_candidate_target_ids,omitempty"`
}

// TaskDeleteDBResult summarizes rows affected during transactional task deletion.
type TaskDeleteDBResult struct {
	Existed               bool     `json:"existed"`
	ConversationsDeleted  int64    `json:"conversations_deleted"`
	ConversationsDetached int64    `json:"conversations_detached"`
	TracesDeleted         int64    `json:"traces_deleted"`
	TrafficDeleted        int64    `json:"traffic_deleted"`
	FindingsDeleted       int64    `json:"findings_deleted"`
	FindingsDetached      int64    `json:"findings_detached"`
	AssetsDeleted         int64    `json:"assets_deleted"`
	AssetsDetached        int64    `json:"assets_detached"`
	DeletedAssetIDs       []string `json:"deleted_asset_ids,omitempty"`
	TargetsPruned         int64    `json:"targets_pruned"`
}

// TaskDeleteAuditRecord records an immutable audit log entry for every task deletion attempt.
type TaskDeleteAuditRecord struct {
	ID             string         `json:"id"`
	TaskID         string         `json:"task_id"`
	TargetURL      string         `json:"target_url,omitempty"`
	MainDomain     string         `json:"main_domain,omitempty"`
	PreviousStatus string         `json:"previous_status,omitempty"`
	Options        map[string]any `json:"options,omitempty"`
	Counts         map[string]any `json:"counts,omitempty"`
	Warnings       []string       `json:"warnings,omitempty"`
	Status         string         `json:"status"` // completed | partial_warning | failed
	ErrorMessage   string         `json:"error_message,omitempty"`
	DurationMs     int64          `json:"duration_ms"`
	CreatedAt      time.Time      `json:"created_at"`
}

func cloneConversationMessage(r ConversationMessageRecord) ConversationMessageRecord {
	cp := r
	cp.ActionsTaken = slices.Clone(r.ActionsTaken)
	if r.DetachedAt != nil {
		t := *r.DetachedAt
		cp.DetachedAt = &t
	}
	return cp
}

func (m *MemStore) SaveConversationMessage(_ context.Context, rec ConversationMessageRecord) error {
	rec.ID = strings.TrimSpace(rec.ID)
	rec.TaskID = strings.TrimSpace(rec.TaskID)
	rec.SourceTaskID = strings.TrimSpace(rec.SourceTaskID)
	if rec.SourceTaskID == "" {
		rec.SourceTaskID = rec.TaskID
	}
	if rec.ID == "" || rec.SourceTaskID == "" {
		return nil
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conversations == nil {
		m.conversations = make(map[string]ConversationMessageRecord)
	}
	if _, exists := m.conversations[rec.ID]; !exists {
		m.conversationOrder = append(m.conversationOrder, rec.ID)
	}
	m.conversations[rec.ID] = cloneConversationMessage(rec)
	return nil
}

func (m *MemStore) ListConversationMessages(_ context.Context, q ConversationQuery) ([]ConversationMessageRecord, error) {
	taskID := strings.TrimSpace(q.TaskID)
	sourceTaskID := strings.TrimSpace(q.SourceTaskID)
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]ConversationMessageRecord, 0)
	for _, id := range m.conversationOrder {
		rec, ok := m.conversations[id]
		if !ok {
			continue
		}
		if taskID != "" && rec.TaskID != taskID {
			continue
		}
		if sourceTaskID != "" && rec.SourceTaskID != sourceTaskID {
			continue
		}
		if q.DetachedOnly && rec.DetachedAt == nil {
			continue
		}
		out = append(out, cloneConversationMessage(rec))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemStore) PreviewTaskDeleteDB(_ context.Context, taskID string) (TaskDeletePreviewDBCounts, error) {
	taskID = strings.TrimSpace(taskID)
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out TaskDeletePreviewDBCounts
	if _, ok := m.runs[taskID]; ok {
		out.RunExists = true
	}

	for _, rec := range m.conversations {
		if rec.TaskID == taskID || (rec.TaskID == "" && rec.SourceTaskID == taskID) {
			out.ConversationsCount++
		}
	}
	for _, tr := range m.workerTraces {
		if tr.TaskID == taskID {
			out.TracesCount++
		}
	}
	for _, tr := range m.agentTraces {
		if tr.TaskID == taskID {
			out.TracesCount++
		}
	}
	for _, tf := range m.traffic {
		if tf.RunID == taskID {
			out.TrafficCount++
		}
	}
	for _, f := range m.findings {
		if f.RunID == taskID || (f.RunID == "" && f.SourceTaskID == taskID) {
			out.FindingsCount++
		}
	}

	taskAssetSet := make(map[string]struct{})
	otherAssetSet := make(map[string]struct{})
	for _, ta := range m.taskAssets {
		if ta.TaskID == taskID {
			taskAssetSet[ta.AssetID] = struct{}{}
		} else {
			otherAssetSet[ta.AssetID] = struct{}{}
		}
	}
	for aid := range taskAssetSet {
		if _, shared := otherAssetSet[aid]; shared {
			out.SharedAssetIDs = append(out.SharedAssetIDs, aid)
		} else {
			out.ExclusiveAssetIDs = append(out.ExclusiveAssetIDs, aid)
		}
	}
	slices.Sort(out.ExclusiveAssetIDs)
	slices.Sort(out.SharedAssetIDs)

	affectedTargets := make(map[string]struct{})
	otherTargetTasks := make(map[string]int)
	for _, tt := range m.taskTargets {
		if tt.TaskID == taskID {
			affectedTargets[tt.TargetID] = struct{}{}
		} else {
			otherTargetTasks[tt.TargetID]++
		}
	}
	for tid, t := range m.targets {
		if t.LastTaskID == taskID {
			affectedTargets[tid] = struct{}{}
		}
	}
	for tid := range affectedTargets {
		out.AffectedTargetIDs = append(out.AffectedTargetIDs, tid)
		if otherTargetTasks[tid] == 0 {
			out.OrphanCandidateTgtID = append(out.OrphanCandidateTgtID, tid)
		}
	}
	slices.Sort(out.AffectedTargetIDs)
	slices.Sort(out.OrphanCandidateTgtID)
	return out, nil
}

func (m *MemStore) DeleteTaskDB(_ context.Context, taskID string, opts TaskDeleteDBOptions) (TaskDeleteDBResult, error) {
	taskID = strings.TrimSpace(taskID)
	m.mu.Lock()
	defer m.mu.Unlock()

	var res TaskDeleteDBResult
	if _, ok := m.runs[taskID]; ok {
		res.Existed = true
		delete(m.runs, taskID)
	}

	now := time.Now().UTC()

	// 1. Conversations
	if opts.DeleteConversations {
		keptOrder := make([]string, 0, len(m.conversationOrder))
		for _, id := range m.conversationOrder {
			rec, ok := m.conversations[id]
			if !ok {
				continue
			}
			if rec.TaskID == taskID || rec.SourceTaskID == taskID {
				delete(m.conversations, id)
				res.ConversationsDeleted++
				res.Existed = true
				continue
			}
			keptOrder = append(keptOrder, id)
		}
		m.conversationOrder = keptOrder
	} else {
		for id, rec := range m.conversations {
			if rec.TaskID == taskID {
				rec.TaskID = ""
				if rec.DetachedAt == nil {
					t := now
					rec.DetachedAt = &t
				}
				m.conversations[id] = rec
				res.ConversationsDetached++
				res.Existed = true
			}
		}
	}

	// 2. Traces
	if opts.DeleteTraces {
		keptW := make([]WorkerTraceRecord, 0, len(m.workerTraces))
		for _, tr := range m.workerTraces {
			if tr.TaskID == taskID {
				delete(m.workerTraceKeys, tr.TaskID+"|"+tr.IntentID+"|"+strings.ToLower(tr.StepID))
				res.TracesDeleted++
				res.Existed = true
				continue
			}
			keptW = append(keptW, tr)
		}
		m.workerTraces = keptW

		keptA := make([]AgentTraceRecord, 0, len(m.agentTraces))
		for _, tr := range m.agentTraces {
			if tr.TaskID == taskID {
				delete(m.agentTraceKeys, agentTraceUniqueKey(tr.TaskID, tr.ActorRole, tr.RunRef, tr.StepID))
				res.TracesDeleted++
				res.Existed = true
				continue
			}
			keptA = append(keptA, tr)
		}
		m.agentTraces = keptA
	}

	// 3. Traffic
	if opts.DeleteTraffic {
		keptT := make([]TrafficRecord, 0, len(m.traffic))
		for _, tf := range m.traffic {
			if tf.RunID == taskID {
				res.TrafficDeleted++
				res.Existed = true
				continue
			}
			keptT = append(keptT, tf)
		}
		m.traffic = keptT
	}

	// 4. Findings
	if opts.DeleteFindings {
		removedFindingIDs := make(map[string]struct{})
		for id, f := range m.findings {
			if f.RunID == taskID || (f.RunID == "" && f.SourceTaskID == taskID) {
				delete(m.findings, id)
				removedFindingIDs[id] = struct{}{}
				res.FindingsDeleted++
				res.Existed = true
			}
		}
		if len(removedFindingIDs) > 0 {
			keptHist := make([]string, 0, len(m.findingHistOrder))
			for _, hid := range m.findingHistOrder {
				h, ok := m.findingHist[hid]
				if !ok {
					continue
				}
				if _, rm := removedFindingIDs[h.FindingID]; rm {
					delete(m.findingHist, hid)
					continue
				}
				keptHist = append(keptHist, hid)
			}
			m.findingHistOrder = keptHist
		}
	} else {
		for id, f := range m.findings {
			if f.RunID == taskID {
				f.RunID = ""
				m.findings[id] = f
				res.FindingsDetached++
				res.Existed = true
			}
		}
	}

	// 5. Task assets & exclusive/shared partition
	taskAssetSet := make(map[string]struct{})
	otherAssetSet := make(map[string]struct{})
	for k, ta := range m.taskAssets {
		if ta.TaskID == taskID {
			taskAssetSet[ta.AssetID] = struct{}{}
			delete(m.taskAssets, k)
			res.Existed = true
		} else {
			otherAssetSet[ta.AssetID] = struct{}{}
		}
	}
	for aid := range taskAssetSet {
		if _, shared := otherAssetSet[aid]; shared {
			res.AssetsDetached++
		} else if opts.DeleteAssets {
			res.DeletedAssetIDs = append(res.DeletedAssetIDs, aid)
			res.AssetsDeleted++
		} else {
			res.AssetsDetached++
		}
	}
	slices.Sort(res.DeletedAssetIDs)

	// 6. Task targets, last_task_id recalculation & optional orphan target pruning
	affectedTargets := make(map[string]struct{})
	for k, tt := range m.taskTargets {
		if tt.TaskID == taskID {
			affectedTargets[tt.TargetID] = struct{}{}
			delete(m.taskTargets, k)
			res.Existed = true
		}
	}
	for tid, t := range m.targets {
		if t.LastTaskID == taskID {
			affectedTargets[tid] = struct{}{}
		}
	}

	for tid := range affectedTargets {
		t, exists := m.targets[tid]
		if !exists {
			continue
		}
		var latestTaskID string
		var latestCovered time.Time
		remTasks := 0
		for _, tt := range m.taskTargets {
			if tt.TargetID == tid {
				remTasks++
				if latestTaskID == "" || tt.CoveredAt.After(latestCovered) {
					latestTaskID = tt.TaskID
					latestCovered = tt.CoveredAt
				}
			}
		}
		remFindings := 0
		for _, f := range m.findings {
			if f.TargetID == tid || (t.MainDomain != "" && strings.EqualFold(f.MainDomain, t.MainDomain)) {
				remFindings++
			}
		}
		remTaskAssets := 0
		for _, ta := range m.taskAssets {
			if ta.TargetID == tid {
				remTaskAssets++
			}
		}
		if opts.PruneOrphanTarget && remTasks == 0 && remFindings == 0 && remTaskAssets == 0 {
			delete(m.targets, tid)
			delete(m.targetByDomain, strings.ToLower(strings.TrimSpace(t.MainDomain)))
			res.TargetsPruned++
			continue
		}
		if t.LastTaskID == taskID {
			t.LastTaskID = latestTaskID
			t.UpdatedAt = now
			m.targets[tid] = t
		}
	}

	return res, nil
}

func (m *MemStore) RecordTaskDeleteAudit(_ context.Context, rec TaskDeleteAuditRecord) error {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleteAudits = append(m.deleteAudits, rec)
	return nil
}

func (m *MemStore) ListTaskDeleteAudits(_ context.Context, taskID string, limit int) ([]TaskDeleteAuditRecord, error) {
	taskID = strings.TrimSpace(taskID)
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]TaskDeleteAuditRecord, 0, min(limit, len(m.deleteAudits)))
	for i := len(m.deleteAudits) - 1; i >= 0; i-- {
		rec := m.deleteAudits[i]
		if taskID != "" && rec.TaskID != taskID {
			continue
		}
		out = append(out, rec)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
