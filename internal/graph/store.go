package graph

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned when a requested graph entity does not exist.
var ErrNotFound = errors.New("graph record not found")

// GraphStore abstracts persistence for Dual Graph entities (Asset Graph, Exploration Graph, Runs, and Findings).
type GraphStore interface {
	SaveAssetGraph(ctx context.Context, g AssetGraph) error
	GetAssetGraph(ctx context.Context, projectID string) (AssetGraph, error)
	UpsertAssetNode(ctx context.Context, node AssetNode) error
	UpsertAssetEdge(ctx context.Context, edge AssetEdge) error
	DeleteAssetNodes(ctx context.Context, nodeIDs []string) (int64, error)

	CreateRun(ctx context.Context, run AssessmentRun) error
	UpdateRun(ctx context.Context, run AssessmentRun) error
	GetRun(ctx context.Context, runID string) (AssessmentRun, error)
	ListRuns(ctx context.Context, projectID string) ([]AssessmentRun, error)

	AddExplorationStep(ctx context.Context, step ExplorationStep) error
	GetExplorationGraph(ctx context.Context, runID string) (ExplorationGraph, error)

	SaveFinding(ctx context.Context, f Finding) error
	ListFindings(ctx context.Context, runID string) ([]Finding, error)
	UpdateFindingRetestStatus(ctx context.Context, findingID, status string) error
}

// MemGraphStore is a thread-safe in-memory GraphStore for zero-DB local runs and unit tests.
type MemGraphStore struct {
	mu          sync.RWMutex
	assetNodes  map[string]map[string]AssetNode // projectID -> nodeID -> AssetNode
	assetNOrder map[string][]string             // projectID -> ordered nodeIDs
	assetEdges  map[string]map[string]AssetEdge // projectID -> edgeID -> AssetEdge
	assetEOrder map[string][]string             // projectID -> ordered edgeIDs

	runs     map[string]AssessmentRun
	runOrder []string

	stepsByRun map[string][]ExplorationStep

	findings     map[string]Finding
	findingsByID []string
}

// NewMemGraphStore initializes an empty thread-safe MemGraphStore.
func NewMemGraphStore() *MemGraphStore {
	return &MemGraphStore{
		assetNodes:  make(map[string]map[string]AssetNode),
		assetNOrder: make(map[string][]string),
		assetEdges:  make(map[string]map[string]AssetEdge),
		assetEOrder: make(map[string][]string),
		runs:        make(map[string]AssessmentRun),
		stepsByRun:  make(map[string][]ExplorationStep),
		findings:    make(map[string]Finding),
	}
}

func (m *MemGraphStore) SaveAssetGraph(_ context.Context, g AssetGraph) error {
	if g.ProjectID == "" {
		return errors.New("project_id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	nodesMap := make(map[string]AssetNode, len(g.Nodes))
	nodeOrd := make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		cp := cloneAssetNode(n)
		if cp.ProjectID == "" {
			cp.ProjectID = g.ProjectID
		}
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = now
		}
		if _, exists := nodesMap[cp.ID]; !exists {
			nodeOrd = append(nodeOrd, cp.ID)
		}
		nodesMap[cp.ID] = cp
	}

	edgesMap := make(map[string]AssetEdge, len(g.Edges))
	edgeOrd := make([]string, 0, len(g.Edges))
	for _, e := range g.Edges {
		cp := e
		if cp.ProjectID == "" {
			cp.ProjectID = g.ProjectID
		}
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = now
		}
		if _, exists := edgesMap[cp.ID]; !exists {
			edgeOrd = append(edgeOrd, cp.ID)
		}
		edgesMap[cp.ID] = cp
	}

	m.assetNodes[g.ProjectID] = nodesMap
	m.assetNOrder[g.ProjectID] = nodeOrd
	m.assetEdges[g.ProjectID] = edgesMap
	m.assetEOrder[g.ProjectID] = edgeOrd
	return nil
}

