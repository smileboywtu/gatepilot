package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMemGraphStoreDualGraphLifecycle(t *testing.T) {
	ctx := context.Background()
	store := NewMemGraphStore()

	// 1. Asset Graph save & reload
	ag := AssetGraph{
		ProjectID: "proj_1",
		Nodes: []AssetNode{
			{ID: "n_entry_h5", NodeType: NodeTypeEntryPoint, Name: "H5 Entry", Metadata: map[string]any{"entry_type": "h5"}},
			{ID: "n_ep_sms", NodeType: NodeTypeEndpoint, Name: "POST /h5/send-code", Metadata: map[string]any{"auth_method": "sms"}},
		},
		Edges: []AssetEdge{
			{ID: "e_1", SourceNodeID: "n_entry_h5", TargetNodeID: "n_ep_sms", Relation: RelExposes},
		},
	}
	if err := store.SaveAssetGraph(ctx, ag); err != nil {
		t.Fatalf("SaveAssetGraph: %v", err)
	}
	if err := store.UpsertAssetNode(ctx, AssetNode{
		ID:        "n_def_cap",
		ProjectID: "proj_1",
		NodeType:  NodeTypeDefenseControl,
		Name:      "CAPTCHA",
		Metadata:  map[string]any{"control_type": "captcha"},
	}); err != nil {
		t.Fatalf("UpsertAssetNode: %v", err)
	}
	if err := store.UpsertAssetEdge(ctx, AssetEdge{
		ID:           "e_2",
		ProjectID:    "proj_1",
		SourceNodeID: "n_ep_sms",
		TargetNodeID: "n_def_cap",
		Relation:     RelProtectedBy,
	}); err != nil {
		t.Fatalf("UpsertAssetEdge: %v", err)
	}

	gotAG, err := store.GetAssetGraph(ctx, "proj_1")
	if err != nil {
		t.Fatalf("GetAssetGraph: %v", err)
	}
	if len(gotAG.Nodes) != 3 || len(gotAG.Edges) != 2 {
		t.Fatalf("expected 3 nodes and 2 edges, got %d nodes and %d edges", len(gotAG.Nodes), len(gotAG.Edges))
	}

	// Verify JSON serialization has Vue Flow / REST friendly keys
	raw, err := json.Marshal(gotAG)
	if err != nil {
		t.Fatalf("marshal AssetGraph: %v", err)
	}
	if !strings.Contains(string(raw), `"source_node_id"`) || !strings.Contains(string(raw), `"node_type"`) {
		t.Fatalf("unexpected AssetGraph JSON: %s", string(raw))
	}

	// 2. AssessmentRun create & update
	run := AssessmentRun{
		ID:        "run_1",
		ProjectID: "proj_1",
		Status:    RunStatusRunning,
	}
	if err := store.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	fin := time.Now().UTC()
	run.Status = RunStatusCompleted
	run.Score = 62
	run.RequestsUsed = 24
	run.FinishedAt = &fin
	if err := store.UpdateRun(ctx, run); err != nil {
		t.Fatalf("UpdateRun: %v", err)
	}
	gotRun, err := store.GetRun(ctx, "run_1")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if gotRun.Score != 62 || gotRun.Status != RunStatusCompleted || gotRun.FinishedAt == nil {
		t.Fatalf("unexpected run state: %+v", gotRun)
	}
	if _, err := store.GetRun(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// 3. ExplorationGraph steps & derived edges
	steps := []ExplorationStep{
		{ID: "st_1", RunID: "run_1", AssetNodeID: "n_ep_sms", PlaybookID: "PB-01", Intent: "IP rate limit probe", Outcome: OutcomeBlocked, Summary: "429 after 5 reqs"},
		{ID: "st_2", RunID: "run_1", AssetNodeID: "n_ep_sms", PlaybookID: "PB-03", Intent: "CAPTCHA bypass probe", Outcome: OutcomeBypassed, Summary: "Accepted empty captcha"},
	}
	for _, st := range steps {
		if err := store.AddExplorationStep(ctx, st); err != nil {
			t.Fatalf("AddExplorationStep: %v", err)
		}
	}
	eg, err := store.GetExplorationGraph(ctx, "run_1")
	if err != nil {
		t.Fatalf("GetExplorationGraph: %v", err)
	}
	if eg.ProjectID != "proj_1" || len(eg.Steps) != 2 {
		t.Fatalf("unexpected exploration graph: %+v", eg)
	}
	// 1 next_step edge + 2 targets_asset edges = 3
	if len(eg.Edges) != 3 {
		t.Fatalf("expected 3 exploration edges, got %d: %+v", len(eg.Edges), eg.Edges)
	}

	// 4. Findings & retest status
	f := Finding{
		ID:          "f_1",
		ProjectID:   "proj_1",
		RunID:       "run_1",
		PlaybookID:  "PB-03",
		EntryPoint:  "h5",
		AuthMethod:  "sms",
		Severity:    SeverityHigh,
		Title:       "H5 SMS send-code lacks CAPTCHA enforcement",
		Remediation: "Require server-verified Turnstile token",
		EvidenceIDs: []string{"tr_001"},
	}
	if err := store.SaveFinding(ctx, f); err != nil {
		t.Fatalf("SaveFinding: %v", err)
	}
	if err := store.UpdateFindingRetestStatus(ctx, "f_1", RetestStatusFixed); err != nil {
		t.Fatalf("UpdateFindingRetestStatus: %v", err)
	}
	findings, err := store.ListFindings(ctx, "run_1")
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(findings) != 1 || findings[0].RetestStatus != RetestStatusFixed {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}

func TestMemGraphStoreConcurrency(t *testing.T) {
	ctx := context.Background()
	store := NewMemGraphStore()

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			runID := fmt.Sprintf("run_%d", idx)
			_ = store.CreateRun(ctx, AssessmentRun{ID: runID, ProjectID: "proj_race", Status: RunStatusRunning})
			_ = store.AddExplorationStep(ctx, ExplorationStep{
				ID:         fmt.Sprintf("step_%d", idx),
				RunID:      runID,
				PlaybookID: "PB-01",
				Intent:     "probe",
				Outcome:    OutcomeBlocked,
			})
			_ = store.SaveFinding(ctx, Finding{
				ID:         fmt.Sprintf("f_%d", idx),
				ProjectID:  "proj_race",
				RunID:      runID,
				PlaybookID: "PB-01",
				Severity:   SeverityLow,
				Title:      "Concurrent finding",
			})
			_, _ = store.GetExplorationGraph(ctx, runID)
			_, _ = store.ListRuns(ctx, "proj_race")
			_, _ = store.ListFindings(ctx, runID)
		}(i)
	}
	wg.Wait()

	runs, err := store.ListRuns(ctx, "proj_race")
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 16 {
		t.Fatalf("expected 16 runs, got %d", len(runs))
	}
}

