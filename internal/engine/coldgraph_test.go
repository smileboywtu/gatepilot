package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
)

type stubCompactionLLM struct {
	calls   atomic.Int32
	onCall  func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error)
}

func (s *stubCompactionLLM) ChatWithTools(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
	s.calls.Add(1)
	if s.onCall != nil {
		return s.onCall(ctx, req)
	}
	return agent.ChatResponse{Content: "- LLM 折叠摘要：已收敛历史探测分支。"}, nil
}

func (s *stubCompactionLLM) TestConnection(context.Context) error {
	return nil
}

func TestColdGraphReachabilityAndRevive(t *testing.T) {
	nodes := []ExplorationNode{
		{ID: "goal_active", NodeType: NodeTypeGoal, Status: "pending", Label: "主目标"},
		{ID: "intent_live", NodeType: NodeTypeIntent, Status: "running", Label: "运行中探测"},
		{ID: "intent_anc", NodeType: NodeTypeIntent, Status: "done", Label: "上游已结束意图"},
		{ID: "fact_anc", NodeType: NodeTypeFact, Status: "high", Label: "被引用事实"},

		// Settled cold branch: intent_cold -> fact_cold_1 -> fact_cold_2
		{ID: "intent_cold", NodeType: NodeTypeIntent, Status: "done", Label: "已收敛意图"},
		{ID: "fact_cold_1", NodeType: NodeTypeFact, Status: "low", Label: "无果事实1"},
		{ID: "fact_cold_2", NodeType: NodeTypeFact, Status: "low", Label: "无果事实2"},

		// Finding & hint (always hot)
		{ID: "finding_1", NodeType: NodeTypeFinding, Status: "open", Label: "高危漏洞"},
		{ID: "intent_finding_src", NodeType: NodeTypeIntent, Status: "done", Label: "发现漏洞的意图"},
		{ID: "hint_1", NodeType: NodeTypeHint, Status: "active", Label: "人工提示"},

		// Derived digest covering cold branch (covers edge must NOT keep anything hot)
		{ID: "digest_old", NodeType: NodeTypeDigest, Status: "active", Label: "旧摘要"},
	}
	edges := []ExplorationEdge{
		{ID: "e1", Source: "goal_active", Target: "intent_anc", Relation: EdgeSpawns},
		{ID: "e2", Source: "intent_anc", Target: "fact_anc", Relation: EdgeYields},
		{ID: "e3", Source: "intent_live", Target: "fact_anc", Relation: EdgeDerivedFrom},
		{ID: "e4", Source: "goal_active", Target: "intent_cold", Relation: EdgeSpawns},
		{ID: "e5", Source: "intent_cold", Target: "fact_cold_1", Relation: EdgeYields},
		{ID: "e6", Source: "fact_cold_2", Target: "fact_cold_1", Relation: EdgeDerivedFrom},
		{ID: "e7", Source: "intent_finding_src", Target: "finding_1", Relation: EdgeYields},
		{ID: "e8", Source: "digest_old", Target: "intent_cold", Relation: EdgeCovers},
	}

	params := ColdParams{DebounceRounds: 3, MinBlockSize: 2, MinorThreshold: 4, MajorThreshold: 4, Cooldown: time.Second}
	coldSince := make(map[string]int)

	// Round 1: stamp cold nodes; none eligible yet (1 - 1 < 3).
	rep1 := AnalyzeHotCold(nodes, edges, coldSince, 1, params)
	for _, hotID := range []string{"goal_active", "intent_live", "fact_anc", "intent_anc", "finding_1", "intent_finding_src", "hint_1"} {
		if !rep1.HotSet[hotID] {
			t.Fatalf("expected %s to be in HotSet", hotID)
		}
	}
	for _, coldID := range []string{"intent_cold", "fact_cold_1", "fact_cold_2"} {
		if rep1.HotSet[coldID] {
			t.Fatalf("expected %s to be cold, not hot", coldID)
		}
		if !rep1.StructuralCold[coldID] {
			t.Fatalf("expected %s to be StructuralCold", coldID)
		}
		if coldSince[coldID] != 1 {
			t.Fatalf("expected coldSince[%s]=1, got %d", coldID, coldSince[coldID])
		}
		if rep1.EligibleCold[coldID] {
			t.Fatalf("expected %s not yet eligible at round 1", coldID)
		}
	}

	// Round 4 (4 - 1 == 3 >= R=3): all three cold nodes become eligible.
	rep4 := AnalyzeHotCold(nodes, edges, coldSince, 4, params)
	for _, coldID := range []string{"intent_cold", "fact_cold_1", "fact_cold_2"} {
		if !rep4.EligibleCold[coldID] {
			t.Fatalf("expected %s to be EligibleCold at round 4", coldID)
		}
	}

	// Revive fact_cold_1 by attaching a new live intent derived_from it -> clears cold stamp on fact_cold_1 & intent_cold!
	nodes = append(nodes, ExplorationNode{ID: "intent_reviver", NodeType: NodeTypeIntent, Status: "open", Label: "复盘意图"})
	edges = append(edges, ExplorationEdge{ID: "e_rev", Source: "intent_reviver", Target: "fact_cold_1", Relation: EdgeDerivedFrom})

	rep5 := AnalyzeHotCold(nodes, edges, coldSince, 5, params)
	if !rep5.HotSet["fact_cold_1"] || !rep5.HotSet["intent_cold"] {
		t.Fatalf("expected revived branch fact_cold_1 and ancestor intent_cold to become hot")
	}
	if _, stamped := coldSince["fact_cold_1"]; stamped {
		t.Fatalf("expected cold_since_round cleared for revived fact_cold_1")
	}
	for _, n := range nodes {
		if n.ID == "fact_cold_1" {
			if _, ok := n.Metadata["cold_since_round"]; ok {
				t.Fatalf("expected metadata cold_since_round cleared for revived fact_cold_1")
			}
		}
	}
	if rep5.HotSet["fact_cold_2"] {
		t.Fatalf("fact_cold_2 is downstream of fact_cold_1 and should remain cold")
	}
}

