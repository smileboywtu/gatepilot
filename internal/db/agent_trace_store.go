package db

import (
	"context"
	"strings"
	"time"
)

// AgentTraceRecord stores a single persistent execution step for non-worker agents
// (planner, main_agent, goals, retester) in the dedicated agent_traces table.
type AgentTraceRecord struct {
	ID        int64     `json:"id,omitempty"`
	TaskID    string    `json:"task_id"`
	ActorRole string    `json:"actor_role"`
	RunRef    string    `json:"run_ref,omitempty"`
	StepID    string    `json:"step_id"`
	Kind      string    `json:"kind"`
	ToolName  string    `json:"tool_name,omitempty"`
	IsError   bool      `json:"is_error,omitempty"`
	Arguments string    `json:"arguments,omitempty"`
	Summary   string    `json:"summary"`
	Detail    string    `json:"detail,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AgentTraceQuery filters persisted non-worker agent traces for debugging/forensics.
type AgentTraceQuery struct {
	TaskID        string
	ActorRole     string
	RunRef        string
	Query         string
	Limit         int
	IncludeDetail bool
}

func agentTraceUniqueKey(taskID, actorRole, runRef, stepID string) string {
	return taskID + "\x00" + actorRole + "\x00" + runRef + "\x00" + stepID
}

func (m *MemStore) AppendAgentTrace(_ context.Context, rec AgentTraceRecord) error {
	rec.TaskID = strings.TrimSpace(rec.TaskID)
	rec.ActorRole = strings.TrimSpace(rec.ActorRole)
	rec.RunRef = strings.TrimSpace(rec.RunRef)
	rec.StepID = strings.TrimSpace(rec.StepID)
	if rec.TaskID == "" || rec.ActorRole == "" || rec.StepID == "" {
		return nil
	}
	if strings.TrimSpace(rec.Kind) == "" {
		rec.Kind = "tool_result"
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.agentTraceKeys == nil {
		m.agentTraceKeys = make(map[string]struct{})
	}
	key := agentTraceUniqueKey(rec.TaskID, rec.ActorRole, rec.RunRef, rec.StepID)
	if _, exists := m.agentTraceKeys[key]; exists {
		return nil
	}
	m.agentTraceSeq++
	rec.ID = m.agentTraceSeq
	m.agentTraceKeys[key] = struct{}{}
	m.agentTraces = append(m.agentTraces, rec)
	return nil
}

func (m *MemStore) ListAgentTraces(_ context.Context, q AgentTraceQuery) ([]AgentTraceRecord, error) {
	taskID := strings.TrimSpace(q.TaskID)
	role := strings.TrimSpace(q.ActorRole)
	runRef := strings.TrimSpace(q.RunRef)
	kw := strings.ToLower(strings.TrimSpace(q.Query))
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	// Collect newest-first up to limit, then reverse so callers get chronological order.
	matched := make([]AgentTraceRecord, 0, min(limit, len(m.agentTraces)))
	for i := len(m.agentTraces) - 1; i >= 0; i-- {
		rec := m.agentTraces[i]
		if taskID != "" && rec.TaskID != taskID {
			continue
		}
		if role != "" && rec.ActorRole != role {
			continue
		}
		if runRef != "" && rec.RunRef != runRef {
			continue
		}
		if kw != "" {
			hay := strings.ToLower(rec.ToolName + "\n" + rec.Summary + "\n" + rec.Detail + "\n" + rec.Arguments)
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		if !q.IncludeDetail {
			rec.Detail = ""
			rec.Arguments = ""
		}
		matched = append(matched, rec)
		if len(matched) >= limit {
			break
		}
	}
	for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
		matched[i], matched[j] = matched[j], matched[i]
	}
	return matched, nil
}
