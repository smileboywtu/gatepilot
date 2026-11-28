package importer

import (
	"time"

	"github.com/smileboywtu/gatepilot/internal/graph"
)

// BuildAssetGraph converts imported endpoints into a 3-tier AssetGraph:
// company --(owns)--> domain --(exposes)--> url (--(protected_by)--> defense_control).
func BuildAssetGraph(projectID string, endpoints []ImportedEndpoint) graph.AssetGraph {
	return BuildAssetGraphWithCompany(projectID, "", endpoints)
}

// BuildAssetGraphWithCompany converts imported endpoints into a 3-tier AssetGraph
// grouped under company (or inferred from each endpoint's root domain when empty).
func BuildAssetGraphWithCompany(projectID, company string, endpoints []ImportedEndpoint) graph.AssetGraph {
	now := time.Now().UTC()
	out := graph.AssetGraph{
		ProjectID: projectID,
		Nodes:     make([]graph.AssetNode, 0),
		Edges:     make([]graph.AssetEdge, 0),
	}

	nodeSeen := make(map[string]struct{})
	edgeSeen := make(map[string]struct{})

	for _, ep := range endpoints {
		meta := map[string]any{
			"role":          ep.Role,
			"captcha_field": ep.CaptchaField,
			"device_header": ep.DeviceHeader,
			"auth_header":   ep.AuthHeader,
			"host":          ep.Host,
			"path":          ep.Path,
		}
		nodes, edges, _ := graph.BuildThreeTierAssets(graph.HierarchyInput{
			ProjectID:        projectID,
			Company:          company,
			RawURL:           ep.URL,
			Method:           ep.Method,
			Name:             ep.Name,
			EntryType:        ep.EntryType,
			AuthMethod:       ep.AuthMethod,
			Tested:           false,
			ObservedDefenses: ep.ObservedDefenses,
			Metadata:         meta,
			Now:              now,
		})
		for _, n := range nodes {
			if _, ok := nodeSeen[n.ID]; ok {
				continue
			}
			nodeSeen[n.ID] = struct{}{}
			out.Nodes = append(out.Nodes, n)
		}
		for _, e := range edges {
			if _, ok := edgeSeen[e.ID]; ok {
				continue
			}
			edgeSeen[e.ID] = struct{}{}
			out.Edges = append(out.Edges, e)
		}
	}

	return out
}
