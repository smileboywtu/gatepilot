package db

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

// TargetRecord represents a canonical assessment target grouped by main_domain (eTLD+1),
// while preserving all observed subdomains/hosts under that main_domain.
type TargetRecord struct {
	ID          string    `json:"id"`
	MainDomain  string    `json:"main_domain"`
	Company     string    `json:"company"`
	Hosts       []string  `json:"hosts"`
	FirstSeenAt time.Time `json:"first_seen_at"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	LastTaskID  string    `json:"last_task_id,omitempty"`
	LastScore   int       `json:"last_score"`
	LastSummary string    `json:"last_summary,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TaskTargetRecord tracks which tasks covered which targets (and with what host/URL).
type TaskTargetRecord struct {
	TaskID     string    `json:"task_id"`
	TargetID   string    `json:"target_id"`
	MainDomain string    `json:"main_domain"`
	Host       string    `json:"host"`
	TargetURL  string    `json:"target_url"`
	CoveredAt  time.Time `json:"covered_at"`
}

// TaskAssetRecord tracks per-task asset test coverage so global assets do not leak tested=true across tasks.
type TaskAssetRecord struct {
	TaskID   string     `json:"task_id"`
	AssetID  string     `json:"asset_id"`
	TargetID string     `json:"target_id,omitempty"`
	Tested   bool       `json:"tested"`
	TestedAt *time.Time `json:"tested_at,omitempty"`
}

// AssessmentRunRecord mirrors assessment_runs to satisfy findings.run_id FK constraints reliably.
type AssessmentRunRecord struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	Status       string     `json:"status"`
	Score        int        `json:"score"`
	RequestsUsed int        `json:"requests_used"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

// FindingEvidenceItem stores structured evidence attached to a centralized finding.
type FindingEvidenceItem struct {
	TaskID     string    `json:"task_id"`
	TrafficIDs []string  `json:"traffic_ids,omitempty"`
	Summary    string    `json:"summary,omitempty"`
	RecordedAt time.Time `json:"recorded_at"`
}

// CentralFinding represents a deduplicated, target-scoped vulnerability stored in the findings table.
type CentralFinding struct {
	ID           string                `json:"id"`
	ProjectID    string                `json:"project_id"`
	RunID        string                `json:"run_id"`
	TargetID     string                `json:"target_id"`
	MainDomain   string                `json:"main_domain"`
	Host         string                `json:"host"`
	Path         string                `json:"path"`
	ParamName    string                `json:"param_name,omitempty"`
	VulnType     string                `json:"vuln_type"`
	Fingerprint  string                `json:"fingerprint"`
	Status       string                `json:"status"`        // open | fixed | regressed
	RetestStatus string                `json:"retest_status"` // synced with status
	Severity     string                `json:"severity"`      // critical | high | medium | low | info
	Title        string                `json:"title"`
	EntryPoint   string                `json:"entry_point"`
	AuthMethod   string                `json:"auth_method"`
	Summary      string                `json:"summary"`
	Remediation  string                `json:"remediation"`
	AssetID      string                `json:"asset_id,omitempty"`
	SourceTaskID string                `json:"source_task_id"`
	LastTaskID   string                `json:"last_task_id"`
	VerifyCount  int                   `json:"verify_count"`
	EvidenceIDs  []string              `json:"evidence_ids"`
	Evidence     []FindingEvidenceItem `json:"evidence"`
	RetestNote   string                `json:"retest_note,omitempty"`
	FirstSeenAt  time.Time             `json:"first_seen_at"`
	LastSeenAt   time.Time             `json:"last_seen_at"`
	RetestedAt   *time.Time            `json:"retested_at,omitempty"`
	CreatedAt    time.Time             `json:"created_at"`
}

// FindingQuery filters centralized findings by target, status, severity, or task.
type FindingQuery struct {
	TargetID   string
	MainDomain string
	TaskID     string
	Status     string // open | fixed | regressed | "" (all)
	Severity   string // critical | high | medium | low | info | "" (all)
	Limit      int
}

// FindingStatusHistoryRecord is an immutable audit trail entry for finding status changes.
type FindingStatusHistoryRecord struct {
	ID         string    `json:"id"`
	FindingID  string    `json:"finding_id"`
	TaskID     string    `json:"task_id,omitempty"`
	FromStatus string    `json:"from_status,omitempty"`
	ToStatus   string    `json:"to_status"`
	Reason     string    `json:"reason,omitempty"`
	ChangedBy  string    `json:"changed_by"`
	Operator   string    `json:"operator"`
	CreatedAt  time.Time `json:"created_at"`
}

// FindingTriagePatch describes manual triage updates (status and/or severity) to a finding.
type FindingTriagePatch struct {
	Status   string
	Severity string
	Reason   string
	Operator string
	TaskID   string
}

// ExtractMainDomain normalizes rawURLOrHost into (mainDomain, host).
// Examples:
//   - "https://www.acme.example/login" -> ("acme.example", "www.acme.example")
//   - "api.v2.example.com.cn:8443"    -> ("example.com.cn", "api.v2.example.com.cn:8443")
//   - "http://127.0.0.1:18888/reg"    -> ("127.0.0.1", "127.0.0.1:18888")
func ExtractMainDomain(rawURLOrHost string) (mainDomain, host string) {
	s := strings.TrimSpace(rawURLOrHost)
	if s == "" {
		return "", ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			host = strings.ToLower(strings.TrimSpace(u.Host))
		}
	}
	if host == "" {
		// Strip leading HTTP method if present (e.g., "POST https://a.com/x")
		if fields := strings.Fields(s); len(fields) >= 2 && strings.Contains(fields[1], "://") {
			if u, err := url.Parse(fields[1]); err == nil && u.Host != "" {
				host = strings.ToLower(strings.TrimSpace(u.Host))
			}
		}
	}
	if host == "" {
		candidate := s
		if idx := strings.Index(candidate, "/"); idx > 0 {
			candidate = candidate[:idx]
		}
		if idx := strings.Index(candidate, "?"); idx > 0 {
			candidate = candidate[:idx]
		}
		host = strings.ToLower(strings.TrimSpace(candidate))
	}
	if host == "" || strings.HasPrefix(host, "/") {
		return "", ""
	}
	hostNoPort := host
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		hostNoPort = h
	}
	hostNoPort = strings.Trim(hostNoPort, "[]")
	if hostNoPort == "" {
		return "", ""
	}
	if hostNoPort == "localhost" || net.ParseIP(hostNoPort) != nil {
		return hostNoPort, host
	}
	parts := strings.Split(hostNoPort, ".")
	if len(parts) <= 2 {
		return hostNoPort, host
	}
	lastTwo := parts[len(parts)-2] + "." + parts[len(parts)-1]
	switch lastTwo {
	case "com.cn", "net.cn", "org.cn", "gov.cn", "edu.cn", "co.uk", "org.uk", "co.jp", "com.hk", "com.tw", "com.sg", "com.au":
		if len(parts) >= 3 {
			return strings.Join(parts[len(parts)-3:], "."), host
		}
	}
	return lastTwo, host
}

// DeterministicTargetID returns a stable primary key for a normalized main_domain.
func DeterministicTargetID(mainDomain string) string {
	norm := strings.ToLower(strings.TrimSpace(mainDomain))
	sum := sha256.Sum256([]byte("target|" + norm))
	return "tgt_" + hex.EncodeToString(sum[:6])
}

// DeterministicHistoryID builds a stable audit entry ID for idempotent backfill.
func DeterministicHistoryID(parts ...string) string {
	sum := sha256.Sum256([]byte("fhist|" + strings.Join(parts, "|")))
	return "fhist_" + hex.EncodeToString(sum[:8])
}

// ComputeFindingFingerprint computes the canonical deduplication key from (host, path, paramName, vulnType).
func ComputeFindingFingerprint(host, path, paramName, vulnType string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	p := normalizeFindingPath(path)
	param := strings.ToLower(strings.TrimSpace(paramName))
	vt := strings.ToLower(strings.TrimSpace(vulnType))
	if vt == "" {
		vt = "generic_auth_weakness"
	}
	raw := h + "|" + p + "|" + param + "|" + vt
	sum := sha256.Sum256([]byte(raw))
	return "fp_" + hex.EncodeToString(sum[:12])
}

// normalizeFindingPath canonicalizes an endpoint path for stable fingerprinting.
func normalizeFindingPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "/"
	}
	// Strip leading HTTP method like "POST /api/auth/register"
	if fields := strings.Fields(s); len(fields) >= 2 && isLikelyMethod(fields[0]) {
		s = fields[1]
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Path
		}
	}
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "/"
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	if len(s) > 1 {
		s = strings.TrimRight(s, "/")
	}
	return strings.ToLower(s)
}

func isLikelyMethod(tok string) bool {
	switch strings.ToUpper(strings.TrimSpace(tok)) {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		return true
	default:
		return false
	}
}

// ExtractFindingLocation extracts normalized (host, path, paramName) from targetURL, entryPoint, and summary.
func ExtractFindingLocation(targetURL, entryPoint, summary string) (host, path, paramName string) {
	_, fallbackHost := ExtractMainDomain(targetURL)
	ep := strings.TrimSpace(entryPoint)
	if fields := strings.Fields(ep); len(fields) >= 2 && isLikelyMethod(fields[0]) {
		ep = fields[1]
	}
	if strings.Contains(ep, "://") {
		if u, err := url.Parse(ep); err == nil {
			if u.Host != "" {
				host = strings.ToLower(u.Host)
			}
			path = normalizeFindingPath(u.Path)
			if q := u.Query(); len(q) > 0 {
				keys := make([]string, 0, len(q))
				for k := range q {
					keys = append(keys, strings.ToLower(strings.TrimSpace(k)))
				}
				slices.Sort(keys)
				paramName = keys[0]
			}
		}
	} else {
		path = normalizeFindingPath(ep)
		if idx := strings.Index(ep, "?"); idx >= 0 && idx+1 < len(ep) {
			if q, err := url.ParseQuery(ep[idx+1:]); err == nil && len(q) > 0 {
				keys := make([]string, 0, len(q))
				for k := range q {
					keys = append(keys, strings.ToLower(strings.TrimSpace(k)))
				}
				slices.Sort(keys)
				paramName = keys[0]
			}
		}
	}
	if host == "" {
		host = fallbackHost
	}
	if paramName == "" {
		paramName = inferKeyParamName(entryPoint + " " + summary)
	}
	return host, path, paramName
}

func inferKeyParamName(text string) string {
	low := strings.ToLower(text)
	candidates := []string{
		"x-forwarded-for", "x-real-ip", "captcha", "ticket", "sms_code", "verify_code",
		"email", "username", "phone", "mobile", "password", "token", "device_id",
	}
	for _, c := range candidates {
		if strings.Contains(low, c) {
			return c
		}
	}
	return ""
}

// InferVulnType derives a stable canonical vulnerability class / CWE tag when not explicitly supplied.
func InferVulnType(title, summary, entryPoint, authMethod string) string {
	combined := strings.ToLower(title + " " + summary + " " + entryPoint)
	switch {
	case strings.Contains(combined, "cwe-"):
		// Preserve explicit CWE code if present.
		idx := strings.Index(combined, "cwe-")
		end := idx + 4
		for end < len(combined) && combined[end] >= '0' && combined[end] <= '9' {
			end++
		}
		if end > idx+4 {
			return combined[idx:end]
		}
	case strings.Contains(combined, "枚举") || strings.Contains(combined, "enum") || strings.Contains(combined, "oracle"):
		return "cwe-204:account_enumeration"
	case strings.Contains(combined, "validator") || strings.Contains(combined, "结构体") || strings.Contains(combined, "回显") || strings.Contains(combined, "信息泄露") || strings.Contains(combined, "版本号"):
		return "cwe-209:error_info_disclosure"
	case strings.Contains(combined, "x-forwarded-for") || strings.Contains(combined, "代理头") || strings.Contains(combined, "xff"):
		return "cwe-290:ip_header_spoofing"
	case strings.Contains(combined, "人机") || strings.Contains(combined, "captcha") || strings.Contains(combined, "验证码") || strings.Contains(combined, "自动化注册"):
		return "cwe-799:missing_captcha_or_verification"
	case strings.Contains(combined, "频控") || strings.Contains(combined, "限流") || strings.Contains(combined, "rate limit") || strings.Contains(combined, "429"):
		return "cwe-307:weak_rate_limit"
	case strings.Contains(combined, "cookie") || strings.Contains(combined, "samesite") || strings.Contains(combined, "httponly") || strings.Contains(combined, "会话") || strings.Contains(combined, "session"):
		return "cwe-384:session_cookie_weakness"
	case strings.Contains(combined, "未鉴权") || strings.Contains(combined, "无鉴权") || strings.Contains(combined, "unauth") || strings.Contains(combined, "越权"):
		return "cwe-284:improper_access_control"
	case strings.Contains(combined, "邮箱") && (strings.Contains(combined, "未验证") || strings.Contains(combined, "零邮箱") || strings.Contains(combined, "一次性")):
		return "cwe-287:missing_email_verification"
	case strings.Contains(combined, "设备") || strings.Contains(combined, "fingerprint") || strings.Contains(combined, "指纹"):
		return "cwe-799:missing_device_risk_control"
	}
	// Stable fallback hash of normalized title + auth_method
	normTitle := strings.ToLower(strings.TrimSpace(title))
	if normTitle == "" {
		normTitle = strings.ToLower(strings.TrimSpace(authMethod))
	}
	sum := sha256.Sum256([]byte(normTitle))
	return "custom:" + hex.EncodeToString(sum[:4])
}

// NormalizeFindingStatus maps status variants into open | fixed | regressed | duplicate | false_positive | ignored.
func NormalizeFindingStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fixed":
		return "fixed"
	case "regressed":
		return "regressed"
	case "duplicate":
		return "duplicate"
	case "false_positive":
		return "false_positive"
	case "ignored":
		return "ignored"
	default:
		return "open"
	}
}

// IsValidFindingStatus reports whether raw is an explicit supported finding status.
func IsValidFindingStatus(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "open", "fixed", "regressed", "duplicate", "false_positive", "ignored":
		return true
	default:
		return false
	}
}

// IsExcludedFindingStatus reports whether a status represents a non-active triaged finding
// that should be excluded from open counts and Planner historical injection.
func IsExcludedFindingStatus(raw string) bool {
	switch NormalizeFindingStatus(raw) {
	case "duplicate", "false_positive", "ignored":
		return true
	default:
		return false
	}
}

// NormalizeFindingSeverity maps severity variants into critical | high | medium | low | info.
func NormalizeFindingSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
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

// IsValidFindingSeverity reports whether raw is an explicit supported finding severity.
func IsValidFindingSeverity(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "high", "medium", "low", "info":
		return true
	default:
		return false
	}
}

// SeverityRank returns sort weight (higher = more severe).
func SeverityRank(sev string) int {
	switch NormalizeFindingSeverity(sev) {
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

// MergeUniqueStrings returns a sorted deduplicated slice of non-empty strings.
func MergeUniqueStrings(existing, incoming []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	for _, s := range existing {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range incoming {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}
