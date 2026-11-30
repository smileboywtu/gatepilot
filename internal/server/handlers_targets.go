package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

type apiTargetSummary struct {
	ID                         string    `json:"id"`
	MainDomain                 string    `json:"main_domain"`
	Company                    string    `json:"company"`
	Hosts                      []string  `json:"hosts"`
	AssetsCount                int       `json:"assets_count"`
	OpenFindingsCount          int       `json:"open_findings_count"`
	FixedFindingsCount         int       `json:"fixed_findings_count"`
	RegressedFindingsCount     int       `json:"regressed_findings_count"`
	DuplicateFindingsCount     int       `json:"duplicate_findings_count"`
	FalsePositiveFindingsCount int       `json:"false_positive_findings_count"`
	IgnoredFindingsCount       int       `json:"ignored_findings_count"`
	TotalFindingsCount         int       `json:"total_findings_count"`
	TasksCount                 int       `json:"tasks_count"`
	LastTaskID                 string    `json:"last_task_id,omitempty"`
	LastScore                  int       `json:"last_score"`
	LastSummary                string    `json:"last_summary,omitempty"`
	FirstSeenAt                time.Time `json:"first_seen_at"`
	LastSeenAt                 time.Time `json:"last_seen_at"`
}

type apiCentralFinding struct {
	db.CentralFinding
	StatusHistory []db.FindingStatusHistoryRecord `json:"status_history,omitempty"`
}

type apiTargetWorkspaceResponse struct {
	Target   apiTargetSummary         `json:"target"`
	Assets   []apiAssetNode           `json:"assets"`
	Findings []apiCentralFinding      `json:"findings"`
	Tasks    []engine.TargetTaskBrief `json:"tasks"`
}

