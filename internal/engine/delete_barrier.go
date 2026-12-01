package engine

import (
	"context"
	"errors"
	"strings"
	"time"
)

const defaultTaskDeleteDrainTimeout = 10 * time.Second

var (
	// ErrTaskDeleting is returned when a mutation or duplicate delete targets a task under deletion.
	ErrTaskDeleting = errors.New("engine: task is currently being deleted")
	// ErrTaskDeleteDrainTimeout is returned when active task goroutines or in-flight ops do not drain in time.
	ErrTaskDeleteDrainTimeout = errors.New("engine: timed out draining active task for deletion")
)

// IsTaskActiveStatus reports whether status represents an active (non-terminal, non-pending) task.
func IsTaskActiveStatus(st TaskStatus) bool {
	return st == TaskStatusRunning || st == TaskStatusPaused || st == TaskStatusWrappingUp
}

// IsTaskDeleting reports whether taskID currently holds the deletion barrier.
func (m *Manager) IsTaskDeleting(taskID string) bool {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return false
	}
	m.deleteMu.RLock()
	defer m.deleteMu.RUnlock()
	return m.deleting[taskID]
}

// beginTaskOp guards mutating/in-flight task operations against concurrent deletion.
func (m *Manager) beginTaskOp(taskID string) (func(), error) {
	taskID = strings.TrimSpace(taskID)
	m.deleteMu.Lock()
	if m.deleting[taskID] {
		m.deleteMu.Unlock()
		return nil, ErrTaskDeleting
	}
	m.inflight[taskID]++
	m.deleteMu.Unlock()

	released := false
	return func() {
		m.deleteMu.Lock()
		if !released {
			released = true
			if m.inflight[taskID] > 1 {
				m.inflight[taskID]--
			} else {
				delete(m.inflight, taskID)
			}
		}
		m.deleteMu.Unlock()
	}, nil
}

func (m *Manager) beginDeleteBarrier(taskID string) error {
	taskID = strings.TrimSpace(taskID)
	m.deleteMu.Lock()
	defer m.deleteMu.Unlock()
	if m.deleting[taskID] {
		return ErrTaskDeleting
	}
	m.deleting[taskID] = true
	return nil
}

func (m *Manager) releaseDeleteBarrier(taskID string) {
	taskID = strings.TrimSpace(taskID)
	m.deleteMu.Lock()
	delete(m.deleting, taskID)
	m.deleteMu.Unlock()
}

func (m *Manager) inflightOpCount(taskID string) int {
	m.deleteMu.RLock()
	defer m.deleteMu.RUnlock()
	return m.inflight[taskID]
}

// TaskSubscriberCount returns the number of active SSE event subscribers for taskID.
func (m *Manager) TaskSubscriberCount(taskID string) int {
	taskID = strings.TrimSpace(taskID)
	m.subMu.RLock()
	defer m.subMu.RUnlock()
	return len(m.subscribers[taskID])
}

// CloseTaskSubscribers closes and removes all active SSE channels subscribed to taskID.
func (m *Manager) CloseTaskSubscribers(taskID string) int {
	taskID = strings.TrimSpace(taskID)
	m.subMu.Lock()
	subs := m.subscribers[taskID]
	delete(m.subscribers, taskID)
	closed := 0
	for ch := range subs {
		close(ch)
		closed++
	}
	m.subMu.Unlock()
	return closed
}

