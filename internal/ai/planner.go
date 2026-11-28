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

// PlaybookTask represents a prioritized evaluation step planned against an AssetGraph.
type PlaybookTask struct {
	PlaybookID   string `json:"playbook_id"`
	Priority     int    `json:"priority"`
	TargetNodeID string `json:"target_node_id,omitempty"`
	EntryPoint   string `json:"entry_point"`
	AuthMethod   string `json:"auth_method"`
	Rationale    string `json:"rationale"`
}

// PlanResult is the output of Planner.RunPlan.
type PlanResult struct {
	Source string         `json:"source"` // "llm" | "deterministic"
	Tasks  []PlaybookTask `json:"tasks"`
	Notes  string         `json:"notes,omitempty"`
}

// Planner prioritizes GatePilot playbooks (PB-01 ~ PB-07) based on the project's AssetGraph.
type Planner struct {
	cfg    Config
	client *llmClient
}

// NewPlanner creates a Planner using the provided Config and optional HTTP client.
func NewPlanner(cfg Config, httpClient *http.Client) *Planner {
	return &Planner{
		cfg:    cfg,
		client: newLLMClient(cfg, httpClient),
	}
}

// RunPlan generates a prioritized list of playbooks for the given AssetGraph.
// When GATEPILOT_LLM_API_KEY is configured, it asks the OpenAI-compatible model to refine priority;
// otherwise (or on LLM error) it falls back to a deterministic rule-based planner.
func (p *Planner) RunPlan(ctx context.Context, assetGraph graph.AssetGraph) (PlanResult, error) {
	deterministic := p.deterministicPlan(assetGraph)
	if !p.cfg.Enabled() {
		return deterministic, nil
	}

	graphJSON, err := json.Marshal(assetGraph)
	if err != nil {
		return deterministic, nil
	}

	systemPrompt := `You are GatePilot's authorized registration-defense assessment planner.
Given an AssetGraph JSON, prioritize GatePilot OSS playbooks PB-01..PB-07 to identify weak links safely:
- PB-01: IP rate-limit probe
- PB-02: Device fingerprint / header spoofing probe
- PB-03: CAPTCHA presence & enforcement probe
- PB-04: Verification token / OTP replay probe
- PB-05: Email verification loop & disposable/alias probe
- PB-06: Cross-entry parity check (App vs H5 vs Web vs Email)
- PB-07: Account / credential enumeration oracle probe
Respond strictly with valid JSON matching: {"tasks":[{"playbook_id":"PB-01","priority":1,"target_node_id":"...","entry_point":"h5","auth_method":"sms","rationale":"..."}],"notes":"..."}.`

	userPrompt := fmt.Sprintf("AssetGraph:\n%s\nReturn prioritized tasks JSON.", string(graphJSON))
	raw, err := p.client.complete(ctx, systemPrompt, userPrompt)
	if err != nil {
		deterministic.Notes = fmt.Sprintf("LLM unavailable (%v); used deterministic rule-based planner.", err)
		return deterministic, nil
	}

	var llmResp struct {
		Tasks []PlaybookTask `json:"tasks"`
		Notes string         `json:"notes"`
	}
	if err := json.Unmarshal([]byte(extractJSON(raw)), &llmResp); err != nil || len(llmResp.Tasks) == 0 {
		deterministic.Notes = "LLM returned unparseable plan; used deterministic rule-based planner."
		return deterministic, nil
	}

	slices.SortStableFunc(llmResp.Tasks, func(a, b PlaybookTask) int {
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		return strings.Compare(a.PlaybookID, b.PlaybookID)
	})
	return PlanResult{
		Source: "llm",
		Tasks:  llmResp.Tasks,
		Notes:  llmResp.Notes,
	}, nil
}

