package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestDomainToolsRegistryAndAgentCatalog(t *testing.T) {
	mgr := NewManager(ManagerConfig{})

	sharedTools := []string{
		"list_untested_assets",
		"list_assets",
		"list_companies",
		"list_facts",
		"list_findings",
		"node_detail",
		"list_worker_traces",
		"get_worker_trace",
		"query_traffic",
		"get_traffic_detail",
		"bind_finding_traffic",
	}
	plannerOnlyNew := []string{
		"set_goals",
	}
	governanceOnlyNew := []string{
		"set_constraints",
	}

	allNew := append(append(slices.Clone(sharedTools), plannerOnlyNew...), governanceOnlyNew...)
	for _, name := range allNew {
		spec, ok := mgr.Tools().GetTool(name)
		if !ok {
			t.Fatalf("expected tool %q to be registered in ToolRegistry", name)
		}
		if !spec.Enabled {
			t.Fatalf("expected tool %q to be enabled by default", name)
		}
		if spec.DisplayName == "" || spec.DisplayName == name {
			t.Fatalf("expected Chinese display_name for tool %q, got %q", name, spec.DisplayName)
		}
		if spec.Description == "" {
			t.Fatalf("expected non-empty description for tool %q", name)
		}
		if len(spec.ParametersSchema) == 0 {
			t.Fatalf("expected JSON schema for tool %q", name)
		}
	}

	plannerAgent, ok := mgr.Agents().GetAgent(agent.RolePlanner)
	if !ok {
		t.Fatal("planner agent missing")
	}
	workerAgent, ok := mgr.Agents().GetAgent(agent.RoleWorker)
	if !ok {
		t.Fatal("worker agent missing")
	}

	for _, name := range sharedTools {
		if !slices.Contains(plannerAgent.EnabledTools, name) {
			t.Fatalf("expected planner EnabledTools to contain shared tool %q", name)
		}
		if !slices.Contains(workerAgent.EnabledTools, name) {
			t.Fatalf("expected worker EnabledTools to contain shared tool %q", name)
		}
	}
	for _, name := range plannerOnlyNew {
		if !slices.Contains(plannerAgent.EnabledTools, name) {
			t.Fatalf("expected planner EnabledTools to contain %q", name)
		}
		if slices.Contains(workerAgent.EnabledTools, name) {
			t.Fatalf("did not expect worker EnabledTools to contain planner-only tool %q", name)
		}
	}
	// Aligned with ARTEX: set_constraints is restricted to Goals Decomposer and MainAgent, not Planner/Worker.
	goalsAgent, ok := mgr.Agents().GetAgent(agent.RoleGoals)
	if !ok {
		t.Fatal("goals decomposer agent missing")
	}
	mainAgent, ok := mgr.Agents().GetAgent(agent.RoleMainAgent)
	if !ok {
		t.Fatal("mainagent missing")
	}
	for _, name := range governanceOnlyNew {
		if slices.Contains(plannerAgent.EnabledTools, name) {
			t.Fatalf("did not expect planner EnabledTools to contain governance tool %q", name)
		}
		if slices.Contains(workerAgent.EnabledTools, name) {
			t.Fatalf("did not expect worker EnabledTools to contain governance tool %q", name)
		}
		if !slices.Contains(goalsAgent.EnabledTools, name) {
			t.Fatalf("expected goals decomposer EnabledTools to contain %q", name)
		}
		if !slices.Contains(mainAgent.EnabledTools, name) {
			t.Fatalf("expected mainagent EnabledTools to contain %q", name)
		}
	}
}

