package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
)

const MaxBatchTaskDeleteCount = 100

// DeleteTaskOptions controls scoped hard deletion of a task and its attached entities.
// All destructive optional layers default to false for safety.
type DeleteTaskOptions struct {
	DeleteConversations bool `json:"delete_conversations"`
	DeleteTraces        bool `json:"delete_traces"`
	DeleteTraffic       bool `json:"delete_traffic"`
	DeleteFindings      bool `json:"delete_findings"`
	DeleteAssets        bool `json:"delete_assets"`
	PruneOrphanTarget   bool `json:"prune_orphan_target"`
	Force               bool `json:"force"`
}

// DeleteTaskCounts reports exact per-layer deletion/detachment/cleanup counts.
type DeleteTaskCounts struct {
	ConversationsDeleted  int64 `json:"conversations_deleted"`
	ConversationsDetached int64 `json:"conversations_detached"`
	TracesDeleted         int64 `json:"traces_deleted"`
	TrafficDeleted        int64 `json:"traffic_deleted"`
	FindingsDeleted       int64 `json:"findings_deleted"`
	FindingsDetached      int64 `json:"findings_detached"`
	AssetsDeleted         int64 `json:"assets_deleted"`
	AssetsDetached        int64 `json:"assets_detached"`
	TargetsPruned         int64 `json:"targets_pruned"`
	SessionsClosed        int   `json:"sessions_closed"`
	WSObserversClosed     int   `json:"ws_observers_closed"`
	SSESubscribersClosed  int   `json:"sse_subscribers_closed"`
	KeyframesCleared      int   `json:"keyframes_cleared"`
	BroadcastsRemoved     int   `json:"broadcasts_removed"`
	ApprovalsRemoved      int   `json:"approvals_removed"`
	IntentsRemoved        int   `json:"intents_removed"`
}

// TaskDeletePreview summarizes the blast radius of deleting a single task before confirmation.
type TaskDeletePreview struct {
	TaskID               string     `json:"task_id"`
	TargetURL            string     `json:"target_url"`
	MainDomain           string     `json:"main_domain,omitempty"`
	Status               TaskStatus `json:"status"`
	IsActive             bool       `json:"is_active"`
	RequiresForce        bool       `json:"requires_force"`
	ActiveSessions       int        `json:"active_sessions"`
	ActiveWSObservers    int        `json:"active_ws_observers"`
	ActiveSSESubscribers int        `json:"active_sse_subscribers"`
	CachedKeyframes      int        `json:"cached_keyframes"`
	ConversationsCount   int64      `json:"conversations_count"`
	TracesCount          int64      `json:"traces_count"`
	TrafficCount         int64      `json:"traffic_count"`
	FindingsCount        int64      `json:"findings_count"`
	ExclusiveAssetsCount int        `json:"exclusive_assets_count"`
	SharedAssetsCount    int        `json:"shared_assets_count"`
	OrphanTargetsCount   int        `json:"orphan_targets_count"`
	// Internal sets used by batch preview aggregation (omitted from JSON).
	exclusiveAssetIDs []string
	sharedAssetIDs    []string
	orphanTargetIDs   []string
}

// BatchTaskDeletePreviewSummary aggregates blast radius across multiple selected tasks.
type BatchTaskDeletePreviewSummary struct {
	TotalTasks           int   `json:"total_tasks"`
	ActiveTasks          int   `json:"active_tasks"`
	RequiresForce        bool  `json:"requires_force"`
	ActiveSessions       int   `json:"active_sessions"`
	ActiveWSObservers    int   `json:"active_ws_observers"`
	ActiveSSESubscribers int   `json:"active_sse_subscribers"`
	CachedKeyframes      int   `json:"cached_keyframes"`
	ConversationsCount   int64 `json:"conversations_count"`
	TracesCount          int64 `json:"traces_count"`
	TrafficCount         int64 `json:"traffic_count"`
	FindingsCount        int64 `json:"findings_count"`
	ExclusiveAssetsCount int   `json:"exclusive_assets_count"`
	SharedAssetsCount    int   `json:"shared_assets_count"`
	OrphanTargetsCount   int   `json:"orphan_targets_count"`
}

// BatchTaskDeletePreview is returned by POST /api/v1/tasks/delete-preview/batch.
type BatchTaskDeletePreview struct {
	Items      []TaskDeletePreview           `json:"items"`
	MissingIDs []string                      `json:"missing_ids"`
	Summary    BatchTaskDeletePreviewSummary `json:"summary"`
}

