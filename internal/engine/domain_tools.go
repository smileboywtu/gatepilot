package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
)

// ExecuteDomainTool implements agent.DomainToolHandler so both Planner and Worker agents
// share the exact same task-scoped dual-graph, trace inspection, and traffic evidence tools.
func (r *TaskRunner) ExecuteDomainTool(ctx context.Context, toolName, rawArgs string) (string, error) {
	if strings.TrimSpace(rawArgs) == "" {
		rawArgs = "{}"
	}
	switch toolName {
	case "get_target_context":
		return r.toolGetTargetContext(ctx, rawArgs), nil
	case "list_untested_assets":
		return r.toolListUntestedAssets(ctx, rawArgs), nil
	case "list_assets":
		return r.toolListAssets(ctx, rawArgs), nil
	case "list_companies":
		return r.toolListCompanies(ctx), nil
	case "list_facts":
		return r.toolListFacts(rawArgs), nil
	case "list_findings":
		return r.toolListFindings(ctx, rawArgs), nil
	case "node_detail":
		return r.toolNodeDetail(ctx, rawArgs), nil
	case "list_worker_traces":
		return r.toolListWorkerTraces(ctx, rawArgs), nil
	case "get_worker_trace":
		return r.toolGetWorkerTrace(ctx, rawArgs), nil
	case "get_worker_output":
		return r.toolGetWorkerOutput(ctx, rawArgs), nil
	case "query_traffic":
		return r.toolQueryTraffic(ctx, rawArgs), nil
	case "get_traffic_detail":
		return r.toolGetTrafficDetail(ctx, rawArgs), nil
	case "bind_finding_traffic":
		return r.toolBindFindingTraffic(ctx, rawArgs), nil
	case "expand_digest":
		return r.toolExpandDigest(ctx, rawArgs), nil
	default:
		return "", fmt.Errorf("unknown domain tool: %s", toolName)
	}
}

// isReadOnlyDomainTool reports whether a shared domain tool should trigger a follow-up sub-turn
// within the same Planner round so the Planner can act on the returned inspection data.
func isReadOnlyDomainTool(name string) bool {
	switch name {
	case "get_target_context",
		"list_untested_assets",
		"list_assets",
		"list_companies",
		"list_facts",
		"list_findings",
		"node_detail",
		"list_worker_traces",
		"get_worker_trace",
		"get_worker_output",
		"query_traffic",
		"get_traffic_detail",
		"expand_digest":
		return true
	default:
		return false
	}
}

// --- Group 1: Dual Graph & Uncovered Asset Tools ---

func (r *TaskRunner) loadProjectAssetGraph(ctx context.Context) graph.AssetGraph {
	r.mu.RLock()
	projectID := r.task.ProjectID
	r.mu.RUnlock()

	if r.manager != nil && r.manager.graphStore != nil && projectID != "" {
		if ag, err := r.manager.graphStore.GetAssetGraph(ctx, projectID); err == nil && len(ag.Nodes) > 0 {
			return ag
		}
	}
	return r.snapshotGraph().Assets
}

type assetSummary struct {
	ID       string         `json:"id"`
	NodeType string         `json:"node_type"`
	Name     string         `json:"name"`
	Company  string         `json:"company,omitempty"`
	Domain   string         `json:"domain,omitempty"`
	URL      string         `json:"url,omitempty"`
	Tested   bool           `json:"tested"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

func summarizeAssetNode(n graph.AssetNode) assetSummary {
	return assetSummary{
		ID:       n.ID,
		NodeType: n.NodeType,
		Name:     n.Name,
		Company:  assetCompany(n),
		Domain:   assetDomain(n),
		URL:      metaString(n.Metadata, "url"),
		Tested:   isAssetTested(n),
		Metadata: maps.Clone(n.Metadata),
	}
}

func (r *TaskRunner) isAssetTestedInTask(ctx context.Context, n graph.AssetNode, storeTested map[string]bool) bool {
	r.mu.RLock()
	taskID := r.task.ID
	memTested := r.taskTestedAssets != nil && r.taskTestedAssets[n.ID]
	r.mu.RUnlock()
	if memTested || storeTested[n.ID] {
		return true
	}
	// Legacy fallback: only honor asset_nodes.metadata["tested"] when it explicitly belongs to THIS task.
	// Previous tasks' tested=true flags MUST NOT suppress coverage in a new task.
	if isAssetTested(n) && metaString(n.Metadata, "task_id") == taskID {
		return true
	}
	return false
}

func (r *TaskRunner) loadTaskTestedMap(ctx context.Context) map[string]bool {
	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()
	if r.manager != nil && r.manager.store != nil {
		if m, err := r.manager.store.ListTaskTestedAssets(ctx, taskID); err == nil {
			return m
		}
	}
	return map[string]bool{}
}

func (r *TaskRunner) toolGetTargetContext(ctx context.Context, rawArgs string) string {
	var args struct {
		Target string `json:"target"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 10, 50)
	targetKey := strings.TrimSpace(args.Target)

	r.mu.RLock()
	taskID := r.task.ID
	taskDomain := r.task.MainDomain
	taskURL := r.task.TargetURL
	r.mu.RUnlock()

	if targetKey == "" {
		targetKey = taskDomain
		if targetKey == "" {
			targetKey, _ = db.ExtractMainDomain(taskURL)
		}
	}
	hctx := r.manager.BuildTargetHistoryContext(ctx, targetKey, taskID, limit)
	return mustJSONString(map[string]any{
		"ok":         true,
		"disclaimer": "以下均为该目标历史任务的沉淀上下文，不是本次任务的实测结果，请结合本轮探测独立验证。",
		"context":    hctx,
	})
}

