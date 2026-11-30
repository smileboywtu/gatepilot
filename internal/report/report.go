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

// TaskMetadata carries task-level execution metadata included in exported task reports.
type TaskMetadata struct {
	TaskID         string     `json:"task_id"`
	TaskName       string     `json:"task_name"`
	TargetURL      string     `json:"target_url"`
	Status         string     `json:"status"`
	TerminalReason string     `json:"terminal_reason,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	Duration       string     `json:"duration"`
	RequestsUsed   int        `json:"requests_used"`
	MaxRequests    int        `json:"max_requests"`
	LLMRequests    int64      `json:"llm_requests,omitempty"`
	LLMTotalTokens int64      `json:"llm_total_tokens,omitempty"`
}

// GoalReportItem represents a top-level or tactical sub-goal in the exported report.
type GoalReportItem struct {
	ID           string `json:"id"`
	Description  string `json:"description"`
	Priority     string `json:"priority,omitempty"`
	Status       string `json:"status"`
	IsPrimary    bool   `json:"is_primary,omitempty"`
	ProgressNote string `json:"progress_note,omitempty"`
}

// FactReportItem represents a consolidated exploration fact (key conclusion/observation).
type FactReportItem struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Topic      string   `json:"topic,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Confidence string   `json:"confidence,omitempty"`
	TrafficIDs []string `json:"traffic_ids,omitempty"`
}

// AssetReportItem represents a discovered asset row in the exported asset table.
type AssetReportItem struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // company | domain | url | endpoint
	Name     string   `json:"name"`
	Domain   string   `json:"domain,omitempty"`
	URL      string   `json:"url,omitempty"`
	Method   string   `json:"method,omitempty"`
	Tested   bool     `json:"tested"`
	Defenses []string `json:"defenses,omitempty"`
}

