package recorder

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
)

const maxCapturedBodyBytes = 64 * 1024

var sensitiveHeaders = map[string]struct{}{
	"authorization": {},
	"cookie":        {},
	"set-cookie":    {},
	"x-api-key":     {},
	"x-auth-token":  {},
}

var sensitiveJSONKeys = map[string]struct{}{
	"password":      {},
	"passwd":        {},
	"secret":        {},
	"token":         {},
	"access_token":  {},
	"refresh_token": {},
	"api_key":       {},
}

// Meta binds recorded traffic to an assessment run, step, and asset node.
type Meta struct {
	ProjectID   string
	RunID       string
	StepID      string
	AssetNodeID string
}

// Transport wraps an http.RoundTripper with Guardrails, Traffic Dyeing, and redacted persistence.
type Transport struct {
	Base  http.RoundTripper
	Guard *guardrails.Guard
	Store db.Store
	Meta  Meta
}

// RoundTrip enforces Guardrails, applies traffic dyeing, executes the request, and records redacted evidence.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}

	start := time.Now()
	clone := req.Clone(req.Context())

	var reqBodyBytes []byte
	if req.Body != nil {
		var err error
		reqBodyBytes, err = io.ReadAll(io.LimitReader(req.Body, maxCapturedBodyBytes+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		clone.Body = io.NopCloser(bytes.NewReader(reqBodyBytes))
	}

	if t.Guard != nil {
		if err := t.Guard.CheckAndConsume(clone.Context(), clone); err != nil {
			t.saveRecord(clone, reqBodyBytes, nil, nil, time.Since(start), false, err)
			return nil, err
		}
	}

	dyed := false
	if t.Guard != nil {
		dyed = t.Guard.ApplyDye(clone)
	}

	resp, err := base.RoundTrip(clone)
	duration := time.Since(start)
	if err != nil {
		t.saveRecord(clone, reqBodyBytes, nil, nil, duration, dyed, err)
		return nil, err
	}

	var respBodyBytes []byte
	if resp.Body != nil {
		respBodyBytes, _ = io.ReadAll(io.LimitReader(resp.Body, maxCapturedBodyBytes+1))
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBodyBytes))
	}

	t.saveRecord(clone, reqBodyBytes, resp, respBodyBytes, duration, dyed, nil)
	return resp, nil
}

func (t *Transport) saveRecord(
	req *http.Request,
	reqBody []byte,
	resp *http.Response,
	respBody []byte,
	duration time.Duration,
	dyed bool,
	reqErr error,
) {
	if t.Store == nil {
		return
	}

	rec := db.TrafficRecord{
		ID:          newID("tr"),
		ProjectID:   t.Meta.ProjectID,
		RunID:       t.Meta.RunID,
		StepID:      t.Meta.StepID,
		AssetNodeID: t.Meta.AssetNodeID,
		Method:      req.Method,
		URL:         req.URL.String(),
		ReqHeaders:  RedactHeaders(req.Header),
		ReqBody:     RedactBody(reqBody),
		DurationMs:  duration.Milliseconds(),
		Dyed:        dyed,
		CreatedAt:   time.Now().UTC(),
	}
	if resp != nil {
		rec.StatusCode = resp.StatusCode
		rec.RespHeaders = RedactHeaders(resp.Header)
		rec.RespBody = RedactBody(respBody)
	}
	if reqErr != nil {
		rec.ErrorMessage = reqErr.Error()
	}

	_ = t.Store.SaveTraffic(req.Context(), rec)
}

// RedactHeaders returns a copy of headers with sensitive credentials masked.
func RedactHeaders(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, vals := range h {
		if _, sensitive := sensitiveHeaders[strings.ToLower(k)]; sensitive {
			out[k] = []string{"[REDACTED]"}
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	return out
}

// RedactBody masks sensitive fields in JSON payloads and truncates oversized bodies.
func RedactBody(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	truncated := false
	if len(raw) > maxCapturedBodyBytes {
		raw = raw[:maxCapturedBodyBytes]
		truncated = true
	}

	var parsed any
	if err := json.Unmarshal(raw, &parsed); err == nil {
		redactAny(parsed)
		if masked, err := json.Marshal(parsed); err == nil {
			if truncated {
				return string(masked) + "...[TRUNCATED]"
			}
			return string(masked)
		}
	}

	s := string(raw)
	if truncated {
		return s + "...[TRUNCATED]"
	}
	return s
}

func redactAny(v any) {
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			if _, sensitive := sensitiveJSONKeys[strings.ToLower(k)]; sensitive {
				node[k] = "[REDACTED]"
				continue
			}
			redactAny(val)
		}
	case []any:
		for _, item := range node {
			redactAny(item)
		}
	}
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
