package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

const (
	CompactionModeMinor = "minor"
	CompactionModeMajor = "major"
)

// GraphCompactor tracks planner rounds, cold_since_round stamps, and orchestrates
// asynchronous Minor/Major compaction of settled cold subgraphs into digest nodes.
type GraphCompactor struct {
	mu              sync.Mutex
	params          ColdParams
	roundNo         int
	coldSince       map[string]int
	running         bool
	lastCompactedAt time.Time
	nowFn           func() time.Time
	bgWG            sync.WaitGroup
}

// NewGraphCompactor creates a GraphCompactor with normalized ColdParams.
func NewGraphCompactor(params ColdParams) *GraphCompactor {
	return &GraphCompactor{
		params:    params.Normalize(),
		coldSince: make(map[string]int),
		nowFn:     func() time.Time { return time.Now().UTC() },
	}
}

// SetParams updates compaction parameters (primarily for tests and tuning).
func (c *GraphCompactor) SetParams(params ColdParams) {
	c.mu.Lock()
	c.params = params.Normalize()
	c.mu.Unlock()
}

// Params returns a copy of the current ColdParams.
func (c *GraphCompactor) Params() ColdParams {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.params
}

// RoundNo returns the current planner round counter maintained by the compactor.
func (c *GraphCompactor) RoundNo() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.roundNo
}

// Wait blocks until any in-flight background compaction goroutine completes.
func (c *GraphCompactor) Wait() {
	c.bgWG.Wait()
}

// Maintain performs the synchronous, zero-LLM hot/cold bookkeeping pass:
// bumps round_no, updates cold_since_round stamps on nodes, and returns coverage counts.
func (c *GraphCompactor) Maintain(runner *TaskRunner) (int, HotColdReport) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.roundNo++
	roundNo := c.roundNo

	runner.mu.Lock()
	report := AnalyzeHotCold(runner.nodes, runner.edges, c.coldSince, roundNo, c.params)
	runner.mu.Unlock()

	return roundNo, report
}

// OnPlannerRound is called synchronously on every Planner wake-up.
// It runs zero-LLM hot/cold maintenance and, when Minor or Major thresholds are met
// (and not already running or in cooldown), spawns a background compaction goroutine.
func (c *GraphCompactor) OnPlannerRound(ctx context.Context, runner *TaskRunner) {
	if c == nil || runner == nil {
		return
	}

	c.mu.Lock()
	c.roundNo++
	roundNo := c.roundNo

	runner.mu.Lock()
	report := AnalyzeHotCold(runner.nodes, runner.edges, c.coldSince, roundNo, c.params)
	runner.mu.Unlock()

	mode := ""
	if report.ActiveDigestCnt >= c.params.MajorThreshold {
		mode = CompactionModeMajor
	} else if report.UncoveredCount >= c.params.MinorThreshold {
		mode = CompactionModeMinor
	}

	now := c.nowFn()
	inCooldown := !c.lastCompactedAt.IsZero() && now.Sub(c.lastCompactedAt) < c.params.Cooldown
	if mode == "" || c.running || inCooldown {
		c.mu.Unlock()
		return
	}

	c.running = true
	c.bgWG.Add(1)
	c.mu.Unlock()

	go c.runCompaction(ctx, runner, mode, roundNo)
}