func (p *Planner) deterministicPlan(assetGraph graph.AssetGraph) PlanResult {
	var (
		endpoints      []graph.AssetNode
		entryTypes     = make(map[string]struct{})
		hasEmailMethod bool
		primaryTarget  graph.AssetNode
	)

	for _, n := range assetGraph.Nodes {
		if n.NodeType == graph.NodeTypeEntryPoint {
			if et, ok := n.Metadata["entry_type"].(string); ok && et != "" {
				entryTypes[et] = struct{}{}
			}
		}
		if n.NodeType == graph.NodeTypeEndpoint {
			endpoints = append(endpoints, n)
			if primaryTarget.ID == "" {
				primaryTarget = n
			}
			if am, ok := n.Metadata["auth_method"].(string); ok && strings.EqualFold(am, "email") {
				hasEmailMethod = true
			}
		}
	}

	tasks := make([]PlaybookTask, 0, 7)
	seenPB := make(map[string]struct{})
	addTask := func(pbID string, prio int, nodeID, entry, auth, rationale string) {
		if _, ok := seenPB[pbID]; ok {
			return
		}
		seenPB[pbID] = struct{}{}
		if entry == "" {
			entry = "web"
		}
		if auth == "" {
			auth = "sms"
		}
		tasks = append(tasks, PlaybookTask{
			PlaybookID:   pbID,
			Priority:     prio,
			TargetNodeID: nodeID,
			EntryPoint:   entry,
			AuthMethod:   auth,
			Rationale:    rationale,
		})
	}

	// Inspect endpoints for missing defenses first (highest risk weak links).
	for _, ep := range endpoints {
		entry, _ := ep.Metadata["entry_type"].(string)
		auth, _ := ep.Metadata["auth_method"].(string)
		captcha, _ := ep.Metadata["captcha_field"].(string)
		deviceHdr, _ := ep.Metadata["device_header"].(string)

		if captcha == "" {
			addTask("PB-03", 1, ep.ID, entry, auth, "No CAPTCHA field observed on endpoint; high risk of automated registration abuse.")
		}
		if deviceHdr == "" {
			addTask("PB-02", 2, ep.ID, entry, auth, "No device fingerprint header observed; evaluate device identity enforcement.")
		}
		if strings.EqualFold(auth, "email") {
			addTask("PB-05", 3, ep.ID, entry, auth, "Email verification endpoint detected; verify OTP/link loop and alias/rate controls.")
		}
	}

	defaultEntry, _ := primaryTarget.Metadata["entry_type"].(string)
	defaultAuth, _ := primaryTarget.Metadata["auth_method"].(string)

	if len(entryTypes) >= 2 {
		addTask("PB-06", 2, primaryTarget.ID, "multi-entry", defaultAuth, "Multiple entry points detected; verify defense parity across App/H5/Web.")
	}

	addTask("PB-01", 3, primaryTarget.ID, defaultEntry, defaultAuth, "Baseline IP rate-limit enforcement check.")
	addTask("PB-02", 4, primaryTarget.ID, defaultEntry, defaultAuth, "Device fingerprint spoofing and header rotation check.")
	addTask("PB-03", 4, primaryTarget.ID, defaultEntry, defaultAuth, "CAPTCHA enforcement and empty/replayed token check.")
	addTask("PB-04", 5, primaryTarget.ID, defaultEntry, defaultAuth, "Verification code / token replay and TTL invalidation check.")
	if hasEmailMethod {
		addTask("PB-05", 5, primaryTarget.ID, defaultEntry, "email", "Email verification flow and alias abuse check.")
	} else {
		addTask("PB-05", 6, primaryTarget.ID, defaultEntry, "email", "Email verification channel check (if enabled).")
	}
	addTask("PB-06", 6, primaryTarget.ID, defaultEntry, defaultAuth, "Cross-entry defense parity verification.")
	addTask("PB-07", 7, primaryTarget.ID, defaultEntry, defaultAuth, "Account / credential enumeration response-oracle check.")

	slices.SortStableFunc(tasks, func(a, b PlaybookTask) int {
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		return strings.Compare(a.PlaybookID, b.PlaybookID)
	})

	return PlanResult{
		Source: "deterministic",
		Tasks:  tasks,
		Notes:  "Generated by GatePilot deterministic rule-based planner (zero external API keys required).",
	}
}
