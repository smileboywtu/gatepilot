package playbook

import (
	"context"
	"os/exec"
)

// PlaybookResult status values.
const (
	StatusBlocked  = "blocked"
	StatusBypassed = "bypassed"
	StatusWeak     = "weak"
	StatusSkipped  = "skipped"
	StatusError    = "error"
)

// PlaybookResult severity values.
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
	SeverityInfo     = "info"
)

// EntryPoint describes a single registration or verification entry point to assess.
type EntryPoint struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	EntryType      string            `json:"entry_type"`      // e.g. "app", "h5", "web", "email"
	AuthMethod     string            `json:"auth_method"`     // e.g. "sms", "email", "password"
	SendCodeURL    string            `json:"send_code_url"`   // optional verification-code trigger endpoint
	RegisterURL    string            `json:"register_url"`    // registration submission endpoint
	Method         string            `json:"method"`          // HTTP method (defaults to POST)
	DefaultHeaders map[string]string `json:"default_headers"` // baseline headers for legitimate requests
	BodyTemplate   map[string]any    `json:"body_template"`   // baseline JSON body fields
	DeviceHeader   string            `json:"device_header"`   // e.g. "X-Device-ID"
	CaptchaField   string            `json:"captcha_field"`   // e.g. "captcha_token"
}

// MailLookup triggers or observes verification-code delivery for an email address
// and returns the extracted verification code. It bridges both Target Lab's
// LastEmailCode helper and internal/mail providers.
type MailLookup interface {
	SendAndFetchCode(ctx context.Context, email string) (string, error)
}

// MailLookupFunc adapts an ordinary function to the MailLookup interface.
type MailLookupFunc func(ctx context.Context, email string) (string, error)

// SendAndFetchCode invokes f(ctx, email).
func (f MailLookupFunc) SendAndFetchCode(ctx context.Context, email string) (string, error) {
	return f(ctx, email)
}

// BrowserProbeRequest configures a headless or stealth browser probe for PB-03.
type BrowserProbeRequest struct {
	EntryPoint EntryPoint `json:"entry_point"`
	Level      string     `json:"level"` // "headless_l1" or "stealth_l2"
	URL        string     `json:"url"`
}

// BrowserProbeResult captures the outcome of a browser automation probe.
type BrowserProbeResult struct {
	Available  bool   `json:"available"`
	Succeeded  bool   `json:"succeeded"`
	StatusCode int    `json:"status_code,omitempty"`
	Note       string `json:"note,omitempty"`
}

// BrowserRunner is a pluggable interface for Playwright Headless (L1) and Stealth (L2)
// browser automation checks in PB-03.
type BrowserRunner interface {
	Run(ctx context.Context, req BrowserProbeRequest) (BrowserProbeResult, error)
}

// CLIPlaywrightRunner checks for a local Playwright CLI and cleanly falls back
// when Playwright is not installed in the runtime environment.
type CLIPlaywrightRunner struct {
	Binary string
}

// Run detects Playwright availability and returns a clean fallback result if unavailable.
func (r *CLIPlaywrightRunner) Run(_ context.Context, req BrowserProbeRequest) (BrowserProbeResult, error) {
	bin := r.Binary
	if bin == "" {
		bin = "playwright"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return BrowserProbeResult{
			Available: false,
			Succeeded: false,
			Note:      "playwright CLI not installed; skipped " + req.Level + " browser probe",
		}, nil
	}
	// Playwright CLI is present, but browser-level form execution requires a target page script.
	return BrowserProbeResult{
		Available: true,
		Succeeded: false,
		Note:      "playwright CLI detected; no page script configured for " + req.Level + " API-only entry",
	}, nil
}

// PlaybookResult records the outcome of running one playbook against an entry point (or comparison).
type PlaybookResult struct {
	PlaybookID   string         `json:"playbook_id"`
	PlaybookName string         `json:"playbook_name"`
	EntryPointID string         `json:"entry_point_id"`
	AuthMethod   string         `json:"auth_method"`
	Status       string         `json:"status"`
	Severity     string         `json:"severity"`
	Summary      string         `json:"summary"`
	Remediation  string         `json:"remediation"`
	EvidenceIDs  []string       `json:"evidence_ids"`
	Metrics      map[string]any `json:"metrics,omitempty"`
}

// MatrixCell summarizes the defense posture of a single EntryPoint × AuthMethod combination.
type MatrixCell struct {
	EntryPointID     string            `json:"entry_point_id"`
	EntryName        string            `json:"entry_name"`
	EntryType        string            `json:"entry_type"`
	AuthMethod       string            `json:"auth_method"`
	Score            int               `json:"score"`
	Blocked          int               `json:"blocked"`
	Weak             int               `json:"weak"`
	Bypassed         int               `json:"bypassed"`
	PlaybookStatuses map[string]string `json:"playbook_statuses"`
	IsWeakestLink    bool              `json:"is_weakest_link"`
}

// RunReport aggregates all playbook results, the multi-entry comparison matrix,
// overall defense score, weakest link, and total request budget consumed.
type RunReport struct {
	RunID        string           `json:"run_id"`
	ProjectID    string           `json:"project_id"`
	Results      []PlaybookResult `json:"results"`
	Matrix       []MatrixCell     `json:"matrix"`
	Score        int              `json:"score"`
	WeakestLink  string           `json:"weakest_link"`
	RequestsUsed int              `json:"requests_used"`
}