// DeleteTaskResult is returned by DELETE /api/v1/tasks/{id}.
type DeleteTaskResult struct {
	Deleted        string           `json:"deleted"`
	AlreadyDeleted bool             `json:"already_deleted"`
	Counts         DeleteTaskCounts `json:"counts"`
	Warnings       []string         `json:"warnings,omitempty"`
}

// BatchDeleteTaskItem reports per-task outcome in POST /api/v1/tasks/delete/batch.
type BatchDeleteTaskItem struct {
	TaskID string            `json:"task_id"`
	OK     bool              `json:"ok"`
	Code   string            `json:"code,omitempty"`
	Error  string            `json:"error,omitempty"`
	Result *DeleteTaskResult `json:"result,omitempty"`
}

// BatchDeleteTaskResult is returned by POST /api/v1/tasks/delete/batch.
type BatchDeleteTaskResult struct {
	Total     int                   `json:"total"`
	Succeeded int                   `json:"succeeded"`
	Failed    int                   `json:"failed"`
	Items     []BatchDeleteTaskItem `json:"items"`
}

// PreviewTaskDelete inspects in-memory runtime state and database rows to report deletion impact.
func (m *Manager) PreviewTaskDelete(ctx context.Context, taskID string) (TaskDeletePreview, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return TaskDeletePreview{}, ErrTaskNotFound
	}

	runner, err := m.getRunner(taskID)
	var dbCounts db.TaskDeletePreviewDBCounts
	if m.store != nil {
		var dbErr error
		dbCounts, dbErr = m.store.PreviewTaskDeleteDB(ctx, taskID)
		if dbErr != nil {
			return TaskDeletePreview{}, dbErr
		}
	}
	if err != nil && !dbCounts.RunExists {
		return TaskDeletePreview{}, ErrTaskNotFound
	}

	preview := TaskDeletePreview{
		TaskID:               taskID,
		ConversationsCount:   dbCounts.ConversationsCount,
		TracesCount:          dbCounts.TracesCount,
		TrafficCount:         dbCounts.TrafficCount,
		FindingsCount:        dbCounts.FindingsCount,
		ExclusiveAssetsCount: len(dbCounts.ExclusiveAssetIDs),
		SharedAssetsCount:    len(dbCounts.SharedAssetIDs),
		OrphanTargetsCount:   len(dbCounts.OrphanCandidateTgtID),
		exclusiveAssetIDs:    dbCounts.ExclusiveAssetIDs,
		sharedAssetIDs:       dbCounts.SharedAssetIDs,
		orphanTargetIDs:      dbCounts.OrphanCandidateTgtID,
	}

	if runner != nil {
		snap := runner.snapshotTask()
		preview.TargetURL = snap.TargetURL
		preview.MainDomain = snap.MainDomain
		preview.Status = snap.Status
		preview.IsActive = IsTaskActiveStatus(snap.Status)
		preview.RequiresForce = preview.IsActive

		chatHist := runner.snapshotChatHistory()
		if int64(len(chatHist)) > preview.ConversationsCount {
			preview.ConversationsCount = int64(len(chatHist))
		}
		runner.mu.RLock()
		memFindings := int64(len(runner.findings))
		runner.mu.RUnlock()
		if memFindings > preview.FindingsCount {
			preview.FindingsCount = memFindings
		}
	}

	if m.browserManager != nil {
		sessions, wsObs, kfs := m.browserManager.TaskResourceCounts(taskID)
		preview.ActiveSessions = sessions
		preview.ActiveWSObservers = wsObs
		preview.CachedKeyframes = kfs
	}
	preview.ActiveSSESubscribers = m.TaskSubscriberCount(taskID)

	return preview, nil
}

