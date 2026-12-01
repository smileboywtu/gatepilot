package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

var ErrIntentNotFound = errors.New("engine: intent not found")

// TaskStateReader provides read-only access to persisted task facts, findings, anchors, and constraints
// so Workers build their initial prompt strictly from store records rather than Planner conversation state.
type TaskStateReader interface {
	TaskProjectAndTarget() (projectID, taskID, targetURL string, constraints []agent.Constraint)
	AnchoredFactsAndFindings(assetIDs []string) (facts []ExplorationNode, findings []Finding)
}

// IntentContext is the store-backed context bundle injected into a Worker when it claims an Intent.
// Planner and Workers never share LLM message histories or pass live in-memory Planner structs directly.
type IntentContext struct {
	Intent      Intent
	TargetURL   string
	Assets      []graph.AssetNode
	Facts       []ExplorationNode
	Findings    []Finding
	Constraints []agent.Constraint
}

// FormatWorkerPrompt renders the store-injected IntentContext into a structured Worker initial prompt.
func (ic IntentContext) FormatWorkerPrompt() string {
	var b strings.Builder
	fmt.Fprintf(&b, "目标 URL: %s\n", ic.TargetURL)
	fmt.Fprintf(&b, "当前探索意图 [%s]: %s\n", ic.Intent.ID, ic.Intent.Title)
	fmt.Fprintf(&b, "执行指令: %s\n", ic.Intent.Instruction)
	if ic.Intent.TargetHint != "" {
		fmt.Fprintf(&b, "目标提示: %s\n", ic.Intent.TargetHint)
	}
	if len(ic.Intent.AssetIDs) > 0 {
		fmt.Fprintf(&b, "关联资产 ID: %s\n", strings.Join(ic.Intent.AssetIDs, ", "))
	}

	if len(ic.Assets) > 0 {
		b.WriteString("\n关联资产上下文 (来自 GraphStore):\n")
		for _, a := range ic.Assets {
			fmt.Fprintf(&b, "- [%s] (%s) %s", a.ID, a.NodeType, a.Name)
			if len(a.Metadata) > 0 {
				if rawMeta, err := json.Marshal(a.Metadata); err == nil && string(rawMeta) != "{}" {
					fmt.Fprintf(&b, " | metadata=%s", truncateSnippet(string(rawMeta), 320))
				}
			}
			b.WriteByte('\n')
		}
	}

	if len(ic.Facts) > 0 {
		b.WriteString("\n关联历史事实 (Anchored Facts):\n")
		for _, f := range ic.Facts {
			fmt.Fprintf(&b, "- [%s] %s", f.ID, f.Label)
			if strings.TrimSpace(f.Summary) != "" {
				fmt.Fprintf(&b, " — %s", truncateSnippet(f.Summary, 240))
			}
			b.WriteByte('\n')
		}
	}

	if len(ic.Findings) > 0 {
		b.WriteString("\n关联已有缺陷 (Anchored Findings):\n")
		for _, f := range ic.Findings {
			fmt.Fprintf(&b, "- [%s] (%s) %s @ %s: %s\n", f.ID, strings.ToUpper(f.Severity), f.Title, f.EntryPoint, truncateSnippet(f.Summary, 200))
		}
	}

	b.WriteString("\n安全约束:\n")
	for _, c := range ic.Constraints {
		fmt.Fprintf(&b, "- %s\n", formatConstraintLine(c))
	}
	return b.String()
}

// FrontierStore defines the decoupled task-state store boundary between Planner and the Worker pool.
type FrontierStore interface {
	EnqueueIntent(ctx context.Context, intent Intent) error
	ClaimNextIntent(ctx context.Context, taskID, workerID string) (*Intent, error)
	CompleteIntent(ctx context.Context, intentID, status, summary, errMsg string) error
	CancelIntent(ctx context.Context, intentID, reason string) (Intent, error)
	GetIntent(ctx context.Context, intentID string) (Intent, bool)
	ListIntents(ctx context.Context, taskID string) []Intent
	QueuedCount(ctx context.Context, taskID string) int
	DeleteByTask(taskID string) int
	GetIntentContextFromStore(ctx context.Context, intentID string, graphStore graph.GraphStore, state TaskStateReader) (IntentContext, error)
}

// MemFrontierStore is a thread-safe in-memory FrontierStore implementation.
type MemFrontierStore struct {
	mu      sync.RWMutex
	order   []string
	intents map[string]*Intent
}