func TestMinorCompactionAndDigestOverview(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:  "http://127.0.0.1:18080/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner: %v", err)
	}

	runner.compactor.SetParams(ColdParams{
		DebounceRounds: 2,
		MinBlockSize:   2,
		MinorThreshold: 4,
		MajorThreshold: 8,
		Cooldown:       time.Millisecond,
	})

	now := time.Now().UTC()
	runner.mu.Lock()
	runner.nodes = append(runner.nodes,
		// Cold branch 1 (2 nodes)
		ExplorationNode{ID: "int_c1", TaskID: task.ID, NodeType: NodeTypeIntent, Status: "done", Label: "探测旧入口A", Summary: "返回404", CreatedAt: now},
		ExplorationNode{ID: "fact_c1", TaskID: task.ID, NodeType: NodeTypeFact, Status: "low", Label: "旧入口A不存在", Summary: "GET /v1/old 返回 404", CreatedAt: now},
		// Cold branch 2 (2 nodes)
		ExplorationNode{ID: "int_c2", TaskID: task.ID, NodeType: NodeTypeIntent, Status: "failed", Label: "探测旧入口B", Summary: "超时", CreatedAt: now},
		ExplorationNode{ID: "fact_c2", TaskID: task.ID, NodeType: NodeTypeFact, Status: "low", Label: "旧入口B不可达", Summary: "GET /v1/legacy 连接超时", CreatedAt: now},
		// Hot finding
		ExplorationNode{ID: "find_hot", TaskID: task.ID, NodeType: NodeTypeFinding, Status: "open", Label: "验证码缺失", Summary: "POST /api/signup 无验证码校验", CreatedAt: now},
	)
	runner.edges = append(runner.edges,
		ExplorationEdge{ID: "ec1", Source: "int_c1", Target: "fact_c1", Relation: EdgeYields},
		ExplorationEdge{ID: "ec2", Source: "int_c2", Target: "fact_c2", Relation: EdgeYields},
	)
	runner.mu.Unlock()

	ctx := context.Background()
	// Round 1 (stamps cold_since_round=1) & Round 2 (2-1=1 < R=2): should not compact yet.
	runner.compactor.OnPlannerRound(ctx, runner)
	runner.compactor.OnPlannerRound(ctx, runner)
	runner.compactor.Wait()

	graphBefore := runner.snapshotGraph()
	for _, n := range graphBefore.Nodes {
		if n.NodeType == NodeTypeDigest {
			t.Fatalf("did not expect digest before debounce rounds reached")
		}
	}

	// Round 3 (3-1=2 >= R=2, uncovered=4 >= N=4): triggers Minor background compaction!
	runner.compactor.OnPlannerRound(ctx, runner)
	runner.compactor.Wait()

	graphAfter := runner.snapshotGraph()
	digests := make([]ExplorationNode, 0)
	for _, n := range graphAfter.Nodes {
		if n.NodeType == NodeTypeDigest && IsActiveDigest(n) {
			digests = append(digests, n)
		}
	}
	if len(digests) != 2 {
		t.Fatalf("expected 2 active digest nodes for 2 disconnected cold blocks, got %d", len(digests))
	}

	coversCount := 0
	for _, e := range graphAfter.Edges {
		if e.Relation == EdgeCovers {
			coversCount++
		}
	}
	if coversCount != 4 {
		t.Fatalf("expected 4 covers edges, got %d", coversCount)
	}

	for _, d := range digests {
		if metaString(d.Metadata, "compaction_mode") != CompactionModeMinor {
			t.Fatalf("expected compaction_mode=minor, got %v", d.Metadata["compaction_mode"])
		}
		if metaString(d.Metadata, "content_hash") == "" {
			t.Fatalf("expected non-empty content_hash on digest %s", d.ID)
		}
		if len(metaStringSlice(d.Metadata, "member_ids")) != 2 {
			t.Fatalf("expected 2 member_ids on digest %s, got %v", d.ID, d.Metadata["member_ids"])
		}
	}

	// Verify BroadcastItem emitted.
	broadcasts := runner.snapshotBroadcasts()
	foundBroadcast := false
	for _, b := range broadcasts {
		if strings.Contains(b.Title, "探索图冷节点折叠完成") {
			foundBroadcast = true
			break
		}
	}
	if !foundBroadcast {
		t.Fatalf("expected broadcast '探索图冷节点折叠完成', got %+v", broadcasts)
	}

	// Verify buildDualGraphDigest renders active digests & hot finding, while omitting covered raw cold facts.
	overview := runner.buildDualGraphDigest(nil)
	if !strings.Contains(overview, "find_hot") {
		t.Fatalf("expected hot finding in overview:\n%s", overview)
	}
	if strings.Contains(overview, "fact_c1") || strings.Contains(overview, "fact_c2") {
		t.Fatalf("expected covered cold facts omitted from overview:\n%s", overview)
	}
	for _, d := range digests {
		if !strings.Contains(overview, d.ID) {
			t.Fatalf("expected active digest %s in overview:\n%s", d.ID, overview)
		}
	}
	if !strings.Contains(overview, "expand_digest") {
		t.Fatalf("expected expand_digest hint in overview:\n%s", overview)
	}

	// Verify expand_digest restores covered member details.
	rawOut, err := runner.ExecuteDomainTool(ctx, "expand_digest", fmt.Sprintf(`{"digest_id":%q}`, digests[0].ID))
	if err != nil {
		t.Fatalf("ExecuteDomainTool(expand_digest): %v", err)
	}
	var parsed struct {
		OK          bool             `json:"ok"`
		DigestID    string           `json:"digest_id"`
		Summary     string           `json:"summary"`
		MemberCount int              `json:"member_count"`
		MemberIDs   []string         `json:"member_ids"`
		Members     []map[string]any `json:"members"`
	}
	if err := json.Unmarshal([]byte(rawOut), &parsed); err != nil {
		t.Fatalf("unmarshal expand_digest output: %v", err)
	}
	if !parsed.OK || parsed.DigestID != digests[0].ID || parsed.MemberCount != 2 || len(parsed.Members) != 2 {
		t.Fatalf("unexpected expand_digest response: %+v", parsed)
	}
	if strings.TrimSpace(parsed.Summary) == "" {
		t.Fatalf("expected non-empty digest summary in expand_digest response")
	}
}