// PreviewBatchTaskDelete aggregates deletion previews for up to MaxBatchTaskDeleteCount tasks.
func (m *Manager) PreviewBatchTaskDelete(ctx context.Context, rawIDs []string) (BatchTaskDeletePreview, error) {
	ids := dedupeTaskIDs(rawIDs)
	if len(ids) == 0 {
		return BatchTaskDeletePreview{}, errors.New("task_ids cannot be empty")
	}
	if len(ids) > MaxBatchTaskDeleteCount {
		return BatchTaskDeletePreview{}, fmt.Errorf("batch size exceeds maximum of %d tasks", MaxBatchTaskDeleteCount)
	}

	out := BatchTaskDeletePreview{
		Items:      make([]TaskDeletePreview, 0, len(ids)),
		MissingIDs: make([]string, 0),
	}

	exclusiveUnion := make(map[string]struct{})
	sharedUnion := make(map[string]struct{})
	orphanTargetsUnion := make(map[string]struct{})

	for _, id := range ids {
		p, err := m.PreviewTaskDelete(ctx, id)
		if errors.Is(err, ErrTaskNotFound) {
			out.MissingIDs = append(out.MissingIDs, id)
			continue
		}
		if err != nil {
			return BatchTaskDeletePreview{}, err
		}
		out.Items = append(out.Items, p)
		out.Summary.TotalTasks++
		if p.IsActive {
			out.Summary.ActiveTasks++
			out.Summary.RequiresForce = true
		}
		out.Summary.ActiveSessions += p.ActiveSessions
		out.Summary.ActiveWSObservers += p.ActiveWSObservers
		out.Summary.ActiveSSESubscribers += p.ActiveSSESubscribers
		out.Summary.CachedKeyframes += p.CachedKeyframes
		out.Summary.ConversationsCount += p.ConversationsCount
		out.Summary.TracesCount += p.TracesCount
		out.Summary.TrafficCount += p.TrafficCount
		out.Summary.FindingsCount += p.FindingsCount
		for _, aid := range p.exclusiveAssetIDs {
			exclusiveUnion[aid] = struct{}{}
		}
		for _, aid := range p.sharedAssetIDs {
			sharedUnion[aid] = struct{}{}
		}
		for _, tid := range p.orphanTargetIDs {
			orphanTargetsUnion[tid] = struct{}{}
		}
	}
	// Remove any asset from sharedUnion that is already counted in exclusiveUnion.
	for aid := range exclusiveUnion {
		delete(sharedUnion, aid)
	}
	out.Summary.ExclusiveAssetsCount = len(exclusiveUnion)
	out.Summary.SharedAssetsCount = len(sharedUnion)
	out.Summary.OrphanTargetsCount = len(orphanTargetsUnion)
	return out, nil
}

