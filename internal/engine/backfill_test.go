package engine

import (
	"context"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestExtractMainDomainAndFindingFingerprint(t *testing.T) {
	cases := []struct {
		raw      string
		wantMain string
		wantHost string
	}{
		{"https://www.acme.example/register", "acme.example", "www.acme.example"},
		{"https://api.acme.example/v1/auth", "acme.example", "api.acme.example"},
		{"https://m.shop.example.com.cn:8443/reg", "example.com.cn", "m.shop.example.com.cn:8443"},
		{"http://127.0.0.1:18888/signup", "127.0.0.1", "127.0.0.1:18888"},
		{"http://localhost:3000/login", "localhost", "localhost:3000"},
	}
	for _, tc := range cases {
		md, h := db.ExtractMainDomain(tc.raw)
		if md != tc.wantMain || h != tc.wantHost {
			t.Fatalf("ExtractMainDomain(%q) = (%q, %q), want (%q, %q)", tc.raw, md, h, tc.wantMain, tc.wantHost)
		}
	}

	fp1 := db.ComputeFindingFingerprint("www.acme.example", "POST /api/auth/register/", "email", "cwe-799:missing_captcha_or_verification")
	fp2 := db.ComputeFindingFingerprint("WWW.ACME.EXAMPLE", "/api/auth/register?foo=1", "EMAIL", "CWE-799:missing_captcha_or_verification")
	if fp1 != fp2 {
		t.Fatalf("expected identical fingerprint for normalized inputs: %s vs %s", fp1, fp2)
	}
}

func TestTargetCentricBackfillIdempotentAndDeduplication(t *testing.T) {
	ctx := context.Background()
	store := db.NewMemStore()
	gs := graph.NewMemGraphStore()
	mgr := NewManager(ManagerConfig{
		Store:      store,
		GraphStore: gs,
	})

	// Create two tasks under different subdomains of the SAME main_domain (acme.example)
	// plus one task under a different domain (other.example).
	t1, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://www.acme.example/",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	t2, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://api.acme.example/v1/register",
		Company:    "智软科技",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}
	t3, err := mgr.CreateTask(ctx, CreateTaskRequest{
		TargetURL:  "https://auth.other.example/signup",
		Company:    "其他站点",
		Authorized: true,
	})
	if err != nil {
		t.Fatalf("CreateTask t3: %v", err)
	}

	if t1.MainDomain != "acme.example" || t2.MainDomain != "acme.example" || t1.TargetID != t2.TargetID {
		t.Fatalf("expected t1 & t2 to share target_id for acme.example, got t1=(%s,%s) t2=(%s,%s)", t1.MainDomain, t1.TargetID, t2.MainDomain, t2.TargetID)
	}
	if t3.TargetID == t1.TargetID {
		t.Fatalf("expected different target_id for other.example")
	}

	// Verify both subdomains aggregated onto the same Target record.
	tgt, err := store.GetTargetByMainDomain(ctx, "acme.example")
	if err != nil {
		t.Fatalf("GetTargetByMainDomain: %v", err)
	}
	if len(tgt.Hosts) != 2 {
		t.Fatalf("expected 2 hosts on acme.example target, got %v", tgt.Hosts)
	}

	// Record the SAME vulnerability in both t1 and t2 -> Route A+ appends independently by ID (no write-time merge)
	// while retaining identical fingerprint for read-time folding & manual triage.
	r1, _ := mgr.getRunner(t1.ID)
	r2, _ := mgr.getRunner(t2.ID)
	f1, err := r1.RecordFinding(ctx, agent.FindingInput{
		Severity:    "high",
		Title:       "注册接口缺少人机验证码",
		EntryPoint:  "POST https://www.acme.example/api/auth/register",
		AuthMethod:  "email",
		Summary:     "无需 captcha 即可直接注册",
		Remediation: "增加服务端人机校验",
		EvidenceIDs: []string{"tr_1"},
	})
	if err != nil {
		t.Fatalf("r1.RecordFinding: %v", err)
	}
	f2, err := r2.RecordFinding(ctx, agent.FindingInput{
		Severity:    "high",
		Title:       "注册接口无验证码防护",
		EntryPoint:  "POST https://www.acme.example/api/auth/register",
		AuthMethod:  "email",
		Summary:     "纯脚本无需 captcha 即可批量建号",
		Remediation: "强制服务端人机验证",
		EvidenceIDs: []string{"tr_2"},
	})
	if err != nil {
		t.Fatalf("r2.RecordFinding: %v", err)
	}

	findings, err := store.ListCentralFindings(ctx, db.FindingQuery{MainDomain: "acme.example"})
	if err != nil {
		t.Fatalf("ListCentralFindings: %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("expected 2 independent appended findings for acme.example, got %d: %+v", len(findings), findings)
	}
	if f1 == f2 || findings[0].ID == findings[1].ID {
		t.Fatalf("expected distinct finding IDs across tasks, got %s and %s", findings[0].ID, findings[1].ID)
	}
	if findings[0].Fingerprint == "" || findings[0].Fingerprint != findings[1].Fingerprint {
		t.Fatalf("expected matching non-empty fingerprint across same-vuln tasks, got %q vs %q", findings[0].Fingerprint, findings[1].Fingerprint)
	}

	// Simulate fresh store + backfill from persisted runners: run dry-run, apply once, apply twice -> second apply writes 0!
	freshStore := db.NewMemStore()
	mgr.store = freshStore

	dryStats, err := mgr.RunTargetCentricBackfill(ctx, BackfillOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run backfill: %v", err)
	}
	if dryStats.TargetsWritten != 2 || dryStats.FindingsWritten != 2 {
		t.Fatalf("unexpected dry-run stats: %+v", dryStats)
	}
	if list, _ := freshStore.ListTargets(ctx); len(list) != 0 {
		t.Fatalf("dry-run must not mutate store, got %d targets", len(list))
	}

	run1, err := mgr.RunTargetCentricBackfill(ctx, BackfillOptions{DryRun: false})
	if err != nil {
		t.Fatalf("apply backfill #1: %v", err)
	}
	if run1.TargetsWritten != 2 || run1.TaskTargetsWritten != 3 || run1.FindingsWritten != 2 {
		t.Fatalf("unexpected apply #1 stats: %+v", run1)
	}

	run2, err := mgr.RunTargetCentricBackfill(ctx, BackfillOptions{DryRun: false})
	if err != nil {
		t.Fatalf("apply backfill #2: %v", err)
	}
	if run2.TargetsWritten != 0 || run2.TaskTargetsWritten != 0 || run2.RunsWritten != 0 || run2.FindingsWritten != 0 || run2.HistoryWritten != 0 || run2.TaskAssetsWritten != 0 {
		t.Fatalf("expected strictly idempotent 0 writes on second backfill, got %+v", run2)
	}
	afterFindings, _ := freshStore.ListCentralFindings(ctx, db.FindingQuery{MainDomain: "acme.example"})
	if len(afterFindings) != 2 {
		t.Fatalf("expected 2 findings preserved after idempotent re-run, got %+v", afterFindings)
	}
}