func TestDomainToolsDualGraphAndUntestedAssets(t *testing.T) {
	ctx := context.Background()
	gStore := graph.NewMemGraphStore()
	mgr := NewManager(ManagerConfig{GraphStore: gStore})

	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		ProjectID:    "proj_dom",
		Company:      "Acme Corp",
		TargetURL:    "https://auth.acme.test/register",
		Authorized:   true,
		AllowedHosts: []string{"auth.acme.test", "*.acme.test"},
		TemplateIDs:  []string{"multi_entry_discovery"},
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner failed: %v", err)
	}

	// Seed additional in-scope tested URL, in-scope untested URL, and out-of-scope untested URL.
	testedNodes, testedEdges, testedURLID := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: "proj_dom",
		Company:   "Acme Corp",
		RawURL:    "https://api.acme.test/v1/signup",
		Method:    http.MethodPost,
		Name:      "POST /v1/signup",
		Tested:    true,
		TaskID:    task.ID,
	})
	untestedNodes, untestedEdges, untestedURLID := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: "proj_dom",
		Company:   "Acme Corp",
		RawURL:    "https://m.acme.test/h5/register",
		Method:    http.MethodPost,
		Name:      "POST /h5/register",
		Tested:    false,
		TaskID:    task.ID,
	})
	outOfScopeNodes, outOfScopeEdges, outURLID := graph.BuildThreeTierAssets(graph.HierarchyInput{
		ProjectID: "proj_dom",
		Company:   "Other Corp",
		RawURL:    "https://evil.other.invalid/signup",
		Method:    http.MethodPost,
		Name:      "POST /signup",
		Tested:    false,
		TaskID:    task.ID,
	})
	for _, batch := range []struct {
		n []graph.AssetNode
		e []graph.AssetEdge
	}{
		{testedNodes, testedEdges},
		{untestedNodes, untestedEdges},
		{outOfScopeNodes, outOfScopeEdges},
	} {
		for _, n := range batch.n {
			_ = gStore.UpsertAssetNode(ctx, n)
		}
		for _, e := range batch.e {
			_ = gStore.UpsertAssetEdge(ctx, e)
		}
	}

	// 1. list_untested_assets(asset_type="url") should include seed /register and /h5/register,
	//    but exclude tested /v1/signup and out-of-scope evil.other.invalid.
	raw, err := runner.ExecuteDomainTool(ctx, "list_untested_assets", `{"asset_type":"url","limit":50}`)
	if err != nil {
		t.Fatalf("list_untested_assets failed: %v", err)
	}
	var untestedResp struct {
		OK     bool           `json:"ok"`
		Total  int            `json:"total"`
		Assets []assetSummary `json:"assets"`
	}
	if err := json.Unmarshal([]byte(raw), &untestedResp); err != nil {
		t.Fatalf("unmarshal untestedResp: %v", err)
	}
	if !untestedResp.OK || untestedResp.Total != 2 {
		t.Fatalf("expected 2 untested in-scope URLs, got %+v", untestedResp)
	}
	gotIDs := make([]string, 0, len(untestedResp.Assets))
	for _, a := range untestedResp.Assets {
		gotIDs = append(gotIDs, a.ID)
		if a.Tested {
			t.Fatalf("unexpected tested asset in list_untested_assets: %+v", a)
		}
	}
	if !slices.Contains(gotIDs, untestedURLID) {
		t.Fatalf("expected untestedURLID %q in %v", untestedURLID, gotIDs)
	}
	if slices.Contains(gotIDs, testedURLID) || slices.Contains(gotIDs, outURLID) {
		t.Fatalf("should not contain tested %q or out-of-scope %q in %v", testedURLID, outURLID, gotIDs)
	}

	// 2. list_assets with filters.
	raw, err = runner.ExecuteDomainTool(ctx, "list_assets", `{"company":"Acme","domain":"m.acme.test","node_type":"url","q":"h5"}`)
	if err != nil {
		t.Fatalf("list_assets failed: %v", err)
	}
	var assetsResp struct {
		OK     bool           `json:"ok"`
		Total  int            `json:"total"`
		Assets []assetSummary `json:"assets"`
	}
	_ = json.Unmarshal([]byte(raw), &assetsResp)
	if !assetsResp.OK || assetsResp.Total != 1 || assetsResp.Assets[0].ID != untestedURLID {
		t.Fatalf("unexpected list_assets result: %+v", assetsResp)
	}

	// 3. list_companies summarizes Acme Corp and Other Corp.
	raw, err = runner.ExecuteDomainTool(ctx, "list_companies", `{}`)
	if err != nil {
		t.Fatalf("list_companies failed: %v", err)
	}
	var compResp struct {
		OK        bool             `json:"ok"`
		Total     int              `json:"total"`
		Companies []companySummary `json:"companies"`
	}
	_ = json.Unmarshal([]byte(raw), &compResp)
	if !compResp.OK || compResp.Total != 2 {
		t.Fatalf("expected 2 companies, got %+v", compResp)
	}
	var acme companySummary
	for _, c := range compResp.Companies {
		if c.Name == "Acme Corp" {
			acme = c
		}
	}
	if acme.DomainCount != 3 || acme.URLCount != 3 || acme.UntestedURLCount != 2 {
		t.Fatalf("unexpected Acme Corp summary: %+v", acme)
	}

	// 4. list_facts & list_findings & node_detail.
	factID, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:   "intent_seed",
		AssetID:    testedURLID,
		TrafficID:  "tr_fact_1",
		Summary:    "未检测到图形验证码字段",
		Detail:     "POST /v1/signup 仅要求 email 和 password",
		Confidence: "high",
	})
	if err != nil {
		t.Fatalf("RecordFact failed: %v", err)
	}
	highFindingID, err := runner.RecordFinding(ctx, agent.FindingInput{
		IntentID:    "intent_seed",
		AssetID:     testedURLID,
		Severity:    "high",
		Title:       "X-Forwarded-For 频控绕过",
		EntryPoint:  "/v1/signup",
		AuthMethod:  "email",
		Summary:     "伪造 XFF 可绕过限流",
		Remediation: "仅信任内网网关 IP",
		EvidenceIDs: []string{"tr_find_1"},
	})
	if err != nil {
		t.Fatalf("RecordFinding high failed: %v", err)
	}
	_, err = runner.RecordFinding(ctx, agent.FindingInput{
		IntentID:    "intent_seed",
		AssetID:     testedURLID,
		Severity:    "low",
		Title:       "响应头暴露版本号",
		EntryPoint:  "/v1/signup",
		AuthMethod:  "email",
		Summary:     "Server 头暴露版本",
		Remediation: "隐藏版本头",
	})
	if err != nil {
		t.Fatalf("RecordFinding low failed: %v", err)
	}

	factsRaw, _ := runner.ExecuteDomainTool(ctx, "list_facts", `{"limit":10}`)
	if !strings.Contains(factsRaw, factID) || !strings.Contains(factsRaw, "未检测到图形验证码字段") {
		t.Fatalf("unexpected list_facts output: %s", factsRaw)
	}

	findingsRaw, _ := runner.ExecuteDomainTool(ctx, "list_findings", `{"severity":"high","limit":10}`)
	var findingsResp struct {
		OK       bool      `json:"ok"`
		Total    int       `json:"total"`
		Findings []Finding `json:"findings"`
	}
	_ = json.Unmarshal([]byte(findingsRaw), &findingsResp)
	if !findingsResp.OK || findingsResp.Total != 1 || findingsResp.Findings[0].ID != highFindingID {
		t.Fatalf("expected 1 high finding, got %+v", findingsResp)
	}

	// node_detail on exploration finding node.
	nodeRaw, _ := runner.ExecuteDomainTool(ctx, "node_detail", mustJSONString(map[string]any{"node_id": highFindingID}))
	var expDetail struct {
		OK                 bool     `json:"ok"`
		Kind               string   `json:"kind"`
		AnchoredAssetIDs   []string `json:"anchored_asset_ids"`
		TrafficEvidenceIDs []string `json:"traffic_evidence_ids"`
	}
	_ = json.Unmarshal([]byte(nodeRaw), &expDetail)
	if !expDetail.OK || expDetail.Kind != "exploration" || !slices.Contains(expDetail.AnchoredAssetIDs, testedURLID) || !slices.Contains(expDetail.TrafficEvidenceIDs, "tr_find_1") {
		t.Fatalf("unexpected exploration node_detail: %+v (raw=%s)", expDetail, nodeRaw)
	}

	// node_detail on asset node.
	assetDetailRaw, _ := runner.ExecuteDomainTool(ctx, "node_detail", mustJSONString(map[string]any{"node_id": testedURLID}))
	var assetDetail struct {
		OK                 bool     `json:"ok"`
		Kind               string   `json:"kind"`
		AnchoredNodeIDs    []string `json:"anchored_node_ids"`
		TrafficEvidenceIDs []string `json:"traffic_evidence_ids"`
	}
	_ = json.Unmarshal([]byte(assetDetailRaw), &assetDetail)
	if !assetDetail.OK || assetDetail.Kind != "asset" || !slices.Contains(assetDetail.AnchoredNodeIDs, factID) || !slices.Contains(assetDetail.TrafficEvidenceIDs, "tr_fact_1") {
		t.Fatalf("unexpected asset node_detail: %+v (raw=%s)", assetDetail, assetDetailRaw)
	}
}