func (r *TaskRunner) toolListUntestedAssets(ctx context.Context, rawArgs string) string {
	var args struct {
		AssetType string `json:"asset_type"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 50, 200)
	wantType := strings.ToLower(strings.TrimSpace(args.AssetType))

	r.mu.RLock()
	allowedHosts := slices.Clone(r.task.AllowedHosts)
	mainDomain := r.task.MainDomain
	targetURL := r.task.TargetURL
	r.mu.RUnlock()
	if mainDomain == "" {
		mainDomain, _ = db.ExtractMainDomain(targetURL)
	}

	testedMap := r.loadTaskTestedMap(ctx)
	ag := r.loadProjectAssetGraph(ctx)
	matched := make([]assetSummary, 0)
	for _, n := range ag.Nodes {
		nt := strings.ToLower(strings.TrimSpace(n.NodeType))
		if wantType != "" {
			if nt != wantType {
				continue
			}
		} else {
			if nt != graph.NodeTypeURL && nt != graph.NodeTypeDomain && nt != graph.NodeTypeEntryPoint && nt != graph.NodeTypeEndpoint {
				continue
			}
		}
		if r.isAssetTestedInTask(ctx, n, testedMap) {
			continue
		}
		// Match either allowed_hosts or same target main_domain (anti-cross-site guard).
		inScope := assetInScope(n, allowedHosts)
		if !inScope && mainDomain != "" && len(allowedHosts) == 0 {
			inScope = assetBelongsToMainDomain(n, mainDomain)
		}
		if !inScope {
			continue
		}
		s := summarizeAssetNode(n)
		s.Tested = false
		matched = append(matched, s)
	}

	total := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return mustJSONString(map[string]any{
		"ok":       true,
		"total":    total,
		"returned": len(matched),
		"assets":   matched,
	})
}

func (r *TaskRunner) toolListAssets(ctx context.Context, rawArgs string) string {
	var args struct {
		Target   string `json:"target"`
		Company  string `json:"company"`
		Domain   string `json:"domain"`
		NodeType string `json:"node_type"`
		Query    string `json:"q"`
		Limit    int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 50, 200)
	targetFilter := strings.TrimSpace(args.Target)
	targetMainDomain := ""
	if targetFilter != "" {
		md, _ := db.ExtractMainDomain(targetFilter)
		if md != "" {
			targetMainDomain = md
		} else {
			targetMainDomain = strings.ToLower(targetFilter)
		}
	}
	companyFilter := strings.ToLower(strings.TrimSpace(args.Company))
	domainFilter := strings.ToLower(strings.TrimSpace(args.Domain))
	typeFilter := strings.ToLower(strings.TrimSpace(args.NodeType))
	qFilter := strings.ToLower(strings.TrimSpace(args.Query))

	testedMap := r.loadTaskTestedMap(ctx)
	ag := r.loadProjectAssetGraph(ctx)
	matched := make([]assetSummary, 0)
	for _, n := range ag.Nodes {
		if targetMainDomain != "" && !assetBelongsToMainDomain(n, targetMainDomain) {
			continue
		}
		if typeFilter != "" && !strings.EqualFold(n.NodeType, typeFilter) {
			continue
		}
		comp := strings.ToLower(assetCompany(n))
		if companyFilter != "" && !strings.Contains(comp, companyFilter) {
			continue
		}
		dom := strings.ToLower(assetDomain(n))
		if domainFilter != "" && !strings.Contains(dom, domainFilter) {
			continue
		}
		if qFilter != "" && !assetMatchesQuery(n, qFilter) {
			continue
		}
		s := summarizeAssetNode(n)
		s.Tested = r.isAssetTestedInTask(ctx, n, testedMap)
		matched = append(matched, s)
	}

	total := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return mustJSONString(map[string]any{
		"ok":       true,
		"total":    total,
		"returned": len(matched),
		"assets":   matched,
	})
}

type companySummary struct {
	CompanyID        string   `json:"company_id,omitempty"`
	Name             string   `json:"name"`
	DomainCount      int      `json:"domain_count"`
	URLCount         int      `json:"url_count"`
	UntestedURLCount int      `json:"untested_url_count"`
	Domains          []string `json:"domains"`
}

func (r *TaskRunner) toolListCompanies(ctx context.Context) string {
	testedMap := r.loadTaskTestedMap(ctx)
	ag := r.loadProjectAssetGraph(ctx)

	type agg struct {
		id          string
		name        string
		domains     map[string]struct{}
		urlCount    int
		untestedURL int
	}
	byKey := make(map[string]*agg)
	ensure := func(name string) *agg {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			trimmed = graph.DefaultCompanyName
		}
		key := strings.ToLower(trimmed)
		if a, ok := byKey[key]; ok {
			return a
		}
		a := &agg{
			name:    trimmed,
			domains: make(map[string]struct{}),
		}
		byKey[key] = a
		return a
	}

	for _, n := range ag.Nodes {
		nt := strings.ToLower(strings.TrimSpace(n.NodeType))
		switch nt {
		case graph.NodeTypeCompany:
			a := ensure(n.Name)
			a.id = n.ID
		case graph.NodeTypeDomain:
			dom := assetDomain(n)
			comp := assetCompany(n)
			if comp == "" {
				comp = graph.InferCompanyFromDomain(dom)
			}
			a := ensure(comp)
			if dom != "" {
				a.domains[dom] = struct{}{}
			}
		case graph.NodeTypeURL, graph.NodeTypeEndpoint, graph.NodeTypeEntryPoint:
			dom := assetDomain(n)
			comp := assetCompany(n)
			if comp == "" {
				comp = graph.InferCompanyFromDomain(dom)
			}
			a := ensure(comp)
			if dom != "" {
				a.domains[dom] = struct{}{}
			}
			a.urlCount++
			if !r.isAssetTestedInTask(ctx, n, testedMap) {
				a.untestedURL++
			}
		}
	}

	companies := make([]companySummary, 0, len(byKey))
	for _, a := range byKey {
		doms := make([]string, 0, len(a.domains))
		for d := range a.domains {
			doms = append(doms, d)
		}
		slices.Sort(doms)
		companies = append(companies, companySummary{
			CompanyID:        a.id,
			Name:             a.name,
			DomainCount:      len(doms),
			URLCount:         a.urlCount,
			UntestedURLCount: a.untestedURL,
			Domains:          doms,
		})
	}
	slices.SortFunc(companies, func(a, b companySummary) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	return mustJSONString(map[string]any{
		"ok":        true,
		"total":     len(companies),
		"companies": companies,
	})
}

func (r *TaskRunner) toolListFacts(rawArgs string) string {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 50, 200)

	r.mu.RLock()
	facts := make([]map[string]any, 0)
	for i := len(r.nodes) - 1; i >= 0; i-- {
		n := r.nodes[i]
		if n.NodeType != NodeTypeFact {
			continue
		}
		facts = append(facts, map[string]any{
			"id":         n.ID,
			"summary":    n.Label,
			"detail":     n.Summary,
			"confidence": n.Status,
			"intent_id":  metaString(n.Metadata, "intent_id"),
			"asset_id":   metaString(n.Metadata, "asset_id"),
			"traffic_id": metaString(n.Metadata, "traffic_id"),
			"metadata":   maps.Clone(n.Metadata),
			"created_at": n.CreatedAt,
		})
	}
	r.mu.RUnlock()

	total := len(facts)
	if len(facts) > limit {
		facts = facts[:limit]
	}
	return mustJSONString(map[string]any{
		"ok":       true,
		"total":    total,
		"returned": len(facts),
		"facts":    facts,
	})
}

func (r *TaskRunner) toolListFindings(ctx context.Context, rawArgs string) string {
	var args struct {
		Status   string `json:"status"`
		Severity string `json:"severity"`
		Scope    string `json:"scope"`
		Target   string `json:"target"`
		Limit    int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 50, 200)
	statusFilter := strings.ToLower(strings.TrimSpace(args.Status))
	sevFilter := strings.ToLower(strings.TrimSpace(args.Severity))
	scope := strings.ToLower(strings.TrimSpace(args.Scope))
	if scope == "" {
		scope = "target"
	}

	if scope == "task" {
		all := r.snapshotFindings()
		filtered := make([]Finding, 0, len(all))
		for _, f := range all {
			if sevFilter != "" && sevFilter != "all" && !strings.EqualFold(f.Severity, sevFilter) {
				continue
			}
			if statusFilter != "" && statusFilter != "all" && !strings.EqualFold(db.NormalizeFindingStatus(f.RetestStatus), statusFilter) {
				continue
			}
			filtered = append(filtered, f)
		}
		total := len(filtered)
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
		return mustJSONString(map[string]any{
			"ok":       true,
			"scope":    "task",
			"total":    total,
			"returned": len(filtered),
			"findings": filtered,
		})
	}

	// Default target scope: query centralized findings for the target's main_domain (never leaking other targets).
	r.mu.RLock()
	mainDomain := r.task.MainDomain
	targetURL := r.task.TargetURL
	taskID := r.task.ID
	r.mu.RUnlock()

	if targetArg := strings.TrimSpace(args.Target); targetArg != "" {
		if md, _ := db.ExtractMainDomain(targetArg); md != "" {
			mainDomain = md
		} else {
			mainDomain = strings.ToLower(targetArg)
		}
	}
	if mainDomain == "" {
		mainDomain, _ = db.ExtractMainDomain(targetURL)
	}

	type findingView struct {
		ID           string    `json:"id"`
		TaskID       string    `json:"task_id"`
		SourceTaskID string    `json:"source_task_id,omitempty"`
		LastTaskID   string    `json:"last_task_id,omitempty"`
		TargetID     string    `json:"target_id,omitempty"`
		MainDomain   string    `json:"main_domain,omitempty"`
		Fingerprint  string    `json:"fingerprint,omitempty"`
		Severity     string    `json:"severity"`
		Status       string    `json:"status"`
		RetestStatus string    `json:"retest_status"`
		Title        string    `json:"title"`
		EntryPoint   string    `json:"entry_point"`
		AuthMethod   string    `json:"auth_method"`
		Summary      string    `json:"summary"`
		Remediation  string    `json:"remediation"`
		VerifyCount  int       `json:"verify_count"`
		EvidenceIDs  []string  `json:"evidence_ids"`
		IsHistorical bool      `json:"is_historical"`
		FirstSeenAt  time.Time `json:"first_seen_at"`
		LastSeenAt   time.Time `json:"last_seen_at"`
	}

	results := make([]findingView, 0)
	seenIDs := make(map[string]bool)
	seenFPs := make(map[string]bool)

	if r.manager != nil && r.manager.store != nil && mainDomain != "" {
		central, err := r.manager.store.ListCentralFindings(ctx, db.FindingQuery{
			MainDomain: mainDomain,
			Status:     statusFilter,
			Severity:   sevFilter,
		})
		if err == nil {
			for _, cf := range central {
				if statusFilter == "" && db.IsExcludedFindingStatus(cf.Status) {
					continue
				}
				isHist := cf.SourceTaskID != taskID && cf.LastTaskID != taskID
				results = append(results, findingView{
					ID:           cf.ID,
					TaskID:       cf.LastTaskID,
					SourceTaskID: cf.SourceTaskID,
					LastTaskID:   cf.LastTaskID,
					TargetID:     cf.TargetID,
					MainDomain:   cf.MainDomain,
					Fingerprint:  cf.Fingerprint,
					Severity:     cf.Severity,
					Status:       cf.Status,
					RetestStatus: cf.RetestStatus,
					Title:        cf.Title,
					EntryPoint:   cf.EntryPoint,
					AuthMethod:   cf.AuthMethod,
					Summary:      cf.Summary,
					Remediation:  cf.Remediation,
					VerifyCount:  cf.VerifyCount,
					EvidenceIDs:  cf.EvidenceIDs,
					IsHistorical: isHist,
					FirstSeenAt:  cf.FirstSeenAt,
					LastSeenAt:   cf.LastSeenAt,
				})
				seenIDs[cf.ID] = true
				if cf.Fingerprint != "" {
					seenFPs[cf.Fingerprint] = true
				}
			}
		}
	}

	// Supplement with any in-memory task findings not yet in centralized store (only when querying own target).
	if strings.TrimSpace(args.Target) == "" {
		for _, f := range r.snapshotFindings() {
			if seenIDs[f.ID] || (f.Fingerprint != "" && seenFPs[f.Fingerprint]) {
				continue
			}
			if sevFilter != "" && sevFilter != "all" && !strings.EqualFold(f.Severity, sevFilter) {
				continue
			}
			st := db.NormalizeFindingStatus(f.RetestStatus)
			if statusFilter != "" && statusFilter != "all" && !strings.EqualFold(st, statusFilter) {
				continue
			}
			results = append(results, findingView{
				ID:           f.ID,
				TaskID:       f.TaskID,
				SourceTaskID: f.TaskID,
				LastTaskID:   f.TaskID,
				TargetID:     f.TargetID,
				MainDomain:   f.MainDomain,
				Fingerprint:  f.Fingerprint,
				Severity:     f.Severity,
				Status:       st,
				RetestStatus: st,
				Title:        f.Title,
				EntryPoint:   f.EntryPoint,
				AuthMethod:   f.AuthMethod,
				Summary:      f.Summary,
				Remediation:  f.Remediation,
				VerifyCount:  1,
				EvidenceIDs:  f.EvidenceIDs,
				IsHistorical: false,
				FirstSeenAt:  f.CreatedAt,
				LastSeenAt:   f.CreatedAt,
			})
		}
	}

	total := len(results)
	if len(results) > limit {
		results = results[:limit]
	}
	return mustJSONString(map[string]any{
		"ok":          true,
		"scope":       "target",
		"main_domain": mainDomain,
		"total":       total,
		"returned":    len(results),
		"findings":    results,
	})
}

func (r *TaskRunner) toolNodeDetail(ctx context.Context, rawArgs string) string {
	var args struct {
		NodeID string `json:"node_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	nodeID := strings.TrimSpace(args.NodeID)
	if nodeID == "" {
		return `{"ok":false,"error":"node_id is required"}`
	}

	// 1. Check exploration graph nodes first.
	r.mu.RLock()
	var foundNode *ExplorationNode
	for i := range r.nodes {
		if r.nodes[i].ID == nodeID {
			cp := r.nodes[i]
			cp.Metadata = maps.Clone(r.nodes[i].Metadata)
			foundNode = &cp
			break
		}
	}

	if foundNode != nil {
		anchoredAssets := make([]string, 0)
		addAsset := func(id string) {
			id = strings.TrimSpace(id)
			if id != "" && !slices.Contains(anchoredAssets, id) {
				anchoredAssets = append(anchoredAssets, id)
			}
		}
		for _, anc := range r.anchors {
			if anc.NodeID == nodeID {
				addAsset(anc.AssetID)
			}
		}
		addAsset(metaString(foundNode.Metadata, "asset_id"))
		for _, aid := range metaStringSlice(foundNode.Metadata, "asset_ids") {
			addAsset(aid)
		}

		trafficIDs := make([]string, 0)
		addTraffic := func(id string) {
			id = strings.TrimSpace(id)
			if id != "" && !slices.Contains(trafficIDs, id) {
				trafficIDs = append(trafficIDs, id)
			}
		}
		addTraffic(metaString(foundNode.Metadata, "traffic_id"))
		for _, tid := range metaStringSlice(foundNode.Metadata, "evidence_ids") {
			addTraffic(tid)
		}

		relatedEdges := make([]ExplorationEdge, 0)
		for _, e := range r.edges {
			if e.Source == nodeID || e.Target == nodeID {
				relatedEdges = append(relatedEdges, e)
			}
		}

		var payload any
		switch foundNode.NodeType {
		case NodeTypeFinding:
			for _, f := range r.findings {
				if f.ID == nodeID {
					cp := f
					cp.EvidenceIDs = slices.Clone(f.EvidenceIDs)
					payload = cp
					addAsset(cp.AssetID)
					for _, tid := range cp.EvidenceIDs {
						addTraffic(tid)
					}
					break
				}
			}
		case NodeTypeGoal:
			for _, g := range r.task.Goals {
				if g.ID == nodeID {
					payload = g
					break
				}
			}
		}
		r.mu.RUnlock()

		if foundNode.NodeType == NodeTypeIntent && r.frontier != nil {
			if it, ok := r.frontier.GetIntent(ctx, nodeID); ok {
				payload = it
				for _, aid := range it.AssetIDs {
					if aid = strings.TrimSpace(aid); aid != "" && !slices.Contains(anchoredAssets, aid) {
						anchoredAssets = append(anchoredAssets, aid)
					}
				}
			}
		}

		return mustJSONString(map[string]any{
			"ok":                   true,
			"kind":                 "exploration",
			"node":                 foundNode,
			"payload":              payload,
			"anchored_asset_ids":   anchoredAssets,
			"traffic_evidence_ids": trafficIDs,
			"edges":                relatedEdges,
		})
	}
	r.mu.RUnlock()

	// 2. Fall back to Asset Graph nodes in GraphStore.
	ag := r.loadProjectAssetGraph(ctx)
	for _, an := range ag.Nodes {
		if an.ID != nodeID {
			continue
		}
		assetEdges := make([]graph.AssetEdge, 0)
		for _, e := range ag.Edges {
			if e.SourceNodeID == nodeID || e.TargetNodeID == nodeID {
				assetEdges = append(assetEdges, e)
			}
		}

		anchoredNodes := make([]string, 0)
		trafficIDs := make([]string, 0)
		r.mu.RLock()
		for _, anc := range r.anchors {
			if anc.AssetID == nodeID && !slices.Contains(anchoredNodes, anc.NodeID) {
				anchoredNodes = append(anchoredNodes, anc.NodeID)
			}
		}
		for _, n := range r.nodes {
			if metaString(n.Metadata, "asset_id") == nodeID || slices.Contains(anchoredNodes, n.ID) {
				if !slices.Contains(anchoredNodes, n.ID) {
					anchoredNodes = append(anchoredNodes, n.ID)
				}
				if tid := metaString(n.Metadata, "traffic_id"); tid != "" && !slices.Contains(trafficIDs, tid) {
					trafficIDs = append(trafficIDs, tid)
				}
				for _, tid := range metaStringSlice(n.Metadata, "evidence_ids") {
					if !slices.Contains(trafficIDs, tid) {
						trafficIDs = append(trafficIDs, tid)
					}
				}
			}
		}
		for _, f := range r.findings {
			if f.AssetID == nodeID {
				for _, tid := range f.EvidenceIDs {
					if tid = strings.TrimSpace(tid); tid != "" && !slices.Contains(trafficIDs, tid) {
						trafficIDs = append(trafficIDs, tid)
					}
				}
			}
		}
		r.mu.RUnlock()

		return mustJSONString(map[string]any{
			"ok":                   true,
			"kind":                 "asset",
			"node":                 an,
			"asset_edges":          assetEdges,
			"anchored_node_ids":    anchoredNodes,
			"traffic_evidence_ids": trafficIDs,
		})
	}

	return mustJSONString(map[string]any{
		"ok":      false,
		"error":   "node not found",
		"node_id": nodeID,
	})
}

// --- Group 2: Worker Process Trace Inspection Tools ---

type workerTraceIndexItem struct {
	IntentID   string     `json:"intent_id"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`
	Worker     string     `json:"worker"`
	StepCount  int        `json:"step_count"`
	HasError   bool       `json:"has_error,omitempty"`
	Summary    string     `json:"summary,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

func (r *TaskRunner) toolListWorkerTraces(ctx context.Context, rawArgs string) string {
	var args struct {
		Query string `json:"q"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 30, 100)
	q := strings.ToLower(strings.TrimSpace(args.Query))

	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()

	var statsByIntent map[string]db.WorkerTraceStats
	var matchedStepIntents map[string]bool
	useStore := r.manager != nil && r.manager.store != nil
	if useStore {
		if stats, err := r.manager.store.CountWorkerTracesByTask(ctx, taskID); err == nil {
			statsByIntent = stats
			if q != "" {
				if hits, sErr := r.manager.store.SearchWorkerTraces(ctx, taskID, "", "", args.Query, 200); sErr == nil {
					matchedStepIntents = make(map[string]bool, len(hits))
					for _, h := range hits {
						matchedStepIntents[h.IntentID] = true
					}
				}
			}
		} else {
			useStore = false
		}
	}

	var stepsByIntent map[string][]agent.TraceEntry
	if !useStore {
		r.mu.RLock()
		stepsByIntent = make(map[string][]agent.TraceEntry)
		for _, tr := range r.traces {
			if isIgnoredTraceKind(tr.Kind) {
				continue
			}
			stepsByIntent[tr.IntentID] = append(stepsByIntent[tr.IntentID], tr)
		}
		r.mu.RUnlock()
	}

	intents := r.frontier.ListIntents(ctx, taskID)
	items := make([]workerTraceIndexItem, 0, len(intents))
	for _, it := range intents {
		// Only include intents that have started/executed (running / done / completed / cancelled / failed / timed_out).
		st := strings.ToLower(strings.TrimSpace(it.Status))
		if st == "" || st == "queued" {
			continue
		}
		stepCount := 0
		hasErr := strings.TrimSpace(it.Error) != ""
		if useStore {
			if s, ok := statsByIntent[it.ID]; ok {
				stepCount = s.StepCount
				hasErr = hasErr || s.HasError
			}
		} else {
			steps := stepsByIntent[it.ID]
			stepCount = len(steps)
			for _, tr := range steps {
				if tr.IsError {
					hasErr = true
					break
				}
			}
		}
		if q != "" {
			matched := strings.Contains(strings.ToLower(it.ID), q) ||
				strings.Contains(strings.ToLower(it.Title), q) ||
				strings.Contains(strings.ToLower(it.Summary), q) ||
				strings.Contains(strings.ToLower(it.WorkerID), q) ||
				strings.Contains(st, q) ||
				(st == "done" && strings.Contains("completed", q))
			if !matched {
				if useStore {
					matched = matchedStepIntents[it.ID]
				} else {
					for _, tr := range stepsByIntent[it.ID] {
						if strings.Contains(strings.ToLower(tr.ToolName), q) ||
							strings.Contains(strings.ToLower(tr.Summary), q) ||
							strings.Contains(strings.ToLower(tr.Detail), q) {
							matched = true
							break
						}
					}
				}
			}
			if !matched {
				continue
			}
		}
		items = append(items, workerTraceIndexItem{
			IntentID:   it.ID,
			Title:      it.Title,
			Status:     it.Status,
			Worker:     it.WorkerID,
			StepCount:  stepCount,
			HasError:   hasErr,
			Summary:    firstLineRunes(it.Summary, traceViewSummaryRunes),
			StartedAt:  it.StartedAt,
			FinishedAt: it.FinishedAt,
		})
	}

	total := len(items)
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	return mustJSONString(map[string]any{
		"ok":       true,
		"total":    total,
		"returned": len(items),
		"traces":   items,
	})
}