func TestPGSQLQueriesMatchSchemaTables(t *testing.T) {
	checks := map[string]string{
		"asset_nodes":       PGSQLQueries.UpsertAssetNode,
		"asset_edges":       PGSQLQueries.UpsertAssetEdge,
		"assessment_runs":   PGSQLQueries.InsertAssessmentRun,
		"exploration_steps": PGSQLQueries.InsertExplorationStep,
		"findings":          PGSQLQueries.InsertFinding,
	}
	for table, query := range checks {
		if !strings.Contains(query, table) {
			t.Fatalf("expected query for %s to reference table %s, got: %s", table, table, query)
		}
	}
}

func TestMemGraphStoreLosslessAssetMerge(t *testing.T) {
	ctx := context.Background()
	store := NewMemGraphStore()

	t1 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 5, 12, 0, 0, 0, time.UTC)

	if err := store.UpsertAssetNode(ctx, AssetNode{
		ID:        "url_reg",
		ProjectID: "proj_1",
		NodeType:  NodeTypeURL,
		Name:      "POST /api/auth/register",
		Metadata: map[string]any{
			"url":               "https://www.acme.example/api/auth/register",
			"auth_method":       "sms",
			"observed_defenses": []string{"turnstile", "ip_rate_limit"},
			"http_status":       200,
		},
		CreatedAt: t1,
	}); err != nil {
		t.Fatalf("UpsertAssetNode #1: %v", err)
	}

	// Second write on same URL with sparse metadata, empty observed_defenses, and auth_method="unknown"
	// MUST NOT wipe old observed_defenses or downgrade auth_method / name.
	if err := store.UpsertAssetNode(ctx, AssetNode{
		ID:        "url_reg",
		ProjectID: "proj_1",
		NodeType:  "",
		Name:      "",
		Metadata: map[string]any{
			"url":               "https://www.acme.example/api/auth/register",
			"auth_method":       "unknown",
			"observed_defenses": []string{},
			"waf_vendor":        "cloudflare",
		},
		CreatedAt: t2,
	}); err != nil {
		t.Fatalf("UpsertAssetNode #2: %v", err)
	}

	// Third write adds a new defense control -> should union & deduplicate.
	if err := store.UpsertAssetNode(ctx, AssetNode{
		ID:        "url_reg",
		ProjectID: "proj_1",
		NodeType:  NodeTypeURL,
		Name:      "POST /api/auth/register",
		Metadata: map[string]any{
			"observed_defenses": []string{"device_fp", "turnstile"},
		},
		CreatedAt: t2,
	}); err != nil {
		t.Fatalf("UpsertAssetNode #3: %v", err)
	}

	ag, err := store.GetAssetGraph(ctx, "proj_1")
	if err != nil {
		t.Fatalf("GetAssetGraph: %v", err)
	}
	if len(ag.Nodes) != 1 {
		t.Fatalf("expected 1 merged node, got %d", len(ag.Nodes))
	}
	n := ag.Nodes[0]
	if n.Name != "POST /api/auth/register" || n.NodeType != NodeTypeURL {
		t.Fatalf("expected scalar fields preserved, got name=%q type=%q", n.Name, n.NodeType)
	}
	if n.Metadata["auth_method"] != "sms" {
		t.Fatalf("expected auth_method=sms preserved against unknown, got %v", n.Metadata["auth_method"])
	}
	if n.Metadata["waf_vendor"] != "cloudflare" {
		t.Fatalf("expected new key waf_vendor=cloudflare merged, got %v", n.Metadata["waf_vendor"])
	}
	defs := toStringSlice(n.Metadata["observed_defenses"])
	if len(defs) != 3 || defs[0] != "device_fp" || defs[1] != "ip_rate_limit" || defs[2] != "turnstile" {
		t.Fatalf("expected unioned observed_defenses [device_fp ip_rate_limit turnstile], got %v", defs)
	}
	if !n.FirstSeenAt.Equal(t1) || !n.LastSeenAt.Equal(t2) {
		t.Fatalf("expected first_seen_at=%v last_seen_at=%v, got first=%v last=%v", t1, t2, n.FirstSeenAt, n.LastSeenAt)
	}
}