func TestDomainToolsWorkerTraces(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:   "https://trace.acme.test/register",
		Authorized:  true,
		TemplateIDs: []string{"multi_entry_discovery"},
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, _ := mgr.getRunner(task.ID)

	// Enqueue 3 intents: 1 queued (should be excluded), 1 running, 1 done.
	_ = runner.frontier.EnqueueIntent(ctx, Intent{
		ID: "int_queued", TaskID: task.ID, Title: "尚未领取的意图", Status: "queued", Priority: "low",
	})
	_ = runner.frontier.EnqueueIntent(ctx, Intent{
		ID: "int_run", TaskID: task.ID, Title: "探测 H5 注册页", Status: "queued", Priority: "high",
	})
	_, _ = runner.frontier.ClaimNextIntent(ctx, task.ID, "worker-1")

	_ = runner.frontier.EnqueueIntent(ctx, Intent{
		ID: "int_done", TaskID: task.ID, Title: "验证 IP 限流", Status: "queued", Priority: "high",
	})
	_, _ = runner.frontier.ClaimNextIntent(ctx, task.ID, "worker-2")
	_ = runner.frontier.CompleteIntent(ctx, "int_done", "done", "确认存在 XFF 绕过", "")

	runner.appendTrace(agent.TraceEntry{
		WorkerID:  "worker-1",
		IntentID:  "int_run",
		ToolName:  "fetch_page_and_js",
		Arguments: `{"url":"https://trace.acme.test/h5"}`,
		Summary:   "发现 /h5/api/register",
		Timestamp: time.Now().UTC(),
	})
	runner.appendTrace(agent.TraceEntry{
		WorkerID:  "worker-1",
		IntentID:  "int_run",
		ToolName:  "http_probe",
		Arguments: `{"method":"POST","url":"https://trace.acme.test/h5/api/register"}`,
		Summary:   "返回 200 OK",
		Timestamp: time.Now().UTC(),
	})

	// list_worker_traces excludes queued intents and reports step_count accurately.
	listRaw, err := runner.ExecuteDomainTool(ctx, "list_worker_traces", `{}`)
	if err != nil {
		t.Fatalf("list_worker_traces failed: %v", err)
	}
	var listResp struct {
		OK     bool                   `json:"ok"`
		Total  int                    `json:"total"`
		Traces []workerTraceIndexItem `json:"traces"`
	}
	_ = json.Unmarshal([]byte(listRaw), &listResp)
	if !listResp.OK || listResp.Total != 2 {
		t.Fatalf("expected 2 executed traces (excluding queued), got %+v", listResp)
	}
	for _, item := range listResp.Traces {
		if item.IntentID == "int_queued" {
			t.Fatalf("queued intent should not appear in list_worker_traces")
		}
		if item.IntentID == "int_run" && (item.StepCount != 2 || item.Worker != "worker-1") {
			t.Fatalf("unexpected int_run trace index item: %+v", item)
		}
	}

	// get_worker_trace with step_ids filter.
	traceRaw, err := runner.ExecuteDomainTool(ctx, "get_worker_trace", `{"intent_id":"int_run","step_ids":["step_2"]}`)
	if err != nil {
		t.Fatalf("get_worker_trace failed: %v", err)
	}
	var traceResp struct {
		OK         bool               `json:"ok"`
		IntentID   string             `json:"intent_id"`
		TotalSteps int                `json:"total_steps"`
		Steps      []agent.TraceEntry `json:"steps"`
	}
	_ = json.Unmarshal([]byte(traceRaw), &traceResp)
	if !traceResp.OK || traceResp.TotalSteps != 2 || len(traceResp.Steps) != 1 || traceResp.Steps[0].ToolName != "http_probe" || traceResp.Steps[0].StepID != "step_2" {
		t.Fatalf("unexpected filtered get_worker_trace response: %+v", traceResp)
	}
}