func (s *Server) handleListTargets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	targets, err := s.store.ListTargets(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	ag, _ := s.engine.GetGlobalAssetGraph(ctx, "global")
	allFindings, _ := s.store.ListCentralFindings(ctx, db.FindingQuery{})
	allTasks := s.engine.ListTasks()

	// Pre-aggregate counts by main_domain so the list endpoint stays O(N).
	assetCountByDomain := make(map[string]int)
	hostsByDomain := make(map[string][]string)
	for _, n := range ag.Nodes {
		raw := ""
		if n.Metadata != nil {
			if d, ok := n.Metadata["domain"].(string); ok && d != "" {
				raw = d
			} else if u, ok := n.Metadata["url"].(string); ok && u != "" {
				raw = u
			}
		}
		if raw == "" && strings.EqualFold(n.NodeType, graph.NodeTypeDomain) {
			raw = n.Name
		}
		md, h := db.ExtractMainDomain(raw)
		if md == "" {
			continue
		}
		if h != "" {
			hostsByDomain[md] = append(hostsByDomain[md], h)
		}
		nt := strings.ToLower(strings.TrimSpace(n.NodeType))
		if nt == graph.NodeTypeURL || nt == graph.NodeTypeEndpoint || nt == graph.NodeTypeEntryPoint {
			assetCountByDomain[md]++
		}
	}

	type fCounts struct{ open, fixed, regressed, duplicate, falsePositive, ignored, total int }
	findingsByDomain := make(map[string]*fCounts)
	for _, f := range allFindings {
		md := strings.ToLower(strings.TrimSpace(f.MainDomain))
		if md == "" {
			continue
		}
		c := findingsByDomain[md]
		if c == nil {
			c = &fCounts{}
			findingsByDomain[md] = c
		}
		c.total++
		switch db.NormalizeFindingStatus(f.Status) {
		case "fixed":
			c.fixed++
		case "regressed":
			c.regressed++
		case "duplicate":
			c.duplicate++
		case "false_positive":
			c.falsePositive++
		case "ignored":
			c.ignored++
		default:
			c.open++
		}
	}

	tasksCountByDomain := make(map[string]int)
	for _, t := range allTasks {
		md := strings.ToLower(strings.TrimSpace(t.MainDomain))
		if md == "" {
			md, _ = db.ExtractMainDomain(t.TargetURL)
		}
		if md != "" {
			tasksCountByDomain[md]++
		}
	}

	items := make([]apiTargetSummary, 0, len(targets))
	for _, t := range targets {
		fc := findingsByDomain[t.MainDomain]
		if fc == nil {
			fc = &fCounts{}
		}
		hosts := db.MergeUniqueStrings(t.Hosts, hostsByDomain[t.MainDomain])
		items = append(items, apiTargetSummary{
			ID:                         t.ID,
			MainDomain:                 t.MainDomain,
			Company:                    t.Company,
			Hosts:                      hosts,
			AssetsCount:                assetCountByDomain[t.MainDomain],
			OpenFindingsCount:          fc.open,
			FixedFindingsCount:         fc.fixed,
			RegressedFindingsCount:     fc.regressed,
			DuplicateFindingsCount:     fc.duplicate,
			FalsePositiveFindingsCount: fc.falsePositive,
			IgnoredFindingsCount:       fc.ignored,
			TotalFindingsCount:         fc.total,
			TasksCount:                 tasksCountByDomain[t.MainDomain],
			LastTaskID:                 t.LastTaskID,
			LastScore:                  t.LastScore,
			LastSummary:                t.LastSummary,
			FirstSeenAt:                t.FirstSeenAt,
			LastSeenAt:                 t.LastSeenAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"targets":        items,
		"total":          len(items),
		"backfill_stats": s.engine.BackfillStats(),
	})
}

func (s *Server) handleGetTargetWorkspace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key := strings.TrimSpace(r.PathValue("key"))
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target key is required"})
		return
	}

	var tgt db.TargetRecord
	var err error
	if strings.HasPrefix(key, "tgt_") {
		tgt, err = s.store.GetTargetByID(ctx, key)
	} else {
		md, _ := db.ExtractMainDomain(key)
		if md == "" {
			md = strings.ToLower(key)
		}
		tgt, err = s.store.GetTargetByMainDomain(ctx, md)
	}
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "目标不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	// 1. Target-scoped assets (strictly filtered by main_domain).
	ag, _ := s.engine.GetGlobalAssetGraph(ctx, "global")
	filteredNodes := make([]graph.AssetNode, 0)
	extraHosts := make([]string, 0)
	urlAssetCount := 0
	for _, n := range ag.Nodes {
		raw := ""
		if n.Metadata != nil {
			if d, ok := n.Metadata["domain"].(string); ok && d != "" {
				raw = d
			} else if u, ok := n.Metadata["url"].(string); ok && u != "" {
				raw = u
			}
		}
		if raw == "" && strings.EqualFold(n.NodeType, graph.NodeTypeDomain) {
			raw = n.Name
		}
		md, h := db.ExtractMainDomain(raw)
		if !strings.EqualFold(md, tgt.MainDomain) {
			continue
		}
		if h != "" {
			extraHosts = append(extraHosts, h)
		}
		filteredNodes = append(filteredNodes, n)
		nt := strings.ToLower(strings.TrimSpace(n.NodeType))
		if nt == graph.NodeTypeURL || nt == graph.NodeTypeEndpoint || nt == graph.NodeTypeEntryPoint {
			urlAssetCount++
		}
	}
	apiAssets := toAPIAssetGraph(graph.AssetGraph{ProjectID: ag.ProjectID, Nodes: filteredNodes}).Nodes

	// 2. Centralized findings + status history for this target.
	rawFindings, err := s.store.ListCentralFindings(ctx, db.FindingQuery{MainDomain: tgt.MainDomain})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	var openCnt, fixedCnt, regressedCnt, dupCnt, fpCnt, ignoredCnt int
	apiFindings := make([]apiCentralFinding, 0, len(rawFindings))
	for _, f := range rawFindings {
		switch db.NormalizeFindingStatus(f.Status) {
		case "fixed":
			fixedCnt++
		case "regressed":
			regressedCnt++
		case "duplicate":
			dupCnt++
		case "false_positive":
			fpCnt++
		case "ignored":
			ignoredCnt++
		default:
			openCnt++
		}
		hist, _ := s.store.ListFindingStatusHistory(ctx, f.ID)
		apiFindings = append(apiFindings, apiCentralFinding{
			CentralFinding: f,
			StatusHistory:  hist,
		})
	}

	// 3. Historical tasks under this target.
	hctx := s.engine.BuildTargetHistoryContext(ctx, tgt.MainDomain, "", 50)
	hosts := db.MergeUniqueStrings(tgt.Hosts, extraHosts)

	summary := apiTargetSummary{
		ID:                         tgt.ID,
		MainDomain:                 tgt.MainDomain,
		Company:                    tgt.Company,
		Hosts:                      hosts,
		AssetsCount:                urlAssetCount,
		OpenFindingsCount:          openCnt,
		FixedFindingsCount:         fixedCnt,
		RegressedFindingsCount:     regressedCnt,
		DuplicateFindingsCount:     dupCnt,
		FalsePositiveFindingsCount: fpCnt,
		IgnoredFindingsCount:       ignoredCnt,
		TotalFindingsCount:         len(apiFindings),
		TasksCount:                 len(hctx.HistoricalTasks),
		LastTaskID:                 tgt.LastTaskID,
		LastScore:                  tgt.LastScore,
		LastSummary:                tgt.LastSummary,
		FirstSeenAt:                tgt.FirstSeenAt,
		LastSeenAt:                 tgt.LastSeenAt,
	}

	writeJSON(w, http.StatusOK, apiTargetWorkspaceResponse{
		Target:   summary,
		Assets:   apiAssets,
		Findings: apiFindings,
		Tasks:    hctx.HistoricalTasks,
	})
}