// DeleteTask performs scoped hard deletion of taskID while preserving global LLM usage statistics.
// Running/paused/wrapping_up tasks are rejected with ErrTaskRunning unless opts.Force is true.
func (m *Manager) DeleteTask(ctx context.Context, taskID string, opts DeleteTaskOptions) (DeleteTaskResult, error) {
	started := time.Now()
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return DeleteTaskResult{}, errors.New("task id is required")
	}

	if err := m.beginDeleteBarrier(taskID); err != nil {
		return DeleteTaskResult{}, err
	}
	defer m.releaseDeleteBarrier(taskID)

	runner, runnerErr := m.getRunner(taskID)
	hadRunner := runnerErr == nil && runner != nil

	var targetURL, mainDomain, prevStatus string
	if hadRunner {
		snap := runner.snapshotTask()
		targetURL = snap.TargetURL
		mainDomain = snap.MainDomain
		prevStatus = string(snap.Status)

		if IsTaskActiveStatus(snap.Status) && !opts.Force {
			return DeleteTaskResult{}, ErrTaskRunning
		}

		// Flush any in-memory chat history before detaching so no message is lost when preserving conversations.
		if !opts.DeleteConversations && m.store != nil {
			for _, cm := range runner.snapshotChatHistory() {
				if strings.TrimSpace(cm.ID) == "" {
					continue
				}
				_ = m.store.SaveConversationMessage(ctx, db.ConversationMessageRecord{
					ID:           cm.ID,
					TaskID:       taskID,
					SourceTaskID: taskID,
					TargetURL:    targetURL,
					Role:         cm.Role,
					Content:      cm.Content,
					ActionsTaken: slices.Clone(cm.ActionsTaken),
					CreatedAt:    cm.CreatedAt,
				})
			}
		}

		if err := m.stopAndDrainForDelete(ctx, runner, 0); err != nil {
			m.recordDeleteAudit(ctx, taskID, targetURL, mainDomain, prevStatus, opts, DeleteTaskCounts{}, nil, "failed", err.Error(), time.Since(started))
			return DeleteTaskResult{}, err
		}
	}

	var counts DeleteTaskCounts
	warnings := make([]string, 0)

	// 1. Transactional DB delete first (authoritative commit point).
	var dbRes db.TaskDeleteDBResult
	if m.store != nil {
		var err error
		dbRes, err = m.store.DeleteTaskDB(ctx, taskID, db.TaskDeleteDBOptions{
			DeleteConversations: opts.DeleteConversations,
			DeleteTraces:        opts.DeleteTraces,
			DeleteTraffic:       opts.DeleteTraffic,
			DeleteFindings:      opts.DeleteFindings,
			DeleteAssets:        opts.DeleteAssets,
			PruneOrphanTarget:   opts.PruneOrphanTarget,
		})
		if err != nil {
			m.recordDeleteAudit(ctx, taskID, targetURL, mainDomain, prevStatus, opts, counts, nil, "failed", err.Error(), time.Since(started))
			return DeleteTaskResult{}, err
		}
		counts.ConversationsDeleted = dbRes.ConversationsDeleted
		counts.ConversationsDetached = dbRes.ConversationsDetached
		counts.TracesDeleted = dbRes.TracesDeleted
		counts.TrafficDeleted = dbRes.TrafficDeleted
		counts.FindingsDeleted = dbRes.FindingsDeleted
		counts.FindingsDetached = dbRes.FindingsDetached
		counts.AssetsDeleted = dbRes.AssetsDeleted
		counts.AssetsDetached = dbRes.AssetsDetached
		counts.TargetsPruned = dbRes.TargetsPruned
	}

	// Idempotent path: task existed neither in memory nor in DB.
	if !hadRunner && !dbRes.Existed {
		return DeleteTaskResult{
			Deleted:        taskID,
			AlreadyDeleted: true,
			Counts:         counts,
		}, nil
	}

	// 2. Post-commit resource cleanup (best-effort; failures surface as warnings on 200 OK).
	if opts.DeleteAssets && len(dbRes.DeletedAssetIDs) > 0 && m.graphStore != nil {
		// PostgresStore already deleted asset_nodes inside the DB tx; keep MemGraphStore in sync.
		if _, isPG := m.store.(*db.PostgresStore); !isPG {
			if _, err := m.graphStore.DeleteAssetNodes(ctx, dbRes.DeletedAssetIDs); err != nil {
				warnings = append(warnings, fmt.Sprintf("同步删除内存资产节点失败: %v", err))
			}
		}
	}

	if m.browserManager != nil {
		sessions, wsObs, kfs := m.browserManager.CloseTaskSessions(taskID)
		counts.SessionsClosed = sessions
		counts.WSObserversClosed = wsObs
		counts.KeyframesCleared = kfs
	}
	counts.SSESubscribersClosed = m.CloseTaskSubscribers(taskID)
	bcRm, appRm, intRm := m.purgeTaskApprovalsAndBroadcasts(taskID)
	counts.BroadcastsRemoved = bcRm
	counts.ApprovalsRemoved = appRm
	counts.IntentsRemoved = intRm

	// 3. Remove runner from Manager memory (intentionally leaves m.llmPool usage untouched!).
	m.mu.Lock()
	delete(m.tasks, taskID)
	if len(m.taskOrder) > 0 {
		kept := make([]string, 0, len(m.taskOrder))
		for _, id := range m.taskOrder {
			if id != taskID {
				kept = append(kept, id)
			}
		}
		m.taskOrder = kept
	}
	m.mu.Unlock()

	// 4. Flush updated monolithic snapshot (preserving m.llmPool.GetUsage()).
	if m.persistenceEnabled() {
		if err := m.SavePersistedState(); err != nil {
			warnings = append(warnings, fmt.Sprintf("写入状态快照失败（数据库已提交）: %v", err))
		}
	}

	auditStatus := "completed"
	if len(warnings) > 0 {
		auditStatus = "partial_warning"
	}
	m.recordDeleteAudit(ctx, taskID, targetURL, mainDomain, prevStatus, opts, counts, warnings, auditStatus, "", time.Since(started))

	res := DeleteTaskResult{
		Deleted:        taskID,
		AlreadyDeleted: false,
		Counts:         counts,
	}
	if len(warnings) > 0 {
		res.Warnings = warnings
	}
	return res, nil
}

