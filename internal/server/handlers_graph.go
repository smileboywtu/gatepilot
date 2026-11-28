package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/importer"
)

type importRequest struct {
	Format  string `json:"format"`
	Content string `json:"content"`
}

// graphNodeView matches web/src/api/types.ts GraphNodeData for Vue Flow rendering.
type graphNodeView struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Label      string         `json:"label"`
	Subtitle   string         `json:"subtitle,omitempty"`
	Status     string         `json:"status,omitempty"`
	Severity   string         `json:"severity,omitempty"`
	Meta       map[string]any `json:"meta,omitempty"`
	EvidenceID string         `json:"evidence_id,omitempty"`
}

// graphEdgeView matches web/src/api/types.ts GraphEdgeData for Vue Flow rendering.
type graphEdgeView struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Label    string `json:"label,omitempty"`
	Animated bool   `json:"animated,omitempty"`
	Status   string `json:"status,omitempty"`
}

type graphLayerView struct {
	Nodes []graphNodeView `json:"nodes"`
	Edges []graphEdgeView `json:"edges"`
}

type projectGraphsResponse struct {
	ProjectID        string         `json:"project_id"`
	AssetGraph       graphLayerView `json:"asset_graph"`
	ExplorationGraph graphLayerView `json:"exploration_graph"`
}

