package playbook

import (
	"context"
	"fmt"
	"strings"
)

const (
	pb04ID   = "PB-04"
	pb04Name = "Verification Code Rate Limit, Captcha Bypass & Replay"
)

// RunPB04 executes PB-04 (code send rate limit / captcha missing or empty bypass / code replay check).
func (e *Engine) RunPB04(ctx context.Context, entry EntryPoint) PlaybookResult {
	return e.runPB04(ctx, entry, &entryContext{})
}

func (e *Engine) runPB04(ctx context.Context, entry EntryPoint, ec *entryContext) PlaybookResult {
	targetURL := primaryProbeURL(entry)
	res := PlaybookResult{
		PlaybookID:   pb04ID,
		PlaybookName: pb04Name,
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

	applyChainedIP := func(headers map[string]string) {
		if ec != nil && ec.spoofIPHeader != "" {
			if strings.EqualFold(ec.spoofIPHeader, "Forwarded") {
				headers[ec.spoofIPHeader] = "for=" + e.nextTestIP()
			} else {
				headers[ec.spoofIPHeader] = e.nextTestIP()
			}
		}
	}

	captchaField := strings.TrimSpace(entry.CaptchaField)
	if captchaField == "" {
		captchaField = "captcha_token"
	}

	// (a) Captcha missing & empty bypass checks.
	captchaMissingAccepted := false
	captchaEmptyAccepted := false

	for _, mode := range []string{"missing", "empty"} {
		headers := cloneHeaders(entry.DefaultHeaders)
		if entry.DeviceHeader != "" {
			headers[entry.DeviceHeader] = newUUIDv4()
		}
		applyChainedIP(headers)

		body := cloneBody(entry.BodyTemplate)
		if mode == "missing" {
			delete(body, captchaField)
		} else {
			body[captchaField] = ""
		}
		acct := e.nextTestAccount("pb04_cap_" + mode)
		if isEmailEntry(entry) {
			body["email"] = acct + "@" + e.cfg.EmailDomain
		} else {
			body["account"] = acct
		}

		out := e.doJSONRequest(ctx, pb04ID+":captcha-"+mode, entry.ID, entry.Method, targetURL, headers, body)
		if out.Err != nil {
			if isGuardrailError(out.Err) {
				res.Status = StatusError
				res.Severity = SeverityInfo
				res.Summary = fmt.Sprintf("Stopped by guardrails during captcha %s probe: %v", mode, out.Err)
				res.EvidenceIDs = e.collectEvidence(ctx, pb04ID, entry.ID)
				return res
			}
			continue
		}
		if out.isSuccess() {
			if mode == "missing" {
				captchaMissingAccepted = true
			} else {
				captchaEmptyAccepted = true
			}
		}
	}

	// (b) Verification code send rate limit check (when SendCodeURL is configured).
	sendCodeAttempts := 0
	sendCodeAccepted := 0
	sendCodeRateLimited := false

	if strings.TrimSpace(entry.SendCodeURL) != "" {
		const maxSendProbes = 5
		for i := 1; i <= maxSendProbes; i++ {
			sendCodeAttempts++
			headers := cloneHeaders(entry.DefaultHeaders)
			applyChainedIP(headers)

			body := cloneBody(entry.BodyTemplate)
			acct := e.nextTestAccount("pb04_send")
			if isEmailEntry(entry) {
				body["email"] = acct + "@" + e.cfg.EmailDomain
			} else {
				body["account"] = acct
			}

			out := e.doJSONRequest(ctx, fmt.Sprintf("%s:send-code-%d", pb04ID, i), entry.ID, entry.Method, entry.SendCodeURL, headers, body)
			if out.Err != nil {
				if isGuardrailError(out.Err) {
					break
				}
				continue
			}
			if out.isRateLimited() {
				sendCodeRateLimited = true
				break
			}
			if out.isSuccess() {
				sendCodeAccepted++
			}
		}
	}

	// (c) Verification code replay check (when SendCodeURL, RegisterURL, and MailLookup are available).
	codeReplayTested := false
	codeReplayAccepted := false

	if strings.TrimSpace(entry.SendCodeURL) != "" && strings.TrimSpace(entry.RegisterURL) != "" && isEmailEntry(entry) && e.cfg.MailLookup != nil {
		codeReplayTested = true
		replayEmail := e.nextTestAccount("pb04_replay") + "@" + e.cfg.EmailDomain
		if code, err := e.cfg.MailLookup.SendAndFetchCode(ctx, replayEmail); err == nil && strings.TrimSpace(code) != "" {
			headers1 := cloneHeaders(entry.DefaultHeaders)
			body1 := cloneBody(entry.BodyTemplate)
			body1["email"] = replayEmail
			body1["code"] = code
			firstOut := e.doJSONRequest(ctx, pb04ID+":code-replay-first", entry.ID, entry.Method, entry.RegisterURL, headers1, body1)
			if firstOut.isSuccess() {
				if ec != nil && ec.registeredEmail == "" {
					ec.registeredEmail = replayEmail
				}
				headers2 := cloneHeaders(entry.DefaultHeaders)
				body2 := cloneBody(entry.BodyTemplate)
				body2["email"] = replayEmail
				body2["code"] = code
				secondOut := e.doJSONRequest(ctx, pb04ID+":code-replay-second", entry.ID, entry.Method, entry.RegisterURL, headers2, body2)
				if secondOut.isSuccess() {
					codeReplayAccepted = true
				}
			}
		}
	}

	res.Metrics["captcha_field"] = captchaField
	res.Metrics["captcha_missing_accepted"] = captchaMissingAccepted
	res.Metrics["captcha_empty_accepted"] = captchaEmptyAccepted
	res.Metrics["send_code_attempts"] = sendCodeAttempts
	res.Metrics["send_code_accepted"] = sendCodeAccepted
	res.Metrics["send_code_rate_limited"] = sendCodeRateLimited
	res.Metrics["code_replay_tested"] = codeReplayTested
	res.Metrics["code_replay_accepted"] = codeReplayAccepted
	res.EvidenceIDs = e.collectEvidence(ctx, pb04ID, entry.ID)

	reasons := make([]string, 0, 3)
	if captchaMissingAccepted {
		reasons = append(reasons, "missing captcha field accepted")
	}
	if captchaEmptyAccepted {
		reasons = append(reasons, "empty captcha token accepted")
	}
	if codeReplayAccepted {
		reasons = append(reasons, "verification code replay succeeded")
	}

	switch {
	case len(reasons) > 0:
		res.Status = StatusBypassed
		res.Severity = SeverityHigh
		res.Summary = fmt.Sprintf("Code/captcha defense bypassed: %s.", strings.Join(reasons, "; "))
		res.Remediation = "Strictly validate non-empty server-side captcha tokens on every registration/send-code call, and invalidate verification codes immediately after first use (single-use nonce)."
	case sendCodeAttempts > 0 && sendCodeAccepted >= sendCodeAttempts && !sendCodeRateLimited:
		res.Status = StatusWeak
		res.Severity = SeverityMedium
		res.Summary = fmt.Sprintf("Send-code endpoint accepted all %d consecutive requests without rate limiting.", sendCodeAccepted)
		res.Remediation = "Apply per-account, per-IP, and per-device cooldowns on verification-code dispatch endpoints."
	default:
		res.Status = StatusBlocked
		res.Severity = SeverityInfo
		res.Summary = "Missing/empty captcha tokens were rejected and no verification-code replay or rate-limit bypass was observed."
		res.Remediation = "No action required; captcha and verification code controls are enforced."
	}
	return res
}