// DeleteTasksBatch deletes up to MaxBatchTaskDeleteCount tasks serially and returns per-item outcomes.
func (m *Manager) DeleteTasksBatch(ctx context.Context, rawIDs []string, opts DeleteTaskOptions) (BatchDeleteTaskResult, error) {
	ids := dedupeTaskIDs(rawIDs)
	if len(ids) == 0 {
		return BatchDeleteTaskResult{}, errors.New("task_ids cannot be empty")
	}
	if len(ids) > MaxBatchTaskDeleteCount {
		return BatchDeleteTaskResult{}, fmt.Errorf("batch size exceeds maximum of %d tasks", MaxBatchTaskDeleteCount)
	}

	out := BatchDeleteTaskResult{
		Total: len(ids),
		Items: make([]BatchDeleteTaskItem, 0, len(ids)),
	}
	for _, id := range ids {
		res, err := m.DeleteTask(ctx, id, opts)
		if err != nil {
			out.Failed++
			out.Items = append(out.Items, BatchDeleteTaskItem{
				TaskID: id,
				OK:     false,
				Code:   ClassifyDeleteErrorCode(err),
				Error:  err.Error(),
			})
			continue
		}
		out.Succeeded++
		cp := res
		out.Items = append(out.Items, BatchDeleteTaskItem{
			TaskID: id,
			OK:     true,
			Result: &cp,
		})
	}
	return out, nil
}

// ClassifyDeleteErrorCode maps task deletion errors to stable machine-readable API error codes.
func ClassifyDeleteErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrTaskRunning):
		return "TASK_RUNNING"
	case errors.Is(err, ErrTaskDeleting):
		return "TASK_DELETING"
	case errors.Is(err, ErrTaskDeleteDrainTimeout):
		return "DRAIN_TIMEOUT"
	case errors.Is(err, ErrTaskNotFound):
		return "TASK_NOT_FOUND"
	default:
		return "DELETE_FAILED"
	}
}

// ListConversations queries decoupled MainAgent conversation messages (including detached ones).
func (m *Manager) ListConversations(ctx context.Context, q db.ConversationQuery) ([]db.ConversationMessageRecord, error) {
	if m.store == nil {
		return []db.ConversationMessageRecord{}, nil
	}
	return m.store.ListConversationMessages(ctx, q)
}

// ListTaskDeleteAudits returns recent task deletion audit entries.
func (m *Manager) ListTaskDeleteAudits(ctx context.Context, taskID string, limit int) ([]db.TaskDeleteAuditRecord, error) {
	if m.store == nil {
		return []db.TaskDeleteAuditRecord{}, nil
	}
	return m.store.ListTaskDeleteAudits(ctx, taskID, limit)
}

func (m *Manager) recordDeleteAudit(
	ctx context.Context,
	taskID, targetURL, mainDomain, prevStatus string,
	opts DeleteTaskOptions,
	counts DeleteTaskCounts,
	warnings []string,
	status, errMsg string,
	dur time.Duration,
) {
	if m.store == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ctx
	_ = m.store.RecordTaskDeleteAudit(auditCtx, db.TaskDeleteAuditRecord{
		ID:             newID("del"),
		TaskID:         taskID,
		TargetURL:      targetURL,
		MainDomain:     mainDomain,
		PreviousStatus: prevStatus,
		Options: map[string]any{
			"delete_conversations": opts.DeleteConversations,
			"delete_traces":        opts.DeleteTraces,
			"delete_traffic":       opts.DeleteTraffic,
			"delete_findings":      opts.DeleteFindings,
			"delete_assets":        opts.DeleteAssets,
			"prune_orphan_target":  opts.PruneOrphanTarget,
			"force":                opts.Force,
		},
		Counts: map[string]any{
			"conversations_deleted":  counts.ConversationsDeleted,
			"conversations_detached": counts.ConversationsDetached,
			"traces_deleted":         counts.TracesDeleted,
			"traffic_deleted":        counts.TrafficDeleted,
			"findings_deleted":       counts.FindingsDeleted,
			"findings_detached":      counts.FindingsDetached,
			"assets_deleted":         counts.AssetsDeleted,
			"assets_detached":        counts.AssetsDetached,
			"targets_pruned":         counts.TargetsPruned,
			"sessions_closed":        counts.SessionsClosed,
			"ws_observers_closed":    counts.WSObserversClosed,
			"sse_subscribers_closed": counts.SSESubscribersClosed,
			"keyframes_cleared":      counts.KeyframesCleared,
			"broadcasts_removed":     counts.BroadcastsRemoved,
			"approvals_removed":      counts.ApprovalsRemoved,
			"intents_removed":        counts.IntentsRemoved,
		},
		Warnings:     slices.Clone(warnings),
		Status:       status,
		ErrorMessage: errMsg,
		DurationMs:   dur.Milliseconds(),
		CreatedAt:    time.Now().UTC(),
	})
}

func dedupeTaskIDs(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
