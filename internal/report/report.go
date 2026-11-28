package report

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// FindingInput is the normalized finding payload used to compute scores, heatmaps, and reports.
type FindingInput struct {
	ID           string   `json:"id"`
	PlaybookID   string   `json:"playbook_id"`
	PlaybookName string   `json:"playbook_name,omitempty"`
	EntryPoint   string   `json:"entry_point"`
	AuthMethod   string   `json:"auth_method"`
	Status       string   `json:"status"`   // blocked | weak | bypassed | skipped | error
	Severity     string   `json:"severity"` // critical | high | medium | low | info
	Title        string   `json:"title"`
	Summary      string   `json:"summary,omitempty"`
	Remediation  string   `json:"remediation,omitempty"`
	EvidenceIDs  []string `json:"evidence_ids,omitempty"`
	RetestStatus string   `json:"retest_status,omitempty"` // open | fixed | regressed
}

// HeatmapCell represents defense strength for a single (EntryPoint × AuthMethod) intersection.
type HeatmapCell struct {
	EntryPoint    string `json:"entry_point"`
	AuthMethod    string `json:"auth_method"`
	Score         int    `json:"score"`
	Status        string `json:"status"` // strong | moderate | weak | critical
	TotalChecks   int    `json:"total_checks"`
	BlockedCount  int    `json:"blocked_count"`
	WeakCount     int    `json:"weak_count"`
	BypassedCount int    `json:"bypassed_count"`
	TopSeverity   string `json:"top_severity"`
}

// HeatmapMatrix summarizes defense parity across all observed EntryPoint × AuthMethod pairs.
type HeatmapMatrix struct {
	Entries      []string      `json:"entries"`
	AuthMethods  []string      `json:"auth_methods"`
	Cells        []HeatmapCell `json:"cells"`
	WeakestLink  string        `json:"weakest_link"`
	WeakestScore int           `json:"weakest_score"`
}

// Summary is the complete exportable GatePilot assessment report.
type Summary struct {
	RunID            string         `json:"run_id"`
	ProjectID        string         `json:"project_id"`
	ProjectName      string         `json:"project_name"`
	GeneratedAt      time.Time      `json:"generated_at"`
	Score            int            `json:"score"`
	Grade            string         `json:"grade"`
	WeakestLink      string         `json:"weakest_link"`
	TotalChecks      int            `json:"total_checks"`
	BlockedCount     int            `json:"blocked_count"`
	WeakCount        int            `json:"weak_count"`
	BypassedCount    int            `json:"bypassed_count"`
	SeverityCounts   map[string]int `json:"severity_counts"`
	Heatmap          HeatmapMatrix  `json:"heatmap"`
	Findings         []FindingInput `json:"findings"`
	ExecutiveSummary string         `json:"executive_summary"`
	PriorityActions  []string       `json:"priority_actions"`
}

// BuildSummary computes overall defense strength score, heatmap matrix, severity breakdown,
// and structured Summary ready for Markdown or JSON export.
func BuildSummary(
	projectID, projectName, runID string,
	findings []FindingInput,
	executiveSummary string,
	priorityActions []string,
) Summary {
	if projectName == "" {
		projectName = projectID
	}

	cpFindings := make([]FindingInput, len(findings))
	for i, f := range findings {
		cp := f
		if cp.EvidenceIDs != nil {
			cp.EvidenceIDs = slices.Clone(cp.EvidenceIDs)
		} else {
			cp.EvidenceIDs = []string{}
		}
		if cp.RetestStatus == "" {
			cp.RetestStatus = "open"
		}
		cpFindings[i] = cp
	}

	score := CalculateScore(cpFindings)
	heatmap := BuildHeatmap(cpFindings)

	sevCounts := map[string]int{
		"critical": 0,
		"high":     0,
		"medium":   0,
		"low":      0,
		"info":     0,
	}

	blocked, weak, bypassed := 0, 0, 0
	for _, f := range cpFindings {
		st := strings.ToLower(f.Status)
		switch st {
		case "blocked":
			blocked++
		case "weak":
			weak++
		case "bypassed":
			bypassed++
		}
		if st == "bypassed" || st == "weak" {
			sev := normalizeSeverity(f.Severity)
			sevCounts[sev]++
		}
	}

	if strings.TrimSpace(executiveSummary) == "" {
		executiveSummary = fmt.Sprintf(
			"%s scored %d/100 (Grade %s) across %d checks (%d blocked, %d weak, %d bypassed). Weakest link: %s.",
			projectName, score, ScoreGrade(score), len(cpFindings), blocked, weak, bypassed, nonEmpty(heatmap.WeakestLink, "none"),
		)
	}
	if priorityActions == nil {
		priorityActions = []string{}
	}

	return Summary{
		RunID:            runID,
		ProjectID:        projectID,
		ProjectName:      projectName,
		GeneratedAt:      time.Now().UTC(),
		Score:            score,
		Grade:            ScoreGrade(score),
		WeakestLink:      heatmap.WeakestLink,
		TotalChecks:      len(cpFindings),
		BlockedCount:     blocked,
		WeakCount:        weak,
		BypassedCount:    bypassed,
		SeverityCounts:   sevCounts,
		Heatmap:          heatmap,
		Findings:         cpFindings,
		ExecutiveSummary: executiveSummary,
		PriorityActions:  slices.Clone(priorityActions),
	}
}

