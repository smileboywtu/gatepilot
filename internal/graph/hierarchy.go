package graph

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net"
	"net/url"
	"strings"
	"time"
)

const DefaultCompanyName = "默认主体"

// HierarchyInput describes an observed or imported URL/endpoint to be mapped into
// the 3-tier Asset Graph hierarchy: company --(owns)--> domain --(exposes)--> url (--> defense_control).
type HierarchyInput struct {
	ProjectID        string
	Company          string
	RawURL           string
	Method           string
	Name             string
	EntryType        string
	AuthMethod       string
	Tested           bool
	TaskID           string
	ObservedDefenses []string
	Metadata         map[string]any
	Now              time.Time
}

// DeterministicAssetID generates a stable hex-suffixed ID for deduplicated asset nodes and edges.
func DeterministicAssetID(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return prefix + "_" + hex.EncodeToString(sum[:6])
}

// NormalizeDomain extracts a canonical lowercased host (preserving port for local/IP targets when present).
func NormalizeDomain(rawURLOrHost string) string {
	s := strings.TrimSpace(rawURLOrHost)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			return strings.ToLower(u.Host)
		}
	}
	if idx := strings.Index(s, "/"); idx > 0 {
		s = s[:idx]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// InferCompanyFromDomain derives a default company/root-domain label when no explicit company is provided.
func InferCompanyFromDomain(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" {
		return DefaultCompanyName
	}
	host := d
	if h, _, err := net.SplitHostPort(d); err == nil {
		host = h
	}
	if host == "" {
		return DefaultCompanyName
	}
	if host == "localhost" || net.ParseIP(host) != nil {
		return host
	}
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	// Handle common two-level public suffixes like .com.cn, .co.uk, .org.cn, .net.cn
	lastTwo := parts[len(parts)-2] + "." + parts[len(parts)-1]
	switch lastTwo {
	case "com.cn", "net.cn", "org.cn", "gov.cn", "co.uk", "co.jp", "com.hk", "com.tw", "com.sg":
		if len(parts) >= 3 {
			return strings.Join(parts[len(parts)-3:], ".")
		}
	}
	return lastTwo
}

