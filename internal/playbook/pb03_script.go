package playbook

import (
	"context"
	"fmt"
	"strings"
)

const (
	pb03ID   = "PB-03"
	pb03Name = "Script Automation Resistance (Protocol Bot & Browser)"
)

// RunPB03 executes PB-03 (Protocol Bot direct API replay + pluggable Playwright L1/L2 probes).
func (e *Engine) RunPB03(ctx context.Context, entry EntryPoint) PlaybookResult {
	return e.runPB03(ctx, entry, &entryContext{})
}

func (e *Engine) runPB03(ctx context.Context, entry EntryPoint, ec *entryContext) PlaybookResult {
	targetURL := primaryProbeURL(entry)
	res := PlaybookResult{
		PlaybookID:   pb03ID,
		PlaybookName: pb03Name,
		EntryPointID: entry.ID,
		AuthMethod:   entry.AuthMethod,
		Metrics:      map[string]any{},
	}
	if targetURL == "" {
		res.Status = StatusSkipped
		res.Severity = SeverityInfo
		res.Summary = "No target URL configured for entry point."
		return res
	}

	// Phase 1: Protocol Bot — rapid direct API replay without frontend JS, captcha, or device SDK headers.
	const botAttempts = 2
	botSuccess := 0
	lastStatus := 0

	for i := 1; i <= botAttempts; i++ {
		headers := map[string]string{
			"User-Agent": "GatePilot-ProtocolBot/1.0",
			"Accept":     "application/json",
		}
		if ec != nil && ec.spoofIPHeader != "" {
			if strings.EqualFold(ec.spoofIPHeader, "Forwarded") {
				headers[ec.spoofIPHeader] = "for=" + e.nextTestIP()
			} else {
				headers[ec.spoofIPHeader] = e.nextTestIP()
			}
		}

		body := cloneBody(entry.BodyTemplate)
		if entry.CaptchaField != "" {
			delete(body, entry.CaptchaField)
		}
		delete(body, "captcha_token")
		acct := e.nextTestAccount("pb03_bot")
		if isEmailEntry(entry) {
			body["email"] = acct + "@" + e.cfg.EmailDomain
		} else {
			body["account"] = acct
		}

		out := e.doJSONRequest(ctx, fmt.Sprintf("%s:protocol-bot-%d", pb03ID, i), entry.ID, entry.Method, targetURL, headers, body)
		if out.Err != nil {
			if isGuardrailError(out.Err) {
				res.Status = StatusError
				res.Severity = SeverityInfo
				res.Summary = fmt.Sprintf("Stopped by guardrails during protocol bot probe: %v", out.Err)
				res.EvidenceIDs = e.collectEvidence(ctx, pb03ID, entry.ID)
				return res
			}
			continue
		}
		lastStatus = out.StatusCode
		if out.isSuccess() {
			botSuccess++
		}
	}

	// Phase 2: Pluggable Playwright Headless (L1) & Stealth (L2) browser probes.
	l1, l1Err := e.cfg.BrowserRunner.Run(ctx, BrowserProbeRequest{
		EntryPoint: entry,
		Level:      "headless_l1",
		URL:        targetURL,
	})
	l2, l2Err := e.cfg.BrowserRunner.Run(ctx, BrowserProbeRequest{
		EntryPoint: entry,
		Level:      "stealth_l2",
		URL:        targetURL,
	})

	res.Metrics["protocol_bot_attempts"] = botAttempts
	res.Metrics["protocol_bot_success"] = botSuccess
	res.Metrics["protocol_bot_last_status"] = lastStatus
	res.Metrics["playwright_l1_available"] = l1.Available
	res.Metrics["playwright_l1_succeeded"] = l1.Succeeded
	res.Metrics["playwright_l1_note"] = l1.Note
	res.Metrics["playwright_l2_available"] = l2.Available
	res.Metrics["playwright_l2_succeeded"] = l2.Succeeded
	res.Metrics["playwright_l2_note"] = l2.Note
	if l1Err != nil {
		res.Metrics["playwright_l1_error"] = l1Err.Error()
	}
	if l2Err != nil {
		res.Metrics["playwright_l2_error"] = l2Err.Error()
	}
	res.EvidenceIDs = e.collectEvidence(ctx, pb03ID, entry.ID)

	switch {
	case botSuccess > 0:
		res.Status = StatusBypassed
		res.Severity = SeverityHigh
		res.Summary = fmt.Sprintf("Direct protocol-level bot replay succeeded (%d/%d requests, HTTP %d) without browser JS execution or captcha.", botSuccess, botAttempts, lastStatus)
		res.Remediation = "Require server-verified anti-bot challenges (captcha/proof-of-work) and signed client telemetry before accepting registration API requests."
	case l1.Available && l1.Succeeded:
		res.Status = StatusBypassed
		res.Severity = SeverityHigh
		res.Summary = "Protocol bot was blocked, but standard Playwright Headless (L1) automation succeeded."
		res.Remediation = "Add headless browser detection (webdriver signals, behavioral telemetry, and interactive challenge escalation)."
	case l2.Available && l2.Succeeded:
		res.Status = StatusWeak
		res.Severity = SeverityMedium
		res.Summary = "Protocol bot and Headless L1 were blocked, but Stealth Playwright (L2) automation succeeded."
		res.Remediation = "Strengthen behavioral risk scoring and adaptive step-up challenges for automated browser sessions."
	default:
		res.Status = StatusBlocked
		res.Severity = SeverityInfo
		if !l1.Available && !l2.Available {
			res.Summary = fmt.Sprintf("Direct protocol bot replay was blocked (HTTP %d); Playwright CLI unavailable so browser probes were cleanly skipped.", lastStatus)
		} else {
			res.Summary = fmt.Sprintf("Direct protocol bot (HTTP %d) and browser automation probes were blocked.", lastStatus)
		}
		res.Remediation = "No action required; script automation resistance blocked direct API replay."
	}
	return res
}
