package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScoreAndHeatmapAndRenderers(t *testing.T) {
	findings := []FindingInput{
		{
			ID:           "f_1",
			PlaybookID:   "PB-01",
			PlaybookName: "IP Rate Limit",
			EntryPoint:   "app",
			AuthMethod:   "sms",
			Status:       "blocked",
			Severity:     "info",
			Title:        "App SMS rate limit enforced",
		},
		{
			ID:           "f_2",
			PlaybookID:   "PB-03",
			PlaybookName: "CAPTCHA Enforcement",
			EntryPoint:   "h5",
			AuthMethod:   "sms",
			Status:       "bypassed",
			Severity:     "critical",
			Title:        "H5 SMS endpoint skips CAPTCHA validation",
			Summary:      "Empty captcha_token accepted with HTTP 200.",
			Remediation:  "Require server-side CAPTCHA verification on H5.",
			EvidenceIDs:  []string{"tr_101", "tr_102"},
			RetestStatus: "open",
		},
		{
			ID:           "f_3",
			PlaybookID:   "PB-05",
			PlaybookName: "Email Verification Loop",
			EntryPoint:   "web",
			AuthMethod:   "email",
			Status:       "weak",
			Severity:     "medium",
			Title:        "Web email allows plus-address aliases",
			Remediation:  "Normalize email aliases before deduplication.",
			EvidenceIDs:  []string{"tr_201"},
			RetestStatus: "open",
		},
	}

	score := CalculateScore(findings)
	// 100 - 28 (critical bypassed) - 8 (medium weak) = 64
	if score != 64 {
		t.Fatalf("expected score 64, got %d", score)
	}

	summary := BuildSummary("proj_lab", "Target Lab", "run_42", findings, "", []string{
		"Enforce CAPTCHA on H5 SMS endpoint.",
		"Normalize email aliases on Web registration.",
	})
	if summary.Score != 64 || summary.Grade != "D" {
		t.Fatalf("unexpected summary score/grade: %d / %s", summary.Score, summary.Grade)
	}
	if summary.WeakestLink != "h5 / sms" {
		t.Fatalf("expected weakest link 'h5 / sms', got %q", summary.WeakestLink)
	}
	if summary.BlockedCount != 1 || summary.WeakCount != 1 || summary.BypassedCount != 1 {
		t.Fatalf("unexpected counts: blocked=%d weak=%d bypassed=%d", summary.BlockedCount, summary.WeakCount, summary.BypassedCount)
	}
	if len(summary.Heatmap.Cells) != 3 {
		t.Fatalf("expected 3 heatmap cells, got %d", len(summary.Heatmap.Cells))
	}

	md := RenderMarkdown(summary)
	for _, expected := range []string{
		"# GatePilot Assessment Report: Target Lab",
		"**64 / 100** (Grade **D**)",
		"## Entry × Auth Method Weak-Link Heatmap",
		"| h5 | sms | 72 |",
		"PB-03 — H5 SMS endpoint skips CAPTCHA validation",
		"`tr_101`, `tr_102`",
	} {
		if !strings.Contains(md, expected) {
			t.Fatalf("expected Markdown report to contain %q, got:\n%s", expected, md)
		}
	}

	rawJSON, err := RenderJSON(summary)
	if err != nil {
		t.Fatalf("RenderJSON failed: %v", err)
	}
	var decoded Summary
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("unmarshal RenderJSON output: %v", err)
	}
	if decoded.RunID != "run_42" || decoded.Score != 64 || decoded.WeakestLink != "h5 / sms" {
		t.Fatalf("unexpected decoded JSON summary: %+v", decoded)
	}
}

func TestCalculateScoreBounds(t *testing.T) {
	if s := CalculateScore(nil); s != 100 {
		t.Fatalf("expected empty findings score 100, got %d", s)
	}

	manyCritical := make([]FindingInput, 10)
	for i := range manyCritical {
		manyCritical[i] = FindingInput{Status: "bypassed", Severity: "critical"}
	}
	if s := CalculateScore(manyCritical); s != 0 {
		t.Fatalf("expected floor score 0, got %d", s)
	}
}