func TestWorkerTraceProgressiveDisclosureAndSelfExclusion(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://trace-v2.acme.test/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, _ := mgr.getRunner(task.ID)

	_ = runner.frontier.EnqueueIntent(ctx, Intent{
		ID: "int_a", TaskID: task.ID, Title: "探测注册接口", Status: "queued", Priority: "high",
	})
	_, _ = runner.frontier.ClaimNextIntent(ctx, task.ID, "worker-1")

	_ = runner.frontier.EnqueueIntent(ctx, Intent{
		ID: "int_b", TaskID: task.ID, Title: "探测短信接口", Status: "queued", Priority: "high",
	})
	_, _ = runner.frontier.ClaimNextIntent(ctx, task.ID, "worker-2")

	// Append 7 tool steps + 1 thinking noise step + 1 final result step on int_a.
	runner.appendTrace(agent.TraceEntry{
		StepID: "step_think", WorkerID: "worker-1", IntentID: "int_a", Kind: "thinking",
		Summary: "内部思考不该出现", Detail: "internal thinking noise", Timestamp: time.Now().UTC(),
	})
	longChinese := strings.Repeat("中文摘要超长内容测试", 20) + "\n第二行不应出现在单行摘要里"
	deepDetail := strings.Repeat("A", 400) + " SECRET_TOKEN_XYZ_999 " + strings.Repeat("B", 400)
	for i := 1; i <= 7; i++ {
		det := fmt.Sprintf("step %d full output body", i)
		if i == 3 {
			det = deepDetail
		}
		runner.appendTrace(agent.TraceEntry{
			StepID:    fmt.Sprintf("step_%d", i),
			WorkerID:  "worker-1",
			IntentID:  "int_a",
			Kind:      "tool_result",
			ToolName:  "http_probe",
			IsError:   i == 5,
			Arguments: fmt.Sprintf(`{"url":"https://trace-v2.acme.test/ep%d"}`, i),
			Summary:   longChinese,
			Detail:    det,
			Timestamp: time.Now().UTC(),
		})
	}
	runner.appendTrace(agent.TraceEntry{
		StepID:    "step_result",
		WorkerID:  "worker-1",
		IntentID:  "int_a",
		Kind:      "result",
		Summary:   "确认存在验证码绕过",
		Detail:    "完整最终结论：/api/register 接受空 captcha 参数并直接返回 200 OK。",
		Timestamp: time.Now().UTC(),
	})
	// Own step on int_b with same keyword to test self-exclusion in SearchTraces.
	runner.appendTrace(agent.TraceEntry{
		StepID: "step_b1", WorkerID: "worker-2", IntentID: "int_b", Kind: "tool_result",
		ToolName: "http_probe", Summary: "own step", Detail: "SECRET_TOKEN_XYZ_999 on self",
		Timestamp: time.Now().UTC(),
	})

	// 1) Mode ①: summary-only stream (excludes thinking, strips detail/arguments, compresses summary <= 101 runes single-line)
	sumRaw, err := runner.ExecuteDomainTool(ctx, "get_worker_trace", `{"intent_id":"int_a"}`)
	if err != nil {
		t.Fatalf("get_worker_trace summary mode: %v", err)
	}
	var sumResp struct {
		OK         bool               `json:"ok"`
		Mode       string             `json:"mode"`
		TotalSteps int                `json:"total_steps"`
		Steps      []agent.TraceEntry `json:"steps"`
	}
	_ = json.Unmarshal([]byte(sumRaw), &sumResp)
	if !sumResp.OK || sumResp.Mode != "summary" || sumResp.TotalSteps != 8 || len(sumResp.Steps) != 8 {
		t.Fatalf("unexpected summary mode response: %+v", sumResp)
	}
	for _, st := range sumResp.Steps {
		if st.Kind == "thinking" {
			t.Fatalf("thinking step leaked into get_worker_trace: %+v", st)
		}
		if st.Detail != "" || st.Arguments != "" {
			t.Fatalf("summary mode must omit detail & arguments, got: %+v", st)
		}
		if strings.Contains(st.Summary, "\n") || len([]rune(st.Summary)) > 101 {
			t.Fatalf("summary must be single-line <=100 runes (+ellipsis), got len=%d %q", len([]rune(st.Summary)), st.Summary)
		}
	}

	// 2) Mode ②: keyword search hits deep inside detail (>400B) while returning summary-only
	qRaw, err := runner.ExecuteDomainTool(ctx, "get_worker_trace", `{"intent_id":"int_a","q":"SECRET_TOKEN_XYZ_999"}`)
	if err != nil {
		t.Fatalf("get_worker_trace search mode: %v", err)
	}
	var qResp struct {
		OK           bool               `json:"ok"`
		Mode         string             `json:"mode"`
		MatchedSteps int                `json:"matched_steps"`
		Steps        []agent.TraceEntry `json:"steps"`
	}
	_ = json.Unmarshal([]byte(qRaw), &qResp)
	if !qResp.OK || qResp.Mode != "search" || qResp.MatchedSteps != 1 || len(qResp.Steps) != 1 || qResp.Steps[0].StepID != "step_3" || qResp.Steps[0].Detail != "" {
		t.Fatalf("unexpected search mode response: %+v", qResp)
	}

	// 3) Mode ③: drill-down with 7 step_ids (incl. numeric & duplicate) -> capped at 5 + omitted_step_ids + full detail
	detRaw, err := runner.ExecuteDomainTool(ctx, "get_worker_trace", `{"intent_id":"int_a","step_ids":["1","step_2","step_2","step_3","step_4","step_5","step_6","step_7"]}`)
	if err != nil {
		t.Fatalf("get_worker_trace detail mode: %v", err)
	}
	var detResp struct {
		OK              bool               `json:"ok"`
		Mode            string             `json:"mode"`
		ReturnedStepIDs []string           `json:"returned_step_ids"`
		OmittedStepIDs  []string           `json:"omitted_step_ids"`
		Notice          string             `json:"notice"`
		Steps           []agent.TraceEntry `json:"steps"`
	}
	_ = json.Unmarshal([]byte(detRaw), &detResp)
	if !detResp.OK || detResp.Mode != "detail" || len(detResp.Steps) != 5 || len(detResp.OmittedStepIDs) != 2 || detResp.Notice == "" {
		t.Fatalf("unexpected detail cap response: %+v", detResp)
	}
	if !strings.Contains(detResp.Steps[2].Detail, "SECRET_TOKEN_XYZ_999") {
		t.Fatalf("expected full detail on step_3, got: %+v", detResp.Steps[2])
	}

	// 4) Cross-worker SearchTraces excludes caller's own intent (int_b) and returns summary-only from int_a
	hits := runner.SearchTraces("int_b", "SECRET_TOKEN_XYZ_999", 10)
	if len(hits) != 1 || hits[0].IntentID != "int_a" || hits[0].StepID != "step_3" || hits[0].Detail != "" {
		t.Fatalf("expected SearchTraces to exclude self (int_b) and hit int_a summary-only, got: %+v", hits)
	}

	// 5) get_worker_output returns final result full text directly
	outRaw, err := runner.ExecuteDomainTool(ctx, "get_worker_output", `{"intent_id":"int_a"}`)
	if err != nil {
		t.Fatalf("get_worker_output failed: %v", err)
	}
	var outResp struct {
		OK        bool   `json:"ok"`
		FinalText string `json:"final_text"`
	}
	_ = json.Unmarshal([]byte(outRaw), &outResp)
	if !outResp.OK || !strings.Contains(outResp.FinalText, "接受空 captcha 参数") {
		t.Fatalf("unexpected get_worker_output response: %+v", outResp)
	}

	// 6) Simulate process restart: wipe in-memory r.traces and verify Store-backed queries still succeed!
	runner.mu.Lock()
	runner.traces = nil
	runner.mu.Unlock()

	afterSumRaw, _ := runner.ExecuteDomainTool(ctx, "get_worker_trace", `{"intent_id":"int_a"}`)
	var afterSum struct {
		OK         bool               `json:"ok"`
		TotalSteps int                `json:"total_steps"`
		Steps      []agent.TraceEntry `json:"steps"`
	}
	_ = json.Unmarshal([]byte(afterSumRaw), &afterSum)
	if !afterSum.OK || afterSum.TotalSteps != 8 || len(afterSum.Steps) != 8 || afterSum.Steps[0].Detail != "" {
		t.Fatalf("expected persisted traces after memory wipe, got: %+v", afterSum)
	}

	afterDetRaw, _ := runner.ExecuteDomainTool(ctx, "get_worker_trace", `{"intent_id":"int_a","step_ids":["step_3"]}`)
	var afterDet struct {
		OK    bool               `json:"ok"`
		Steps []agent.TraceEntry `json:"steps"`
	}
	_ = json.Unmarshal([]byte(afterDetRaw), &afterDet)
	if !afterDet.OK || len(afterDet.Steps) != 1 || !strings.Contains(afterDet.Steps[0].Detail, "SECRET_TOKEN_XYZ_999") {
		t.Fatalf("expected persisted full detail after memory wipe, got: %+v", afterDet)
	}

	afterOutRaw, _ := runner.ExecuteDomainTool(ctx, "get_worker_output", `{"intent_id":"int_a"}`)
	var afterOut struct {
		OK        bool   `json:"ok"`
		FinalText string `json:"final_text"`
	}
	_ = json.Unmarshal([]byte(afterOutRaw), &afterOut)
	if !afterOut.OK || !strings.Contains(afterOut.FinalText, "接受空 captcha 参数") {
		t.Fatalf("expected persisted worker output after memory wipe, got: %+v", afterOut)
	}
}

