package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

const (
	maxPlannerTargetContextRunes = 1150
	defaultTopOpenFindings       = 6
)

// TargetTaskBrief summarizes a historical task associated with a target.
type TargetTaskBrief struct {
	ID             string     `json:"id"`
	TargetURL      string     `json:"target_url"`
	Host           string     `json:"host"`
	Status         TaskStatus `json:"status"`
	Score          int        `json:"score"`
	FindingsCount  int        `json:"findings_count"`
	RequestsUsed   int        `json:"requests_used"`
	WrapupSummary  string     `json:"wrapup_summary,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

// TargetHistoryContext aggregates cross-task assets, centralized findings, and prior run conclusions
// for a single target (grouped by main_domain).
type TargetHistoryContext struct {
	TargetID            string              `json:"target_id"`
	MainDomain          string              `json:"main_domain"`
	Company             string              `json:"company"`
	Hosts               []string            `json:"hosts"`
	KnownAssetCount     int                 `json:"known_asset_count"`
	SampleAssets        []assetSummary      `json:"sample_assets"`
	OpenFindingCount    int                 `json:"open_finding_count"`
	FixedFindingCount   int                 `json:"fixed_finding_count"`
	RegressedCount      int                 `json:"regressed_finding_count"`
	TotalFindingCount   int                 `json:"total_finding_count"`
	TopOpenFindings     []db.CentralFinding `json:"top_open_findings"`
	HistoricalTaskCount int                 `json:"historical_task_count"`
	HistoricalTasks     []TargetTaskBrief   `json:"historical_tasks,omitempty"`
	LastTaskID          string              `json:"last_task_id,omitempty"`
	LastScore           int                 `json:"last_score"`
	LastTestedAt        *time.Time          `json:"last_tested_at,omitempty"`
	LastSummary         string              `json:"last_summary,omitempty"`
	FirstSeenAt         *time.Time          `json:"first_seen_at,omitempty"`
	LastSeenAt          *time.Time          `json:"last_seen_at,omitempty"`
	HasHistory          bool                `json:"has_history"`
}

// BuildTargetHistoryContext collects target-scoped historical assets, centralized open/all findings,
// and previous task summaries for targetKey (which may be a target_id, main_domain, host, or URL).
// excludeTaskID optionally excludes the currently running task so historical context never echoes current-run data.
func (m *Manager) BuildTargetHistoryContext(ctx context.Context, targetKey, excludeTaskID string, topFindingsLimit int) TargetHistoryContext {
	if topFindingsLimit <= 0 {
		topFindingsLimit = defaultTopOpenFindings
	}
	key := strings.TrimSpace(targetKey)
	out := TargetHistoryContext{
		Hosts:           []string{},
		SampleAssets:    []assetSummary{},
		TopOpenFindings: []db.CentralFinding{},
		HistoricalTasks: []TargetTaskBrief{},
	}
	if key == "" {
		return out
	}

	var tgt db.TargetRecord
	var foundTarget bool
	if m.store != nil {
		if strings.HasPrefix(key, "tgt_") {
			if rec, err := m.store.GetTargetByID(ctx, key); err == nil {
				tgt = rec
				foundTarget = true
			}
		}
		if !foundTarget {
			md, _ := db.ExtractMainDomain(key)
			if md == "" {
				md = strings.ToLower(key)
			}
			if rec, err := m.store.GetTargetByMainDomain(ctx, md); err == nil {
				tgt = rec
				foundTarget = true
			} else {
				out.MainDomain = md
				out.TargetID = db.DeterministicTargetID(md)
			}
		}
	} else {
		md, _ := db.ExtractMainDomain(key)
		if md == "" {
			md = strings.ToLower(key)
		}
		out.MainDomain = md
		out.TargetID = db.DeterministicTargetID(md)
	}

	if foundTarget {
		out.TargetID = tgt.ID
		out.MainDomain = tgt.MainDomain
		out.Company = tgt.Company
		out.Hosts = slices.Clone(tgt.Hosts)
		out.LastScore = tgt.LastScore
		out.LastTaskID = tgt.LastTaskID
		out.LastSummary = tgt.LastSummary
		if !tgt.FirstSeenAt.IsZero() {
			t := tgt.FirstSeenAt
			out.FirstSeenAt = &t
		}
		if !tgt.LastSeenAt.IsZero() {
			t := tgt.LastSeenAt
			out.LastSeenAt = &t
		}
	}
	if out.MainDomain == "" {
		return out
	}

	// 1. Collect target-scoped assets from GraphStore (filtered strictly by main_domain).
	hostSet := make(map[string]struct{}, len(out.Hosts))
	for _, h := range out.Hosts {
		if strings.TrimSpace(h) != "" {
			hostSet[strings.ToLower(strings.TrimSpace(h))] = struct{}{}
		}
	}
	if m.graphStore != nil {
		if ag, err := m.graphStore.GetAssetGraph(ctx, defaultGlobalProjectID); err == nil {
			urlAssets := make([]assetSummary, 0)
			for _, n := range ag.Nodes {
				if !assetBelongsToMainDomain(n, out.MainDomain) {
					continue
				}
				if d := assetDomain(n); d != "" {
					hostSet[strings.ToLower(d)] = struct{}{}
				}
				nt := strings.ToLower(strings.TrimSpace(n.NodeType))
				if nt == graph.NodeTypeURL || nt == graph.NodeTypeEndpoint || nt == graph.NodeTypeEntryPoint {
					urlAssets = append(urlAssets, summarizeAssetNode(n))
				}
			}
			out.KnownAssetCount = len(urlAssets)
			if len(urlAssets) > 12 {
				out.SampleAssets = urlAssets[:12]
			} else {
				out.SampleAssets = urlAssets
			}
		}
	}
	hosts := make([]string, 0, len(hostSet))
	for h := range hostSet {
		hosts = append(hosts, h)
	}
	slices.Sort(hosts)
	out.Hosts = hosts

	// 2. Collect centralized findings for this target from Store (excluding findings created solely by excludeTaskID).
	if m.store != nil {
		allFindings, err := m.store.ListCentralFindings(ctx, db.FindingQuery{MainDomain: out.MainDomain})
		if err == nil {
			openList := make([]db.CentralFinding, 0)
			for _, f := range allFindings {
				if excludeTaskID != "" && f.SourceTaskID == excludeTaskID && f.LastTaskID == excludeTaskID && f.VerifyCount <= 1 {
					continue
				}
				out.TotalFindingCount++
				switch db.NormalizeFindingStatus(f.Status) {
				case "fixed":
					out.FixedFindingCount++
				case "regressed":
					out.RegressedCount++
					openList = append(openList, f)
				default:
					out.OpenFindingCount++
					openList = append(openList, f)
				}
			}
			// Sort open/regressed findings by severity DESC, verify_count DESC, last_seen_at DESC.
			slices.SortFunc(openList, func(a, b db.CentralFinding) int {
				ra, rb := db.SeverityRank(a.Severity), db.SeverityRank(b.Severity)
				if ra != rb {
					return rb - ra
				}
				if a.VerifyCount != b.VerifyCount {
					return b.VerifyCount - a.VerifyCount
				}
				if b.LastSeenAt.After(a.LastSeenAt) {
					return 1
				}
				if a.LastSeenAt.After(b.LastSeenAt) {
					return -1
				}
				return strings.Compare(a.ID, b.ID)
			})
			if len(openList) > topFindingsLimit {
				out.TopOpenFindings = openList[:topFindingsLimit]
			} else {
				out.TopOpenFindings = openList
			}
		}
	}

	// 3. Collect historical tasks under this main_domain (excluding excludeTaskID).
	m.mu.RLock()
	runners := make([]*TaskRunner, 0, len(m.taskOrder))
	for _, id := range m.taskOrder {
		if r, ok := m.tasks[id]; ok {
			runners = append(runners, r)
		}
	}
	m.mu.RUnlock()

	var latestPrior *TargetTaskBrief
	for _, r := range runners {
		ts := r.snapshotTask()
		if excludeTaskID != "" && ts.ID == excludeTaskID {
			continue
		}
		md := ts.MainDomain
		var h string
		if md == "" {
			md, h = db.ExtractMainDomain(ts.TargetURL)
		} else {
			_, h = db.ExtractMainDomain(ts.TargetURL)
		}
		if !strings.EqualFold(md, out.MainDomain) {
			continue
		}
		brief := TargetTaskBrief{
			ID:            ts.ID,
			TargetURL:     ts.TargetURL,
			Host:          h,
			Status:        ts.Status,
			Score:         ts.Score,
			FindingsCount: len(r.snapshotFindings()),
			RequestsUsed:  ts.RequestsUsed,
			WrapupSummary: strings.TrimSpace(ts.WrapupSummary),
			CreatedAt:     ts.CreatedAt,
			FinishedAt:    ts.FinishedAt,
		}
		out.HistoricalTasks = append(out.HistoricalTasks, brief)
		if latestPrior == nil || brief.CreatedAt.After(latestPrior.CreatedAt) {
			cp := brief
			latestPrior = &cp
		}
	}
	slices.SortFunc(out.HistoricalTasks, func(a, b TargetTaskBrief) int {
		if b.CreatedAt.After(a.CreatedAt) {
			return 1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		return strings.Compare(b.ID, a.ID)
	})
	out.HistoricalTaskCount = len(out.HistoricalTasks)

	if latestPrior != nil {
		t := latestPrior.CreatedAt
		if latestPrior.FinishedAt != nil && !latestPrior.FinishedAt.IsZero() {
			t = *latestPrior.FinishedAt
		}
		out.LastTestedAt = &t
		out.LastTaskID = latestPrior.ID
		out.LastScore = latestPrior.Score
		if latestPrior.WrapupSummary != "" {
			out.LastSummary = latestPrior.WrapupSummary
		} else {
			out.LastSummary = fmt.Sprintf("上次任务（%s）状态为 %s，防御评分 %d/100，发现 %d 项缺陷。",
				latestPrior.ID, latestPrior.Status, latestPrior.Score, latestPrior.FindingsCount)
		}
	}

	out.HasHistory = out.HistoricalTaskCount > 0 || out.TotalFindingCount > 0 || out.KnownAssetCount > 1
	return out
}

// FormatPlannerTargetContextDigest formats a bounded (<= 1150 runes) historical context block
// for Planner Round-1 injection, explicitly warning that the records are historical references,
// not results of the current run.
func FormatPlannerTargetContextDigest(hctx TargetHistoryContext) string {
	if !hctx.HasHistory {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 同目标历史上下文摘要（仅供参考，非本次实测结果）\n")
	b.WriteString("【重要声明】以下内容来自该目标过往历史任务的沉淀数据，属于历史参考上下文，**不是本次任务的实测结果**。请勿直接将历史状态当作本轮结论；请结合本轮目标优先复核历史未修复（open）漏洞，并增量覆盖尚未测试的入口。如需细节，请按需调用 `get_target_context`、`list_findings` 或 `list_assets(target=...)`。\n")

	hostPreview := "暂无"
	if len(hctx.Hosts) > 0 {
		shown := hctx.Hosts
		suffix := ""
		if len(shown) > 6 {
			shown = shown[:6]
			suffix = fmt.Sprintf(" 等共 %d 个主机", len(hctx.Hosts))
		}
		hostPreview = strings.Join(shown, ", ") + suffix
	}
	fmt.Fprintf(&b, "- 目标主域名: `%s`（历史任务 %d 次，已知 URL 资产 %d 个，主机: %s）\n",
		hctx.MainDomain, hctx.HistoricalTaskCount, hctx.KnownAssetCount, hostPreview)

	if hctx.LastTestedAt != nil {
		lastLine := truncateRunes(strings.TrimSpace(hctx.LastSummary), 120)
		if lastLine == "" {
			lastLine = fmt.Sprintf("防御评分 %d/100", hctx.LastScore)
		}
		fmt.Fprintf(&b, "- 上次测试时间: `%s`（任务 `%s`）｜一句话结论: %s\n",
			hctx.LastTestedAt.UTC().Format("2006-01-02 15:04Z"), hctx.LastTaskID, lastLine)
	}

	if len(hctx.SampleAssets) > 0 {
		eps := make([]string, 0, min(6, len(hctx.SampleAssets)))
		for i := 0; i < len(hctx.SampleAssets) && i < 6; i++ {
			a := hctx.SampleAssets[i]
			label := strings.TrimSpace(a.Name)
			if label == "" {
				label = a.URL
			}
			if label != "" {
				eps = append(eps, truncateRunes(label, 48))
			}
		}
		if len(eps) > 0 {
			fmt.Fprintf(&b, "- 历史已知端点样本: %s\n", strings.Join(eps, "；"))
		}
	}

	openTotal := hctx.OpenFindingCount + hctx.RegressedCount
	fmt.Fprintf(&b, "- 历史未修复漏洞（open/regressed）: 共 %d 条（累计 %d 条，已修复 %d 条）\n",
		openTotal, hctx.TotalFindingCount, hctx.FixedFindingCount)
	for i, f := range hctx.TopOpenFindings {
		if i >= 5 {
			break
		}
		ep := strings.TrimSpace(f.EntryPoint)
		if ep == "" {
			ep = f.Path
		}
		line := fmt.Sprintf("  %d. [%s/%s] %s（入口: %s，历史验证 %d 次）\n",
			i+1, strings.ToUpper(f.Severity), f.Status,
			truncateRunes(f.Title, 52), truncateRunes(ep, 42), f.VerifyCount)
		// Guard against exceeding the 800-1200 rune cap.
		if len([]rune(b.String()))+len([]rune(line)) > maxPlannerTargetContextRunes-32 {
			break
		}
		b.WriteString(line)
	}
	b.WriteByte('\n')

	return clampRunes(b.String(), maxPlannerTargetContextRunes)
}

func assetBelongsToMainDomain(n graph.AssetNode, mainDomain string) bool {
	want := strings.ToLower(strings.TrimSpace(mainDomain))
	if want == "" {
		return false
	}
	dom := assetDomain(n)
	if dom == "" {
		dom = metaString(n.Metadata, "url")
	}
	if dom == "" && strings.EqualFold(n.NodeType, graph.NodeTypeDomain) {
		dom = n.Name
	}
	if dom == "" {
		return false
	}
	md, _ := db.ExtractMainDomain(dom)
	return strings.EqualFold(md, want)
}

func truncateRunes(s string, maxLen int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), "\r\n", " "), "\n", " ")
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-1]) + "…"
}

func clampRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return strings.TrimRight(string(runes[:maxLen-2]), "\n") + "…\n"
}