func TestCommitTimeLivenessRecheckDropsRevivedNodes(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:  "http://127.0.0.1:18080/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner: %v", err)
	}

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	stub := &stubCompactionLLM{
		onCall: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return agent.ChatResponse{Content: "- LLM 摘要"}, nil
		},
	}
	runner.llmClient = stub
	runner.compactor.SetParams(ColdParams{
		DebounceRounds: 1,
		MinBlockSize:   2,
		MinorThreshold: 2,
		MajorThreshold: 8,
		Cooldown:       time.Nanosecond,
	})

	now := time.Now().UTC()
	runner.mu.Lock()
	runner.nodes = append(runner.nodes,
		ExplorationNode{ID: "int_rev", TaskID: task.ID, NodeType: NodeTypeIntent, Status: "done", Label: "待复活意图", CreatedAt: now},
		ExplorationNode{ID: "fact_rev", TaskID: task.ID, NodeType: NodeTypeFact, Status: "low", Label: "待复活事实", CreatedAt: now},
	)
	runner.edges = append(runner.edges,
		ExplorationEdge{ID: "er1", Source: "int_rev", Target: "fact_rev", Relation: EdgeYields},
	)
	runner.mu.Unlock()

	ctx := context.Background()
	// Round 1 stamps cold_since_round=1; Round 2 triggers background compaction.
	runner.compactor.OnPlannerRound(ctx, runner)
	runner.compactor.OnPlannerRound(ctx, runner)

	// Wait until background LLM summarization has started.
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background compaction to start")
	}

	// Revive the branch mid-flight by attaching an active intent derived from fact_rev!
	runner.mu.Lock()
	runner.nodes = append(runner.nodes, ExplorationNode{
		ID: "int_live_reviver", TaskID: task.ID, NodeType: NodeTypeIntent, Status: "running", Label: "新活跃意图", CreatedAt: now,
	})
	runner.edges = append(runner.edges, ExplorationEdge{
		ID: "er_live", Source: "int_live_reviver", Target: "fact_rev", Relation: EdgeDerivedFrom,
	})
	runner.mu.Unlock()

	// Unblock LLM and wait for commit phase.
	close(release)
	runner.compactor.Wait()

	// Commit-time liveness recheck MUST have dropped the revived nodes and committed zero digests!
	g := runner.snapshotGraph()
	for _, n := range g.Nodes {
		if n.NodeType == NodeTypeDigest {
			t.Fatalf("expected revived branch to be dropped at commit time, but digest %s was committed", n.ID)
		}
	}
}