func TestAgentTracePersistenceAndIsolation(t *testing.T) {
	ctx := context.Background()
	store := db.NewMemStore()
	mgr := NewManager(ManagerConfig{Store: store})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL: "https://agent-trace.acme.test",
		Note:      "禁止访问 /pay 接口，仅限测试 /register",
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, _ := mgr.getRunner(task.ID)

	// Record traces across all 4 non-worker roles.
	runner.appendAgentTrace(agent.RolePlanner, "round_1", "", "thinking", "", false, "", "Planner决定先探测注册入口\n第二行细节", "完整思考内容含 PLANNER_DEEP_KEY")
	runner.appendAgentTrace(agent.RolePlanner, "round_1", "", "tool_result", "dispatch_intent", false, `{"title":"探测注册"}`, `dispatch_intent: {"ok":true}`, `{"ok":true,"intent_id":"int_p1"}`)
	runner.appendAgentTrace(agent.RoleMainAgent, "chatrun_1", "", "result", "", false, "重点测短信接口", "已新增约束并唤醒 Planner", "已新增约束并唤醒 Planner")
	runner.appendAgentTrace(agent.RoleGoals, "round_0", "", "result", "", false, "", "Round-0 目标与约束拆解完成", "Round-0 目标与约束拆解完成")
	runner.appendAgentTrace(agent.RoleRetester, "finding_f1", "", "result", "retest_finding", true, `{"finding_id":"f1"}`, "复测仍可复现", "重放 3 次全部返回 200")

	// 1) Default summary-only query omits detail/arguments, returns all 5 in chronological order.
	allSum, err := mgr.ListTaskAgentTraces(ctx, db.AgentTraceQuery{TaskID: task.ID})
	if err != nil {
		t.Fatalf("ListTaskAgentTraces failed: %v", err)
	}
	if len(allSum) != 5 {
		t.Fatalf("expected 5 agent traces, got %d", len(allSum))
	}
	for _, tr := range allSum {
		if tr.Detail != "" || tr.Arguments != "" {
			t.Fatalf("summary-only agent trace must omit detail/arguments: %+v", tr)
		}
		if strings.Contains(tr.Summary, "\n") {
			t.Fatalf("summary must be single-line: %q", tr.Summary)
		}
	}

	// 2) Role + keyword search penetrates detail and returns detail when IncludeDetail=true.
	hits, err := mgr.ListTaskAgentTraces(ctx, db.AgentTraceQuery{
		TaskID:        task.ID,
		ActorRole:     agent.RolePlanner,
		Query:         "PLANNER_DEEP_KEY",
		IncludeDetail: true,
	})
	if err != nil {
		t.Fatalf("ListTaskAgentTraces filtered failed: %v", err)
	}
	if len(hits) != 1 || hits[0].RunRef != "round_1" || !strings.Contains(hits[0].Detail, "PLANNER_DEEP_KEY") {
		t.Fatalf("expected 1 planner trace with deep detail, got: %+v", hits)
	}

	// 3) Strict isolation: non-worker agent traces must NEVER leak into worker trace search.
	workerHits := runner.SearchTraces("", "PLANNER_DEEP_KEY", 10)
	if len(workerHits) != 0 {
		t.Fatalf("non-worker agent trace leaked into worker SearchTraces: %+v", workerHits)
	}
}

func TestTaskTerminalSettlementAllPaths(t *testing.T) {
	ctx := context.Background()

	runCase := func(name string, trigger func(r *TaskRunner), wantStatus TaskStatus) {
		t.Run(name, func(t *testing.T) {
			store := db.NewMemStore()
			mgr := NewManager(ManagerConfig{Store: store})
			task, err := mgr.CreateTask(ctx, CreateTaskRequest{
				TargetURL: "https://settle.acme.test",
			})
			if err != nil {
				t.Fatalf("CreateTask failed: %v", err)
			}
			runner, _ := mgr.getRunner(task.ID)

			// Seed active running state: zombie running intent node, mixed todos, and a pending approval.
			runner.mu.Lock()
			runner.task.Status = TaskStatusRunning
			runner.nodes = append(runner.nodes,
				ExplorationNode{ID: "int_run", TaskID: task.ID, NodeType: NodeTypeIntent, Label: "探测注册", Status: "running"},
				ExplorationNode{ID: "int_done", TaskID: task.ID, NodeType: NodeTypeIntent, Label: "已完成探测", Status: "done"},
			)
			runner.task.TodoList = []TodoItem{
				{ID: "td_1", Title: "已完成待办", Status: "done"},
				{ID: "td_2", Title: "进行中待办", Status: "in_progress"},
				{ID: "td_3", Title: "待执行待办", Status: "pending"},
			}
			runner.mu.Unlock()

			ch := runner.registerPendingApproval(ApprovalRecord{
				ID:        "apr_settle_1",
				TaskID:    task.ID,
				ToolName:  "http_probe",
				Status:    "pending",
				RiskReason: "high risk test",
				CreatedAt: time.Now().UTC(),
			})

			trigger(runner)

			// 1) Approval channel must be unblocked with reject decision.
			select {
			case dec := <-ch:
				if dec.Decision != "reject" {
					t.Fatalf("expected reject decision on terminal settlement, got %+v", dec)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("pending approval channel was not unblocked on terminal settlement")
			}

			// 2) Verify nodes, todos, approvals, and task status.
			runner.mu.RLock()
			gotStatus := runner.task.Status
			nodeStatuses := map[string]string{}
			for _, n := range runner.nodes {
				nodeStatuses[n.ID] = n.Status
			}
			todoStatuses := map[string]string{}
			for _, td := range runner.task.TodoList {
				todoStatuses[td.ID] = td.Status
			}
			pendingAprLeft := 0
			for _, a := range runner.approvals {
				if a.Status == "pending" {
					pendingAprLeft++
				}
			}
			runner.mu.RUnlock()

			if gotStatus != wantStatus {
				t.Fatalf("expected task status %q, got %q", wantStatus, gotStatus)
			}
			if nodeStatuses["int_run"] != "cancelled" || nodeStatuses["int_done"] != "done" {
				t.Fatalf("unexpected intent node settlement: %+v", nodeStatuses)
			}
			if todoStatuses["td_1"] != "done" || todoStatuses["td_2"] != "skipped" || todoStatuses["td_3"] != "skipped" {
				t.Fatalf("unexpected todo settlement: %+v", todoStatuses)
			}
			if pendingAprLeft != 0 {
				t.Fatalf("expected 0 pending approvals left, got %d", pendingAprLeft)
			}
		})
	}

	runCase("finishTask", func(r *TaskRunner) {
		r.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "done")
	}, TaskStatusCompleted)

	runCase("triggerGracefulWrapup", func(r *TaskRunner) {
		r.triggerGracefulWrapup(TerminalReasonTimeoutWrapup, "超时收尾", "graceful")
	}, TaskStatusCompleted)

	runCase("stop", func(r *TaskRunner) {
		_ = r.stop()
	}, TaskStatusStopped)
}