func (s *Server) handleListCentralFindings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := db.FindingQuery{
		Status:   strings.TrimSpace(r.URL.Query().Get("status")),
		Severity: strings.TrimSpace(r.URL.Query().Get("severity")),
		TaskID:   strings.TrimSpace(r.URL.Query().Get("task_id")),
	}
	if targetArg := strings.TrimSpace(r.URL.Query().Get("target")); targetArg != "" {
		if strings.HasPrefix(targetArg, "tgt_") {
			q.TargetID = targetArg
		} else {
			md, _ := db.ExtractMainDomain(targetArg)
			if md != "" {
				q.MainDomain = md
			} else {
				q.MainDomain = strings.ToLower(targetArg)
			}
		}
	}
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			if n > 500 {
				n = 500
			}
			q.Limit = n
		}
	}

	list, err := s.store.ListCentralFindings(ctx, q)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"findings": list,
		"total":    len(list),
	})
}

func (s *Server) handlePatchFinding(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	findingID := strings.TrimSpace(r.PathValue("id"))
	if findingID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "finding id is required"})
		return
	}

	var req struct {
		Status   string `json:"status"`
		Severity string `json:"severity"`
		Reason   string `json:"reason"`
		Operator string `json:"operator"`
		TaskID   string `json:"task_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}

	req.Status = strings.TrimSpace(req.Status)
	req.Severity = strings.TrimSpace(req.Severity)
	if req.Status == "" && req.Severity == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "status or severity is required"})
		return
	}
	if req.Status != "" && !db.IsValidFindingStatus(req.Status) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid finding status"})
		return
	}
	if req.Severity != "" && !db.IsValidFindingSeverity(req.Severity) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid finding severity"})
		return
	}

	updated, histEntry, err := s.engine.UpdateFindingTriage(ctx, findingID, db.FindingTriagePatch{
		Status:   req.Status,
		Severity: req.Severity,
		Reason:   req.Reason,
		Operator: req.Operator,
		TaskID:   req.TaskID,
	})
	if errors.Is(err, engine.ErrFindingNotFound) || errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到对应的缺陷记录"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	histList, _ := s.store.ListFindingStatusHistory(ctx, findingID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"finding": apiCentralFinding{
			CentralFinding: updated,
			StatusHistory:  histList,
		},
		"history_entry": histEntry,
	})
}

func (s *Server) handleGetTaskHistoryContext(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	task, err := s.engine.GetTask(taskID)
	if errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	mainDomain := strings.TrimSpace(task.MainDomain)
	if mainDomain == "" {
		mainDomain, _ = db.ExtractMainDomain(task.TargetURL)
	}
	hctx := s.engine.BuildTargetHistoryContext(r.Context(), mainDomain, task.ID, 12)
	preview := engine.FormatPlannerTargetContextDigest(hctx)

	// Sort hosts deterministically.
	slices.Sort(hctx.Hosts)
	writeJSON(w, http.StatusOK, map[string]any{
		"task_id":         task.ID,
		"disclaimer":      "以下数据来自同主域名历史任务沉淀，仅作参考，并非本次任务的实测结果。",
		"context":         hctx,
		"planner_preview": preview,
	})
}

func (s *Server) handleGetTaskAgentTraces(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if taskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing task id"})
		return
	}
	if _, err := s.engine.GetTask(taskID); errors.Is(err, engine.ErrTaskNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	q := r.URL.Query()
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	includeDetail := strings.EqualFold(strings.TrimSpace(q.Get("include_detail")), "true") || strings.TrimSpace(q.Get("include_detail")) == "1"

	items, err := s.engine.ListTaskAgentTraces(r.Context(), db.AgentTraceQuery{
		TaskID:        taskID,
		ActorRole:     strings.TrimSpace(q.Get("role")),
		RunRef:        strings.TrimSpace(q.Get("run_ref")),
		Query:         strings.TrimSpace(q.Get("q")),
		Limit:         limit,
		IncludeDetail: includeDetail,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"task_id":        taskID,
		"count":          len(items),
		"include_detail": includeDetail,
		"traces":         items,
	})
}