const maxTraceDetailSteps = 5

func (r *TaskRunner) toolGetWorkerTrace(ctx context.Context, rawArgs string) string {
	var args struct {
		IntentID string   `json:"intent_id"`
		Query    string   `json:"q"`
		StepIDs  []string `json:"step_ids"`
		Limit    int      `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	intentID := strings.TrimSpace(args.IntentID)
	if intentID == "" {
		return `{"ok":false,"error":"intent_id is required"}`
	}

	intent, hasIntent := r.frontier.GetIntent(ctx, intentID)
	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()

	useStore := r.manager != nil && r.manager.store != nil
	totalSteps := 0
	if useStore {
		if stats, err := r.manager.store.CountWorkerTracesByTask(ctx, taskID); err == nil {
			totalSteps = stats[intentID].StepCount
		} else {
			useStore = false
		}
	}

	// Fallback in-memory path when Store is unavailable.
	var memSteps []agent.TraceEntry
	var memByStepID map[string]agent.TraceEntry
	if !useStore {
		r.mu.RLock()
		for _, tr := range r.traces {
			if tr.IntentID != intentID || isIgnoredTraceKind(tr.Kind) {
				continue
			}
			memSteps = append(memSteps, tr)
		}
		r.mu.RUnlock()
		totalSteps = len(memSteps)
		memByStepID = make(map[string]agent.TraceEntry, len(memSteps))
		for i := range memSteps {
			if strings.TrimSpace(memSteps[i].StepID) == "" {
				memSteps[i].StepID = fmt.Sprintf("step_%d", i+1)
			}
			if strings.TrimSpace(memSteps[i].Kind) == "" {
				memSteps[i].Kind = "tool_result"
			}
			memByStepID[strings.ToLower(memSteps[i].StepID)] = memSteps[i]
		}
	}

	if !hasIntent && totalSteps == 0 {
		return mustJSONString(map[string]any{
			"ok":        false,
			"error":     "worker trace not found",
			"intent_id": intentID,
		})
	}

	// Mode ③: explicit step_ids drill-down -> return full detail + arguments, capped at maxTraceDetailSteps (5).
	if len(args.StepIDs) > 0 {
		orderedIDs := make([]string, 0, len(args.StepIDs))
		seen := make(map[string]bool, len(args.StepIDs))
		for _, raw := range args.StepIDs {
			s := strings.ToLower(strings.TrimSpace(raw))
			if s == "" {
				continue
			}
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				s = fmt.Sprintf("step_%d", n)
			}
			if seen[s] {
				continue
			}
			seen[s] = true
			orderedIDs = append(orderedIDs, s)
		}

		var omitted []string
		if len(orderedIDs) > maxTraceDetailSteps {
			omitted = append(omitted, orderedIDs[maxTraceDetailSteps:]...)
			orderedIDs = orderedIDs[:maxTraceDetailSteps]
		}

		selected := make([]agent.TraceEntry, 0, len(orderedIDs))
		returnedIDs := make([]string, 0, len(orderedIDs))
		if useStore {
			if recs, err := r.manager.store.GetWorkerTraceDetails(ctx, taskID, intentID, orderedIDs); err == nil {
				byID := make(map[string]agent.TraceEntry, len(recs))
				for _, rec := range recs {
					st := traceRecordToEntry(rec)
					if st.Detail == "" {
						st.Detail = st.Summary
					}
					byID[strings.ToLower(st.StepID)] = st
				}
				for _, sid := range orderedIDs {
					if st, ok := byID[sid]; ok {
						selected = append(selected, st)
						returnedIDs = append(returnedIDs, st.StepID)
					}
				}
			}
		} else {
			for _, sid := range orderedIDs {
				if st, ok := memByStepID[sid]; ok {
					if st.Detail == "" {
						st.Detail = st.Summary
					}
					selected = append(selected, st)
					returnedIDs = append(returnedIDs, st.StepID)
				}
			}
		}

		resp := map[string]any{
			"ok":                true,
			"mode":              "detail",
			"intent_id":         intentID,
			"title":             intent.Title,
			"status":            intent.Status,
			"worker":            intent.WorkerID,
			"summary":           firstLineRunes(intent.Summary, traceStoredSummaryRunes),
			"error":             intent.Error,
			"total_steps":       totalSteps,
			"returned_step_ids": returnedIDs,
			"steps":             selected,
		}
		if len(omitted) > 0 {
			resp["omitted_step_ids"] = omitted
			resp["notice"] = fmt.Sprintf(
				"每次最多取 %d 个步骤的完整内容，本次已返回前 %d 个（%v），未取的 %d 个为 %v。若已足够定位则无需再取；确需继续时用这些 step_id 再调一次。",
				maxTraceDetailSteps, len(returnedIDs), returnedIDs, len(omitted), omitted,
			)
		}
		return mustJSONString(resp)
	}

	// Mode ②: keyword search within this work (matches summary + full detail + arguments + tool_name),
	// returning summary-only rows (≤100 runes single-line).
	q := strings.ToLower(strings.TrimSpace(args.Query))
	if q != "" {
		limit := clampLimit(args.Limit, 50, 500)
		matched := make([]agent.TraceEntry, 0)
		truncated := false
		totalMatched := 0
		if useStore {
			if recs, err := r.manager.store.SearchWorkerTraces(ctx, taskID, intentID, "", args.Query, limit+1); err == nil {
				if len(recs) > limit {
					truncated = true
					recs = recs[:limit]
				}
				for _, rec := range recs {
					matched = append(matched, projectTraceSummary(traceRecordToEntry(rec)))
				}
				totalMatched = len(matched)
			}
		} else {
			for _, st := range memSteps {
				if strings.Contains(strings.ToLower(st.Summary), q) ||
					strings.Contains(strings.ToLower(st.Detail), q) ||
					strings.Contains(strings.ToLower(st.ToolName), q) ||
					strings.Contains(strings.ToLower(st.Arguments), q) {
					matched = append(matched, projectTraceSummary(st))
				}
			}
			totalMatched = len(matched)
			if len(matched) > limit {
				matched = matched[:limit]
				truncated = true
			}
		}
		return mustJSONString(map[string]any{
			"ok":            true,
			"mode":          "search",
			"query":         args.Query,
			"intent_id":     intentID,
			"title":         intent.Title,
			"status":        intent.Status,
			"worker":        intent.WorkerID,
			"summary":       firstLineRunes(intent.Summary, traceStoredSummaryRunes),
			"error":         intent.Error,
			"total_steps":   totalSteps,
			"matched_steps": totalMatched,
			"truncated":     truncated,
			"steps":         matched,
			"hint":          "以上为命中步骤的单行摘要（≤100字）；需查看完整输出请传 step_ids=[...]（单次最多 5 个）。",
		})
	}

	// Mode ①: summary-only step stream (≤100 runes single-line, detail/arguments omitted).
	limit := clampLimit(args.Limit, 100, 500)
	projected := make([]agent.TraceEntry, 0)
	if useStore {
		if recs, err := r.manager.store.ListWorkerTraces(ctx, taskID, intentID, limit); err == nil {
			for _, rec := range recs {
				projected = append(projected, projectTraceSummary(traceRecordToEntry(rec)))
			}
		}
	} else {
		for i := 0; i < len(memSteps) && i < limit; i++ {
			projected = append(projected, projectTraceSummary(memSteps[i]))
		}
	}
	return mustJSONString(map[string]any{
		"ok":          true,
		"mode":        "summary",
		"intent_id":   intentID,
		"title":       intent.Title,
		"status":      intent.Status,
		"worker":      intent.WorkerID,
		"summary":     firstLineRunes(intent.Summary, traceStoredSummaryRunes),
		"error":       intent.Error,
		"total_steps": totalSteps,
		"returned":    len(projected),
		"truncated":   totalSteps > limit,
		"steps":       projected,
		"hint":        "以上为单行摘要流（≤100字，不含完整输出）；可用 q 按关键字检索完整输出，或用 step_ids=[...] 取最多 5 步完整 detail。",
	})
}

func (r *TaskRunner) toolGetWorkerOutput(ctx context.Context, rawArgs string) string {
	var args struct {
		IntentID string `json:"intent_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	intentID := strings.TrimSpace(args.IntentID)
	if intentID == "" {
		return `{"ok":false,"error":"intent_id is required"}`
	}
	intent, hasIntent := r.frontier.GetIntent(ctx, intentID)
	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()

	var pick *agent.TraceEntry
	if r.manager != nil && r.manager.store != nil {
		if rec, err := r.manager.store.GetWorkerTraceOutput(ctx, taskID, intentID); err == nil && rec != nil {
			st := traceRecordToEntry(*rec)
			pick = &st
		}
	}
	if pick == nil {
		r.mu.RLock()
		var resultStep, textStep *agent.TraceEntry
		for i := range r.traces {
			tr := r.traces[i]
			if tr.IntentID != intentID {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(tr.Kind)) {
			case "result":
				cp := tr
				resultStep = &cp
			case "text":
				cp := tr
				textStep = &cp
			}
		}
		r.mu.RUnlock()
		if resultStep != nil {
			pick = resultStep
		} else {
			pick = textStep
		}
	}

	if !hasIntent && pick == nil {
		return mustJSONString(map[string]any{
			"ok":        false,
			"error":     "worker output not found",
			"intent_id": intentID,
		})
	}

	finalText := strings.TrimSpace(intent.Summary)
	summary := firstLineRunes(intent.Summary, traceStoredSummaryRunes)
	isErr := strings.TrimSpace(intent.Error) != "" || strings.EqualFold(intent.Status, "failed")
	if pick != nil {
		if strings.TrimSpace(pick.Detail) != "" {
			finalText = pick.Detail
		} else if strings.TrimSpace(pick.Summary) != "" {
			finalText = pick.Summary
		}
		if strings.TrimSpace(pick.Summary) != "" {
			summary = pick.Summary
		}
		isErr = isErr || pick.IsError
	}
	if finalText == "" && strings.TrimSpace(intent.Error) != "" {
		finalText = "执行出错: " + strings.TrimSpace(intent.Error)
	}
	if finalText == "" {
		finalText = "（该 work 尚无最终输出）"
	}

	return mustJSONString(map[string]any{
		"ok":         true,
		"intent_id":  intentID,
		"title":      intent.Title,
		"status":     intent.Status,
		"worker":     intent.WorkerID,
		"final_text": finalText,
		"summary":    summary,
		"error":      intent.Error,
		"is_error":   isErr,
	})
}

// --- Group 3: Traffic Evidence Query & Binding Tools ---

type trafficSummary struct {
	ID         string    `json:"id"`
	Method     string    `json:"method"`
	URL        string    `json:"url"`
	StatusCode int       `json:"status_code"`
	DurationMs int64     `json:"duration_ms"`
	Dyed       bool      `json:"dyed"`
	CreatedAt  time.Time `json:"created_at"`
}

func (r *TaskRunner) toolQueryTraffic(ctx context.Context, rawArgs string) string {
	var args struct {
		URLContains string `json:"url_contains"`
		Method      string `json:"method"`
		StatusCode  int    `json:"status_code"`
		Limit       int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	limit := clampLimit(args.Limit, 30, 100)
	urlSub := strings.ToLower(strings.TrimSpace(args.URLContains))
	methodFilter := strings.ToUpper(strings.TrimSpace(args.Method))

	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()

	records, err := r.manager.store.ListTraffic(ctx, taskID, 1000)
	if err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}

	matched := make([]trafficSummary, 0)
	for _, rec := range records {
		if urlSub != "" && !strings.Contains(strings.ToLower(rec.URL), urlSub) {
			continue
		}
		if methodFilter != "" && !strings.EqualFold(rec.Method, methodFilter) {
			continue
		}
		if args.StatusCode > 0 && rec.StatusCode != args.StatusCode {
			continue
		}
		matched = append(matched, trafficSummary{
			ID:         rec.ID,
			Method:     rec.Method,
			URL:        rec.URL,
			StatusCode: rec.StatusCode,
			DurationMs: rec.DurationMs,
			Dyed:       rec.Dyed,
			CreatedAt:  rec.CreatedAt,
		})
	}

	total := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return mustJSONString(map[string]any{
		"ok":       true,
		"total":    total,
		"returned": len(matched),
		"records":  matched,
	})
}

func (r *TaskRunner) toolGetTrafficDetail(ctx context.Context, rawArgs string) string {
	var args struct {
		TrafficID string `json:"traffic_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	trafficID := strings.TrimSpace(args.TrafficID)
	if trafficID == "" {
		return `{"ok":false,"error":"traffic_id is required"}`
	}

	r.mu.RLock()
	taskID := r.task.ID
	r.mu.RUnlock()

	records, err := r.manager.store.ListTraffic(ctx, taskID, 1000)
	if err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	for _, rec := range records {
		if rec.ID == trafficID {
			return mustJSONString(map[string]any{
				"ok":      true,
				"traffic": rec,
			})
		}
	}
	return mustJSONString(map[string]any{
		"ok":         false,
		"error":      "traffic record not found",
		"traffic_id": trafficID,
	})
}

func (r *TaskRunner) toolBindFindingTraffic(ctx context.Context, rawArgs string) string {
	var args struct {
		FindingID  string   `json:"finding_id"`
		TrafficIDs []string `json:"traffic_ids"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	findingID := strings.TrimSpace(args.FindingID)
	if findingID == "" {
		return `{"ok":false,"error":"finding_id is required"}`
	}
	if len(args.TrafficIDs) == 0 {
		return `{"ok":false,"error":"traffic_ids is required"}`
	}

	now := time.Now().UTC()
	var updated Finding
	added := make([]string, 0, len(args.TrafficIDs))
	found := false

	r.mu.Lock()
	taskID := r.task.ID
	for i := range r.findings {
		if r.findings[i].ID == findingID {
			found = true
			if r.findings[i].EvidenceIDs == nil {
				r.findings[i].EvidenceIDs = make([]string, 0, len(args.TrafficIDs))
			}
			for _, tid := range args.TrafficIDs {
				tid = strings.TrimSpace(tid)
				if tid == "" || slices.Contains(r.findings[i].EvidenceIDs, tid) {
					continue
				}
				r.findings[i].EvidenceIDs = append(r.findings[i].EvidenceIDs, tid)
				added = append(added, tid)
			}
			updated = r.findings[i]
			updated.EvidenceIDs = slices.Clone(r.findings[i].EvidenceIDs)
			break
		}
	}
	if found {
		for i := range r.nodes {
			if r.nodes[i].ID == findingID && r.nodes[i].NodeType == NodeTypeFinding {
				if r.nodes[i].Metadata == nil {
					r.nodes[i].Metadata = make(map[string]any)
				}
				r.nodes[i].Metadata["evidence_ids"] = slices.Clone(updated.EvidenceIDs)
				break
			}
		}
	}
	r.mu.Unlock()

	if !found {
		return mustJSONString(map[string]any{
			"ok":         false,
			"error":      "finding not found",
			"finding_id": findingID,
		})
	}

	if r.manager != nil && r.manager.graphStore != nil {
		_ = r.manager.graphStore.SaveFinding(ctx, graph.Finding{
			ID:           updated.ID,
			ProjectID:    updated.ProjectID,
			RunID:        updated.TaskID,
			EntryPoint:   updated.EntryPoint,
			AuthMethod:   updated.AuthMethod,
			Severity:     updated.Severity,
			Title:        updated.Title,
			Remediation:  updated.Remediation,
			EvidenceIDs:  updated.EvidenceIDs,
			RetestStatus: updated.RetestStatus,
			CreatedAt:    updated.CreatedAt,
		})
	}

	r.manager.publish(ActivityEvent{
		ID:       newID("evt"),
		TaskID:   taskID,
		Type:     EventGraphUpdated,
		Actor:    "engine",
		Message:  fmt.Sprintf("为缺陷 %s 追加绑定 %d 条流量证据", findingID, len(added)),
		Data:     map[string]any{"finding_id": findingID, "added_traffic_ids": added, "evidence_ids": updated.EvidenceIDs},
		Timestamp: now,
	})

	return mustJSONString(map[string]any{
		"ok":           true,
		"finding_id":   findingID,
		"added":        added,
		"evidence_ids": updated.EvidenceIDs,
	})
}

// --- Group 4: Runtime Goal & Constraint Tools (Planner Only) ---

func (r *TaskRunner) applySetGoals(rawArgs string) string {
	var args struct {
		Goals []struct {
			Text        string `json:"text"`
			Category    string `json:"category"`
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"goals"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || len(args.Goals) == 0 {
		return `{"ok":false,"error":"goals array is required"}`
	}

	now := time.Now().UTC()
	addedIDs := make([]string, 0, len(args.Goals))

	r.mu.Lock()
	taskID := r.task.ID
	primaryID := ""
	for _, existing := range r.task.Goals {
		if existing.IsPrimary {
			primaryID = existing.ID
			break
		}
	}
	for _, g := range args.Goals {
		text := strings.TrimSpace(g.Text)
		if text == "" {
			text = strings.TrimSpace(g.Description)
		}
		if text == "" {
			text = strings.TrimSpace(g.Title)
		}
		if text == "" {
			continue
		}
		title := strings.TrimSpace(g.Title)
		if title == "" {
			title = truncateSnippet(text, 64)
		}
		cat := strings.TrimSpace(g.Category)
		if cat == "" {
			cat = "runtime"
		}
		goalID := newID("goal")
		r.task.Goals = append(r.task.Goals, agent.GoalSpec{
			ID:           goalID,
			TemplateID:   cat,
			Title:        title,
			Description:  text,
			Priority:     "high",
			IsPrimary:    false,
			ParentGoalID: primaryID,
			Category:     cat,
			Status:       "pending",
		})
		r.goalProven[goalID] = false
		meta := map[string]any{
			"category":   cat,
			"dynamic":    true,
			"priority":   "high",
			"is_primary": false,
		}
		if primaryID != "" {
			meta["parent_goal_id"] = primaryID
		}
		r.nodes = append(r.nodes, ExplorationNode{
			ID:        goalID,
			TaskID:    taskID,
			NodeType:  NodeTypeGoal,
			Label:     title,
			Summary:   text,
			Status:    "pending",
			Metadata:  meta,
			CreatedAt: now,
		})
		if primaryID != "" {
			r.edges = append(r.edges, ExplorationEdge{
				ID:       newID("edge"),
				Source:   primaryID,
				Target:   goalID,
				Relation: EdgeSpawns,
			})
		}
		addedIDs = append(addedIDs, goalID)
	}
	totalGoals := len(r.task.Goals)
	r.mu.Unlock()

	if len(addedIDs) == 0 {
		return `{"ok":false,"error":"at least one goal with non-empty text is required"}`
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "planner",
		Message:   fmt.Sprintf("Planner 动态追加了 %d 项测试目标", len(addedIDs)),
		Data:      map[string]any{"goal_ids": addedIDs, "total_goals": totalGoals},
		Timestamp: now,
	})
	r.emitBroadcast("info", "planner", fmt.Sprintf("动态追加测试目标（+%d）", len(addedIDs)), fmt.Sprintf("当前任务共有 %d 项测试目标", totalGoals), "planner")

	return mustJSONString(map[string]any{
		"ok":          true,
		"added_count": len(addedIDs),
		"goal_ids":    addedIDs,
		"total_goals": totalGoals,
	})
}

func (r *TaskRunner) applySetConstraints(rawArgs string) string {
	var args struct {
		Constraints []struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"constraints"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil || len(args.Constraints) == 0 {
		return `{"ok":false,"error":"constraints array is required"}`
	}

	now := time.Now().UTC()
	addedIDs := make([]string, 0, len(args.Constraints))

	r.mu.Lock()
	taskID := r.task.ID
	addedSummaries := make([]string, 0, len(args.Constraints))
	for _, c := range args.Constraints {
		desc := strings.TrimSpace(c.Description)
		if desc == "" {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(c.Type))
		if typ != "allow" && typ != "deny" {
			typ = "deny"
		}
		// Deduplicate similar constraints so Planner never appends duplicate rules across rounds.
		dup := false
		for _, existing := range r.task.Constraints {
			if strings.EqualFold(existing.Type, typ) && strings.EqualFold(strings.TrimSpace(existing.Rule), desc) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		cid := newID("c")
		r.task.Constraints = append(r.task.Constraints, agent.Constraint{
			ID:       cid,
			Type:     typ,
			Rule:     desc,
			Severity: "runtime",
		})
		addedIDs = append(addedIDs, cid)
		label := "禁止"
		if typ == "allow" {
			label = "允许"
		}
		addedSummaries = append(addedSummaries, fmt.Sprintf("[%s] %s", label, desc))
	}
	totalConstraints := len(r.task.Constraints)
	r.mu.Unlock()

	if len(addedIDs) == 0 {
		return mustJSONString(map[string]any{
			"ok":                true,
			"added_count":       0,
			"total_constraints": totalConstraints,
			"note":              "constraints already exist",
		})
	}

	r.manager.publish(ActivityEvent{
		ID:        newID("evt"),
		TaskID:    taskID,
		Type:      EventGraphUpdated,
		Actor:     "planner",
		Message:   fmt.Sprintf("Planner 动态新增了 %d 条运行约束", len(addedIDs)),
		Data:      map[string]any{"constraint_ids": addedIDs, "total_constraints": totalConstraints},
		Timestamp: now,
	})
	r.emitBroadcast("info", "goal", fmt.Sprintf("新增运行约束（+%d）", len(addedIDs)), strings.Join(addedSummaries, "；"), "planner")

	return mustJSONString(map[string]any{
		"ok":                true,
		"added_count":       len(addedIDs),
		"constraint_ids":    addedIDs,
		"total_constraints": totalConstraints,
	})
}

// --- Helpers ---

func clampLimit(v, def, maxVal int) int {
	if v <= 0 {
		return def
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func metaString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func metaStringSlice(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return slices.Clone(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func isAssetTested(n graph.AssetNode) bool {
	if n.Metadata == nil {
		return false
	}
	switch v := n.Metadata["tested"].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

func assetDomain(n graph.AssetNode) string {
	if d := metaString(n.Metadata, "domain"); d != "" {
		return graph.NormalizeDomain(d)
	}
	if h := metaString(n.Metadata, "host"); h != "" {
		return graph.NormalizeDomain(h)
	}
	if u := metaString(n.Metadata, "url"); u != "" {
		return graph.NormalizeDomain(u)
	}
	if strings.EqualFold(n.NodeType, graph.NodeTypeDomain) {
		return graph.NormalizeDomain(n.Name)
	}
	if strings.Contains(n.Name, "://") {
		if parsed, err := url.Parse(n.Name); err == nil && parsed.Host != "" {
			return strings.ToLower(parsed.Host)
		}
	}
	return ""
}

func assetCompany(n graph.AssetNode) string {
	if c := metaString(n.Metadata, "company"); c != "" {
		return c
	}
	if strings.EqualFold(n.NodeType, graph.NodeTypeCompany) {
		return strings.TrimSpace(n.Name)
	}
	return ""
}

func assetInScope(n graph.AssetNode, allowedHosts []string) bool {
	if len(allowedHosts) == 0 {
		return true
	}
	dom := strings.ToLower(strings.TrimSpace(assetDomain(n)))
	if dom == "" {
		return false
	}
	domHost := stripHostPort(dom)
	for _, rawAllowed := range allowedHosts {
		allowed := strings.ToLower(strings.TrimSpace(rawAllowed))
		if allowed == "" {
			continue
		}
		if allowed == dom {
			return true
		}
		allowedHost := stripHostPort(allowed)
		if strings.HasPrefix(allowedHost, "*.") {
			suffix := strings.TrimPrefix(allowedHost, "*.")
			if domHost == suffix || strings.HasSuffix(domHost, "."+suffix) {
				return true
			}
			continue
		}
		// Match host regardless of port if allowed host did not specify a port.
		if !strings.Contains(allowed, ":") && domHost == allowedHost {
			return true
		}
	}
	return false
}

func stripHostPort(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func assetMatchesQuery(n graph.AssetNode, q string) bool {
	if strings.Contains(strings.ToLower(n.ID), q) ||
		strings.Contains(strings.ToLower(n.Name), q) ||
		strings.Contains(strings.ToLower(n.NodeType), q) {
		return true
	}
	for _, v := range n.Metadata {
		switch val := v.(type) {
		case string:
			if strings.Contains(strings.ToLower(val), q) {
				return true
			}
		case []string:
			for _, s := range val {
				if strings.Contains(strings.ToLower(s), q) {
					return true
				}
			}
		}
	}
	return false
}

func formatConstraintLine(c agent.Constraint) string {
	if t := strings.ToUpper(strings.TrimSpace(c.Type)); t != "" {
		return fmt.Sprintf("[%s] %s", t, c.Rule)
	}
	return c.Rule
}

func (r *TaskRunner) toolExpandDigest(ctx context.Context, rawArgs string) string {
	var args struct {
		DigestID string `json:"digest_id"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
		return mustJSONString(map[string]any{"ok": false, "error": err.Error()})
	}
	digestID := strings.TrimSpace(args.DigestID)
	if digestID == "" {
		return `{"ok":false,"error":"digest_id is required"}`
	}

	r.mu.RLock()
	var digestNode *ExplorationNode
	nodesByID := make(map[string]ExplorationNode, len(r.nodes))
	for i := range r.nodes {
		cp := r.nodes[i]
		cp.Metadata = maps.Clone(r.nodes[i].Metadata)
		nodesByID[cp.ID] = cp
		if cp.ID == digestID {
			nCopy := cp
			digestNode = &nCopy
		}
	}
	if digestNode == nil {
		r.mu.RUnlock()
		return mustJSONString(map[string]any{
			"ok":        false,
			"error":     "digest not found",
			"digest_id": digestID,
		})
	}
	if digestNode.NodeType != NodeTypeDigest {
		r.mu.RUnlock()
		return mustJSONString(map[string]any{
			"ok":        false,
			"error":     fmt.Sprintf("node %s is type %q, expected %q", digestID, digestNode.NodeType, NodeTypeDigest),
			"digest_id": digestID,
		})
	}

	memberIDs := make([]string, 0)
	addMember := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(memberIDs, id) {
			memberIDs = append(memberIDs, id)
		}
	}
	for _, mid := range metaStringSlice(digestNode.Metadata, "member_ids") {
		addMember(mid)
	}
	for _, e := range r.edges {
		if e.Source == digestID && strings.EqualFold(strings.TrimSpace(e.Relation), EdgeCovers) {
			addMember(e.Target)
		}
	}

	memberSet := make(map[string]bool, len(memberIDs))
	members := make([]ExplorationNode, 0, len(memberIDs))
	for _, mid := range memberIDs {
		memberSet[mid] = true
		if n, ok := nodesByID[mid]; ok {
			members = append(members, n)
		}
	}

	internalEdges := make([]ExplorationEdge, 0)
	for _, e := range r.edges {
		if strings.EqualFold(strings.TrimSpace(e.Relation), EdgeCovers) {
			continue
		}
		if memberSet[e.Source] || memberSet[e.Target] {
			internalEdges = append(internalEdges, e)
		}
	}
	r.mu.RUnlock()

	// Optionally enrich intent members with frontier intent summaries if available.
	memberDetails := make([]map[string]any, 0, len(members))
	for _, m := range members {
		item := map[string]any{
			"id":         m.ID,
			"node_type":  m.NodeType,
			"label":      m.Label,
			"summary":    m.Summary,
			"status":     m.Status,
			"metadata":   m.Metadata,
			"created_at": m.CreatedAt,
		}
		if m.NodeType == NodeTypeIntent && r.frontier != nil {
			if it, ok := r.frontier.GetIntent(ctx, m.ID); ok {
				item["intent"] = it
			}
		}
		memberDetails = append(memberDetails, item)
	}

	return mustJSONString(map[string]any{
		"ok":           true,
		"digest_id":    digestNode.ID,
		"digest":       digestNode,
		"summary":      digestNode.Summary,
		"member_count": len(memberDetails),
		"member_ids":   memberIDs,
		"members":      memberDetails,
		"edges":        internalEdges,
	})
}
