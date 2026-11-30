package db

import (
	"context"
	"slices"
	"strings"
	"time"
)

// WorkerTraceRecord stores one worker execution step with both a compact single-line
// summary (for list/search views) and a bounded full detail payload (for step_ids drill-down).
type WorkerTraceRecord struct {
	ID        int64     `json:"id,omitempty"`
	TaskID    string    `json:"task_id"`
	IntentID  string    `json:"intent_id"`
	StepID    string    `json:"step_id"`
	WorkerID  string    `json:"worker_id"`
	Kind      string    `json:"kind"`
	ToolName  string    `json:"tool_name,omitempty"`
	IsError   bool      `json:"is_error,omitempty"`
	Arguments string    `json:"arguments,omitempty"`
	Summary   string    `json:"summary"`
	Detail    string    `json:"detail,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// WorkerTraceStats aggregates step count and error state for one intent in a task.
type WorkerTraceStats struct {
	StepCount int
	HasError  bool
}

func isIgnoredTraceKindDB(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "thinking", "usage":
		return true
	default:
		return false
	}
}

func (m *MemStore) AppendWorkerTrace(_ context.Context, rec WorkerTraceRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(rec.TaskID) == "" || strings.TrimSpace(rec.IntentID) == "" || strings.TrimSpace(rec.StepID) == "" {
		return nil
	}
	if strings.TrimSpace(rec.Kind) == "" {
		rec.Kind = "tool_result"
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	key := rec.TaskID + "|" + rec.IntentID + "|" + strings.ToLower(rec.StepID)
	if _, exists := m.workerTraceKeys[key]; exists {
		return nil
	}
	m.workerTraceSeq++
	rec.ID = m.workerTraceSeq
	m.workerTraceKeys[key] = struct{}{}
	m.workerTraces = append(m.workerTraces, rec)
	return nil
}

func (m *MemStore) ListWorkerTraces(_ context.Context, taskID, intentID string, limit int) ([]WorkerTraceRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limit <= 0 {
		limit = 100
	}
	out := make([]WorkerTraceRecord, 0)
	for _, tr := range m.workerTraces {
		if tr.TaskID != taskID || tr.IntentID != intentID || isIgnoredTraceKindDB(tr.Kind) {
			continue
		}
		cp := tr
		cp.Detail = ""
		cp.Arguments = ""
		out = append(out, cp)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemStore) SearchWorkerTraces(_ context.Context, taskID, intentID, excludeIntentID, query string, limit int) ([]WorkerTraceRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limit <= 0 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))
	scoped := strings.TrimSpace(intentID)
	excl := strings.TrimSpace(excludeIntentID)

	out := make([]WorkerTraceRecord, 0)
	match := func(tr WorkerTraceRecord) bool {
		if tr.TaskID != taskID || isIgnoredTraceKindDB(tr.Kind) {
			return false
		}
		if scoped != "" && tr.IntentID != scoped {
			return false
		}
		if excl != "" && tr.IntentID == excl {
			return false
		}
		if q == "" {
			return true
		}
		return strings.Contains(strings.ToLower(tr.Summary), q) ||
			strings.Contains(strings.ToLower(tr.Detail), q) ||
			strings.Contains(strings.ToLower(tr.ToolName), q) ||
			strings.Contains(strings.ToLower(tr.Arguments), q) ||
			strings.Contains(strings.ToLower(tr.WorkerID), q)
	}

	if scoped != "" {
		// Single-intent search returns chronological order (ASC).
		for _, tr := range m.workerTraces {
			if !match(tr) {
				continue
			}
			cp := tr
			cp.Detail = ""
			cp.Arguments = ""
			out = append(out, cp)
			if len(out) >= limit {
				break
			}
		}
	} else {
		// Cross-worker search returns newest first (DESC).
		for i := len(m.workerTraces) - 1; i >= 0 && len(out) < limit; i-- {
			tr := m.workerTraces[i]
			if !match(tr) {
				continue
			}
			cp := tr
			cp.Detail = ""
			cp.Arguments = ""
			out = append(out, cp)
		}
	}
	return out, nil
}

func (m *MemStore) GetWorkerTraceDetails(_ context.Context, taskID, intentID string, stepIDs []string) ([]WorkerTraceRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if len(stepIDs) == 0 {
		return []WorkerTraceRecord{}, nil
	}
	want := make(map[string]struct{}, len(stepIDs))
	for _, s := range stepIDs {
		want[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
	}
	out := make([]WorkerTraceRecord, 0, len(stepIDs))
	for _, tr := range m.workerTraces {
		if tr.TaskID != taskID || tr.IntentID != intentID || isIgnoredTraceKindDB(tr.Kind) {
			continue
		}
		if _, ok := want[strings.ToLower(tr.StepID)]; ok {
			out = append(out, tr)
		}
	}
	slices.SortFunc(out, func(a, b WorkerTraceRecord) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out, nil
}

func (m *MemStore) GetWorkerTraceOutput(_ context.Context, taskID, intentID string) (*WorkerTraceRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var resultRec, textRec *WorkerTraceRecord
	for i := range m.workerTraces {
		tr := m.workerTraces[i]
		if tr.TaskID != taskID || tr.IntentID != intentID {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(tr.Kind)) {
		case "result":
			cp := tr
			resultRec = &cp
		case "text":
			cp := tr
			textRec = &cp
		}
	}
	if resultRec != nil {
		return resultRec, nil
	}
	return textRec, nil
}

func (m *MemStore) CountWorkerTracesByTask(_ context.Context, taskID string) (map[string]WorkerTraceStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make(map[string]WorkerTraceStats)
	for _, tr := range m.workerTraces {
		if tr.TaskID != taskID || isIgnoredTraceKindDB(tr.Kind) {
			continue
		}
		st := out[tr.IntentID]
		st.StepCount++
		if tr.IsError {
			st.HasError = true
		}
		out[tr.IntentID] = st
	}
	return out, nil
}