func (c *GraphCompactor) runCompaction(ctx context.Context, runner *TaskRunner, mode string, snapshotRound int) {
	defer func() {
		c.mu.Lock()
		c.running = false
		c.lastCompactedAt = c.nowFn()
		c.mu.Unlock()
		c.bgWG.Done()
	}()

	// 1. Snapshot graph and cold stamps under lock ordering c.mu -> runner.mu.
	c.mu.Lock()
	params := c.params
	coldSinceSnap := make(map[string]int, len(c.coldSince))
	for k, v := range c.coldSince {
		coldSinceSnap[k] = v
	}
	runner.mu.RLock()
	nodesSnap := make([]ExplorationNode, len(runner.nodes))
	copy(nodesSnap, runner.nodes)
	edgesSnap := slices.Clone(runner.edges)
	runner.mu.RUnlock()
	c.mu.Unlock()

	// 2. Determine candidate cold nodes and group into connected blocks.
	hotSet := ComputeHotSet(nodesSnap, edgesSnap)
	structuralCold := make(map[string]bool)
	for _, n := range nodesSnap {
		if n.NodeType != NodeTypeDigest && !hotSet[n.ID] {
			structuralCold[n.ID] = true
		}
	}
	eligibleCold := ComputeEligibleCold(structuralCold, coldSinceSnap, snapshotRound, params.DebounceRounds)
	activeDigests, coveredBy := ComputeDigestCoverage(nodesSnap, edgesSnap)

	candidates := make(map[string]bool, len(eligibleCold))
	for id := range eligibleCold {
		if mode == CompactionModeMajor {
			candidates[id] = true
		} else if _, covered := coveredBy[id]; !covered {
			candidates[id] = true
		}
	}

	blocks := GroupColdBlocks(nodesSnap, edgesSnap, candidates, params.MinBlockSize)
	if len(blocks) == 0 {
		return
	}

	// Build content-hash -> summary lookup from existing digests so unchanged blocks
	// reuse their summaries without redundant LLM calls.
	existingSummaryByHash := make(map[string]string)
	for _, n := range nodesSnap {
		if n.NodeType != NodeTypeDigest {
			continue
		}
		h := metaString(n.Metadata, "content_hash")
		if h != "" && strings.TrimSpace(n.Summary) != "" {
			if _, ok := existingSummaryByHash[h]; !ok || IsActiveDigest(n) {
				existingSummaryByHash[h] = n.Summary
			}
		}
	}
	activeDigestByHash := make(map[string]ExplorationNode, len(activeDigests))
	for _, d := range activeDigests {
		if h := metaString(d.Metadata, "content_hash"); h != "" {
			activeDigestByHash[h] = d
		}
	}

	// 3. Summarize each block outside locks (reusing cached summaries for unchanged hashes).
	type preparedBlock struct {
		block   ColdBlock
		summary string
		reused  bool
	}
	prepared := make([]preparedBlock, 0, len(blocks))
	for _, blk := range blocks {
		if ctx.Err() != nil {
			return
		}
		if cached, ok := existingSummaryByHash[blk.ContentHash]; ok {
			prepared = append(prepared, preparedBlock{
				block:   blk,
				summary: cached,
				reused:  true,
			})
			continue
		}
		summary := runner.summarizeColdBlock(ctx, blk)
		prepared = append(prepared, preparedBlock{
			block:   blk,
			summary: summary,
			reused:  false,
		})
	}

	if ctx.Err() != nil {
		return
	}

	// 4. Commit-time liveness recheck under runner.mu.Lock():
	// drop any member node that revived to hot while background summarization was running.
	now := c.nowFn()
	committedDigests := 0
	foldedNodesTotal := 0

	runner.mu.Lock()
	liveHot := ComputeHotSet(runner.nodes, runner.edges)
	liveNodesByID := make(map[string]ExplorationNode, len(runner.nodes))
	for _, n := range runner.nodes {
		liveNodesByID[n.ID] = n
	}

	keepActiveDigests := make(map[string]bool)
	newlyCoveredMembers := make(map[string]bool)
	newNodes := make([]ExplorationNode, 0, len(prepared))
	newEdges := make([]ExplorationEdge, 0)

	for _, pb := range prepared {
		liveIDs := make([]string, 0, len(pb.block.MemberIDs))
		liveMembers := make([]ExplorationNode, 0, len(pb.block.MemberIDs))
		for _, mid := range pb.block.MemberIDs {
			if liveHot[mid] {
				continue
			}
			n, exists := liveNodesByID[mid]
			if !exists || n.NodeType == NodeTypeDigest {
				continue
			}
			liveIDs = append(liveIDs, mid)
			liveMembers = append(liveMembers, n)
		}
		if len(liveIDs) < params.MinBlockSize {
			continue
		}

		slices.Sort(liveIDs)
		liveHash := ComputeColdBlockHash(liveMembers)
		summary := pb.summary
		if liveHash != pb.block.ContentHash {
			// Some members revived mid-flight; reuse matching cached summary if any, else rebuild deterministic summary.
			if cached, ok := existingSummaryByHash[liveHash]; ok {
				summary = cached
			} else {
				summary = buildDeterministicColdBlockSummary(ColdBlock{
					MemberIDs:   liveIDs,
					Members:     liveMembers,
					ContentHash: liveHash,
				})
			}
		}

		// If an active digest already matches this exact content_hash and member set, keep it untouched.
		if existingActive, ok := activeDigestByHash[liveHash]; ok {
			existingMembers := metaStringSlice(existingActive.Metadata, "member_ids")
			slices.Sort(existingMembers)
			if slices.Equal(existingMembers, liveIDs) {
				keepActiveDigests[existingActive.ID] = true
				continue
			}
		}

		digestID := newID("digest")
		label := fmt.Sprintf("冷节点折叠摘要 (%d 节点)", len(liveIDs))
		digestNode := ExplorationNode{
			ID:       digestID,
			TaskID:   runner.task.ID,
			NodeType: NodeTypeDigest,
			Label:    label,
			Summary:  summary,
			Status:   "active",
			Metadata: map[string]any{
				"member_ids":      liveIDs,
				"content_hash":    liveHash,
				"folded_at_round": snapshotRound,
				"compaction_mode": mode,
			},
			CreatedAt: now,
		}
		newNodes = append(newNodes, digestNode)
		for _, mid := range liveIDs {
			newlyCoveredMembers[mid] = true
			newEdges = append(newEdges, ExplorationEdge{
				ID:       newID("edge"),
				Source:   digestID,
				Target:   mid,
				Relation: EdgeCovers,
			})
		}
		committedDigests++
		foldedNodesTotal += len(liveIDs)
	}

	if committedDigests > 0 {
		// Supersede any old active digests whose covered members are now folded into a newly committed digest.
		if mode == CompactionModeMajor {
			_, liveCoveredBy := ComputeDigestCoverage(runner.nodes, runner.edges)
			superseded := make(map[string]bool)
			for mid := range newlyCoveredMembers {
				if oldDigestID, ok := liveCoveredBy[mid]; ok && !keepActiveDigests[oldDigestID] {
					superseded[oldDigestID] = true
				}
			}
			for i := range runner.nodes {
				if superseded[runner.nodes[i].ID] {
					runner.nodes[i].Status = "superseded"
				}
			}
		}
		runner.nodes = append(runner.nodes, newNodes...)
		runner.edges = append(runner.edges, newEdges...)
	}
	taskID := runner.task.ID
	runner.mu.Unlock()

	if committedDigests > 0 {
		detail := fmt.Sprintf("模式=%s，第 %d 轮：新增 %d 个摘要节点，覆盖 %d 个已收敛冷节点", mode, snapshotRound, committedDigests, foldedNodesTotal)
		runner.emitBroadcast("info", "planner", "探索图冷节点折叠完成", detail, "compactor")
		if runner.manager != nil {
			runner.manager.publish(ActivityEvent{
				ID:        newID("evt"),
				TaskID:    taskID,
				Type:      EventGraphUpdated,
				Actor:     "compactor",
				Message:   "探索图冷节点折叠完成：" + detail,
				Data:      map[string]any{"mode": mode, "digests": committedDigests, "folded_nodes": foldedNodesTotal, "round": snapshotRound},
				Timestamp: now,
			})
		}
	}
}