func TestAllGoalsProvenRequiresAllSubGoals(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(ManagerConfig{Store: db.NewMemStore()})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL: "https://goals-strict.acme.test",
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, _ := mgr.getRunner(task.ID)

	runner.mu.Lock()
	runner.task.Goals = []agent.GoalSpec{
		{ID: "goal_primary", Title: "主目标", IsPrimary: true, Status: "proven"},
		{ID: "goal_sub_1", Title: "子目标1", Status: "proven"},
		{ID: "goal_sub_2", Title: "子目标2", Status: "pending"},
	}
	runner.goalProven = map[string]bool{
		"goal_primary": true,
		"goal_sub_1":   true,
		"goal_sub_2":   false,
	}
	doneWithPendingSub := runner.allGoalsProvenLocked()
	runner.mu.Unlock()

	if doneWithPendingSub {
		t.Fatalf("expected allGoalsProvenLocked=false while goal_sub_2 is still pending even when goal_primary is proven")
	}
	if ids := runner.pendingSubGoalIDs(); len(ids) != 1 || ids[0] != "goal_sub_2" {
		t.Fatalf("expected pendingSubGoalIDs=[goal_sub_2], got %v", ids)
	}

	runner.mu.Lock()
	runner.task.Goals[2].Status = "proven"
	runner.goalProven["goal_sub_2"] = true
	doneAfterAllSubs := runner.allGoalsProvenLocked()
	runner.mu.Unlock()

	if !doneAfterAllSubs {
		t.Fatalf("expected allGoalsProvenLocked=true once all non-cancelled sub-goals are proven")
	}
}

func TestDomainToolsTrafficQueryAndBindFinding(t *testing.T) {
	ctx := context.Background()
	store := db.NewMemStore()
	gStore := graph.NewMemGraphStore()
	mgr := NewManager(ManagerConfig{Store: store, GraphStore: gStore})

	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:   "https://traffic.acme.test/register",
		Authorized:  true,
		TemplateIDs: []string{"ip_ratelimit_spoof"},
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, _ := mgr.getRunner(task.ID)

	_ = store.SaveTraffic(ctx, db.TrafficRecord{
		ID:          "tr_001",
		ProjectID:   task.ProjectID,
		RunID:       task.ID,
		Method:      "GET",
		URL:         "https://traffic.acme.test/register",
		StatusCode:  200,
		DurationMs:  15,
		Dyed:        true,
		ReqHeaders:  map[string][]string{"X-GatePilot-Eval": {"authorized-eval"}},
		RespHeaders: map[string][]string{"Content-Type": {"text/html"}},
		RespBody:    "<form action='/api/signup'></form>",
	})
	_ = store.SaveTraffic(ctx, db.TrafficRecord{
		ID:          "tr_002",
		ProjectID:   task.ProjectID,
		RunID:       task.ID,
		Method:      "POST",
		URL:         "https://traffic.acme.test/api/signup",
		StatusCode:  429,
		DurationMs:  22,
		Dyed:        true,
		ReqHeaders:  map[string][]string{"X-Forwarded-For": {"1.1.1.1"}},
		ReqBody:     `{"email":"gp_test@acme.test"}`,
		RespHeaders: map[string][]string{"Content-Type": {"application/json"}},
		RespBody:    `{"error":"rate_limited"}`,
	})
	_ = store.SaveTraffic(ctx, db.TrafficRecord{
		ID:          "tr_003",
		ProjectID:   task.ProjectID,
		RunID:       task.ID,
		Method:      "POST",
		URL:         "https://traffic.acme.test/api/signup",
		StatusCode:  200,
		DurationMs:  19,
		Dyed:        true,
		ReqHeaders:  map[string][]string{"X-Forwarded-For": {"2.2.2.2"}},
		ReqBody:     `{"email":"gp_test2@acme.test"}`,
		RespHeaders: map[string][]string{"Content-Type": {"application/json"}},
		RespBody:    `{"ok":true,"user_id":"u_123"}`,
	})

	// 1. query_traffic with filters.
	qRaw, err := runner.ExecuteDomainTool(ctx, "query_traffic", `{"url_contains":"/api/signup","method":"POST","status_code":200}`)
	if err != nil {
		t.Fatalf("query_traffic failed: %v", err)
	}
	var qResp struct {
		OK      bool             `json:"ok"`
		Total   int              `json:"total"`
		Records []trafficSummary `json:"records"`
	}
	_ = json.Unmarshal([]byte(qRaw), &qResp)
	if !qResp.OK || qResp.Total != 1 || qResp.Records[0].ID != "tr_003" || !qResp.Records[0].Dyed {
		t.Fatalf("unexpected query_traffic result: %+v", qResp)
	}

	// 2. get_traffic_detail returns full redacted request/response.
	dRaw, err := runner.ExecuteDomainTool(ctx, "get_traffic_detail", `{"traffic_id":"tr_003"}`)
	if err != nil {
		t.Fatalf("get_traffic_detail failed: %v", err)
	}
	var dResp struct {
		OK      bool             `json:"ok"`
		Traffic db.TrafficRecord `json:"traffic"`
	}
	_ = json.Unmarshal([]byte(dRaw), &dResp)
	if !dResp.OK || dResp.Traffic.ID != "tr_003" || !strings.Contains(dResp.Traffic.RespBody, "u_123") {
		t.Fatalf("unexpected get_traffic_detail result: %+v", dResp)
	}

	// 3. bind_finding_traffic appends deduplicated traffic IDs to Finding.EvidenceIDs and syncs GraphStore.
	findingID, err := runner.RecordFinding(ctx, agent.FindingInput{
		Severity:    "high",
		Title:       "XFF 限流绕过",
		EntryPoint:  "/api/signup",
		AuthMethod:  "email",
		Summary:     "切换 XFF 后 429 变为 200",
		Remediation: "校验可信代理",
		EvidenceIDs: []string{"tr_002"},
	})
	if err != nil {
		t.Fatalf("RecordFinding failed: %v", err)
	}

	bRaw, err := runner.ExecuteDomainTool(ctx, "bind_finding_traffic", mustJSONString(map[string]any{
		"finding_id":  findingID,
		"traffic_ids": []string{"tr_002", "tr_003", "tr_003"},
	}))
	if err != nil {
		t.Fatalf("bind_finding_traffic failed: %v", err)
	}
	var bResp struct {
		OK          bool     `json:"ok"`
		Added       []string `json:"added"`
		EvidenceIDs []string `json:"evidence_ids"`
	}
	_ = json.Unmarshal([]byte(bRaw), &bResp)
	if !bResp.OK || len(bResp.Added) != 1 || bResp.Added[0] != "tr_003" || !slices.Equal(bResp.EvidenceIDs, []string{"tr_002", "tr_003"}) {
		t.Fatalf("unexpected bind_finding_traffic result: %+v", bResp)
	}

	findings, _ := mgr.GetTaskFindings(task.ID)
	if len(findings) != 1 || !slices.Equal(findings[0].EvidenceIDs, []string{"tr_002", "tr_003"}) {
		t.Fatalf("task findings not updated: %+v", findings)
	}
	gFindings, _ := gStore.ListFindings(ctx, task.ID)
	if len(gFindings) != 1 || !slices.Equal(gFindings[0].EvidenceIDs, []string{"tr_002", "tr_003"}) {
		t.Fatalf("graphStore findings not updated: %+v", gFindings)
	}
}