// NewMemFrontierStore creates an empty thread-safe MemFrontierStore.
func NewMemFrontierStore() *MemFrontierStore {
	return &MemFrontierStore{
		order:   make([]string, 0),
		intents: make(map[string]*Intent),
	}
}

func cloneIntent(it *Intent) Intent {
	cp := *it
	cp.AssetIDs = slices.Clone(it.AssetIDs)
	if it.StartedAt != nil {
		t := *it.StartedAt
		cp.StartedAt = &t
	}
	if it.FinishedAt != nil {
		t := *it.FinishedAt
		cp.FinishedAt = &t
	}
	return cp
}

// EnqueueIntent persists a new queued Intent into the Frontier store.
func (s *MemFrontierStore) EnqueueIntent(_ context.Context, intent Intent) error {
	if strings.TrimSpace(intent.ID) == "" || strings.TrimSpace(intent.TaskID) == "" {
		return errors.New("intent id and task_id are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	cp := intent
	cp.AssetIDs = slices.Clone(intent.AssetIDs)
	if cp.Status == "" {
		cp.Status = "queued"
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	if _, exists := s.intents[cp.ID]; !exists {
		s.order = append(s.order, cp.ID)
	}
	s.intents[cp.ID] = &cp
	return nil
}

// ClaimNextIntent atomically claims the highest-priority queued Intent for workerID.
func (s *MemFrontierStore) ClaimNextIntent(_ context.Context, taskID, workerID string) (*Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var best *Intent
	bestScore := -1
	for _, id := range s.order {
		it := s.intents[id]
		if it == nil || it.TaskID != taskID || it.Status != "queued" {
			continue
		}
		score := priorityRank(it.Priority)
		if score > bestScore {
			bestScore = score
			best = it
		}
	}
	if best == nil {
		return nil, nil
	}

	now := time.Now().UTC()
	best.Status = "running"
	best.WorkerID = workerID
	best.StartedAt = &now
	cp := cloneIntent(best)
	return &cp, nil
}

// CompleteIntent transitions a running Intent to done/failed (never overwriting an already-cancelled Intent).
func (s *MemFrontierStore) CompleteIntent(_ context.Context, intentID, status, summary, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	it, ok := s.intents[intentID]
	if !ok {
		return ErrIntentNotFound
	}
	if it.Status == "cancelled" {
		return nil
	}
	now := time.Now().UTC()
	it.Status = status
	it.Summary = summary
	it.Error = errMsg
	it.FinishedAt = &now
	return nil
}

// CancelIntent marks an Intent as cancelled with the given reason.
func (s *MemFrontierStore) CancelIntent(_ context.Context, intentID, reason string) (Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	it, ok := s.intents[intentID]
	if !ok {
		return Intent{}, ErrIntentNotFound
	}
	now := time.Now().UTC()
	it.Status = "cancelled"
	it.Error = strings.TrimSpace(reason)
	if it.Summary == "" {
		it.Summary = "已由 Planner 中止：" + strings.TrimSpace(reason)
	}
	it.FinishedAt = &now
	return cloneIntent(it), nil
}

// GetIntent returns a copy of an Intent by ID.
func (s *MemFrontierStore) GetIntent(_ context.Context, intentID string) (Intent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	it, ok := s.intents[intentID]
	if !ok {
		return Intent{}, false
	}
	return cloneIntent(it), true
}

// ListIntents returns snapshots of all Intents for taskID in insertion order.
func (s *MemFrontierStore) ListIntents(_ context.Context, taskID string) []Intent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Intent, 0)
	for _, id := range s.order {
		if it := s.intents[id]; it != nil && (taskID == "" || it.TaskID == taskID) {
			out = append(out, cloneIntent(it))
		}
	}
	return out
}

// QueuedCount returns the number of queued Intents waiting to be claimed for taskID.
func (s *MemFrontierStore) QueuedCount(_ context.Context, taskID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	n := 0
	for _, id := range s.order {
		if it := s.intents[id]; it != nil && (taskID == "" || it.TaskID == taskID) && it.Status == "queued" {
			n++
		}
	}
	return n
}

// DeleteByTask removes all intents belonging to taskID and returns the removed count.
func (s *MemFrontierStore) DeleteByTask(taskID string) int {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	removed := 0
	filtered := make([]string, 0, len(s.order))
	for _, id := range s.order {
		if it := s.intents[id]; it != nil && it.TaskID == taskID {
			delete(s.intents, id)
			removed++
			continue
		}
		filtered = append(filtered, id)
	}
	s.order = filtered
	return removed
}

// GetIntentContextFromStore builds a Worker's execution context exclusively by querying
// FrontierStore, GraphStore (for referenced AssetIDs + company->domain->url ancestors), and TaskStateReader.
func (s *MemFrontierStore) GetIntentContextFromStore(ctx context.Context, intentID string, graphStore graph.GraphStore, state TaskStateReader) (IntentContext, error) {
	intent, ok := s.GetIntent(ctx, intentID)
	if !ok {
		return IntentContext{}, ErrIntentNotFound
	}

	var projectID, taskID, targetURL string
	var constraints []agent.Constraint
	if state != nil {
		projectID, taskID, targetURL, constraints = state.TaskProjectAndTarget()
	}

	var resolvedAssets []graph.AssetNode
	resolvedAssetIDs := make([]string, 0, len(intent.AssetIDs))

	if graphStore != nil && projectID != "" {
		ag, err := graphStore.GetAssetGraph(ctx, projectID)
		if err == nil && len(ag.Nodes) > 0 {
			byID := make(map[string]graph.AssetNode, len(ag.Nodes))
			for _, n := range ag.Nodes {
				byID[n.ID] = n
			}
			// Map child -> parent edges so we can include company -> domain -> url hierarchy metadata.
			parentsByChild := make(map[string][]string, len(ag.Edges))
			for _, e := range ag.Edges {
				parentsByChild[e.TargetNodeID] = append(parentsByChild[e.TargetNodeID], e.SourceNodeID)
			}

			selected := make(map[string]struct{})
			var collectWithAncestors func(id string)
			collectWithAncestors = func(id string) {
				if id == "" {
					return
				}
				if _, seen := selected[id]; seen {
					return
				}
				if _, exists := byID[id]; !exists {
					return
				}
				selected[id] = struct{}{}
				for _, pid := range parentsByChild[id] {
					collectWithAncestors(pid)
				}
			}

			if len(intent.AssetIDs) > 0 {
				for _, aid := range intent.AssetIDs {
					collectWithAncestors(strings.TrimSpace(aid))
				}
			} else {
				// Anti-cross-site guard: when intent does not specify explicit asset_ids,
				// strictly filter global project assets to the current task's target main_domain.
				targetMainDomain, _ := db.ExtractMainDomain(targetURL)
				for _, n := range ag.Nodes {
					if targetMainDomain != "" && !assetBelongsToMainDomain(n, targetMainDomain) {
						continue
					}
					collectWithAncestors(n.ID)
				}
			}

			// Preserve stable ordering from AssetGraph.
			for _, n := range ag.Nodes {
				if _, ok := selected[n.ID]; ok {
					resolvedAssets = append(resolvedAssets, n)
					resolvedAssetIDs = append(resolvedAssetIDs, n.ID)
				}
			}
		}
	}

	// Query facts & findings anchored to those assets.
	var facts []ExplorationNode
	var findings []Finding
	if state != nil {
		lookupIDs := intent.AssetIDs
		if len(lookupIDs) == 0 {
			lookupIDs = resolvedAssetIDs
		}
		facts, findings = state.AnchoredFactsAndFindings(lookupIDs)
	}

	// Also supplement with persisted findings from GraphStore if not already present.
	if graphStore != nil && taskID != "" && len(findings) == 0 {
		if gFindings, err := graphStore.ListFindings(ctx, taskID); err == nil && len(gFindings) > 0 {
			for _, gf := range gFindings {
				findings = append(findings, Finding{
					ID:           gf.ID,
					TaskID:       gf.RunID,
					ProjectID:    gf.ProjectID,
					Severity:     gf.Severity,
					Title:        gf.Title,
					EntryPoint:   gf.EntryPoint,
					AuthMethod:   gf.AuthMethod,
					Remediation:  gf.Remediation,
					EvidenceIDs:  slices.Clone(gf.EvidenceIDs),
					RetestStatus: gf.RetestStatus,
					CreatedAt:    gf.CreatedAt,
				})
			}
		}
	}

	return IntentContext{
		Intent:      intent,
		TargetURL:   targetURL,
		Assets:      resolvedAssets,
		Facts:       facts,
		Findings:    findings,
		Constraints: slices.Clone(constraints),
	}, nil
}