func (s *Server) handleImportProject(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.PathValue("id"))
	if projectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "project id is required"})
		return
	}

	if _, err := s.store.GetProject(r.Context(), projectID); errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "project not found"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read request body"})
		return
	}
	trimmed := strings.TrimSpace(string(rawBody))
	if trimmed == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty import payload"})
		return
	}

	var req importRequest
	var format, content string
	if err := json.Unmarshal(rawBody, &req); err == nil && (req.Content != "" || req.Format != "") {
		format = strings.ToLower(strings.TrimSpace(req.Format))
		content = strings.TrimSpace(req.Content)
	} else if strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"log"`) {
		format = "har"
		content = trimmed
	} else {
		format = "curl"
		content = trimmed
	}

	if content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "content is required"})
		return
	}
	if format == "" {
		if strings.HasPrefix(content, "{") {
			format = "har"
		} else {
			format = "curl"
		}
	}

	var endpoints []importer.ImportedEndpoint
	switch format {
	case "har":
		eps, parseErr := importer.ParseHAR([]byte(content))
		if parseErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": parseErr.Error()})
			return
		}
		endpoints = eps
	case "curl":
		ep, parseErr := importer.ParseCURL(content)
		if parseErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": parseErr.Error()})
			return
		}
		endpoints = []importer.ImportedEndpoint{ep}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported format; expected har or curl"})
		return
	}

	built := importer.BuildAssetGraph(projectID, endpoints)
	for _, node := range built.Nodes {
		if err := s.graphStore.UpsertAssetNode(r.Context(), node); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	for _, edge := range built.Edges {
		if err := s.graphStore.UpsertAssetEdge(r.Context(), edge); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}

	merged, err := s.graphStore.GetAssetGraph(r.Context(), projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	discovered := make([]string, 0, len(endpoints))
	for _, ep := range endpoints {
		discovered = append(discovered, ep.Path)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"imported_entries":     len(endpoints),
		"discovered_endpoints": discovered,
		"message":              fmt.Sprintf("Imported %d endpoint(s) from %s.", len(endpoints), strings.ToUpper(format)),
		"endpoints":            endpoints,
		"asset_graph":          toAssetGraphView(merged),
	})
}

func (s *Server) handleGetProjectGraph(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.PathValue("id"))
	if projectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "project id is required"})
		return
	}

	if _, err := s.store.GetProject(r.Context(), projectID); errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "project not found"})
		return
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	assetGraph, err := s.graphStore.GetAssetGraph(r.Context(), projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	expView := graphLayerView{
		Nodes: make([]graphNodeView, 0),
		Edges: make([]graphEdgeView, 0),
	}

	runs, err := s.graphStore.ListRuns(r.Context(), projectID)
	if err == nil && len(runs) > 0 {
		latest := runs[0]
		expGraph, expErr := s.graphStore.GetExplorationGraph(r.Context(), latest.ID)
		if expErr == nil {
			findings, _ := s.graphStore.ListFindings(r.Context(), latest.ID)
			expView = toExplorationGraphView(latest, expGraph, findings)
		}
	}

	writeJSON(w, http.StatusOK, projectGraphsResponse{
		ProjectID:        projectID,
		AssetGraph:       toAssetGraphView(assetGraph),
		ExplorationGraph: expView,
	})
}

func toAssetGraphView(g graph.AssetGraph) graphLayerView {
	nodes := make([]graphNodeView, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		viewType := mapAssetNodeType(n.NodeType)
		subtitle := deriveAssetSubtitle(n)
		status := "info"
		if viewType == "defense" {
			status = "strong"
		}
		meta := sanitizeGraphMeta(n.Metadata)
		nodes = append(nodes, graphNodeView{
			ID:       n.ID,
			Type:     viewType,
			Label:    n.Name,
			Subtitle: subtitle,
			Status:   status,
			Meta:     meta,
		})
	}

	edges := make([]graphEdgeView, 0, len(g.Edges))
	for _, e := range g.Edges {
		edges = append(edges, graphEdgeView{
			ID:     e.ID,
			Source: e.SourceNodeID,
			Target: e.TargetNodeID,
			Label:  e.Relation,
			Status: "info",
		})
	}

	return graphLayerView{
		Nodes: nodes,
		Edges: edges,
	}
}

func toExplorationGraphView(run graph.AssessmentRun, exp graph.ExplorationGraph, findings []graph.Finding) graphLayerView {
	nodes := make([]graphNodeView, 0)
	edges := make([]graphEdgeView, 0)

	if len(exp.Steps) == 0 && len(findings) == 0 {
		return graphLayerView{Nodes: nodes, Edges: edges}
	}

	runNodeID := "run_root_" + run.ID
	nodes = append(nodes, graphNodeView{
		ID:       runNodeID,
		Type:     "run",
		Label:    "Run " + run.ID,
		Subtitle: fmt.Sprintf("%d Dyed Requests · Score %d/100", run.RequestsUsed, run.Score),
		Status:   "info",
		Meta: map[string]any{
			"run_id":        run.ID,
			"score":         run.Score,
			"requests_used": run.RequestsUsed,
			"status":        run.Status,
		},
	})

	// Index evidence IDs by (playbook_id, entry_point) from findings.
	evByKey := make(map[string]string, len(findings))
	sevByKey := make(map[string]string, len(findings))
	for _, f := range findings {
		key := f.PlaybookID + "|" + f.EntryPoint
		if len(f.EvidenceIDs) > 0 && evByKey[key] == "" {
			evByKey[key] = f.EvidenceIDs[0]
		}
		if f.Severity != "" && sevByKey[key] == "" {
			sevByKey[key] = f.Severity
		}
	}

	pbNodes := make(map[string]string)
	pbStatus := make(map[string]string)
	for _, st := range exp.Steps {
		pbStatus[st.PlaybookID] = worstStatus(pbStatus[st.PlaybookID], st.Outcome)
	}

	evAdded := make(map[string]bool)
	for _, st := range exp.Steps {
		pbNodeID, exists := pbNodes[st.PlaybookID]
		if !exists {
			pbNodeID = "pb_" + st.PlaybookID
			pbNodes[st.PlaybookID] = pbNodeID
			nodes = append(nodes, graphNodeView{
				ID:       pbNodeID,
				Type:     "playbook",
				Label:    st.PlaybookID,
				Subtitle: st.Intent,
				Status:   pbStatus[st.PlaybookID],
			})
			edges = append(edges, graphEdgeView{
				ID:     "ee_run_" + pbNodeID,
				Source: runNodeID,
				Target: pbNodeID,
				Label:  "execute",
				Status: "info",
			})
		}

		key := st.PlaybookID + "|" + st.AssetNodeID
		sev := sevByKey[key]
		if sev == "" {
			sev = "info"
		}
		nodes = append(nodes, graphNodeView{
			ID:       st.ID,
			Type:     "outcome",
			Label:    fmt.Sprintf("%s · %s (%s)", st.AssetNodeID, st.PlaybookID, strings.ToUpper(st.Outcome)),
			Subtitle: st.Summary,
			Status:   st.Outcome,
			Severity: sev,
			Meta: map[string]any{
				"playbook_id": st.PlaybookID,
				"entry_point": st.AssetNodeID,
				"outcome":     st.Outcome,
			},
		})
		edges = append(edges, graphEdgeView{
			ID:       "ee_pb_" + st.ID,
			Source:   pbNodeID,
			Target:   st.ID,
			Label:    st.AssetNodeID,
			Status:   st.Outcome,
			Animated: st.Outcome == graph.OutcomeBypassed,
		})

		if evID := evByKey[key]; evID != "" {
			evNodeID := "ev_" + evID
			if !evAdded[evNodeID] {
				evAdded[evNodeID] = true
				nodes = append(nodes, graphNodeView{
					ID:         evNodeID,
					Type:       "evidence",
					Label:      "Evidence " + evID,
					Subtitle:   fmt.Sprintf("%s on %s", st.PlaybookID, st.AssetNodeID),
					Status:     st.Outcome,
					EvidenceID: evID,
				})
			}
			edges = append(edges, graphEdgeView{
				ID:     "ee_ev_" + st.ID + "_" + evID,
				Source: st.ID,
				Target: evNodeID,
				Label:  "proof",
				Status: st.Outcome,
			})
		}
	}

	return graphLayerView{
		Nodes: nodes,
		Edges: edges,
	}
}

func mapAssetNodeType(nodeType string) string {
	switch nodeType {
	case graph.NodeTypeEntryPoint:
		return "entry"
	case graph.NodeTypeAuthMethod:
		return "auth"
	case graph.NodeTypeEndpoint:
		return "endpoint"
	case graph.NodeTypeDefenseControl:
		return "defense"
	default:
		return nodeType
	}
}

func deriveAssetSubtitle(n graph.AssetNode) string {
	if n.Metadata == nil {
		return ""
	}
	if v, ok := n.Metadata["url"].(string); ok && v != "" {
		return v
	}
	if v, ok := n.Metadata["host"].(string); ok && v != "" {
		return v
	}
	if v, ok := n.Metadata["auth_method"].(string); ok && v != "" {
		return v
	}
	if v, ok := n.Metadata["control_type"].(string); ok && v != "" {
		return v
	}
	return ""
}

func sanitizeGraphMeta(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		switch val := v.(type) {
		case string:
			if val != "" {
				out[k] = val
			}
		case int, int64, float64, bool:
			out[k] = val
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func worstStatus(a, b string) string {
	rank := func(s string) int {
		switch s {
		case graph.OutcomeBypassed:
			return 4
		case graph.OutcomeWeak:
			return 3
		case graph.OutcomeError:
			return 2
		case graph.OutcomeBlocked:
			return 1
		default:
			return 0
		}
	}
	if rank(b) > rank(a) {
		return b
	}
	if a == "" {
		return "info"
	}
	return a
}
