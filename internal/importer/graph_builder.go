package importer

import (
	"fmt"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/graph"
)

// BuildAssetGraph converts imported endpoints into a structured Dual Graph AssetGraph
// containing entry_point, auth_method, endpoint, and defense_control nodes and directed edges.
func BuildAssetGraph(projectID string, endpoints []ImportedEndpoint) graph.AssetGraph {
	now := time.Now().UTC()
	out := graph.AssetGraph{
		ProjectID: projectID,
		Nodes:     make([]graph.AssetNode, 0),
		Edges:     make([]graph.AssetEdge, 0),
	}

	nodeSeen := make(map[string]struct{})
	edgeSeen := make(map[string]struct{})

	addNode := func(n graph.AssetNode) {
		if _, ok := nodeSeen[n.ID]; ok {
			return
		}
		nodeSeen[n.ID] = struct{}{}
		n.ProjectID = projectID
		n.CreatedAt = now
		out.Nodes = append(out.Nodes, n)
	}

	addEdge := func(src, dst, rel string) {
		id := deterministicID("edge", projectID+"|"+src+"|"+dst+"|"+rel)
		if _, ok := edgeSeen[id]; ok {
			return
		}
		edgeSeen[id] = struct{}{}
		out.Edges = append(out.Edges, graph.AssetEdge{
			ID:           id,
			ProjectID:    projectID,
			SourceNodeID: src,
			TargetNodeID: dst,
			Relation:     rel,
			CreatedAt:    now,
		})
	}

	for _, ep := range endpoints {
		entryType := ep.EntryType
		if entryType == "" {
			entryType = "web"
		}
		authMethod := ep.AuthMethod
		if authMethod == "" {
			authMethod = "unknown"
		}

		// 1. Entry point node
		entryID := deterministicID("entry", projectID+"|"+entryType)
		addNode(graph.AssetNode{
			ID:       entryID,
			NodeType: graph.NodeTypeEntryPoint,
			Name:     strings.ToUpper(entryType) + " Entry",
			Metadata: map[string]any{
				"entry_type": entryType,
				"host":       ep.Host,
			},
		})

		// 2. Auth method node scoped to entry point
		authID := deterministicID("auth", projectID+"|"+entryType+"|"+authMethod)
		addNode(graph.AssetNode{
			ID:       authID,
			NodeType: graph.NodeTypeAuthMethod,
			Name:     fmt.Sprintf("%s / %s", strings.ToUpper(entryType), strings.ToUpper(authMethod)),
			Metadata: map[string]any{
				"entry_type":  entryType,
				"auth_method": authMethod,
			},
		})
		addEdge(entryID, authID, graph.RelSupports)

		// 3. Endpoint node
		epID := ep.ID
		if epID == "" {
			epID = deterministicID("ep", ep.Method+"|"+ep.Host+"|"+ep.Path)
		}
		epName := ep.Name
		if epName == "" {
			epName = ep.Method + " " + ep.Path
		}
		addNode(graph.AssetNode{
			ID:       epID,
			NodeType: graph.NodeTypeEndpoint,
			Name:     epName,
			Metadata: map[string]any{
				"method":            ep.Method,
				"url":               ep.URL,
				"host":              ep.Host,
				"path":              ep.Path,
				"role":              ep.Role,
				"entry_type":        entryType,
				"auth_method":       authMethod,
				"captcha_field":     ep.CaptchaField,
				"device_header":     ep.DeviceHeader,
				"auth_header":       ep.AuthHeader,
				"observed_defenses": ep.ObservedDefenses,
			},
		})
		addEdge(authID, epID, graph.RelExposes)

		// 4. Defense control nodes observed on this endpoint
		for _, def := range ep.ObservedDefenses {
			defID := deterministicID("def", projectID+"|"+def)
			addNode(graph.AssetNode{
				ID:       defID,
				NodeType: graph.NodeTypeDefenseControl,
				Name:     formatDefenseName(def),
				Metadata: map[string]any{
					"control_type": def,
				},
			})
			addEdge(epID, defID, graph.RelProtectedBy)
		}
	}

	return out
}

func formatDefenseName(control string) string {
	switch control {
	case "captcha":
		return "CAPTCHA Challenge"
	case "device_fingerprint":
		return "Device Fingerprint"
	case "auth_header":
		return "Auth Token Header"
	case "csrf_token":
		return "CSRF Token"
	case "request_signature":
		return "Request Signature"
	default:
		return strings.ReplaceAll(control, "_", " ")
	}
}
