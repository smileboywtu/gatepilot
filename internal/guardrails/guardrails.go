package guardrails

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrUnauthorizedTarget = errors.New("guardrails: target project is not marked authorized")
	ErrEmptyScope         = errors.New("guardrails: allowed_hosts scope cannot be empty")
	ErrOutOfScopeHost     = errors.New("guardrails: target host is outside allowed_hosts scope")
	ErrOutOfScopePath     = errors.New("guardrails: target path is outside allowed_paths scope")
	ErrBudgetExceeded     = errors.New("guardrails: request budget exceeded")
	ErrStopLossTriggered  = errors.New("guardrails: stop-loss triggered after verified bypass")
)

const (
	DefaultDyeHeader     = "X-GatePilot-Dye"
	DefaultDyeRunHeader  = "X-GatePilot-Run-ID"
	DefaultDyeTimeHeader = "X-GatePilot-Timestamp"
	DefaultDyeSigHeader  = "X-GatePilot-Signature"
)

// DyeConfig controls full-chain traffic dyeing injected into every authorized request.
// Dyeing lets target teams isolate BI metrics and shadow promo funds without bypassing risk controls.
type DyeConfig struct {
	Enabled          bool   `json:"enabled"`
	HeaderName       string `json:"header_name"`
	HeaderValue      string `json:"header_value"`
	RunID            string `json:"run_id"`
	CookieName       string `json:"cookie_name,omitempty"`
	QueryParam       string `json:"query_param,omitempty"`
	CredentialPrefix string `json:"credential_prefix,omitempty"`
	HMACSecret       string `json:"-"`
}

// Policy defines safety boundaries for an assessment run.
type Policy struct {
	Authorized   bool      `json:"authorized"`
	AllowedHosts []string  `json:"allowed_hosts"`
	AllowedPaths []string  `json:"allowed_paths"`
	MaxRequests  int       `json:"max_requests"`
	MaxQPS       float64   `json:"max_qps"`
	Dye          DyeConfig `json:"dye"`
}

// Guard enforces authorization, scope, budget, rate limiting, stop-loss, and traffic dyeing.
type Guard struct {
	policy Policy

	mu          sync.Mutex
	used        int
	stopped     bool
	stopReason  string
	lastRequest time.Time
}

// New creates a new Guard instance for the given Policy.
// MaxRequests <= 0 means unlimited request budget (only constrained by QPS/scope/stop-loss).
func New(policy Policy) *Guard {
	if policy.MaxRequests < 0 {
		policy.MaxRequests = 0
	}
	if policy.MaxQPS <= 0 {
		policy.MaxQPS = 10
	}
	if policy.Dye.Enabled {
		if strings.TrimSpace(policy.Dye.HeaderName) == "" {
			policy.Dye.HeaderName = DefaultDyeHeader
		}
		if strings.TrimSpace(policy.Dye.HeaderValue) == "" {
			policy.Dye.HeaderValue = "authorized-eval"
		}
	}
	return &Guard{policy: policy}
}

// CheckScope validates authorization, allowed_hosts, and allowed_paths without consuming budget or rate limit.
func (g *Guard) CheckScope(req *http.Request) error {
	if !g.policy.Authorized {
		return ErrUnauthorizedTarget
	}
	if len(g.policy.AllowedHosts) == 0 {
		return ErrEmptyScope
	}
	if req == nil || req.URL == nil {
		return ErrOutOfScopeHost
	}
	host := req.URL.Host
	if host == "" {
		host = req.Host
	}
	if !hostAllowed(host, g.policy.AllowedHosts) {
		return fmt.Errorf("%w: %s", ErrOutOfScopeHost, host)
	}
	if len(g.policy.AllowedPaths) > 0 && !pathAllowed(req.URL.Path, g.policy.AllowedPaths) {
		return fmt.Errorf("%w: %s", ErrOutOfScopePath, req.URL.Path)
	}
	return nil
}