// BuildThreeTierAssets builds deterministic deduplicated company -> domain -> url (and optional defense_control)
// nodes and edges for a single URL/endpoint observation.
func BuildThreeTierAssets(in HierarchyInput) (nodes []AssetNode, edges []AssetEdge, urlNodeID string) {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	projectID := strings.TrimSpace(in.ProjectID)
	if projectID == "" {
		projectID = "global"
	}

	rawURL := strings.TrimSpace(in.RawURL)
	var parsed *url.URL
	if rawURL != "" {
		if u, err := url.Parse(rawURL); err == nil {
			parsed = u
		}
	}

	domain := ""
	if parsed != nil && parsed.Host != "" {
		domain = strings.ToLower(parsed.Host)
	}
	if domain == "" && in.Metadata != nil {
		if h, ok := in.Metadata["domain"].(string); ok && strings.TrimSpace(h) != "" {
			domain = NormalizeDomain(h)
		} else if h, ok := in.Metadata["host"].(string); ok && strings.TrimSpace(h) != "" {
			domain = NormalizeDomain(h)
		}
	}
	if domain == "" {
		domain = "unknown"
	}

	company := strings.TrimSpace(in.Company)
	if company == "" && in.Metadata != nil {
		if c, ok := in.Metadata["company"].(string); ok && strings.TrimSpace(c) != "" {
			company = strings.TrimSpace(c)
		}
	}
	if company == "" {
		company = InferCompanyFromDomain(domain)
	}

	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" && in.Metadata != nil {
		if m, ok := in.Metadata["method"].(string); ok && strings.TrimSpace(m) != "" {
			method = strings.ToUpper(strings.TrimSpace(m))
		}
	}
	if method == "" {
		method = "GET"
	}

	path := "/"
	if parsed != nil && parsed.Path != "" {
		path = parsed.Path
	} else if rawURL != "" && strings.HasPrefix(rawURL, "/") {
		path = rawURL
	}
	fullURL := rawURL
	if fullURL == "" {
		fullURL = "https://" + domain + path
	}

	urlLabel := strings.TrimSpace(in.Name)
	if urlLabel == "" {
		urlLabel = method + " " + path
	}

	entryType := strings.TrimSpace(in.EntryType)
	if entryType == "" && in.Metadata != nil {
		if et, ok := in.Metadata["entry_type"].(string); ok {
			entryType = strings.TrimSpace(et)
		}
	}
	if entryType == "" {
		entryType = "web"
	}

	authMethod := strings.TrimSpace(in.AuthMethod)
	if authMethod == "" && in.Metadata != nil {
		if am, ok := in.Metadata["auth_method"].(string); ok {
			authMethod = strings.TrimSpace(am)
		}
	}
	if authMethod == "" {
		authMethod = "unknown"
	}

	// 1. Company node
	companyID := DeterministicAssetID("comp", projectID+"|"+strings.ToLower(company))
	companyNode := AssetNode{
		ID:        companyID,
		ProjectID: projectID,
		NodeType:  NodeTypeCompany,
		Name:      company,
		Metadata: map[string]any{
			"company": company,
		},
		CreatedAt: now,
	}

	// 2. Domain node
	domainID := DeterministicAssetID("dom", projectID+"|"+strings.ToLower(company)+"|"+domain)
	domainNode := AssetNode{
		ID:        domainID,
		ProjectID: projectID,
		NodeType:  NodeTypeDomain,
		Name:      domain,
		Metadata: map[string]any{
			"company": company,
			"domain":  domain,
		},
		CreatedAt: now,
	}

	// 3. URL node
	urlNodeID = DeterministicAssetID("url", projectID+"|"+method+"|"+domain+"|"+path)
	urlMeta := make(map[string]any)
	if in.Metadata != nil {
		maps.Copy(urlMeta, in.Metadata)
	}
	urlMeta["company"] = company
	urlMeta["domain"] = domain
	urlMeta["host"] = domain
	urlMeta["path"] = path
	urlMeta["url"] = fullURL
	urlMeta["method"] = method
	urlMeta["entry_type"] = entryType
	urlMeta["auth_method"] = authMethod
	urlMeta["tested"] = in.Tested
	if strings.TrimSpace(in.TaskID) != "" {
		urlMeta["task_id"] = strings.TrimSpace(in.TaskID)
	}
	if len(in.ObservedDefenses) > 0 {
		urlMeta["observed_defenses"] = in.ObservedDefenses
	}

	urlNode := AssetNode{
		ID:        urlNodeID,
		ProjectID: projectID,
		NodeType:  NodeTypeURL,
		Name:      urlLabel,
		Metadata:  urlMeta,
		CreatedAt: now,
	}

	nodes = []AssetNode{companyNode, domainNode, urlNode}
	edges = []AssetEdge{
		{
			ID:           DeterministicAssetID("aedge", projectID+"|"+companyID+"|"+domainID+"|"+RelOwns),
			ProjectID:    projectID,
			SourceNodeID: companyID,
			TargetNodeID: domainID,
			Relation:     RelOwns,
			CreatedAt:    now,
		},
		{
			ID:           DeterministicAssetID("aedge", projectID+"|"+domainID+"|"+urlNodeID+"|"+RelExposes),
			ProjectID:    projectID,
			SourceNodeID: domainID,
			TargetNodeID: urlNodeID,
			Relation:     RelExposes,
			CreatedAt:    now,
		},
	}

	// 4. Optional defense_control leaf nodes
	for _, def := range in.ObservedDefenses {
		def = strings.TrimSpace(def)
		if def == "" {
			continue
		}
		defID := DeterministicAssetID("def", projectID+"|"+domain+"|"+def)
		nodes = append(nodes, AssetNode{
			ID:        defID,
			ProjectID: projectID,
			NodeType:  NodeTypeDefenseControl,
			Name:      FormatDefenseControlName(def),
			Metadata: map[string]any{
				"company":      company,
				"domain":       domain,
				"control_type": def,
			},
			CreatedAt: now,
		})
		edges = append(edges, AssetEdge{
			ID:           DeterministicAssetID("aedge", projectID+"|"+urlNodeID+"|"+defID+"|"+RelProtectedBy),
			ProjectID:    projectID,
			SourceNodeID: urlNodeID,
			TargetNodeID: defID,
			Relation:     RelProtectedBy,
			CreatedAt:    now,
		})
	}

	return nodes, edges, urlNodeID
}

// FormatDefenseControlName maps a canonical defense control type to a human-readable label.
func FormatDefenseControlName(control string) string {
	switch strings.ToLower(strings.TrimSpace(control)) {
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
