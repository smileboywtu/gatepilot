package playbook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

// EngineConfig configures the playbook execution engine.
type EngineConfig struct {
	ProjectID     string
	RunID         string
	Guard         *guardrails.Guard
	Store         db.Store
	BaseTransport http.RoundTripper
	MailLookup    MailLookup
	BrowserRunner BrowserRunner
	EmailDomain   string
	Timeout       time.Duration
}

// Engine executes PB-01 through PB-07 with every HTTP request routed through
// guardrails.Guard and recorder.Transport.
type Engine struct {
	cfg     EngineConfig
	ipSeq   atomic.Int64
	acctSeq atomic.Int64
}

// NewEngine creates a configured playbook Engine.
func NewEngine(cfg EngineConfig) *Engine {
	if strings.TrimSpace(cfg.RunID) == "" {
		cfg.RunID = newRandomID("run")
	}
	if strings.TrimSpace(cfg.EmailDomain) == "" {
		cfg.EmailDomain = "example.test"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.BrowserRunner == nil {
		cfg.BrowserRunner = &CLIPlaywrightRunner{}
	}
	return &Engine{cfg: cfg}
}

// entryContext carries findings discovered on an entry across sequential playbooks
// (for example, a confirmed proxy-header IP bypass from PB-01 so subsequent
// device/script playbooks can isolate deeper controls without being masked by IP state).
type entryContext struct {
	spoofIPHeader   string
	registeredEmail string
	registeredAcct  string
}

// RunAll executes PB-01 through PB-06 across every entry point and finishes with
// PB-07 multi-entry weakest-link comparison and defense scoring.
func (e *Engine) RunAll(ctx context.Context, entries []EntryPoint) (RunReport, error) {
	report := RunReport{
		RunID:     e.cfg.RunID,
		ProjectID: e.cfg.ProjectID,
		Results:   make([]PlaybookResult, 0, len(entries)*6+1),
	}

	for _, entry := range entries {
		ec := &entryContext{}

		r1 := e.runPB01(ctx, entry, ec)
		report.Results = append(report.Results, r1)

		r2 := e.runPB02(ctx, entry, ec)
		report.Results = append(report.Results, r2)

		r3 := e.runPB03(ctx, entry, ec)
		report.Results = append(report.Results, r3)

		r4 := e.runPB04(ctx, entry, ec)
		report.Results = append(report.Results, r4)

		r5 := e.runPB05(ctx, entry, ec)
		report.Results = append(report.Results, r5)

		r6 := e.runPB06(ctx, entry, ec)
		report.Results = append(report.Results, r6)
	}

	pb07Result, matrix, score, weakest := EvaluateComparison(entries, report.Results)
	report.Results = append(report.Results, pb07Result)
	report.Matrix = matrix
	report.Score = score
	report.WeakestLink = weakest
	if e.cfg.Guard != nil {
		report.RequestsUsed = e.cfg.Guard.Used()
	}

	return report, nil
}

// httpOutcome holds the result of a single guarded & recorded HTTP probe.
type httpOutcome struct {
	StatusCode int
	Body       string
	Headers    http.Header
	Duration   time.Duration
	Err        error
}

func (o httpOutcome) isSuccess() bool {
	return o.Err == nil && o.StatusCode >= 200 && o.StatusCode < 300
}

func (o httpOutcome) isRateLimited() bool {
	return o.Err == nil && o.StatusCode == http.StatusTooManyRequests
}

// doJSONRequest executes a single HTTP request through recorder.Transport + guardrails.Guard.
func (e *Engine) doJSONRequest(
	ctx context.Context,
	stepID string,
	assetNodeID string,
	method string,
	targetURL string,
	headers map[string]string,
	body map[string]any,
) httpOutcome {
	if strings.TrimSpace(method) == "" {
		method = http.MethodPost
	}
	if strings.TrimSpace(targetURL) == "" {
		return httpOutcome{Err: errors.New("playbook: empty target URL")}
	}

	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return httpOutcome{Err: err}
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return httpOutcome{Err: err}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	client := &http.Client{
		Timeout: e.cfg.Timeout,
		Transport: &recorder.Transport{
			Base:  e.cfg.BaseTransport,
			Guard: e.cfg.Guard,
			Store: e.cfg.Store,
			Meta: recorder.Meta{
				ProjectID:   e.cfg.ProjectID,
				RunID:       e.cfg.RunID,
				StepID:      stepID,
				AssetNodeID: assetNodeID,
			},
		},
	}

	start := time.Now()
	resp, err := client.Do(req)
	dur := time.Since(start)
	if err != nil {
		return httpOutcome{Duration: dur, Err: err}
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	return httpOutcome{
		StatusCode: resp.StatusCode,
		Body:       string(respBytes),
		Headers:    resp.Header.Clone(),
		Duration:   dur,
	}
}

// collectEvidence retrieves traffic record IDs persisted for a given playbook and entry point.
func (e *Engine) collectEvidence(ctx context.Context, playbookID, entryID string) []string {
	if e.cfg.Store == nil {
		return nil
	}
	recs, err := e.cfg.Store.ListTraffic(ctx, e.cfg.RunID, 500)
	if err != nil {
		return nil
	}
	prefix := playbookID + ":"
	ids := make([]string, 0)
	for i := len(recs) - 1; i >= 0; i-- {
		rec := recs[i]
		if rec.AssetNodeID == entryID && strings.HasPrefix(rec.StepID, prefix) {
			ids = append(ids, rec.ID)
		}
	}
	return ids
}

func (e *Engine) nextTestAccount(tag string) string {
	n := e.acctSeq.Add(1)
	suffix := fmt.Sprintf("%s_%d", tag, n)
	if e.cfg.Guard != nil {
		return e.cfg.Guard.FormatTestCredential(suffix)
	}
	return "gp_test_" + suffix
}

// nextTestIP returns a deterministic RFC 5737 TEST-NET-3 address (203.0.113.x).
func (e *Engine) nextTestIP() string {
	n := e.ipSeq.Add(1)
	octet := int((n % 240) + 10)
	return fmt.Sprintf("203.0.113.%d", octet)
}

func cloneHeaders(src map[string]string) map[string]string {
	out := make(map[string]string, len(src)+4)
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneBody(src map[string]any) map[string]any {
	out := make(map[string]any, len(src)+4)
	for k, v := range src {
		out[k] = v
	}
	return out
}

func deleteHeaderFold(headers map[string]string, name string) {
	target := strings.ToLower(strings.TrimSpace(name))
	if target == "" {
		return
	}
	for k := range headers {
		if strings.ToLower(k) == target {
			delete(headers, k)
		}
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func newRandomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func isEmailEntry(entry EntryPoint) bool {
	return strings.EqualFold(entry.AuthMethod, "email") ||
		strings.EqualFold(entry.EntryType, "email")
}

func primaryProbeURL(entry EntryPoint) string {
	if isEmailEntry(entry) && strings.TrimSpace(entry.SendCodeURL) != "" {
		return entry.SendCodeURL
	}
	if strings.TrimSpace(entry.RegisterURL) != "" {
		return entry.RegisterURL
	}
	return entry.SendCodeURL
}

func isGuardrailError(err error) bool {
	return errors.Is(err, guardrails.ErrUnauthorizedTarget) ||
		errors.Is(err, guardrails.ErrEmptyScope) ||
		errors.Is(err, guardrails.ErrOutOfScopeHost) ||
		errors.Is(err, guardrails.ErrOutOfScopePath) ||
		errors.Is(err, guardrails.ErrBudgetExceeded) ||
		errors.Is(err, guardrails.ErrStopLossTriggered)
}
