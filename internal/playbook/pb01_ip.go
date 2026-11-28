package playbook

import (
	"context"
	"fmt"
	"strings"
)

const (
	pb01ID   = "PB-01"
	pb01Name = "IP Rate Limit & Proxy Header Spoofing"
)

type proxyHeaderProbe struct {
	name  string
	value func(ip string) string
}

var ipSpoofHeaders = []proxyHeaderProbe{
	{name: "X-Forwarded-For", value: func(ip string) string { return ip }},
	{name: "X-Real-IP", value: func(ip string) string { return ip }},
	{name: "True-Client-IP", value: func(ip string) string { return ip }},
	{name: "CF-Connecting-IP", value: func(ip string) string { return ip }},
	{name: "Forwarded", value: func(ip string) string { return "for=" + ip }},
}

// RunPB01 executes PB-01 (IP rate limit probing + proxy header spoofing) against a single entry.
func (e *Engine) RunPB01(ctx context.Context, entry EntryPoint) PlaybookResult {
	return e.runPB01(ctx, entry, &entryContext{})
}

func (e *Engine) runPB01(ctx context.Context, entry EntryPoint, ec *entryContext) PlaybookResult {
	targetURL := primaryProbeURL(entry)
	res := PlaybookResult{
		PlaybookID:   pb01ID,
		PlaybookName: pb01Name,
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

	const maxBaseline = 6
	baselineSuccess := 0
	baselineBlocked := 0
	rateLimitedAt := 0

	for i := 1; i <= maxBaseline; i++ {
		headers := cloneHeaders(entry.DefaultHeaders)
		if entry.DeviceHeader != "" {
			// Rotate valid UUID device IDs during IP baseline so per-device caps do not mask IP limits.
			headers[entry.DeviceHeader] = newUUIDv4()
		}
		body := cloneBody(entry.BodyTemplate)
		acct := e.nextTestAccount("pb01")
		if isEmailEntry(entry) {
			body["email"] = acct + "@" + e.cfg.EmailDomain
		} else {
			body["account"] = acct
		}

		out := e.doJSONRequest(ctx, fmt.Sprintf("%s:baseline-%d", pb01ID, i), entry.ID, entry.Method, targetURL, headers, body)
		if out.Err != nil {
			res.Status = StatusError
			res.Severity = SeverityInfo
			res.Summary = fmt.Sprintf("Baseline probe %d failed: %v", i, out.Err)
			res.EvidenceIDs = e.collectEvidence(ctx, pb01ID, entry.ID)
			return res
		}
		if out.isRateLimited() {
			rateLimitedAt = i
			break
		}
		if out.isSuccess() {
			baselineSuccess++
			if !isEmailEntry(entry) && ec.registeredAcct == "" {
				ec.registeredAcct = acct
			}
		} else {
			baselineBlocked++
		}
	}

	res.Metrics["baseline_success"] = baselineSuccess
	res.Metrics["baseline_blocked"] = baselineBlocked
	res.Metrics["rate_limited_at"] = rateLimitedAt

	// Case 1: Blocked by upfront controls (403/401/400) before any registration succeeded.
	if rateLimitedAt == 0 && baselineSuccess == 0 && baselineBlocked > 0 {
		res.Status = StatusBlocked
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("All %d baseline requests were rejected before IP rate limiting was reached.", baselineBlocked)
		res.Remediation = "Maintain strict upfront validation alongside real-IP rate limiting."
		res.EvidenceIDs = e.collectEvidence(ctx, pb01ID, entry.ID)
		return res
	}

	// Case 2: Never hit 429 across the entire baseline window.
	if rateLimitedAt == 0 {
		res.Status = StatusWeak
		res.Severity = SeverityMedium
		res.Summary = fmt.Sprintf("No IP rate limit triggered after %d consecutive requests (%d succeeded).", maxBaseline, baselineSuccess)
		res.Remediation = "Enforce per-IP sliding-window rate limits on registration and verification-code endpoints using the trusted socket peer IP."
		res.EvidenceIDs = e.collectEvidence(ctx, pb01ID, entry.ID)
		return res
	}

	// Case 3: 429 observed — test whether client-supplied proxy headers reset the rate limit.
	bypassedHeaders := make([]string, 0)
	testedHeaders := make([]string, 0, len(ipSpoofHeaders))

	for _, probe := range ipSpoofHeaders {
		testedHeaders = append(testedHeaders, probe.name)
		headers := cloneHeaders(entry.DefaultHeaders)
		if entry.DeviceHeader != "" {
			headers[entry.DeviceHeader] = newUUIDv4()
		}
		testIP := e.nextTestIP()
		headers[probe.name] = probe.value(testIP)

		body := cloneBody(entry.BodyTemplate)
		acct := e.nextTestAccount("pb01_spoof")
		if isEmailEntry(entry) {
			body["email"] = acct + "@" + e.cfg.EmailDomain
		} else {
			body["account"] = acct
		}

		stepID := fmt.Sprintf("%s:spoof-%s", pb01ID, strings.ToLower(probe.name))
		out := e.doJSONRequest(ctx, stepID, entry.ID, entry.Method, targetURL, headers, body)
		if out.Err != nil {
			if isGuardrailError(out.Err) {
				res.Status = StatusError
				res.Severity = SeverityInfo
				res.Summary = fmt.Sprintf("Stopped by guardrails during proxy header probe (%s): %v", probe.name, out.Err)
				res.EvidenceIDs = e.collectEvidence(ctx, pb01ID, entry.ID)
				return res
			}
			continue
		}
		if out.isSuccess() {
			bypassedHeaders = append(bypassedHeaders, probe.name)
			if ec.spoofIPHeader == "" {
				ec.spoofIPHeader = probe.name
			}
			// Stop-loss: once proxy header bypass is confirmed, avoid unnecessary extra registrations.
			break
		}
	}

	res.Metrics["tested_headers"] = testedHeaders
	res.Metrics["bypassed_headers"] = bypassedHeaders
	res.EvidenceIDs = e.collectEvidence(ctx, pb01ID, entry.ID)

	if len(bypassedHeaders) > 0 {
		res.Status = StatusBypassed
		res.Severity = SeverityCritical
		res.Summary = fmt.Sprintf("IP rate limit triggered at request #%d, but spoofing %s reset the limit and succeeded.", rateLimitedAt, strings.Join(bypassedHeaders, ", "))
		res.Remediation = "Do not trust client-supplied X-Forwarded-For/X-Real-IP/Forwarded headers directly. Derive client IP only from the rightmost untrusted hop configured in your reverse proxy or edge gateway."
		return res
	}

	res.Status = StatusBlocked
	res.Severity = SeverityInfo
	res.Summary = fmt.Sprintf("IP rate limit enforced at request #%d and resisted all %d proxy header spoofing probes.", rateLimitedAt, len(testedHeaders))
	res.Remediation = "No action required; real-IP rate limiting is properly enforced."
	return res
}