func TestDomainToolsSetGoalsAndSetConstraintsLive(t *testing.T) {
	ctx := context.Background()
	var plannerCalls atomic.Int32
	var workerPromptSeen atomic.Value
	var plannerRound2Digest atomic.Value

	llm := &funcMockLLM{
		chat: func(_ context.Context, req agent.ChatRequest) (agent.ChatResponse, error) {
			// Round-0 Goals Decomposer (only has set_goals & set_constraints, aligned with ARTEX).
			if len(req.Tools) == 2 && req.Tools[0].Name == "set_goals" && req.Tools[1].Name == "set_constraints" {
				return agent.ChatResponse{
					Content: "提取运行约束",
					ToolCalls: []agent.ToolCall{
						{ID: "g1", Name: "set_constraints", Arguments: `{"constraints":[{"type":"deny","description":"禁止请求 /admin 路径"},{"type":"allow","description":"允许探测 /h5/register 接口"}]}`},
					},
				}, nil
			}
			if isPlannerRequest(req) {
				n := plannerCalls.Add(1)
				if n == 1 {
					// Sub-turn 1: Planner calls list_untested_assets and set_goals (Planner cannot call set_constraints).
					return agent.ChatResponse{
						Content: "先检查未测资产并追加新目标",
						ToolCalls: []agent.ToolCall{
							{ID: "c1", Name: "list_untested_assets", Arguments: `{"asset_type":"url"}`},
							{ID: "c2", Name: "set_goals", Arguments: `{"goals":[{"text":"验证 H5 渠道短信验证码重放","category":"captcha"}]}`},
						},
					}, nil
				}
				if n == 2 {
					// Sub-turn 2 (follow-up after list_untested_assets): dispatch an intent so Worker runs.
					return agent.ChatResponse{
						Content: "派发 Worker 意图",
						ToolCalls: []agent.ToolCall{
							{
								ID:        "c4",
								Name:      "dispatch_intent",
								Arguments: `{"title":"检查未测入口","description":"调用 list_companies 并汇总结果","priority":"high"}`,
							},
						},
					}, nil
				}
				// Subsequent Planner round: capture digest (should contain dynamic goals & constraints) and finish.
				plannerRound2Digest.Store(req.Messages[0].Content)
				return agent.ChatResponse{
					Content: "全部完成",
					ToolCalls: []agent.ToolCall{
						{ID: "c5", Name: "finish_exploration", Arguments: `{"summary":"动态目标与约束已生效"}`},
					},
				}, nil
			}

			// Worker turn 1: capture prompt & call shared domain tool list_companies via ToolBox.
			if len(req.Messages) == 1 {
				workerPromptSeen.Store(req.Messages[0].Content)
				return agent.ChatResponse{
					Content: "查询企业主体汇总",
					ToolCalls: []agent.ToolCall{
						{ID: "w1", Name: "list_companies", Arguments: `{}`},
					},
				}, nil
			}
			return agent.ChatResponse{Content: "已完成企业主体汇总查询"}, nil
		},
	}

	mgr := NewManager(ManagerConfig{
		LLMClient:       llm,
		PlannerDebounce: 50 * time.Millisecond,
		PlannerInterval: 10 * time.Second,
	})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:         "https://live.acme.test/register",
		Authorized:        true,
		TemplateIDs:       []string{"multi_entry_discovery"},
		Note:              "请提取运行约束并覆盖 H5 注册面",
		WorkerConcurrency: 1,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if err := mgr.StartTask(ctx, task.ID); err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}

	// Wait for task completion.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := mgr.GetTask(task.ID)
		if snap.Status == TaskStatusCompleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	snap, err := mgr.GetTask(task.ID)
	if err != nil {
		t.Fatalf("GetTask failed: %v", err)
	}
	if snap.Status != TaskStatusCompleted {
		t.Fatalf("expected task completed, got status=%s err=%s", snap.Status, snap.Error)
	}

	// Verify dynamic goal was added to Task.Goals and Exploration Graph (1 primary + 1 initial template + 1 dynamic).
	if len(snap.Goals) != 3 {
		t.Fatalf("expected 3 goals (1 primary + 1 initial + 1 dynamic), got %d: %+v", len(snap.Goals), snap.Goals)
	}
	tg, _ := mgr.GetTaskGraph(task.ID)
	goalNodes := 0
	for _, n := range tg.Nodes {
		if n.NodeType == NodeTypeGoal {
			goalNodes++
		}
	}
	if goalNodes != 3 {
		t.Fatalf("expected 3 goal nodes in Exploration Graph, got %d", goalNodes)
	}

	// Verify dynamic constraints were injected into BOTH Worker prompt and subsequent Planner digest.
	wp, _ := workerPromptSeen.Load().(string)
	if !strings.Contains(wp, "[DENY] 禁止请求 /admin 路径") || !strings.Contains(wp, "[ALLOW] 允许探测 /h5/register 接口") {
		t.Fatalf("expected dynamic constraints in Worker prompt, got:\n%s", wp)
	}
	pd, _ := plannerRound2Digest.Load().(string)
	if !strings.Contains(pd, "[DENY] 禁止请求 /admin 路径") || !strings.Contains(pd, "验证 H5 渠道短信验证码重放") {
		t.Fatalf("expected dynamic goal & constraints in Planner round 2 digest, got:\n%s", pd)
	}

	// Verify ToolRegistry call_count tracking incremented for both Planner and Worker calls.
	for _, toolName := range []string{"list_untested_assets", "set_goals", "set_constraints", "list_companies"} {
		spec, ok := mgr.Tools().GetTool(toolName)
		if !ok || spec.CallCount < 1 {
			t.Fatalf("expected call_count >= 1 for %q, got %+v", toolName, spec)
		}
	}
}

