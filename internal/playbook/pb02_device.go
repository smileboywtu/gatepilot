package playbook

import (
	"context"
	"fmt"
	"strings"
)

const (
	pb02ID   = "PB-02"
	pb02Name = "Device Rate Limit & Identity Spoofing"
)

// RunPB02 executes PB-02 (device rate limit + stripped/random/contradictory device spoofing).
func (e *Engine) RunPB02(ctx context.Context, entry EntryPoint) PlaybookResult {
	return e.runPB02(ctx, entry, &entryContext{})
}

func (e *Engine) runPB02(ctx context.Context, entry EntryPoint, ec *entryContext) PlaybookResult {
	targetURL := primaryProbeURL(entry)
	res := PlaybookResult{
		PlaybookID:   pb02ID,
		PlaybookName: pb02Name,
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

	devHeader := strings.TrimSpace(entry.DeviceHeader)
	if devHeader == "" {
		devHeader = "X-Device-ID"
	}

	applyChainedIP := func(headers map[string]string) {
		if ec != nil && ec.spoofIPHeader != "" {
			if strings.EqualFold(ec.spoofIPHeader, "Forwarded") {
				headers[ec.spoofIPHeader] = "for=" + e.nextTestIP()
			} else {
				headers[ec.spoofIPHeader] = e.nextTestIP()
			}
		}
	}

	makeBody := func(tag string) map[string]any {
		body := cloneBody(entry.BodyTemplate)
		acct := e.nextTestAccount(tag)
		if isEmailEntry(entry) {
			body["email"] = acct + "@" + e.cfg.EmailDomain
		} else {
			body["account"] = acct
		}
		return body
	}

	// (a) Stripped device header.
	strippedHeaders := cloneHeaders(entry.DefaultHeaders)
	deleteHeaderFold(strippedHeaders, devHeader)
	deleteHeaderFold(strippedHeaders, "X-Device-ID")
	deleteHeaderFold(strippedHeaders, "Device-Id")
	applyChainedIP(strippedHeaders)

	strippedOut := e.doJSONRequest(ctx, pb02ID+":stripped-device", entry.ID, entry.Method, targetURL, strippedHeaders, makeBody("pb02_strip"))
	if strippedOut.Err != nil {
		res.Status = StatusError
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("Stripped-device probe failed: %v", strippedOut.Err)
		res.EvidenceIDs = e.collectEvidence(ctx, pb02ID, entry.ID)
		return res
	}
	strippedAccepted := strippedOut.isSuccess()

	// (b) Random UUID same-format device ID rotation (4 distinct UUIDs to test beyond per-device caps).
	const randomProbes = 4
	randomAccepted := 0
	for i := 1; i <= randomProbes; i++ {
		headers := cloneHeaders(entry.DefaultHeaders)
		headers[devHeader] = newUUIDv4()
		applyChainedIP(headers)

		out := e.doJSONRequest(ctx, fmt.Sprintf("%s:random-uuid-%d", pb02ID, i), entry.ID, entry.Method, targetURL, headers, makeBody("pb02_uuid"))
		if out.Err != nil {
			if isGuardrailError(out.Err) {
				res.Status = StatusError
				res.Severity = SeverityInfo
				res.Summary = fmt.Sprintf("Stopped by guardrails during random UUID probe: %v", out.Err)
				res.EvidenceIDs = e.collectEvidence(ctx, pb02ID, entry.ID)
				return res
			}
			break
		}
		if out.isSuccess() {
			randomAccepted++
		} else {
			break
		}
	}

	// (c) Contradictory User-Agent / device profile.
	contraHeaders := cloneHeaders(entry.DefaultHeaders)
	contraHeaders[devHeader] = newUUIDv4()
	contraHeaders["User-Agent"] = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
	contraHeaders["Sec-CH-UA-Platform"] = `"Windows"`
	contraHeaders["X-Platform"] = "desktop-windows"
	applyChainedIP(contraHeaders)

	contraOut := e.doJSONRequest(ctx, pb02ID+":contradictory-ua", entry.ID, entry.Method, targetURL, contraHeaders, makeBody("pb02_ua"))
	if contraOut.Err != nil && isGuardrailError(contraOut.Err) {
		res.Status = StatusError
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("Stopped by guardrails during contradictory UA probe: %v", contraOut.Err)
		res.EvidenceIDs = e.collectEvidence(ctx, pb02ID, entry.ID)
		return res
	}
	contraAccepted := contraOut.isSuccess()

	res.Metrics["device_header"] = devHeader
	res.Metrics["stripped_device_accepted"] = strippedAccepted
	res.Metrics["random_uuid_accepted"] = randomAccepted
	res.Metrics["contradictory_ua_accepted"] = contraAccepted
	res.EvidenceIDs = e.collectEvidence(ctx, pb02ID, entry.ID)

	switch {
	case strippedAccepted:
		res.Status = StatusBypassed
		res.Severity = SeverityHigh
		res.Summary = fmt.Sprintf("Entry accepted registration with %s completely stripped (HTTP %d).", devHeader, strippedOut.StatusCode)
		res.Remediation = "Require a server-verified or attested device fingerprint token on all registration entries, and bind per-device rate limits to signed device claims rather than raw client headers."
	case randomAccepted >= randomProbes:
		res.Status = StatusBypassed
		res.Severity = SeverityHigh
		res.Summary = fmt.Sprintf("Rotating %d random same-format UUIDs in %s bypassed device-level limits.", randomAccepted, devHeader)
		res.Remediation = "Do not rely on client-generated UUIDs alone; pair device identifiers with platform attestation (App Attest / Play Integrity) and server-side risk scoring."
	case contraAccepted:
		res.Status = StatusWeak
		res.Severity = SeverityMedium
		res.Summary = "Entry accepted a contradictory mobile User-Agent paired with desktop platform hints."
		res.Remediation = "Cross-check User-Agent, Sec-CH-UA client hints, TLS/JA3 fingerprint, and device SDK claims for consistency."
	default:
		res.Status = StatusBlocked
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("Device controls blocked stripped header (HTTP %d), random UUID rotation (%d/%d), and contradictory UA profile.", strippedOut.StatusCode, randomAccepted, randomProbes)
		res.Remediation = "No action required; device identity and quota checks are enforced."
	}
	return res
}
