package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func (m *MemStore) UpsertTarget(_ context.Context, t TargetRecord) (TargetRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	mainDomain := strings.ToLower(strings.TrimSpace(t.MainDomain))
	if mainDomain == "" {
		return TargetRecord{}, false, errors.New("main_domain is required")
	}
	if strings.TrimSpace(t.ID) == "" {
		t.ID = DeterministicTargetID(mainDomain)
	}
	t.MainDomain = mainDomain
	now := time.Now().UTC()
	if t.FirstSeenAt.IsZero() {
		t.FirstSeenAt = now
	}
	if t.LastSeenAt.IsZero() {
		t.LastSeenAt = t.FirstSeenAt
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = t.FirstSeenAt
	}
	t.UpdatedAt = now
	t.Hosts = MergeUniqueStrings(nil, t.Hosts)

	if id, ok := m.targetByDomain[mainDomain]; ok {
		existing := m.targets[id]
		merged := existing
		merged.Hosts = MergeUniqueStrings(existing.Hosts, t.Hosts)
		if strings.TrimSpace(t.Company) != "" && (merged.Company == "" || merged.Company == merged.MainDomain) {
			merged.Company = strings.TrimSpace(t.Company)
		}
		if !t.FirstSeenAt.IsZero() && t.FirstSeenAt.Before(merged.FirstSeenAt) {
			merged.FirstSeenAt = t.FirstSeenAt
		}
		if !t.LastSeenAt.IsZero() && !t.LastSeenAt.Before(merged.LastSeenAt) {
			merged.LastSeenAt = t.LastSeenAt
			if strings.TrimSpace(t.LastTaskID) != "" {
				merged.LastTaskID = strings.TrimSpace(t.LastTaskID)
				merged.LastScore = t.LastScore
			}
			if strings.TrimSpace(t.LastSummary) != "" {
				merged.LastSummary = strings.TrimSpace(t.LastSummary)
			}
		} else if merged.LastSummary == "" && strings.TrimSpace(t.LastSummary) != "" {
			merged.LastSummary = strings.TrimSpace(t.LastSummary)
		}
		merged.UpdatedAt = now
		m.targets[id] = merged
		return cloneTargetRecord(merged), false, nil
	}

	m.targets[t.ID] = cloneTargetRecord(t)
	m.targetByDomain[mainDomain] = t.ID
	return cloneTargetRecord(t), true, nil
}

func (m *MemStore) GetTargetByMainDomain(_ context.Context, mainDomain string) (TargetRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.targetByDomain[strings.ToLower(strings.TrimSpace(mainDomain))]
	if !ok {
		return TargetRecord{}, ErrNotFound
	}
	return cloneTargetRecord(m.targets[id]), nil
}

func (m *MemStore) GetTargetByID(_ context.Context, id string) (TargetRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.targets[strings.TrimSpace(id)]
	if !ok {
		return TargetRecord{}, ErrNotFound
	}
	return cloneTargetRecord(t), nil
}

func (m *MemStore) ListTargets(_ context.Context) ([]TargetRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TargetRecord, 0, len(m.targets))
	for _, t := range m.targets {
		out = append(out, cloneTargetRecord(t))
	}
	slices.SortFunc(out, func(a, b TargetRecord) int {
		if b.LastSeenAt.After(a.LastSeenAt) {
			return 1
		}
		if a.LastSeenAt.After(b.LastSeenAt) {
			return -1
		}
		return strings.Compare(a.MainDomain, b.MainDomain)
	})
	return out, nil
}

func (m *MemStore) UpsertTaskTarget(_ context.Context, tt TaskTargetRecord) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := tt.TaskID + "|" + tt.TargetID
	if _, ok := m.taskTargets[key]; ok {
		return false, nil
	}
	if tt.CoveredAt.IsZero() {
		tt.CoveredAt = time.Now().UTC()
	}
	tt.MainDomain = strings.ToLower(strings.TrimSpace(tt.MainDomain))
	tt.Host = strings.ToLower(strings.TrimSpace(tt.Host))
	m.taskTargets[key] = tt
	return true, nil
}

func (m *MemStore) ListTaskTargetsByTarget(_ context.Context, targetID string) ([]TaskTargetRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TaskTargetRecord, 0)
	for _, r := range m.taskTargets {
		if r.TargetID == targetID {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b TaskTargetRecord) int {
		if b.CoveredAt.After(a.CoveredAt) {
			return 1
		}
		if a.CoveredAt.After(b.CoveredAt) {
			return -1
		}
		return strings.Compare(a.TaskID, b.TaskID)
	})
	return out, nil
}

func (m *MemStore) ListTaskTargetsByTask(_ context.Context, taskID string) ([]TaskTargetRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TaskTargetRecord, 0)
	for _, r := range m.taskTargets {
		if r.TaskID == taskID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *MemStore) UpsertAssessmentRun(_ context.Context, run AssessmentRunRecord) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, existed := m.runs[run.ID]
	m.runs[run.ID] = run
	return !existed, nil
}