// CheckAndConsume validates scope, authorization, stop-loss, budget, and rate limits.
func (g *Guard) CheckAndConsume(ctx context.Context, req *http.Request) error {
	if !g.policy.Authorized {
		return ErrUnauthorizedTarget
	}
	if len(g.policy.AllowedHosts) == 0 {
		return ErrEmptyScope
	}
	if req == nil || req.URL == nil {
		return ErrOutOfScopeHost
	}

	host := req.URL.Host
	if host == "" {
		host = req.Host
	}
	if !hostAllowed(host, g.policy.AllowedHosts) {
		return fmt.Errorf("%w: %s", ErrOutOfScopeHost, host)
	}
	if len(g.policy.AllowedPaths) > 0 && !pathAllowed(req.URL.Path, g.policy.AllowedPaths) {
		return fmt.Errorf("%w: %s", ErrOutOfScopePath, req.URL.Path)
	}

	g.mu.Lock()
	if g.stopped {
		reason := g.stopReason
		g.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrStopLossTriggered, reason)
	}
	if g.policy.MaxRequests > 0 && g.used >= g.policy.MaxRequests {
		g.mu.Unlock()
		return fmt.Errorf("%w (%d/%d)", ErrBudgetExceeded, g.used, g.policy.MaxRequests)
	}

	// Enforce simple QPS spacing while avoiding holding the lock during sleep.
	var wait time.Duration
	if g.policy.MaxQPS > 0 && !g.lastRequest.IsZero() {
		minInterval := time.Duration(float64(time.Second) / g.policy.MaxQPS)
		nextAllowed := g.lastRequest.Add(minInterval)
		now := time.Now()
		if nextAllowed.After(now) {
			wait = nextAllowed.Sub(now)
			g.lastRequest = nextAllowed
		} else {
			g.lastRequest = now
		}
	} else {
		g.lastRequest = time.Now()
	}
	g.used++
	g.mu.Unlock()

	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

// TriggerStopLoss halts further requests once a bypass threshold is confirmed.
func (g *Guard) TriggerStopLoss(reason string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = true
	g.stopReason = reason
}

// Used returns the number of requests consumed so far.
func (g *Guard) Used() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.used
}

// ApplyDye injects traffic dyeing markers (headers, optional cookie/query, and HMAC signature).
// Returns true if dyeing was applied.
func (g *Guard) ApplyDye(req *http.Request) bool {
	if !g.policy.Dye.Enabled || req == nil {
		return false
	}

	dye := g.policy.Dye
	req.Header.Set(dye.HeaderName, dye.HeaderValue)
	if dye.RunID != "" {
		req.Header.Set(DefaultDyeRunHeader, dye.RunID)
	}

	if dye.HMACSecret != "" {
		ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
		sig := SignDye(dye.HeaderValue, dye.RunID, ts, dye.HMACSecret)
		req.Header.Set(DefaultDyeTimeHeader, ts)
		req.Header.Set(DefaultDyeSigHeader, sig)
	}

	if dye.CookieName != "" {
		req.AddCookie(&http.Cookie{Name: dye.CookieName, Value: dye.HeaderValue})
	}

	if dye.QueryParam != "" && req.URL != nil {
		q := req.URL.Query()
		q.Set(dye.QueryParam, dye.HeaderValue)
		req.URL.RawQuery = q.Encode()
	}
	return true
}

// FormatTestCredential produces a dyed test identifier such as gp_test_<runid>_<suffix>.
func (g *Guard) FormatTestCredential(suffix string) string {
	pref := strings.TrimSpace(g.policy.Dye.CredentialPrefix)
	if pref == "" {
		pref = "gp_test_"
	}
	if g.policy.Dye.RunID != "" {
		return pref + g.policy.Dye.RunID + "_" + suffix
	}
	return pref + suffix
}

// SignDye computes HMAC-SHA256 over "<dyeValue>|<runID>|<timestamp>".
func SignDye(dyeValue, runID, timestamp, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(dyeValue + "|" + runID + "|" + timestamp))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyDyeSignature verifies an incoming GatePilot HMAC-SHA256 dye signature.
func VerifyDyeSignature(dyeValue, runID, timestamp, signature, secret string) bool {
	expected := SignDye(dyeValue, runID, timestamp, secret)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func hostAllowed(targetHost string, allowed []string) bool {
	targetLower := strings.ToLower(strings.TrimSpace(targetHost))
	targetName := stripPort(targetLower)

	for _, raw := range allowed {
		rule := strings.ToLower(strings.TrimSpace(raw))
		if rule == "" {
			continue
		}
		if rule == targetLower || rule == targetName {
			return true
		}
		if strings.HasPrefix(rule, "*.") {
			suffix := strings.TrimPrefix(rule, "*") // ".example.com"
			if strings.HasSuffix(targetName, suffix) && len(targetName) > len(suffix) {
				return true
			}
		}
	}
	return false
}

func stripPort(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func pathAllowed(targetPath string, allowedPaths []string) bool {
	for _, prefix := range allowedPaths {
		p := strings.TrimSpace(prefix)
		if p == "" {
			continue
		}
		if strings.HasPrefix(targetPath, p) {
			return true
		}
	}
	return false
}