func (m *MemGraphStore) GetAssetGraph(_ context.Context, projectID string) (AssetGraph, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := AssetGraph{
		ProjectID: projectID,
		Nodes:     make([]AssetNode, 0),
		Edges:     make([]AssetEdge, 0),
	}
	if nMap, ok := m.assetNodes[projectID]; ok {
		for _, id := range m.assetNOrder[projectID] {
			if n, exists := nMap[id]; exists {
				out.Nodes = append(out.Nodes, cloneAssetNode(n))
			}
		}
	}
	if eMap, ok := m.assetEdges[projectID]; ok {
		for _, id := range m.assetEOrder[projectID] {
			if e, exists := eMap[id]; exists {
				out.Edges = append(out.Edges, e)
			}
		}
	}
	return out, nil
}

func (m *MemGraphStore) UpsertAssetNode(_ context.Context, node AssetNode) error {
	if node.ID == "" || node.ProjectID == "" {
		return errors.New("asset node id and project_id are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.assetNodes[node.ProjectID] == nil {
		m.assetNodes[node.ProjectID] = make(map[string]AssetNode)
	}
	cp := cloneAssetNode(node)
	now := time.Now().UTC()
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	if cp.FirstSeenAt.IsZero() {
		cp.FirstSeenAt = cp.CreatedAt
	}
	if cp.LastSeenAt.IsZero() {
		cp.LastSeenAt = cp.CreatedAt
	}
	if existing, exists := m.assetNodes[cp.ProjectID][cp.ID]; exists {
		merged := cloneAssetNode(existing)
		if strings.TrimSpace(cp.NodeType) != "" {
			merged.NodeType = cp.NodeType
		}
		if strings.TrimSpace(cp.Name) != "" {
			merged.Name = cp.Name
		}
		merged.Metadata = mergeAssetMetadataLossless(existing.Metadata, cp.Metadata)
		if merged.FirstSeenAt.IsZero() {
			merged.FirstSeenAt = merged.CreatedAt
		}
		if merged.LastSeenAt.IsZero() {
			merged.LastSeenAt = merged.CreatedAt
		}
		if !cp.FirstSeenAt.IsZero() && (merged.FirstSeenAt.IsZero() || cp.FirstSeenAt.Before(merged.FirstSeenAt)) {
			merged.FirstSeenAt = cp.FirstSeenAt
		}
		if !cp.LastSeenAt.IsZero() && (merged.LastSeenAt.IsZero() || cp.LastSeenAt.After(merged.LastSeenAt)) {
			merged.LastSeenAt = cp.LastSeenAt
		}
		if !cp.CreatedAt.IsZero() && (merged.CreatedAt.IsZero() || cp.CreatedAt.Before(merged.CreatedAt)) {
			merged.CreatedAt = cp.CreatedAt
		}
		m.assetNodes[cp.ProjectID][cp.ID] = merged
		return nil
	}
	m.assetNOrder[cp.ProjectID] = append(m.assetNOrder[cp.ProjectID], cp.ID)
	m.assetNodes[cp.ProjectID][cp.ID] = cp
	return nil
}

// DeleteAssetNodes removes the specified asset nodes and any edges incident to them across projects.
func (m *MemGraphStore) DeleteAssetNodes(_ context.Context, nodeIDs []string) (int64, error) {
	if len(nodeIDs) == 0 {
		return 0, nil
	}
	rmSet := make(map[string]struct{}, len(nodeIDs))
	for _, id := range nodeIDs {
		if id = strings.TrimSpace(id); id != "" {
			rmSet[id] = struct{}{}
		}
	}
	if len(rmSet) == 0 {
		return 0, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var deleted int64
	for projID, nodes := range m.assetNodes {
		changed := false
		for id := range rmSet {
			if _, ok := nodes[id]; ok {
				delete(nodes, id)
				deleted++
				changed = true
			}
		}
		if changed {
			kept := make([]string, 0, len(m.assetNOrder[projID]))
			for _, id := range m.assetNOrder[projID] {
				if _, ok := nodes[id]; ok {
					kept = append(kept, id)
				}
			}
			m.assetNOrder[projID] = kept
		}
	}
	for projID, edges := range m.assetEdges {
		changed := false
		for eid, e := range edges {
			_, srcRm := rmSet[e.SourceNodeID]
			_, dstRm := rmSet[e.TargetNodeID]
			if srcRm || dstRm {
				delete(edges, eid)
				changed = true
			}
		}
		if changed {
			kept := make([]string, 0, len(m.assetEOrder[projID]))
			for _, eid := range m.assetEOrder[projID] {
				if _, ok := edges[eid]; ok {
					kept = append(kept, eid)
				}
			}
			m.assetEOrder[projID] = kept
		}
	}
	return deleted, nil
}

func mergeAssetMetadataLossless(existing, incoming map[string]any) map[string]any {
	out := make(map[string]any, len(existing)+len(incoming))
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range incoming {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok {
			trimmed := strings.TrimSpace(s)
			if trimmed == "" {
				continue
			}
			if k == "auth_method" && strings.EqualFold(trimmed, "unknown") {
				if prev, ok := out[k].(string); ok && strings.TrimSpace(prev) != "" && !strings.EqualFold(strings.TrimSpace(prev), "unknown") {
					continue
				}
			}
			out[k] = s
			continue
		}
		if k == "observed_defenses" {
			mergedDefs := unionStringSlices(toStringSlice(out[k]), toStringSlice(v))
			if len(mergedDefs) > 0 {
				out[k] = mergedDefs
			}
			continue
		}
		if ss, ok := v.([]string); ok && len(ss) == 0 {
			continue
		}
		if sa, ok := v.([]any); ok && len(sa) == 0 {
			continue
		}
		out[k] = v
	}
	return out
}

func toStringSlice(v any) []string {
	switch xs := v.(type) {
	case []string:
		return xs
	case []any:
		out := make([]string, 0, len(xs))
		for _, it := range xs {
			if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func unionStringSlices(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range append(append([]string{}, a...), b...) {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func (m *MemGraphStore) UpsertAssetEdge(_ context.Context, edge AssetEdge) error {
	if edge.ID == "" || edge.ProjectID == "" {
		return errors.New("asset edge id and project_id are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.assetEdges[edge.ProjectID] == nil {
		m.assetEdges[edge.ProjectID] = make(map[string]AssetEdge)
	}
	cp := edge
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	if _, exists := m.assetEdges[cp.ProjectID][cp.ID]; !exists {
		m.assetEOrder[cp.ProjectID] = append(m.assetEOrder[cp.ProjectID], cp.ID)
	}
	m.assetEdges[cp.ProjectID][cp.ID] = cp
	return nil
}

func (m *MemGraphStore) CreateRun(_ context.Context, run AssessmentRun) error {
	if run.ID == "" || run.ProjectID == "" {
		return errors.New("run id and project_id are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := cloneRun(run)
	if cp.Status == "" {
		cp.Status = RunStatusPending
	}
	if cp.StartedAt.IsZero() {
		cp.StartedAt = time.Now().UTC()
	}
	if _, exists := m.runs[cp.ID]; !exists {
		m.runOrder = append(m.runOrder, cp.ID)
	}
	m.runs[cp.ID] = cp
	return nil
}

func (m *MemGraphStore) UpdateRun(_ context.Context, run AssessmentRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.runs[run.ID]; !exists {
		return ErrNotFound
	}
	cp := cloneRun(run)
	m.runs[cp.ID] = cp
	return nil
}

func (m *MemGraphStore) GetRun(_ context.Context, runID string) (AssessmentRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	run, ok := m.runs[runID]
	if !ok {
		return AssessmentRun{}, ErrNotFound
	}
	return cloneRun(run), nil
}

func (m *MemGraphStore) ListRuns(_ context.Context, projectID string) ([]AssessmentRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]AssessmentRun, 0)
	for i := len(m.runOrder) - 1; i >= 0; i-- {
		run := m.runs[m.runOrder[i]]
		if projectID != "" && run.ProjectID != projectID {
			continue
		}
		out = append(out, cloneRun(run))
	}
	return out, nil
}

func (m *MemGraphStore) AddExplorationStep(_ context.Context, step ExplorationStep) error {
	if step.ID == "" || step.RunID == "" {
		return errors.New("exploration step id and run_id are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := step
	if cp.Outcome == "" {
		cp.Outcome = OutcomePending
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	m.stepsByRun[cp.RunID] = append(m.stepsByRun[cp.RunID], cp)
	return nil
}

func (m *MemGraphStore) GetExplorationGraph(_ context.Context, runID string) (ExplorationGraph, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var projectID string
	if run, ok := m.runs[runID]; ok {
		projectID = run.ProjectID
	}
	steps := slices.Clone(m.stepsByRun[runID])
	if steps == nil {
		steps = make([]ExplorationStep, 0)
	}
	edges := BuildExplorationEdges(steps)
	return ExplorationGraph{
		RunID:     runID,
		ProjectID: projectID,
		Steps:     steps,
		Edges:     edges,
	}, nil
}

func (m *MemGraphStore) SaveFinding(_ context.Context, f Finding) error {
	if f.ID == "" || f.RunID == "" {
		return errors.New("finding id and run_id are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := cloneFinding(f)
	if cp.RetestStatus == "" {
		cp.RetestStatus = RetestStatusOpen
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	if _, exists := m.findings[cp.ID]; !exists {
		m.findingsByID = append(m.findingsByID, cp.ID)
	}
	m.findings[cp.ID] = cp
	return nil
}

func (m *MemGraphStore) ListFindings(_ context.Context, runID string) ([]Finding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Finding, 0)
	for _, id := range m.findingsByID {
		f := m.findings[id]
		if runID != "" && f.RunID != runID {
			continue
		}
		out = append(out, cloneFinding(f))
	}
	return out, nil
}

func (m *MemGraphStore) UpdateFindingRetestStatus(_ context.Context, findingID, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	f, ok := m.findings[findingID]
	if !ok {
		return ErrNotFound
	}
	f.RetestStatus = status
	m.findings[findingID] = f
	return nil
}

// BuildExplorationEdges builds sequential and asset-link edges for Vue Flow rendering.
func BuildExplorationEdges(steps []ExplorationStep) []ExplorationEdge {
	edges := make([]ExplorationEdge, 0, len(steps)*2)
	for i, s := range steps {
		if i > 0 {
			prev := steps[i-1]
			edges = append(edges, ExplorationEdge{
				ID:       fmt.Sprintf("e_step_%s_%s", prev.ID, s.ID),
				Source:   prev.ID,
				Target:   s.ID,
				Relation: RelNextStep,
			})
		}
		if s.AssetNodeID != "" {
			edges = append(edges, ExplorationEdge{
				ID:       fmt.Sprintf("e_asset_%s_%s", s.ID, s.AssetNodeID),
				Source:   s.ID,
				Target:   s.AssetNodeID,
				Relation: RelTargetsAsset,
			})
		}
	}
	return edges
}

func cloneAssetNode(n AssetNode) AssetNode {
	cp := n
	if n.Metadata != nil {
		cp.Metadata = maps.Clone(n.Metadata)
	} else {
		cp.Metadata = make(map[string]any)
	}
	return cp
}

func cloneRun(r AssessmentRun) AssessmentRun {
	cp := r
	if r.FinishedAt != nil {
		t := *r.FinishedAt
		cp.FinishedAt = &t
	}
	return cp
}

func cloneFinding(f Finding) Finding {
	cp := f
	if f.EvidenceIDs != nil {
		cp.EvidenceIDs = slices.Clone(f.EvidenceIDs)
	} else {
		cp.EvidenceIDs = make([]string, 0)
	}
	return cp
}