func (m *MemStore) UpsertTaskAsset(_ context.Context, ta TaskAssetRecord) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(ta.TaskID) == "" || strings.TrimSpace(ta.AssetID) == "" {
		return false, nil
	}
	key := ta.TaskID + "|" + ta.AssetID
	if existing, ok := m.taskAssets[key]; ok {
		existing.Tested = existing.Tested || ta.Tested
		if ta.TestedAt != nil {
			existing.TestedAt = ta.TestedAt
		}
		if ta.TargetID != "" {
			existing.TargetID = ta.TargetID
		}
		m.taskAssets[key] = existing
		return false, nil
	}
	m.taskAssets[key] = ta
	return true, nil
}

func (m *MemStore) ListTaskTestedAssets(_ context.Context, taskID string) (map[string]bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]bool)
	for _, r := range m.taskAssets {
		if r.TaskID == taskID && r.Tested {
			out[r.AssetID] = true
		}
	}
	return out, nil
}

func (m *MemStore) UpsertCentralFinding(_ context.Context, f CentralFinding) (CentralFinding, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	if strings.TrimSpace(f.ProjectID) == "" {
		f.ProjectID = "global"
	}
	if strings.TrimSpace(f.RunID) == "" {
		f.RunID = f.SourceTaskID
	}
	if strings.TrimSpace(f.SourceTaskID) == "" {
		f.SourceTaskID = f.RunID
	}
	if strings.TrimSpace(f.LastTaskID) == "" {
		f.LastTaskID = f.SourceTaskID
	}
	f.Status = NormalizeFindingStatus(f.Status)
	f.RetestStatus = f.Status
	f.Severity = NormalizeFindingSeverity(f.Severity)
	if f.CreatedAt.IsZero() {
		f.CreatedAt = now
	}
	if f.FirstSeenAt.IsZero() {
		f.FirstSeenAt = f.CreatedAt
	}
	if f.LastSeenAt.IsZero() {
		f.LastSeenAt = f.CreatedAt
	}
	if f.VerifyCount <= 0 {
		f.VerifyCount = 1
	}
	if f.Fingerprint == "" {
		f.Fingerprint = ComputeFindingFingerprint(f.Host, f.Path, f.ParamName, f.VulnType)
	}
	f.EvidenceIDs = MergeUniqueStrings(nil, f.EvidenceIDs)
	if f.Evidence == nil {
		f.Evidence = []FindingEvidenceItem{}
	}

	if existing, ok := m.findings[f.ID]; ok {
		return cloneCentralFinding(existing), false, nil
	}

	m.findings[f.ID] = cloneCentralFinding(f)
	return cloneCentralFinding(f), true, nil
}

func (m *MemStore) GetCentralFindingByID(_ context.Context, id string) (CentralFinding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	f, ok := m.findings[strings.TrimSpace(id)]
	if !ok {
		return CentralFinding{}, ErrNotFound
	}
	return cloneCentralFinding(f), nil
}

