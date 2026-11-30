package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestPlannerRound1TargetContextInjectionAndBounds(t *testing.T) {
	ctx := context.Background()
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := NewManager(ManagerConfig{
		Store:      store,
		GraphStore: gs,
	})

	// Task 1 scans www.acme.example and discovers endpoints + 12 verbose findings.
	t1, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://www.acme.example/",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	r1, _ := mgr.getRunner(t1.ID)
	urlAssetID, err := r1.RecordAsset(ctx, agent.AssetInput{
		NodeType: "url",
		Name:     "POST /api/auth/register",
		Metadata: map[string]any{"url": "https://www.acme.example/api/auth/register", "method": "POST"},
	})
	if err != nil {
		t.Fatalf("r1.RecordAsset: %v", err)
	}

	for i := 0; i < 12; i++ {
		sev := "medium"
		if i == 0 {
			sev = "critical"
		} else if i <= 2 {
			sev = "high"
		}
		_, err = r1.RecordFinding(ctx, agent.FindingInput{
			AssetID:     urlAssetID,
			Severity:    sev,
			Title:       fmt.Sprintf("历史确认缺陷 #%d：%s", i+1, strings.Repeat("详细描述字段内容", 8)),
			EntryPoint:  fmt.Sprintf("POST https://www.acme.example/api/v%d/register", i+1),
			AuthMethod:  "email",
			Summary:     "无需验证码可直接注册",
			Remediation: "增加服务端人机验证",
			EvidenceIDs: []string{fmt.Sprintf("tr_hist_%d", i)},
		})
		if err != nil {
			t.Fatalf("r1.RecordFinding #%d: %v", i, err)
		}
	}
	r1.finishTask(TaskStatusCompleted, TerminalReasonGoalProven, "", "首次评估完成，发现多项高危与危急注册防线短板。")

	// Task 2 targets a subdomain under the SAME main_domain (api.acme.example -> acme.example).
	t2, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:    "https://api.acme.example/v1/signup",
		Company:      "智软科技",
		Authorized:   true,
		AllowedHosts: []string{"*.acme.example", "acme.example"},
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}
	r2, _ := mgr.getRunner(t2.ID)

	// 1) Planner Round-1 digest must include bounded target history with explicit disclaimer.
	hctx := mgr.BuildTargetHistoryContext(ctx, t2.MainDomain, t2.ID, 6)
	section := FormatPlannerTargetContextDigest(hctx)
	if section == "" {
		t.Fatalf("expected non-empty target history digest for same main_domain")
	}
	runeLen := len([]rune(section))
	if runeLen > 1200 {
		t.Fatalf("expected target history digest <= 1200 runes, got %d:\n%s", runeLen, section)
	}
	for _, want := range []string{
		"不是本次任务的实测结果",
		"acme.example",
		"www.acme.example",
		"CRITICAL",
		"历史确认缺陷 #1",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("target history digest missing %q:\n%s", want, section)
		}
	}

	round1Digest := r2.buildDualGraphDigestWithRound(ctx, 1, []TriggerEvent{{Kind: TriggerInit}})
	if !strings.Contains(round1Digest, "同目标历史上下文摘要") {
		t.Fatalf("expected Round 1 Planner digest to contain target history block")
	}
	round2Digest := r2.buildDualGraphDigestWithRound(ctx, 2, []TriggerEvent{{Kind: TriggerPeriodicCheck}})
	if strings.Contains(round2Digest, "同目标历史上下文摘要") {
		t.Fatalf("expected Round 2 non-init Planner digest NOT to repeat target history block")
	}

	// 2) Per-task tested isolation: urlAssetID was tested in t1, MUST STILL be untested in t2!
	t1UntestedRaw, _ := r1.ExecuteDomainTool(ctx, "list_untested_assets", `{"asset_type":"url"}`)
	if strings.Contains(t1UntestedRaw, urlAssetID) {
		t.Fatalf("urlAssetID should be tested (excluded) in t1, got: %s", t1UntestedRaw)
	}
	t2UntestedRaw, _ := r2.ExecuteDomainTool(ctx, "list_untested_assets", `{"asset_type":"url"}`)
	if !strings.Contains(t2UntestedRaw, urlAssetID) {
		t.Fatalf("urlAssetID from t1 MUST remain untested in new task t2, got: %s", t2UntestedRaw)
	}

	// 3) Read-only query tools on t2: get_target_context, list_findings, list_assets(target=...)
	ctxRaw, err := r2.ExecuteDomainTool(ctx, "get_target_context", `{}`)
	if err != nil {
		t.Fatalf("get_target_context failed: %v", err)
	}
	if !strings.Contains(ctxRaw, "acme.example") || !strings.Contains(ctxRaw, "不是本次任务的实测结果") {
		t.Fatalf("unexpected get_target_context output: %s", ctxRaw)
	}

	findingsRaw, err := r2.ExecuteDomainTool(ctx, "list_findings", `{"status":"open","severity":"critical","limit":10}`)
	if err != nil {
		t.Fatalf("list_findings failed: %v", err)
	}
	var findResp struct {
		OK       bool `json:"ok"`
		Total    int  `json:"total"`
		Findings []struct {
			Severity     string `json:"severity"`
			IsHistorical bool   `json:"is_historical"`
		} `json:"findings"`
	}
	_ = json.Unmarshal([]byte(findingsRaw), &findResp)
	if !findResp.OK || findResp.Total != 1 || !findResp.Findings[0].IsHistorical {
		t.Fatalf("expected 1 historical critical open finding for acme.example in t2, got %s", findingsRaw)
	}

	// 4) Anti-cross-site isolation: Task 3 on other.example MUST NOT see acme.example assets or findings!
	t3, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://auth.other.example/login",
		Company:    "Other Inc",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t3: %v", err)
	}
	r3, _ := mgr.getRunner(t3.ID)

	t3Digest := r3.buildDualGraphDigestWithRound(ctx, 1, []TriggerEvent{{Kind: TriggerInit}})
	if strings.Contains(t3Digest, "acme.example") || strings.Contains(t3Digest, "历史确认缺陷") {
		t.Fatalf("cross-site leak in t3 Planner digest:\n%s", t3Digest)
	}
	t3FindingsRaw, _ := r3.ExecuteDomainTool(ctx, "list_findings", `{"status":"open"}`)
	if strings.Contains(t3FindingsRaw, "acme.example") || strings.Contains(t3FindingsRaw, "历史确认缺陷") {
		t.Fatalf("cross-site leak in t3 list_findings: %s", t3FindingsRaw)
	}
	t3AssetsRaw, _ := r3.ExecuteDomainTool(ctx, "list_assets", `{"target":"other.example"}`)
	if strings.Contains(t3AssetsRaw, "acme.example") {
		t.Fatalf("cross-site leak in t3 list_assets(target=other.example): %s", t3AssetsRaw)
	}

	// Verify Frontier GetIntentContextFromStore with empty AssetIDs never leaks acme.example into t3!
	intent := Intent{
		ID:          "intent_iso_1",
		TaskID:      t3.ID,
		Title:       "探测 other.example 登录页",
		Instruction: "抓取页面并分析",
		Status:      "queued",
	}
	_ = mgr.frontierStore.EnqueueIntent(ctx, intent)
	ic, err := mgr.frontierStore.GetIntentContextFromStore(ctx, intent.ID, gs, r3)
	if err != nil {
		t.Fatalf("GetIntentContextFromStore failed: %v", err)
	}
	for _, a := range ic.Assets {
		if strings.Contains(strings.ToLower(a.Name), "acme.example") || strings.Contains(strings.ToLower(metaString(a.Metadata, "domain")), "acme.example") {
			t.Fatalf("cross-site asset leaked into Worker IntentContext: %+v", a)
		}
	}
	// And verify t2's list_assets(target="acme.example") contains BOTH www.acme.example and api.acme.example.
	t2AssetsRaw, _ := r2.ExecuteDomainTool(ctx, "list_assets", `{"target":"acme.example","node_type":"url"}`)
	var t2AssetsResp struct {
		OK     bool           `json:"ok"`
		Assets []assetSummary `json:"assets"`
	}
	_ = json.Unmarshal([]byte(t2AssetsRaw), &t2AssetsResp)
	domains := make([]string, 0, len(t2AssetsResp.Assets))
	for _, a := range t2AssetsResp.Assets {
		domains = append(domains, a.Domain)
	}
	if !slices.Contains(domains, "www.acme.example") || !slices.Contains(domains, "api.acme.example") {
		t.Fatalf("expected both subdomains under target acme.example, got %v", domains)
	}
}