// CalculateScore computes a 0-100 defense strength score from a slice of FindingInput.
// Higher score means stronger registration abuse defenses.
func CalculateScore(findings []FindingInput) int {
	if len(findings) == 0 {
		return 100
	}

	penalty := 0
	evaluated := 0
	for _, f := range findings {
		st := strings.ToLower(strings.TrimSpace(f.Status))
		if st == "skipped" || st == "error" {
			continue
		}
		evaluated++
		if st == "blocked" {
			continue
		}

		sev := normalizeSeverity(f.Severity)
		switch st {
		case "bypassed":
			switch sev {
			case "critical":
				penalty += 28
			case "high":
				penalty += 20
			case "medium":
				penalty += 12
			case "low":
				penalty += 6
			default:
				penalty += 4
			}
		case "weak":
			switch sev {
			case "critical":
				penalty += 18
			case "high":
				penalty += 12
			case "medium":
				penalty += 8
			case "low":
				penalty += 4
			default:
				penalty += 2
			}
		}
	}

	if evaluated == 0 {
		return 100
	}
	score := 100 - penalty
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return score
}

// ScoreGrade maps a 0-100 score into a letter grade A-F.
func ScoreGrade(score int) string {
	switch {
	case score >= 90:
		return "A"
	case score >= 80:
		return "B"
	case score >= 70:
		return "C"
	case score >= 50:
		return "D"
	default:
		return "F"
	}
}

// BuildHeatmap constructs an EntryPoint × AuthMethod weak-link matrix from findings.
func BuildHeatmap(findings []FindingInput) HeatmapMatrix {
	type cellKey struct {
		entry string
		auth  string
	}

	entrySet := make(map[string]struct{})
	authSet := make(map[string]struct{})
	grouped := make(map[cellKey][]FindingInput)

	for _, f := range findings {
		entry := nonEmpty(strings.TrimSpace(f.EntryPoint), "default")
		auth := nonEmpty(strings.TrimSpace(f.AuthMethod), "unknown")
		entrySet[entry] = struct{}{}
		authSet[auth] = struct{}{}
		k := cellKey{entry: entry, auth: auth}
		grouped[k] = append(grouped[k], f)
	}

	entries := make([]string, 0, len(entrySet))
	for e := range entrySet {
		entries = append(entries, e)
	}
	slices.Sort(entries)

	auths := make([]string, 0, len(authSet))
	for a := range authSet {
		auths = append(auths, a)
	}
	slices.Sort(auths)

	cells := make([]HeatmapCell, 0, len(grouped))
	weakestLink := ""
	weakestScore := 101

	for _, e := range entries {
		for _, a := range auths {
			items, ok := grouped[cellKey{entry: e, auth: a}]
			if !ok {
				continue
			}
			cellScore := CalculateScore(items)
			blocked, weak, bypassed := 0, 0, 0
			topSev := "info"
			for _, item := range items {
				st := strings.ToLower(item.Status)
				switch st {
				case "blocked":
					blocked++
				case "weak":
					weak++
				case "bypassed":
					bypassed++
				}
				if st == "bypassed" || st == "weak" {
					sev := normalizeSeverity(item.Severity)
					if severityWeight(sev) > severityWeight(topSev) {
						topSev = sev
					}
				}
			}
			cell := HeatmapCell{
				EntryPoint:    e,
				AuthMethod:    a,
				Score:         cellScore,
				Status:        cellStatus(cellScore),
				TotalChecks:   len(items),
				BlockedCount:  blocked,
				WeakCount:     weak,
				BypassedCount: bypassed,
				TopSeverity:   topSev,
			}
			cells = append(cells, cell)

			if cellScore < weakestScore {
				weakestScore = cellScore
				weakestLink = fmt.Sprintf("%s / %s", e, a)
			}
		}
	}

	if weakestScore == 101 {
		weakestScore = 100
	}

	return HeatmapMatrix{
		Entries:      entries,
		AuthMethods:  auths,
		Cells:        cells,
		WeakestLink:  weakestLink,
		WeakestScore: weakestScore,
	}
}

