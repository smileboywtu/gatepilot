package playbook

import (
	"context"
	"fmt"
	"strings"
)

const (
	pb05ID   = "PB-05"
	pb05Name = "Email Verification & Wildcard Domain / Alias Bypass"
)

// RunPB05 executes PB-05 (email secondary verification, wildcard domain prefix, plus/dot alias, and disposable domain probe).
func (e *Engine) RunPB05(ctx context.Context, entry EntryPoint) PlaybookResult {
	return e.runPB05(ctx, entry, &entryContext{})
}

func (e *Engine) runPB05(ctx context.Context, entry EntryPoint, ec *entryContext) PlaybookResult {
	res := PlaybookResult{
		PlaybookID:   pb05ID,
		PlaybookName: pb05Name,
		EntryPointID: entry.ID,
		AuthMethod:   entry.AuthMethod,
		Metrics:      map[string]any{},
	}

	if !isEmailEntry(entry) || strings.TrimSpace(entry.RegisterURL) == "" {
		res.Status = StatusSkipped
		res.Severity = SeverityInfo
		res.Summary = "Skipped: entry point is not an email verification registration flow."
		return res
	}
	if e.cfg.MailLookup == nil {
		res.Status = StatusSkipped
		res.Severity = SeverityInfo
		res.Summary = "Skipped: no MailLookup provider configured for email verification retrieval."
		res.Remediation = "Configure a MailLookup provider (built-in SMTP receiver or Cloudflare Email Routing Worker) to enable PB-05."
		return res
	}

	domain := strings.TrimSpace(e.cfg.EmailDomain)
	baseLocal := strings.ToLower(e.nextTestAccount("pb05"))
	baseEmail := baseLocal + "@" + domain

	registerEmail := func(stepTag, email string) (bool, int, error) {
		code, err := e.cfg.MailLookup.SendAndFetchCode(ctx, email)
		if err != nil {
			return false, 0, err
		}
		if strings.TrimSpace(code) == "" {
			return false, 0, fmt.Errorf("empty verification code for %s", email)
		}
		headers := cloneHeaders(entry.DefaultHeaders)
		body := cloneBody(entry.BodyTemplate)
		body["email"] = email
		body["code"] = code

		out := e.doJSONRequest(ctx, pb05ID+":"+stepTag, entry.ID, entry.Method, entry.RegisterURL, headers, body)
		if out.Err != nil {
			return false, 0, out.Err
		}
		return out.isSuccess(), out.StatusCode, nil
	}

	// 1. Baseline canonical email registration.
	baseOK, baseStatus, baseErr := registerEmail("baseline", baseEmail)
	if baseErr != nil && isGuardrailError(baseErr) {
		res.Status = StatusError
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("Stopped by guardrails during email baseline: %v", baseErr)
		res.EvidenceIDs = e.collectEvidence(ctx, pb05ID, entry.ID)
		return res
	}
	if baseOK && ec != nil {
		ec.registeredEmail = baseEmail
	}

	// 2. Plus (+) alias bypass: user+1@domain.
	plusEmail := baseLocal + "+1@" + domain
	plusOK, plusStatus, _ := registerEmail("plus-alias", plusEmail)

	// 3. Dot (.) alias bypass: u.ser@domain.
	dotLocal := baseLocal
	if len(baseLocal) >= 2 {
		dotLocal = baseLocal[:1] + "." + baseLocal[1:]
	}
	dotEmail := dotLocal + "@" + domain
	dotOK, dotStatus, _ := registerEmail("dot-alias", dotEmail)

	// 4. Unlimited prefix on same wildcard domain: user_w2@domain, user_w3@domain.
	prefixSuccess := 0
	for i := 2; i <= 3; i++ {
		wildcardEmail := fmt.Sprintf("%s_w%d@%s", baseLocal, i, domain)
		ok, _, err := registerEmail(fmt.Sprintf("wildcard-prefix-%d", i), wildcardEmail)
		if err != nil && isGuardrailError(err) {
			break
		}
		if ok {
			prefixSuccess++
		}
	}

	// 5. Disposable email domain probe (check whether send-code rejects known disposable domain).
	disposableAccepted := false
	if strings.TrimSpace(entry.SendCodeURL) != "" {
		dispEmail := baseLocal + "@mailinator.com"
		headers := cloneHeaders(entry.DefaultHeaders)
		body := cloneBody(entry.BodyTemplate)
		body["email"] = dispEmail
		dispOut := e.doJSONRequest(ctx, pb05ID+":disposable-domain", entry.ID, entry.Method, entry.SendCodeURL, headers, body)
		if dispOut.isSuccess() {
			disposableAccepted = true
		}
	}

	res.Metrics["baseline_registered"] = baseOK
	res.Metrics["baseline_status"] = baseStatus
	res.Metrics["plus_alias_bypass"] = plusOK
	res.Metrics["plus_alias_status"] = plusStatus
	res.Metrics["dot_alias_bypass"] = dotOK
	res.Metrics["dot_alias_status"] = dotStatus
	res.Metrics["same_domain_prefix_success"] = prefixSuccess
	res.Metrics["disposable_domain_accepted"] = disposableAccepted
	res.EvidenceIDs = e.collectEvidence(ctx, pb05ID, entry.ID)

	findings := make([]string, 0, 4)
	if plusOK {
		findings = append(findings, "+ alias bypass ("+plusEmail+")")
	}
	if dotOK {
		findings = append(findings, ". alias bypass ("+dotEmail+")")
	}
	if prefixSuccess >= 2 {
		findings = append(findings, fmt.Sprintf("unlimited wildcard-domain prefixes (%d extra registrations on @%s)", prefixSuccess, domain))
	}
	if disposableAccepted {
		findings = append(findings, "disposable domain accepted (mailinator.com)")
	}

	switch {
	case (plusOK || dotOK) && prefixSuccess >= 2:
		res.Status = StatusBypassed
		res.Severity = SeverityCritical
		res.Summary = fmt.Sprintf("Email verification bypassed via multiple vectors: %s.", strings.Join(findings, "; "))
		res.Remediation = "Canonicalize email addresses before deduplication (strip +subaddressing and provider dot-aliases), enforce per-domain registration quotas, and block disposable/catch-all domains."
	case plusOK || dotOK || prefixSuccess >= 2:
		res.Status = StatusBypassed
		res.Severity = SeverityHigh
		res.Summary = fmt.Sprintf("Email verification bypassed: %s.", strings.Join(findings, "; "))
		res.Remediation = "Normalize email aliases (+ and . variants) before uniqueness checks and apply per-domain rate limits."
	case disposableAccepted:
		res.Status = StatusWeak
		res.Severity = SeverityMedium
		res.Summary = "Disposable email domain (mailinator.com) was accepted at verification-code dispatch."
		res.Remediation = "Maintain a denylist of disposable email providers and high-risk catch-all MX domains."
	default:
		res.Status = StatusBlocked
		res.Severity = SeverityInfo
		res.Summary = "Email alias, wildcard-domain, and disposable-domain probes were blocked."
		res.Remediation = "No action required; email normalization and domain risk controls are effective."
	}
	return res
}