func TestMajorCompactionReusesUnchangedHashes(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:  "http://127.0.0.1:18080/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner: %v", err)
	}

	stub := &stubCompactionLLM{
		onCall: func(ctx context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			return agent.ChatResponse{Content: "- 新合并分支的 LLM 摘要"}, nil
		},
	}
	runner.llmClient = stub
	runner.compactor.SetParams(ColdParams{
		DebounceRounds: 1,
		MinBlockSize:   2,
		MinorThreshold: 100, // disable minor; test major trigger
		MajorThreshold: 2,
		Cooldown:       time.Nanosecond,
	})

	now := time.Now().UTC()
	// Block A (unchanged)
	a1 := ExplorationNode{ID: "a1", TaskID: task.ID, NodeType: NodeTypeIntent, Status: "done", Label: "分支A意图", Summary: "已完成", CreatedAt: now}
	a2 := ExplorationNode{ID: "a2", TaskID: task.ID, NodeType: NodeTypeFact, Status: "low", Label: "分支A事实", Summary: "无异常", CreatedAt: now}
	hashA := ComputeColdBlockHash([]ExplorationNode{a1, a2})
	digestA := ExplorationNode{
		ID: "digest_a", TaskID: task.ID, NodeType: NodeTypeDigest, Status: "active", Label: "旧摘要A", Summary: "复用的分支A摘要",
		Metadata: map[string]any{"member_ids": []string{"a1", "a2"}, "content_hash": hashA}, CreatedAt: now,
	}

	// Block B (has an old digest covering b1+b2, plus a new connected cold node b3 so hash changes!)
	b1 := ExplorationNode{ID: "b1", TaskID: task.ID, NodeType: NodeTypeIntent, Status: "done", Label: "分支B意图", Summary: "已完成", CreatedAt: now}
	b2 := ExplorationNode{ID: "b2", TaskID: task.ID, NodeType: NodeTypeFact, Status: "low", Label: "分支B事实1", Summary: "限流返回429", CreatedAt: now}
	b3 := ExplorationNode{ID: "b3", TaskID: task.ID, NodeType: NodeTypeFact, Status: "low", Label: "分支B事实2", Summary: "更换IP后仍429", CreatedAt: now}
	hashBOld := ComputeColdBlockHash([]ExplorationNode{b1, b2})
	digestB := ExplorationNode{
		ID: "digest_b", TaskID: task.ID, NodeType: NodeTypeDigest, Status: "active", Label: "旧摘要B", Summary: "旧分支B摘要",
		Metadata: map[string]any{"member_ids": []string{"b1", "b2"}, "content_hash": hashBOld}, CreatedAt: now,
	}

	runner.mu.Lock()
	runner.nodes = append(runner.nodes, a1, a2, digestA, b1, b2, b3, digestB)
	runner.edges = append(runner.edges,
		ExplorationEdge{ID: "ea", Source: "a1", Target: "a2", Relation: EdgeYields},
		ExplorationEdge{ID: "eca1", Source: "digest_a", Target: "a1", Relation: EdgeCovers},
		ExplorationEdge{ID: "eca2", Source: "digest_a", Target: "a2", Relation: EdgeCovers},
		ExplorationEdge{ID: "eb1", Source: "b1", Target: "b2", Relation: EdgeYields},
		ExplorationEdge{ID: "eb2", Source: "b1", Target: "b3", Relation: EdgeYields},
		ExplorationEdge{ID: "ecb1", Source: "digest_b", Target: "b1", Relation: EdgeCovers},
		ExplorationEdge{ID: "ecb2", Source: "digest_b", Target: "b2", Relation: EdgeCovers},
	)
	runner.mu.Unlock()

	ctx := context.Background()
	// Round 1 stamps cold_since_round=1 (not yet eligible), Round 2 triggers Major compaction!
	runner.compactor.OnPlannerRound(ctx, runner)
	runner.compactor.Wait()
	// Reset cooldown timestamp so round 2 can trigger immediately after nodes become eligible.
	runner.compactor.mu.Lock()
	runner.compactor.lastCompactedAt = time.Time{}
	runner.compactor.mu.Unlock()

	runner.compactor.OnPlannerRound(ctx, runner)
	runner.compactor.Wait()

	// LLM must be called ONLY once (for changed Block B), NOT for unchanged Block A!
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 LLM call (reusing unchanged Block A hash), got %d", got)
	}

	g := runner.snapshotGraph()
	var activeA, supersededB, newB bool
	for _, n := range g.Nodes {
		if n.NodeType != NodeTypeDigest {
			continue
		}
		if n.ID == "digest_a" && IsActiveDigest(n) {
			activeA = true
		}
		if n.ID == "digest_b" && n.Status == "superseded" {
			supersededB = true
		}
		if n.ID != "digest_a" && n.ID != "digest_b" && IsActiveDigest(n) {
			members := metaStringSlice(n.Metadata, "member_ids")
			if len(members) == 3 && metaString(n.Metadata, "compaction_mode") == CompactionModeMajor {
				newB = true
			}
		}
	}
	if !activeA || !supersededB || !newB {
		t.Fatalf("unexpected Major compaction state: activeA=%v supersededB=%v newB=%v", activeA, supersededB, newB)
	}
}

