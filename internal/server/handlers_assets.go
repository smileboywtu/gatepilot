package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/importer"
)

type apiAssetNode struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	Label       string         `json:"label"`
	Company     string         `json:"company,omitempty"`
	Domain      string         `json:"domain,omitempty"`
	URL         string         `json:"url,omitempty"`
	Method      string         `json:"method,omitempty"`
	EntryType   string         `json:"entry_type,omitempty"`
	AuthMethod  string         `json:"auth_method,omitempty"`
	DefenseType string         `json:"defense_type,omitempty"`
	RiskLevel   string         `json:"risk_level,omitempty"`
	Tested      bool           `json:"tested,omitempty"`
	TaskID      string         `json:"task_id,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

type apiAssetEdge struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Label    string `json:"label,omitempty"`
	Relation string `json:"relation,omitempty"`
}

type apiAssetGraphResponse struct {
	Nodes []apiAssetNode `json:"nodes"`
	Edges []apiAssetEdge `json:"edges"`
}

type importAssetPayload struct {
	TaskID  string `json:"task_id,omitempty"`
	Company string `json:"company,omitempty"`
	Format  string `json:"format,omitempty"`
	Content string `json:"content"`
}

type importAssetResult struct {
	ImportedCount    int    `json:"imported_count"`
	EntryPointsAdded int    `json:"entry_points_added"`
	EndpointsAdded   int    `json:"endpoints_added"`
	Message          string `json:"message"`
}

func (s *Server) handleGetAssetGraph(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if projectID == "" {
		projectID = "global"
	}
	companyFilter := strings.TrimSpace(r.URL.Query().Get("company"))
	domainFilter := strings.TrimSpace(r.URL.Query().Get("domain"))

	ag, err := s.engine.GetGlobalAssetGraph(r.Context(), projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if companyFilter != "" || domainFilter != "" {
		ag = filterAssetGraph(ag, companyFilter, domainFilter)
	}
	writeJSON(w, http.StatusOK, toAPIAssetGraph(ag))
}

func filterAssetGraph(ag graph.AssetGraph, companyFilter, domainFilter string) graph.AssetGraph {
	compLower := strings.ToLower(strings.TrimSpace(companyFilter))
	domLower := strings.ToLower(strings.TrimSpace(domainFilter))

	keepIDs := make(map[string]struct{})
	nodeByID := make(map[string]graph.AssetNode, len(ag.Nodes))
	for _, n := range ag.Nodes {
		nodeByID[n.ID] = n
	}

	// Build parent lookup so filtering by domain also retains its owning company node.
	parentOf := make(map[string][]string)
	for _, e := range ag.Edges {
		parentOf[e.TargetNodeID] = append(parentOf[e.TargetNodeID], e.SourceNodeID)
	}

	for _, n := range ag.Nodes {
		nComp := ""
		nDom := ""
		if n.Metadata != nil {
			if c, ok := n.Metadata["company"].(string); ok {
				nComp = strings.ToLower(strings.TrimSpace(c))
			}
			if d, ok := n.Metadata["domain"].(string); ok {
				nDom = strings.ToLower(strings.TrimSpace(d))
			} else if d, ok := n.Metadata["host"].(string); ok {
				nDom = strings.ToLower(strings.TrimSpace(d))
			}
		}
		if n.NodeType == graph.NodeTypeCompany && nComp == "" {
			nComp = strings.ToLower(strings.TrimSpace(n.Name))
		}
		if n.NodeType == graph.NodeTypeDomain && nDom == "" {
			nDom = strings.ToLower(strings.TrimSpace(n.Name))
		}

		compOK := compLower == "" || strings.Contains(nComp, compLower)
		domOK := domLower == "" || strings.Contains(nDom, domLower)
		if compOK && domOK {
			keepIDs[n.ID] = struct{}{}
			if domLower != "" {
				// Keep ancestor company nodes for matched domains/URLs.
				for _, pid := range parentOf[n.ID] {
					if pn, exists := nodeByID[pid]; exists && pn.NodeType == graph.NodeTypeCompany {
						keepIDs[pid] = struct{}{}
					}
					for _, gpid := range parentOf[pid] {
						if gpn, exists := nodeByID[gpid]; exists && gpn.NodeType == graph.NodeTypeCompany {
							keepIDs[gpid] = struct{}{}
						}
					}
				}
			}
		}
	}

	out := graph.AssetGraph{
		ProjectID: ag.ProjectID,
		Nodes:     make([]graph.AssetNode, 0, len(keepIDs)),
		Edges:     make([]graph.AssetEdge, 0),
	}
	for _, n := range ag.Nodes {
		if _, ok := keepIDs[n.ID]; ok {
			out.Nodes = append(out.Nodes, n)
		}
	}
	for _, e := range ag.Edges {
		_, srcOK := keepIDs[e.SourceNodeID]
		_, dstOK := keepIDs[e.TargetNodeID]
		if srcOK && dstOK {
			out.Edges = append(out.Edges, e)
		}
	}
	return out
}

func (s *Server) handleImportAssets(w http.ResponseWriter, r *http.Request) {
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "读取导入内容失败"})
		return
	}
	trimmed := strings.TrimSpace(string(rawBody))
	if trimmed == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "导入内容不能为空"})
		return
	}

	var req importAssetPayload
	var format, content, company string
	if err := json.Unmarshal(rawBody, &req); err == nil && (req.Content != "" || req.Format != "") {
		format = strings.ToLower(strings.TrimSpace(req.Format))
		content = strings.TrimSpace(req.Content)
		company = strings.TrimSpace(req.Company)
	} else {
		format = "auto"
		content = trimmed
	}

	if content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "导入内容（content）不能为空"})
		return
	}

	endpoints, err := parseHAROrCURL(format, content)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	built := importer.BuildAssetGraphWithCompany("global", company, endpoints)
	entryPointsAdded := 0
	endpointsAdded := 0
	for _, node := range built.Nodes {
		if err := s.graphStore.UpsertAssetNode(r.Context(), node); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		switch node.NodeType {
		case graph.NodeTypeDomain, graph.NodeTypeEntryPoint:
			entryPointsAdded++
		case graph.NodeTypeURL, graph.NodeTypeEndpoint:
			endpointsAdded++
		}
	}
	for _, edge := range built.Edges {
		if err := s.graphStore.UpsertAssetEdge(r.Context(), edge); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}

	writeJSON(w, http.StatusOK, importAssetResult{
		ImportedCount:    len(endpoints),
		EntryPointsAdded: entryPointsAdded,
		EndpointsAdded:   endpointsAdded,
		Message:          fmt.Sprintf("已导入 %d 条请求记录，写入 %d 个域名节点与 %d 个 URL 端点。", len(endpoints), entryPointsAdded, endpointsAdded),
	})
}

func parseHAROrCURL(format, content string) ([]importer.ImportedEndpoint, error) {
	fmtLower := strings.ToLower(strings.TrimSpace(format))
	trimmed := strings.TrimSpace(content)
	if fmtLower == "" || fmtLower == "auto" {
		if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"log"`) {
			fmtLower = "har"
		} else {
			fmtLower = "curl"
		}
	}

	switch fmtLower {
	case "har":
		return importer.ParseHAR([]byte(trimmed))
	case "curl":
		ep, err := importer.ParseCURL(trimmed)
		if err != nil {
			return nil, err
		}
		return []importer.ImportedEndpoint{ep}, nil
	default:
		return nil, errors.New("不支持的导入格式，仅支持 har、curl 或 auto")
	}
}

