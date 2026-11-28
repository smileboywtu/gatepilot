package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/smileboywtu/gatepilot/internal/graph"
)

// SynthesisInput provides assessment outcomes to the Synthesizer.
type SynthesisInput struct {
	ProjectName string                  `json:"project_name"`
	Score       int                     `json:"score"`
	WeakestLink string                  `json:"weakest_link"`
	Findings    []graph.Finding         `json:"findings"`
	Steps       []graph.ExplorationStep `json:"steps,omitempty"`
}

// SynthesisResult contains executive summary and remediation advice.
type SynthesisResult struct {
	Source                string            `json:"source"` // "llm" | "deterministic"
	ExecutiveSummary      string            `json:"executive_summary"`
	PriorityActions       []string          `json:"priority_actions"`
	RemediationByPlaybook map[string]string `json:"remediation_by_playbook"`
}

// Synthesizer produces executive summaries and tailored remediation guidance for an assessment run.
type Synthesizer struct {
	cfg    Config
	client *llmClient
}

// NewSynthesizer creates a Synthesizer using the provided Config and optional HTTP client.
func NewSynthesizer(cfg Config, httpClient *http.Client) *Synthesizer {
	return &Synthesizer{
		cfg:    cfg,
		client: newLLMClient(cfg, httpClient),
	}
}

// SynthesizeReport generates tailored executive advice via an OpenAI-compatible endpoint when
// GATEPILOT_LLM_API_KEY is configured, or falls back cleanly to a deterministic rule-based synthesizer.
func (s *Synthesizer) SynthesizeReport(ctx context.Context, input SynthesisInput) (SynthesisResult, error) {
	deterministic := s.deterministicSynthesize(input)
	if !s.cfg.Enabled() {
		return deterministic, nil
	}

	rawInput, err := json.Marshal(input)
	if err != nil {
		return deterministic, nil
	}

	systemPrompt := `You are GatePilot's defensive security advisor for authorized registration abuse assessments.
Given the run score, weakest link, and findings JSON, produce concise, actionable remediation guidance.
Respond strictly with valid JSON matching:
{"executive_summary":"...","priority_actions":["..."],"remediation_by_playbook":{"PB-01":"..."}}.`

	userPrompt := fmt.Sprintf("Assessment results:\n%s\nGenerate executive remediation JSON.", string(rawInput))
	raw, err := s.client.complete(ctx, systemPrompt, userPrompt)
	if err != nil {
		return deterministic, nil
	}

	var llmResp struct {
		ExecutiveSummary      string            `json:"executive_summary"`
		PriorityActions       []string          `json:"priority_actions"`
		RemediationByPlaybook map[string]string `json:"remediation_by_playbook"`
	}
	if err := json.Unmarshal([]byte(extractJSON(raw)), &llmResp); err != nil || strings.TrimSpace(llmResp.ExecutiveSummary) == "" {
		return deterministic, nil
	}

	if llmResp.RemediationByPlaybook == nil {
		llmResp.RemediationByPlaybook = deterministic.RemediationByPlaybook
	}
	if len(llmResp.PriorityActions) == 0 {
		llmResp.PriorityActions = deterministic.PriorityActions
	}

	return SynthesisResult{
		Source:                "llm",
		ExecutiveSummary:      strings.TrimSpace(llmResp.ExecutiveSummary),
		PriorityActions:       llmResp.PriorityActions,
		RemediationByPlaybook: llmResp.RemediationByPlaybook,
	}, nil
}

func (s *Synthesizer) deterministicSynthesize(input SynthesisInput) SynthesisResult {
	project := input.ProjectName
	if project == "" {
		project = "Target Application"
	}

	band := "strong"
	switch {
	case input.Score < 40:
		band = "critical"
	case input.Score < 70:
		band = "weak"
	case input.Score < 85:
		band = "moderate"
	}

	critCount, highCount, medCount := 0, 0, 0
	for _, f := range input.Findings {
		switch strings.ToLower(f.Severity) {
		case graph.SeverityCritical:
			critCount++
		case graph.SeverityHigh:
			highCount++
		case graph.SeverityMedium:
			medCount++
		}
	}

	weakest := input.WeakestLink
	if weakest == "" {
		weakest = "none identified"
	}

	summary := fmt.Sprintf(
		"%s achieved a registration defense score of %d/100 (%s posture) with %d critical, %d high, and %d medium findings. Primary weak link: %s.",
		project, input.Score, band, critCount, highCount, medCount, weakest,
	)

	// Sort findings by severity descending for priority actions.
	sorted := slices.Clone(input.Findings)
	slices.SortStableFunc(sorted, func(a, b graph.Finding) int {
		return severityRank(b.Severity) - severityRank(a.Severity)
	})

	actions := make([]string, 0, 5)
	remediationByPB := make(map[string]string)

	for _, f := range sorted {
		advice := strings.TrimSpace(f.Remediation)
		if advice == "" {
			advice = defaultRemediationForPlaybook(f.PlaybookID)
		}
		if _, exists := remediationByPB[f.PlaybookID]; !exists && f.PlaybookID != "" {
			remediationByPB[f.PlaybookID] = advice
		}
		if len(actions) < 5 && (strings.EqualFold(f.Severity, graph.SeverityCritical) || strings.EqualFold(f.Severity, graph.SeverityHigh) || strings.EqualFold(f.Severity, graph.SeverityMedium)) {
			actions = append(actions, fmt.Sprintf("[%s] %s (%s/%s): %s", strings.ToUpper(f.Severity), f.PlaybookID, f.EntryPoint, f.AuthMethod, advice))
		}
	}

	if len(actions) == 0 {
		actions = append(actions, "Maintain current defense controls and schedule periodic regression retests after frontend/API releases.")
	}

	return SynthesisResult{
		Source:                "deterministic",
		ExecutiveSummary:      summary,
		PriorityActions:       actions,
		RemediationByPlaybook: remediationByPB,
	}
}

func severityRank(sev string) int {
	switch strings.ToLower(sev) {
	case graph.SeverityCritical:
		return 5
	case graph.SeverityHigh:
		return 4
	case graph.SeverityMedium:
		return 3
	case graph.SeverityLow:
		return 2
	case graph.SeverityInfo:
		return 1
	default:
		return 0
	}
}

func defaultRemediationForPlaybook(pbID string) string {
	switch strings.ToUpper(pbID) {
	case "PB-01":
		return "Enforce sliding-window IP + CIDR rate limiting at the API gateway and backend with HTTP 429 responses."
	case "PB-02":
		return "Require server-verified device attestation/signed tokens rather than trusting client-supplied device headers."
	case "PB-03":
		return "Enforce server-side CAPTCHA / Turnstile verification before issuing OTPs or creating accounts on every entry point."
	case "PB-04":
		return "Bind verification tokens to single-use state, short TTL (<=5 min), and atomic invalidation upon first consumption."
	case "PB-05":
		return "Normalize email aliases (plus-addressing/dots), block disposable domains, and rate-limit verification emails per recipient and IP."
	case "PB-06":
		return "Unify registration risk-control middleware across App, H5, Web, and Email entry points to eliminate weak-link parity gaps."
	case "PB-07":
		return "Return uniform responses and consistent timing for existing vs non-existing accounts to prevent credential enumeration."
	default:
		return "Harden registration risk controls, enforce server-side validation, and retest to confirm remediation."
	}
}