// Summary is the complete exportable GatePilot assessment report.
type Summary struct {
	RunID            string            `json:"run_id"`
	ProjectID        string            `json:"project_id"`
	ProjectName      string            `json:"project_name"`
	GeneratedAt      time.Time         `json:"generated_at"`
	Score            int               `json:"score"`
	Grade            string            `json:"grade"`
	WeakestLink      string            `json:"weakest_link"`
	TotalChecks      int               `json:"total_checks"`
	BlockedCount     int               `json:"blocked_count"`
	WeakCount        int               `json:"weak_count"`
	BypassedCount    int               `json:"bypassed_count"`
	SeverityCounts   map[string]int    `json:"severity_counts"`
	Heatmap          HeatmapMatrix     `json:"heatmap"`
	Findings         []FindingInput    `json:"findings"`
	ExecutiveSummary string            `json:"executive_summary"`
	PriorityActions  []string          `json:"priority_actions"`
	TaskMeta         *TaskMetadata     `json:"task_meta,omitempty"`
	PrimaryObjective string            `json:"primary_objective,omitempty"`
	WrapupSummary    string            `json:"wrapup_summary,omitempty"`
	Goals            []GoalReportItem  `json:"goals,omitempty"`
	Facts            []FactReportItem  `json:"facts,omitempty"`
	Assets           []AssetReportItem `json:"assets,omitempty"`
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
// When TaskMeta is populated, it renders the full structured Chinese task report
// including task metadata, goals, facts, findings, and asset tables.
func RenderMarkdown(s Summary) string {
	if s.TaskMeta != nil {
		return RenderTaskMarkdown(s)
	}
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

// RenderTaskMarkdown renders a structured Chinese Markdown assessment report for a task.
func RenderTaskMarkdown(s Summary) string {
	var b strings.Builder
	meta := s.TaskMeta
	if meta == nil {
		meta = &TaskMetadata{
			TaskID:   s.RunID,
			TaskName: nonEmpty(s.ProjectName, s.ProjectID),
		}
	}

	title := nonEmpty(meta.TaskName, nonEmpty(s.ProjectName, meta.TaskID))
	fmt.Fprintf(&b, "# GatePilot 安全评估报告：%s\n\n", title)

	// 1. 任务基本信息
	b.WriteString("## 一、任务基本信息\n\n")
	b.WriteString("| 字段 | 内容 |\n")
	b.WriteString("| --- | --- |\n")
	fmt.Fprintf(&b, "| 任务 ID | `%s` |\n", escapeMDCell(nonEmpty(meta.TaskID, s.RunID)))
	fmt.Fprintf(&b, "| 任务名称 | %s |\n", escapeMDCell(title))
	if meta.TargetURL != "" {
		fmt.Fprintf(&b, "| 目标 URL | `%s` |\n", escapeMDCell(meta.TargetURL))
	}
	fmt.Fprintf(&b, "| 任务状态 | %s |\n", escapeMDCell(formatTaskStatusCN(meta.Status)))
	if meta.TerminalReason != "" {
		fmt.Fprintf(&b, "| 结束原因 | %s |\n", escapeMDCell(formatTerminalReasonCN(meta.TerminalReason)))
	}
	if !meta.CreatedAt.IsZero() {
		fmt.Fprintf(&b, "| 创建时间 | `%s` |\n", meta.CreatedAt.UTC().Format(time.RFC3339))
	}
	if meta.StartedAt != nil && !meta.StartedAt.IsZero() {
		fmt.Fprintf(&b, "| 开始时间 | `%s` |\n", meta.StartedAt.UTC().Format(time.RFC3339))
	} else {
		b.WriteString("| 开始时间 | — |\n")
	}
	if meta.FinishedAt != nil && !meta.FinishedAt.IsZero() {
		fmt.Fprintf(&b, "| 结束时间 | `%s` |\n", meta.FinishedAt.UTC().Format(time.RFC3339))
	} else {
		b.WriteString("| 结束时间 | 进行中 / 未结束 |\n")
	}
	fmt.Fprintf(&b, "| 持续耗时 | %s |\n", escapeMDCell(nonEmpty(meta.Duration, "—")))
	if meta.MaxRequests > 0 {
		fmt.Fprintf(&b, "| 染色请求消耗 | %d / %d 次 |\n", meta.RequestsUsed, meta.MaxRequests)
	} else {
		fmt.Fprintf(&b, "| 染色请求消耗 | %d 次 |\n", meta.RequestsUsed)
	}
	if meta.LLMTotalTokens > 0 || meta.LLMRequests > 0 {
		fmt.Fprintf(&b, "| LLM 消耗 | %s Tokens（%d 次调用） |\n", formatTokensHuman(meta.LLMTotalTokens), meta.LLMRequests)
	}
	fmt.Fprintf(&b, "| 防御评分 | **%d / 100**（%s 级） |\n", s.Score, nonEmpty(s.Grade, ScoreGrade(s.Score)))
	fmt.Fprintf(&b, "| 报告生成时间 | `%s` |\n\n", s.GeneratedAt.UTC().Format(time.RFC3339))

	// 2. 执行摘要与收尾结论
	b.WriteString("## 二、执行摘要与关键结论\n\n")
	if strings.TrimSpace(s.ExecutiveSummary) != "" {
		b.WriteString(strings.TrimSpace(s.ExecutiveSummary) + "\n\n")
	}
	if strings.TrimSpace(s.WrapupSummary) != "" {
		b.WriteString("### 任务收尾总结\n\n")
		b.WriteString(strings.TrimSpace(s.WrapupSummary) + "\n\n")
	}
	if len(s.PriorityActions) > 0 {
		b.WriteString("### 优先修复建议\n\n")
		for i, act := range s.PriorityActions {
			fmt.Fprintf(&b, "%d. %s\n", i+1, act)
		}
		b.WriteString("\n")
	}

	// 3. 目标与子目标
	b.WriteString("## 三、目标与子目标\n\n")
	if strings.TrimSpace(s.PrimaryObjective) != "" {
		fmt.Fprintf(&b, "- **核心红队主目标**：%s\n\n", strings.TrimSpace(s.PrimaryObjective))
	}
	if len(s.Goals) == 0 {
		b.WriteString("暂无结构化子目标记录。\n\n")
	} else {
		provenCount := 0
		for _, g := range s.Goals {
			if isGoalDoneStatus(g.Status) {
				provenCount++
			}
		}
		pct := int(float64(provenCount) * 100 / float64(len(s.Goals)))
		fmt.Fprintf(&b, "目标完成度：**%d%%（%d / %d）**\n\n", pct, provenCount, len(s.Goals))
		b.WriteString("| 类型 | 目标描述 | 优先级 | 状态 | 进度说明 |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, g := range s.Goals {
			kindLabel := "战术子目标"
			if g.IsPrimary {
				kindLabel = "主目标"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				kindLabel,
				escapeMDCell(g.Description),
				escapeMDCell(nonEmpty(strings.ToUpper(g.Priority), "MEDIUM")),
				escapeMDCell(formatGoalStatusCN(g.Status)),
				escapeMDCell(nonEmpty(g.ProgressNote, "—")),
			)
		}
		b.WriteString("\n")
	}

	// 4. 关键探索事实与发现（Facts）
	b.WriteString("## 四、关键结论与探索事实（Facts）\n\n")
	if len(s.Facts) == 0 {
		b.WriteString("暂无已沉淀的关键探索事实。\n\n")
	} else {
		for i, fact := range s.Facts {
			heading := nonEmpty(fact.Title, fact.ID)
			if fact.Topic != "" && !strings.Contains(heading, fact.Topic) {
				heading = fmt.Sprintf("[%s] %s", fact.Topic, heading)
			}
			fmt.Fprintf(&b, "### %d. %s\n\n", i+1, heading)
			metaParts := make([]string, 0, 3)
			if fact.ID != "" {
				metaParts = append(metaParts, fmt.Sprintf("**事实 ID**：`%s`", fact.ID))
			}
			if fact.Confidence != "" {
				metaParts = append(metaParts, fmt.Sprintf("**置信度**：`%s`", fact.Confidence))
			}
			if len(fact.TrafficIDs) > 0 {
				metaParts = append(metaParts, fmt.Sprintf("**关联流量**：`%s`", strings.Join(fact.TrafficIDs, "`, `")))
			}
			if len(metaParts) > 0 {
				b.WriteString("- " + strings.Join(metaParts, " | ") + "\n")
			}
			if strings.TrimSpace(fact.Summary) != "" {
				b.WriteString("\n" + strings.TrimSpace(fact.Summary) + "\n")
			}
			b.WriteString("\n")
		}
	}

	// 5. 安全短板明细（Findings）
	b.WriteString("## 五、发现的安全短板（Findings）\n\n")
	if len(s.Findings) == 0 {
		b.WriteString("本次评估未发现确认的安全短板。\n\n")
	} else {
		fmt.Fprintf(&b, "共发现 **%d** 项安全短板（危急 %d / 高危 %d / 中危 %d / 低危 %d / 提示 %d）。\n\n",
			len(s.Findings),
			s.SeverityCounts["critical"],
			s.SeverityCounts["high"],
			s.SeverityCounts["medium"],
			s.SeverityCounts["low"],
			s.SeverityCounts["info"],
		)
		b.WriteString("| 严重度 | 标题 | 入口 / 认证方式 | 复测状态 | 证据流量 |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, f := range s.Findings {
			evText := "—"
			if len(f.EvidenceIDs) > 0 {
				evText = "`" + strings.Join(f.EvidenceIDs, "`, `") + "`"
			}
			fmt.Fprintf(&b, "| %s | %s | %s / %s | %s | %s |\n",
				formatSeverityCN(f.Severity),
				escapeMDCell(f.Title),
				escapeMDCell(f.EntryPoint),
				escapeMDCell(f.AuthMethod),
				escapeMDCell(formatRetestStatusCN(f.RetestStatus)),
				evText,
			)
		}
		b.WriteString("\n")

		for i, f := range s.Findings {
			fmt.Fprintf(&b, "### %d. [%s] %s\n\n", i+1, formatSeverityCN(f.Severity), f.Title)
			fmt.Fprintf(&b, "- **入口点**：`%s` | **认证方式**：`%s` | **复测状态**：%s\n",
				nonEmpty(f.EntryPoint, "—"),
				nonEmpty(f.AuthMethod, "unknown"),
				formatRetestStatusCN(f.RetestStatus),
			)
			if len(f.EvidenceIDs) > 0 {
				fmt.Fprintf(&b, "- **染色流量证据**：`%s`\n", strings.Join(f.EvidenceIDs, "`, `"))
			}
			if strings.TrimSpace(f.Summary) != "" {
				b.WriteString("\n**详细分析与复现说明**：\n\n" + strings.TrimSpace(f.Summary) + "\n")
			}
			if strings.TrimSpace(f.Remediation) != "" {
				b.WriteString("\n**修复建议**：" + strings.TrimSpace(f.Remediation) + "\n")
			}
			b.WriteString("\n")
		}
	}

	// 6. 资产列表（表格）
	b.WriteString("## 六、发现资产列表（Assets）\n\n")
	if len(s.Assets) == 0 {
		b.WriteString("暂无本任务关联的资产节点记录。\n\n")
	} else {
		fmt.Fprintf(&b, "共关联 **%d** 个资产节点。\n\n", len(s.Assets))
		b.WriteString("| 类型 | 域名 / 主体 | 方法 | 路径 / URL | 覆盖状态 | 识别防护 |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
		for _, a := range s.Assets {
			covered := "待测"
			if a.Tested {
				covered = "已测"
			}
			defenses := "—"
			if len(a.Defenses) > 0 {
				defenses = strings.Join(a.Defenses, "、")
			}
			urlOrName := nonEmpty(a.URL, a.Name)
			fmt.Fprintf(&b, "| %s | %s | %s | `%s` | %s | %s |\n",
				formatAssetKindCN(a.Kind),
				escapeMDCell(nonEmpty(a.Domain, "—")),
				escapeMDCell(nonEmpty(strings.ToUpper(a.Method), "—")),
				escapeMDCell(urlOrName),
				covered,
				escapeMDCell(defenses),
			)
		}
		b.WriteString("\n")
	}

	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "*本报告由 GatePilot 于 `%s` 自动生成。*\n", s.GeneratedAt.UTC().Format(time.RFC3339))
	return b.String()
}

func escapeMDCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.TrimSpace(s)
}

func isGoalDoneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "proven", "completed", "done":
		return true
	default:
		return false
	}
}

