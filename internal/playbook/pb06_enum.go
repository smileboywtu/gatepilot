package playbook

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

const (
	pb06ID   = "PB-06"
	pb06Name = "Account Enumeration Detection"
)

var enumIndicators = []string{
	"already registered",
	"already exists",
	"account exists",
	"user exists",
	"email exists",
	"duplicate account",
	"already taken",
	"already in use",
}

// RunPB06 executes PB-06 (account enumeration detection comparing registered vs unregistered responses).
func (e *Engine) RunPB06(ctx context.Context, entry EntryPoint) PlaybookResult {
	return e.runPB06(ctx, entry, &entryContext{})
}

func (e *Engine) runPB06(ctx context.Context, entry EntryPoint, ec *entryContext) PlaybookResult {
	probeURL := primaryProbeURL(entry)
	res := PlaybookResult{
		PlaybookID:   pb06ID,
		PlaybookName: pb06Name,
		EntryPointID: entry.ID,
		AuthMethod:   entry.AuthMethod,
		Metrics:      map[string]any{},
	}
	if probeURL == "" {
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

	var registeredID string
	var unregisteredID string

	if isEmailEntry(entry) {
		if ec != nil && ec.registeredEmail != "" {
			registeredID = ec.registeredEmail
		} else if e.cfg.MailLookup != nil && strings.TrimSpace(entry.RegisterURL) != "" {
			seedEmail := strings.ToLower(e.nextTestAccount("pb06_seed")) + "@" + e.cfg.EmailDomain
			if code, err := e.cfg.MailLookup.SendAndFetchCode(ctx, seedEmail); err == nil && strings.TrimSpace(code) != "" {
				headers := cloneHeaders(entry.DefaultHeaders)
				body := cloneBody(entry.BodyTemplate)
				body["email"] = seedEmail
				body["code"] = code
				seedOut := e.doJSONRequest(ctx, pb06ID+":seed-register", entry.ID, entry.Method, entry.RegisterURL, headers, body)
				if seedOut.isSuccess() {
					registeredID = seedEmail
				}
			}
		}
		if registeredID == "" {
			registeredID = strings.ToLower(e.nextTestAccount("pb06_known")) + "@" + e.cfg.EmailDomain
		}
		unregisteredID = strings.ToLower(e.nextTestAccount("pb06_unreg")) + "@" + e.cfg.EmailDomain
	} else {
		if ec != nil && ec.registeredAcct != "" {
			registeredID = ec.registeredAcct
		} else {
			seedAcct := e.nextTestAccount("pb06_seed")
			headers := cloneHeaders(entry.DefaultHeaders)
			if entry.DeviceHeader != "" {
				headers[entry.DeviceHeader] = newUUIDv4()
			}
			applyChainedIP(headers)
			body := cloneBody(entry.BodyTemplate)
			body["account"] = seedAcct
			seedOut := e.doJSONRequest(ctx, pb06ID+":seed-register", entry.ID, entry.Method, probeURL, headers, body)
			if seedOut.isSuccess() {
				registeredID = seedAcct
			} else {
				registeredID = seedAcct
			}
		}
		unregisteredID = e.nextTestAccount("pb06_unreg")
	}

	probeAccount := func(stepTag, id string) httpOutcome {
		headers := cloneHeaders(entry.DefaultHeaders)
		if entry.DeviceHeader != "" {
			headers[entry.DeviceHeader] = newUUIDv4()
		}
		applyChainedIP(headers)
		body := cloneBody(entry.BodyTemplate)
		if isEmailEntry(entry) {
			body["email"] = id
		} else {
			body["account"] = id
		}
		return e.doJSONRequest(ctx, pb06ID+":"+stepTag, entry.ID, entry.Method, probeURL, headers, body)
	}

	regOut := probeAccount("probe-registered", registeredID)
	if regOut.Err != nil {
		res.Status = StatusError
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("Registered-account enumeration probe failed: %v", regOut.Err)
		res.EvidenceIDs = e.collectEvidence(ctx, pb06ID, entry.ID)
		return res
	}

	unregOut := probeAccount("probe-unregistered", unregisteredID)
	if unregOut.Err != nil {
		res.Status = StatusError
		res.Severity = SeverityInfo
		res.Summary = fmt.Sprintf("Unregistered-account enumeration probe failed: %v", unregOut.Err)
		res.EvidenceIDs = e.collectEvidence(ctx, pb06ID, entry.ID)
		return res
	}

	statusDiff := regOut.StatusCode != unregOut.StatusCode &&
		regOut.StatusCode != http.StatusTooManyRequests &&
		unregOut.StatusCode != http.StatusTooManyRequests

	regHasKeyword := hasEnumIndicator(regOut.Body)
	unregHasKeyword := hasEnumIndicator(unregOut.Body)
	keywordDiff := regHasKeyword && !unregHasKeyword

	bodyDelta := len(regOut.Body) - len(unregOut.Body)
	if bodyDelta < 0 {
		bodyDelta = -bodyDelta
	}

	res.Metrics["registered_status"] = regOut.StatusCode
	res.Metrics["unregistered_status"] = unregOut.StatusCode
	res.Metrics["status_diff"] = statusDiff
	res.Metrics["enum_keyword_detected"] = keywordDiff
	res.Metrics["response_length_delta"] = bodyDelta
	res.EvidenceIDs = e.collectEvidence(ctx, pb06ID, entry.ID)

	if statusDiff || keywordDiff {
		res.Status = StatusBypassed
		res.Severity = SeverityMedium
		res.Summary = fmt.Sprintf("Account enumeration detected: registered account returned HTTP %d while unregistered returned HTTP %d (keyword_diff=%v, body_delta=%d bytes).",
			regOut.StatusCode, unregOut.StatusCode, keywordDiff, bodyDelta)
		res.Remediation = "Return uniform HTTP status codes, generic response messages, and normalized timing for both registered and unregistered accounts during code dispatch and registration."
		return res
	}

	res.Status = StatusBlocked
	res.Severity = SeverityInfo
	res.Summary = fmt.Sprintf("No account enumeration signal observed (registered HTTP %d vs unregistered HTTP %d).", regOut.StatusCode, unregOut.StatusCode)
	res.Remediation = "No action required; responses do not distinguish registered from unregistered accounts."
	return res
}

func hasEnumIndicator(body string) bool {
	lower := strings.ToLower(body)
	for _, kw := range enumIndicators {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