func TestExpandDigestToolRegisteredInPlannerCatalog(t *testing.T) {
	reg := agent.NewToolRegistry()
	spec, ok := reg.GetTool("expand_digest")
	if !ok {
		t.Fatalf("expected expand_digest registered in ToolRegistry")
	}
	if spec.Category != "planner" {
		t.Fatalf("expected expand_digest category 'planner', got %q", spec.Category)
	}

	agents := agent.NewAgentRegistry()
	planner, ok := agents.GetAgent(agent.RolePlanner)
	if !ok {
		t.Fatalf("expected planner agent in AgentRegistry")
	}
	found := false
	for _, tn := range planner.EnabledTools {
		if tn == "expand_digest" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected expand_digest in planner EnabledTools, got %v", planner.EnabledTools)
	}
}

func TestLLMPoolMinContextWindowAndCompaction(t *testing.T) {
	pool := agent.NewLLMPool()
	if got := pool.MinContextWindow(nil); got != agent.DefaultContextWindow {
		t.Fatalf("expected DefaultContextWindow (%d) for empty pool, got %d", agent.DefaultContextWindow, got)
	}

	_, err := pool.UpsertProfile(agent.LLMProfile{
		ID:            "p_large",
		Name:          "Large 200k",
		Provider:      agent.ProviderAnthropic,
		APIKey:        "sk-ant-large",
		Model:         "claude-3-5-sonnet-latest",
		ContextWindow: 200000,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("UpsertProfile p_large: %v", err)
	}
	_, err = pool.UpsertProfile(agent.LLMProfile{
		ID:            "p_small",
		Name:          "Small 32k",
		Provider:      agent.ProviderOpenAI,
		APIKey:        "sk-openai-small",
		Model:         "gpt-4o-mini",
		ContextWindow: 32000,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("UpsertProfile p_small: %v", err)
	}
	_, err = pool.UpsertProfile(agent.LLMProfile{
		ID:       "p_default",
		Name:     "Default 128k",
		Provider: agent.ProviderOpenAI,
		APIKey:   "sk-openai-default",
		Model:    "gpt-4o",
		Enabled:  true, // ContextWindow omitted -> defaults to 128000
	})
	if err != nil {
		t.Fatalf("UpsertProfile p_default: %v", err)
	}

	if got := pool.MinContextWindow([]string{"p_large", "p_small"}); got != 32000 {
		t.Fatalf("expected min context window 32000, got %d", got)
	}
	if got := pool.MinContextWindow([]string{"p_large", "p_default"}); got != 128000 {
		t.Fatalf("expected min context window 128000, got %d", got)
	}
	if got := pool.MinContextWindow([]string{"p_large"}, "p_small"); got != 32000 {
		t.Fatalf("expected override p_small to lower min context window to 32000, got %d", got)
	}

	// Verify TaskRunner derives dynamic compaction budget from MinContextWindow.
	mgr := NewManager(ManagerConfig{})
	mgr.llmPool = pool
	task, err := mgr.CreateTask(context.Background(), CreateTaskRequest{
		TargetURL:  "http://127.0.0.1:18080/register",
		Authorized: true,
		LLMChain:   []string{"p_large", "p_small"},
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner: %v", err)
	}
	budget := runner.maxContextTokensForChain(task.LLMChain)
	if budget != 24000 { // 75% of 32000
		t.Fatalf("expected dynamic maxContextTokens=24000 for 32k chain, got %d", budget)
	}
}