func TestRecordFactStrategicConsolidation(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(ManagerConfig{})
	task, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://merge.acme.test/register",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	runner, err := mgr.getRunner(task.ID)
	if err != nil {
		t.Fatalf("getRunner failed: %v", err)
	}

	// 1. Same topic under same intent -> merged into 1 Fact (confidence upgraded, traffic_ids accumulated).
	id1, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:   "intent_1",
		Topic:      "短信频控机制",
		TrafficID:  "tr_1",
		Summary:    "首次探测短信发码返回 200",
		Detail:     "发送第 1 次验证码成功",
		Confidence: "medium",
	})
	if err != nil {
		t.Fatalf("RecordFact 1 failed: %v", err)
	}
	id2, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:   "intent_1",
		Topic:      "短信频控机制",
		TrafficID:  "tr_2",
		Summary:    "连续 5 次发码未触发限流",
		Detail:     "60 秒内 5 次均返回 200 OK",
		Confidence: "high",
	})
	if err != nil {
		t.Fatalf("RecordFact 2 failed: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("expected same topic facts to merge, got %q vs %q", id1, id2)
	}

	// 2. Explicitly distinct topic under same intent -> kept separate (no hard count cap).
	id3, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:   "intent_1",
		Topic:      "图形验证码校验",
		TrafficID:  "tr_3",
		Summary:    "注册接口未校验图形验证码参数",
		Detail:     "删除 captcha 字段后仍可注册",
		Confidence: "high",
	})
	if err != nil {
		t.Fatalf("RecordFact 3 failed: %v", err)
	}
	if id3 == id1 {
		t.Fatalf("expected distinct topic fact to create new node, got same id %q", id3)
	}

	// 3. Same asset_id under same intent -> merged even with different summary wording.
	id4, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:  "intent_1",
		AssetID:   "asset_url_reg",
		TrafficID: "tr_4",
		Summary:   "发现注册提交接口 POST /api/register",
		Detail:    "支持邮箱与手机号两种参数",
	})
	if err != nil {
		t.Fatalf("RecordFact 4 failed: %v", err)
	}
	id5, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:  "intent_1",
		AssetID:   "asset_url_reg",
		TrafficID: "tr_5",
		Summary:   "接口返回完整用户 ID 与 Token",
		Detail:    "响应体暴露 user_id 与 jwt",
	})
	if err != nil {
		t.Fatalf("RecordFact 5 failed: %v", err)
	}
	if id4 != id5 {
		t.Fatalf("expected same asset_id facts to merge, got %q vs %q", id4, id5)
	}

	// 4. High lexical similarity -> merged into id3.
	id6, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID:  "intent_1",
		TrafficID: "tr_6",
		Summary:   "注册接口未校验图形验证码参数（二次复测确认）",
		Detail:    "更换 IP 后同样绕过",
	})
	if err != nil {
		t.Fatalf("RecordFact 6 failed: %v", err)
	}
	if id6 != id3 {
		t.Fatalf("expected high-similarity summary to merge into %q, got %q", id3, id6)
	}

	// 5. Same topic under a DIFFERENT intent -> NOT cross-merged.
	id7, err := runner.RecordFact(ctx, agent.FactInput{
		IntentID: "intent_2",
		Topic:    "短信频控机制",
		Summary:  "H5 渠道发码接口存在 60s 频控",
		Detail:   "返回 429 Too Many Requests",
	})
	if err != nil {
		t.Fatalf("RecordFact 7 failed: %v", err)
	}
	if id7 == id1 {
		t.Fatalf("expected different intent facts not to cross-merge, got %q", id7)
	}

	// Verify final graph contains exactly 4 distinct Fact nodes (id1, id3, id4, id7) with merged details.
	tg, err := mgr.GetTaskGraph(task.ID)
	if err != nil {
		t.Fatalf("GetTaskGraph failed: %v", err)
	}
	factNodes := map[string]ExplorationNode{}
	for _, n := range tg.Nodes {
		if n.NodeType == NodeTypeFact {
			factNodes[n.ID] = n
		}
	}
	if len(factNodes) != 4 {
		t.Fatalf("expected 4 consolidated fact nodes, got %d: %+v", len(factNodes), factNodes)
	}
	f1 := factNodes[id1]
	if f1.Status != "high" {
		t.Fatalf("expected merged fact confidence upgraded to high, got %q", f1.Status)
	}
	if !strings.Contains(f1.Summary, "60 秒内 5 次均返回 200 OK") {
		t.Fatalf("expected merged detail in f1.Summary, got %q", f1.Summary)
	}
	if mc, _ := f1.Metadata["merged_count"].(int); mc != 2 {
		t.Fatalf("expected merged_count=2 on f1, got %#v", f1.Metadata["merged_count"])
	}
}