func (m *MemStore) ListCentralFindings(_ context.Context, q FindingQuery) ([]CentralFinding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	wantTarget := strings.TrimSpace(q.TargetID)
	wantDomain := strings.ToLower(strings.TrimSpace(q.MainDomain))
	wantTask := strings.TrimSpace(q.TaskID)
	wantStatus := strings.ToLower(strings.TrimSpace(q.Status))
	wantSev := strings.ToLower(strings.TrimSpace(q.Severity))

	out := make([]CentralFinding, 0)
	for _, f := range m.findings {
		if wantTarget != "" && f.TargetID != wantTarget {
			continue
		}
		if wantDomain != "" && strings.ToLower(f.MainDomain) != wantDomain {
			continue
		}
		if wantTask != "" && f.SourceTaskID != wantTask && f.LastTaskID != wantTask && f.RunID != wantTask {
			continue
		}
		if wantStatus != "" && wantStatus != "all" && strings.ToLower(f.Status) != wantStatus {
			continue
		}
		if wantSev != "" && wantSev != "all" && strings.ToLower(f.Severity) != wantSev {
			continue
		}
		out = append(out, cloneCentralFinding(f))
	}

	slices.SortFunc(out, func(a, b CentralFinding) int {
		ra, rb := SeverityRank(a.Severity), SeverityRank(b.Severity)
		if ra != rb {
			return rb - ra
		}
		if b.LastSeenAt.After(a.LastSeenAt) {
			return 1
		}
		if a.LastSeenAt.After(b.LastSeenAt) {
			return -1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func (m *MemStore) UpdateCentralFindingStatus(_ context.Context, findingID, taskID, toStatus, reason, changedBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.findings[findingID]
	if !ok {
		return ErrNotFound
	}
	normTo := NormalizeFindingStatus(toStatus)
	now := time.Now().UTC()
	prevStatus := f.Status
	f.Status = normTo
	f.RetestStatus = normTo
	f.RetestNote = strings.TrimSpace(reason)
	f.RetestedAt = &now
	if now.After(f.LastSeenAt) {
		f.LastSeenAt = now
	}
	m.findings[findingID] = f

	if strings.TrimSpace(changedBy) == "" {
		changedBy = "system"
	}
	histID := DeterministicHistoryID(findingID, taskID, prevStatus, normTo, fmt.Sprintf("%d", now.UnixNano()))
	if _, exists := m.findingHist[histID]; !exists {
		m.findingHist[histID] = FindingStatusHistoryRecord{
			ID:         histID,
			FindingID:  findingID,
			TaskID:     taskID,
			FromStatus: prevStatus,
			ToStatus:   normTo,
			Reason:     strings.TrimSpace(reason),
			ChangedBy:  changedBy,
			Operator:   changedBy,
			CreatedAt:  now,
		}
		m.findingHistOrder = append(m.findingHistOrder, histID)
	}
	return nil
}

func (m *MemStore) UpdateCentralFindingTriage(_ context.Context, findingID string, patch FindingTriagePatch) (CentralFinding, FindingStatusHistoryRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := strings.TrimSpace(findingID)
	f, ok := m.findings[id]
	if !ok {
		return CentralFinding{}, FindingStatusHistoryRecord{}, ErrNotFound
	}

	now := time.Now().UTC()
	prevStatus := NormalizeFindingStatus(f.Status)
	nextStatus := prevStatus
	if strings.TrimSpace(patch.Status) != "" {
		nextStatus = NormalizeFindingStatus(patch.Status)
	}
	prevSev := NormalizeFindingSeverity(f.Severity)
	nextSev := prevSev
	if strings.TrimSpace(patch.Severity) != "" {
		nextSev = NormalizeFindingSeverity(patch.Severity)
	}

	reason := strings.TrimSpace(patch.Reason)
	if nextSev != prevSev {
		sevNote := fmt.Sprintf("severity: %s -> %s", prevSev, nextSev)
		if reason == "" {
			reason = sevNote
		} else if !strings.Contains(reason, sevNote) {
			reason = sevNote + "; " + reason
		}
	}

	f.Status = nextStatus
	f.RetestStatus = nextStatus
	f.Severity = nextSev
	if reason != "" {
		f.RetestNote = reason
	}
	f.RetestedAt = &now
	if now.After(f.LastSeenAt) {
		f.LastSeenAt = now
	}
	m.findings[id] = f

	taskID := strings.TrimSpace(patch.TaskID)
	if taskID == "" {
		taskID = f.SourceTaskID
	}
	operator := strings.TrimSpace(patch.Operator)
	histID := DeterministicHistoryID(id, taskID, prevStatus, nextStatus, nextSev, fmt.Sprintf("%d", now.UnixNano()))
	hist := FindingStatusHistoryRecord{
		ID:         histID,
		FindingID:  id,
		TaskID:     taskID,
		FromStatus: prevStatus,
		ToStatus:   nextStatus,
		Reason:     reason,
		ChangedBy:  operator,
		Operator:   operator,
		CreatedAt:  now,
	}
	m.findingHist[histID] = hist
	m.findingHistOrder = append(m.findingHistOrder, histID)

	return cloneCentralFinding(f), hist, nil
}

func (m *MemStore) RecordFindingStatusHistory(_ context.Context, rec FindingStatusHistoryRecord) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = DeterministicHistoryID(rec.FindingID, rec.TaskID, rec.FromStatus, rec.ToStatus)
	}
	if _, exists := m.findingHist[rec.ID]; exists {
		return false, nil
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(rec.ChangedBy) == "" && strings.TrimSpace(rec.Operator) != "" {
		rec.ChangedBy = strings.TrimSpace(rec.Operator)
	}
	if strings.TrimSpace(rec.ChangedBy) == "" {
		rec.ChangedBy = "system"
	}
	rec.Operator = rec.ChangedBy
	rec.ToStatus = NormalizeFindingStatus(rec.ToStatus)
	m.findingHist[rec.ID] = rec
	m.findingHistOrder = append(m.findingHistOrder, rec.ID)
	return true, nil
}

func (m *MemStore) ListFindingStatusHistory(_ context.Context, findingID string) ([]FindingStatusHistoryRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]FindingStatusHistoryRecord, 0)
	for _, id := range m.findingHistOrder {
		if r := m.findingHist[id]; r.FindingID == findingID {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b FindingStatusHistoryRecord) int {
		if b.CreatedAt.After(a.CreatedAt) {
			return 1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out, nil
}

func cloneTargetRecord(t TargetRecord) TargetRecord {
	cp := t
	cp.Hosts = slices.Clone(t.Hosts)
	if cp.Hosts == nil {
		cp.Hosts = []string{}
	}
	return cp
}

func cloneCentralFinding(f CentralFinding) CentralFinding {
	cp := f
	cp.EvidenceIDs = slices.Clone(f.EvidenceIDs)
	if cp.EvidenceIDs == nil {
		cp.EvidenceIDs = []string{}
	}
	cp.Evidence = make([]FindingEvidenceItem, len(f.Evidence))
	for i, it := range f.Evidence {
		it.TrafficIDs = slices.Clone(it.TrafficIDs)
		cp.Evidence[i] = it
	}
	if f.RetestedAt != nil {
		t := *f.RetestedAt
		cp.RetestedAt = &t
	}
	return cp
}