func (r *TaskRunner) summarizeColdBlock(ctx context.Context, block ColdBlock) string {
	hasLLM := r.llmClient != nil || (r.manager != nil && (r.manager.llmOverride != nil || r.manager.llmPool.HasConfiguredProfile()))
	if hasLLM {
		if summary, err := r.summarizeColdBlockWithLLM(ctx, block); err == nil && strings.TrimSpace(summary) != "" {
			return strings.TrimSpace(summary)
		}
	}
	return buildDeterministicColdBlockSummary(block)
}

func (r *TaskRunner) summarizeColdBlockWithLLM(ctx context.Context, block ColdBlock) (string, error) {
	var b strings.Builder
	b.WriteString("请将以下已收敛的红队探索图谱冷分支节点压缩为 2-4 条简洁中文要点，保留关键接口、已验证现象与失败/收敛原因，避免冗余：\n")
	for _, m := range block.Members {
		fmt.Fprintf(&b, "- [%s] (%s/%s) %s", m.ID, m.NodeType, m.Status, m.Label)
		if s := strings.TrimSpace(m.Summary); s != "" {
			fmt.Fprintf(&b, ": %s", truncateSnippet(s, 200))
		}
		b.WriteByte('\n')
	}

	resp, err := r.chatForRole(ctx, agent.RolePlanner, agent.ChatRequest{
		SystemPrompt: "你是 GatePilot 探索图谱后台压缩器。请用简洁、客观的中文要点总结已收敛的历史探索分支，不编造未出现的信息。",
		Messages: []agent.Message{
			{Role: "user", Content: b.String()},
		},
		Temperature: 0.1,
		MaxTokens:   512,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

func buildDeterministicColdBlockSummary(block ColdBlock) string {
	if len(block.Members) == 0 {
		return "（空冷分支摘要）"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "已折叠 %d 个历史冷节点：", len(block.Members))
	const maxBullets = 6
	for i, m := range block.Members {
		if i >= maxBullets {
			fmt.Fprintf(&b, "\n- ……其余 %d 个节点已折叠", len(block.Members)-maxBullets)
			break
		}
		label := strings.TrimSpace(m.Label)
		if label == "" {
			label = m.ID
		}
		line := fmt.Sprintf("\n- [%s/%s] %s", m.NodeType, m.Status, truncateSnippet(label, 80))
		if sum := strings.TrimSpace(m.Summary); sum != "" && sum != label {
			line += "：" + truncateSnippet(sum, 120)
		}
		b.WriteString(line)
	}
	return b.String()
}