func toAPIAssetGraph(ag graph.AssetGraph) apiAssetGraphResponse {
	nodes := make([]apiAssetNode, 0, len(ag.Nodes))
	for _, n := range ag.Nodes {
		an := apiAssetNode{
			ID:       n.ID,
			Kind:     n.NodeType,
			Label:    n.Name,
			Metadata: n.Metadata,
		}
		if n.Metadata != nil {
			if v, ok := n.Metadata["company"].(string); ok {
				an.Company = v
			}
			if v, ok := n.Metadata["domain"].(string); ok {
				an.Domain = v
			} else if v, ok := n.Metadata["host"].(string); ok {
				an.Domain = v
			}
			if v, ok := n.Metadata["url"].(string); ok {
				an.URL = v
			}
			if v, ok := n.Metadata["method"].(string); ok {
				an.Method = v
			}
			if v, ok := n.Metadata["entry_type"].(string); ok {
				an.EntryType = v
			}
			if v, ok := n.Metadata["auth_method"].(string); ok {
				an.AuthMethod = v
			}
			if v, ok := n.Metadata["control_type"].(string); ok {
				an.DefenseType = v
			}
			if v, ok := n.Metadata["risk_level"].(string); ok {
				an.RiskLevel = v
			}
			if v, ok := n.Metadata["tested"].(bool); ok {
				an.Tested = v
			}
			if v, ok := n.Metadata["task_id"].(string); ok {
				an.TaskID = v
			}
		}
		nodes = append(nodes, an)
	}

	edges := make([]apiAssetEdge, 0, len(ag.Edges))
	for _, e := range ag.Edges {
		edges = append(edges, apiAssetEdge{
			ID:       e.ID,
			Source:   e.SourceNodeID,
			Target:   e.TargetNodeID,
			Relation: e.Relation,
			Label:    e.Relation,
		})
	}

	return apiAssetGraphResponse{
		Nodes: nodes,
		Edges: edges,
	}
}