func formatTaskStatusCN(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pending":
		return "等待启动 (pending)"
	case "running":
		return "运行中 (running)"
	case "wrapping_up":
		return "收尾中 (wrapping_up)"
	case "paused":
		return "已暂停 (paused)"
	case "completed":
		return "已完成 (completed)"
	case "stopped":
		return "已停止 (stopped)"
	case "failed":
		return "执行失败 (failed)"
	default:
		return nonEmpty(status, "—")
	}
}

func formatTerminalReasonCN(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "goal_proven":
		return "目标已验证完成"
	case "timeout_wrapup":
		return "超时优雅收尾"
	case "budget_exhausted":
		return "请求预算耗尽"
	case "manual_stop":
		return "人工手动停止"
	case "error":
		return "异常终止"
	default:
		return reason
	}
}

func formatGoalStatusCN(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "proven", "completed", "done":
		return "已完成"
	case "in_progress", "running", "active":
		return "探索中"
	case "failed", "blocked":
		return "受阻"
	default:
		return "待验证"
	}
}

func formatSeverityCN(sev string) string {
	switch normalizeSeverity(sev) {
	case "critical":
		return "危急"
	case "high":
		return "高危"
	case "medium":
		return "中危"
	case "low":
		return "低危"
	default:
		return "提示"
	}
}

func formatRetestStatusCN(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "fixed":
		return "已修复"
	case "regressed":
		return "已回归"
	case "running":
		return "复测中"
	case "pending":
		return "排队复测"
	case "open":
		return "仍存在"
	default:
		return "未复测"
	}
}

func formatAssetKindCN(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "company":
		return "公司"
	case "domain":
		return "域名"
	case "url", "endpoint":
		return "URL 入口"
	case "defense":
		return "防护组件"
	default:
		return nonEmpty(kind, "资产")
	}
}

func formatTokensHuman(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n >= 1_000_000_000 {
		return fmt.Sprintf("%.2fB", float64(n)/1_000_000_000)
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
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