// stopAndDrainForDelete cancels a running/paused/wrapping_up task and waits up to drainTimeout
// for both runner goroutines (runner.wg) and in-flight operations (m.inflight[taskID]) to finish.
// On timeout, it rolls back the runner into a safe resumable paused state and returns ErrTaskDeleteDrainTimeout.
func (m *Manager) stopAndDrainForDelete(ctx context.Context, runner *TaskRunner, drainTimeout time.Duration) error {
	if runner == nil {
		return nil
	}
	if drainTimeout <= 0 {
		drainTimeout = m.deleteDrainTimeout
	}
	if drainTimeout <= 0 {
		drainTimeout = defaultTaskDeleteDrainTimeout
	}

	runner.mu.Lock()
	taskID := runner.task.ID
	prevStatus := runner.task.Status
	deadlineCancel := runner.deadlineCancel
	plannerCancel := runner.plannerCancel
	workerCancel := runner.workerCancel
	if runner.paused && runner.resumeCh != nil {
		close(runner.resumeCh)
		runner.resumeCh = nil
		runner.paused = false
	}
	runner.mu.Unlock()

	if IsTaskActiveStatus(prevStatus) {
		runner.cancelAllPendingApprovals("任务正在被删除，系统自动关闭挂起审批")
		if deadlineCancel != nil {
			deadlineCancel()
		}
		if plannerCancel != nil {
			plannerCancel()
		}
		if workerCancel != nil {
			workerCancel()
		}
	}

	wgDone := make(chan struct{})
	go func() {
		runner.wg.Wait()
		close(wgDone)
	}()

	timer := time.NewTimer(drainTimeout)
	defer timer.Stop()

	wgFinished := false
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		if !wgFinished {
			select {
			case <-wgDone:
				wgFinished = true
			default:
			}
		}
		if wgFinished && m.inflightOpCount(taskID) == 0 {
			if IsTaskActiveStatus(prevStatus) {
				now := time.Now().UTC()
				runner.mu.Lock()
				runner.task.Status = TaskStatusStopped
				runner.task.TerminalReason = TerminalReasonManualStop
				runner.task.FinishedAt = &now
				runner.deadlineCancel = nil
				runner.plannerCancel = nil
				runner.workerCancel = nil
				runner.settleTerminalStateLocked(now)
				runner.mu.Unlock()
			}
			return nil
		}
		select {
		case <-wgDone:
			wgFinished = true
		case <-ticker.C:
		case <-timer.C:
			m.rollbackRunnerAfterDrainTimeout(runner, prevStatus)
			return ErrTaskDeleteDrainTimeout
		case <-ctx.Done():
			m.rollbackRunnerAfterDrainTimeout(runner, prevStatus)
			return ctx.Err()
		}
	}
}

func (m *Manager) rollbackRunnerAfterDrainTimeout(runner *TaskRunner, prevStatus TaskStatus) {
	if runner == nil || !IsTaskActiveStatus(prevStatus) {
		return
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	// Put the task into paused with nil cancel handles so ResumeTask can safely cold-start it later.
	runner.task.Status = TaskStatusPaused
	runner.paused = false
	runner.deadlineCancel = nil
	runner.plannerCancel = nil
	runner.workerCancel = nil
	if strings.TrimSpace(runner.task.Error) == "" {
		runner.task.Error = "任务删除排空超时已回滚为暂停状态，可重试删除或点击继续"
	}
}

// purgeTaskApprovalsAndBroadcasts removes in-memory global approval records, pending approvals,
// global broadcasts, and frontier intents belonging to taskID.
func (m *Manager) purgeTaskApprovalsAndBroadcasts(taskID string) (broadcastsRemoved, approvalsRemoved, intentsRemoved int) {
	taskID = strings.TrimSpace(taskID)

	m.mu.Lock()
	if len(m.broadcasts) > 0 {
		kept := make([]BroadcastItem, 0, len(m.broadcasts))
		for _, bc := range m.broadcasts {
			if bc.TaskID == taskID {
				broadcastsRemoved++
				continue
			}
			kept = append(kept, bc)
		}
		m.broadcasts = kept
	}
	m.mu.Unlock()

	m.approvalMu.Lock()
	for id, pa := range m.pendingApprovals {
		if pa != nil && pa.record.TaskID == taskID {
			delete(m.pendingApprovals, id)
			select {
			case pa.ch <- approvalDecision{Decision: "reject", Note: "任务已被删除"}:
			default:
			}
		}
	}
	if len(m.approvalOrder) > 0 {
		keptOrder := make([]string, 0, len(m.approvalOrder))
		for _, id := range m.approvalOrder {
			if rec, ok := m.approvalRecords[id]; ok && rec.TaskID == taskID {
				delete(m.approvalRecords, id)
				approvalsRemoved++
				continue
			}
			keptOrder = append(keptOrder, id)
		}
		m.approvalOrder = keptOrder
	}
	for id, rec := range m.approvalRecords {
		if rec.TaskID == taskID {
			delete(m.approvalRecords, id)
			approvalsRemoved++
		}
	}
	m.approvalMu.Unlock()

	if m.frontierStore != nil {
		intentsRemoved = m.frontierStore.DeleteByTask(taskID)
	}
	return broadcastsRemoved, approvalsRemoved, intentsRemoved
}