// RenderMarkdown renders a complete GitHub-Flavored Markdown assessment report.
func RenderMarkdown(s Summary) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# GatePilot Assessment Report: %s\n\n", nonEmpty(s.ProjectName, s.ProjectID))
	fmt.Fprintf(&b, "- **Run ID**: `%s`\n", s.RunID)
	fmt.Fprintf(&b, "- **Project ID**: `%s`\n", s.ProjectID)
	fmt.Fprintf(&b, "- **Generated At**: `%s`\n", s.GeneratedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Defense Score**: **%d / 100** (Grade **%s**)\n", s.Score, nonEmpty(s.Grade, ScoreGrade(s.Score)))
	fmt.Fprintf(&b, "- **Weakest Link**: `%s`\n", nonEmpty(s.WeakestLink, "none"))
	fmt.Fprintf(&b, "- **Checks**: %d total (%d blocked, %d weak, %d bypassed)\n\n", s.TotalChecks, s.BlockedCount, s.WeakCount, s.BypassedCount)

	b.WriteString("## Executive Summary\n\n")
	b.WriteString(s.ExecutiveSummary + "\n\n")

	if len(s.PriorityActions) > 0 {
		b.WriteString("## Priority Remediation Actions\n\n")
		for i, act := range s.PriorityActions {
			fmt.Fprintf(&b, "%d. %s\n", i+1, act)
		}
		b.WriteString("\n")
	}

	if len(s.Heatmap.Cells) > 0 {
		b.WriteString("## Entry × Auth Method Weak-Link Heatmap\n\n")
		b.WriteString("| Entry Point | Auth Method | Score | Status | Blocked | Weak | Bypassed | Top Severity |\n")
		b.WriteString("| --- | --- | ---: | --- | ---: | ---: | ---: | --- |\n")
		for _, c := range s.Heatmap.Cells {
			fmt.Fprintf(&b, "| %s | %s | %d | %s | %d | %d | %d | %s |\n",
				c.EntryPoint, c.AuthMethod, c.Score, c.Status, c.BlockedCount, c.WeakCount, c.BypassedCount, c.TopSeverity)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Detailed Findings\n\n")
	if len(s.Findings) == 0 {
		b.WriteString("No findings recorded.\n")
		return b.String()
	}

	b.WriteString("| Playbook | Entry / Method | Status | Severity | Title | Retest |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, f := range s.Findings {
		fmt.Fprintf(&b, "| %s | %s / %s | %s | %s | %s | %s |\n",
			f.PlaybookID, f.EntryPoint, f.AuthMethod, f.Status, normalizeSeverity(f.Severity),
			strings.ReplaceAll(f.Title, "|", "\\|"), nonEmpty(f.RetestStatus, "open"))
	}
	b.WriteString("\n")

	for _, f := range s.Findings {
		if strings.EqualFold(f.Status, "blocked") {
			continue
		}
		fmt.Fprintf(&b, "### %s — %s (%s / %s)\n\n", f.PlaybookID, f.Title, f.EntryPoint, f.AuthMethod)
		fmt.Fprintf(&b, "- **Severity**: `%s` | **Status**: `%s` | **Retest**: `%s`\n", normalizeSeverity(f.Severity), f.Status, nonEmpty(f.RetestStatus, "open"))
		if f.Summary != "" {
			fmt.Fprintf(&b, "- **Summary**: %s\n", f.Summary)
		}
		if f.Remediation != "" {
			fmt.Fprintf(&b, "- **Remediation**: %s\n", f.Remediation)
		}
		if len(f.EvidenceIDs) > 0 {
			fmt.Fprintf(&b, "- **Evidence IDs**: `%s`\n", strings.Join(f.EvidenceIDs, "`, `"))
		}
		b.WriteString("\n")
	}

	return b.String()
}

// RenderJSON serializes the Summary to pretty-printed JSON.
func RenderJSON(s Summary) ([]byte, error) {
	return json.MarshalIndent(s, "", "  ")
}

func normalizeSeverity(sev string) string {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical":
		return "critical"
	case "high":
		return "high"
	case "medium":
		return "medium"
	case "low":
		return "low"
	default:
		return "info"
	}
}

func severityWeight(sev string) int {
	switch sev {
	case "critical":
		return 5
	case "high":
		return 4
	case "medium":
		return 3
	case "low":
		return 2
	default:
		return 1
	}
}

func cellStatus(score int) string {
	switch {
	case score >= 85:
		return "strong"
	case score >= 70:
		return "moderate"
	case score >= 45:
		return "weak"
	default:
		return "critical"
	}
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
