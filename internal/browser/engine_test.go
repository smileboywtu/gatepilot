package browser

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/recorder"
)

func TestResolveProfilePresetsAndOverrides(t *testing.T) {
	plain := ResolveProfile(ProfileSpec{Preset: PresetPlainHeadless})
	if plain.HideAutomation || plain.AntiDebug || plain.CanvasMode != "native" || plain.WebGLMode != "native" {
		t.Fatalf("unexpected plain_headless profile: %+v", plain)
	}

	win := ResolveProfile(ProfileSpec{Preset: PresetStealthWinChrome, FPSeed: "seed-1"})
	if !win.HideAutomation || !win.AntiDebug || win.CanvasMode != "seeded_noise" || win.WebGLMode != "spoof_gpu" || win.CPUCores != 8 || win.FPSeed != "seed-1" {
		t.Fatalf("unexpected stealth_win_chrome profile: %+v", win)
	}

	mismatch := ResolveProfile(ProfileSpec{Preset: PresetMismatchEnv})
	if !strings.Contains(mismatch.UserAgent, "Macintosh") || mismatch.Platform != "Win32" || mismatch.CPUCores != 2 {
		t.Fatalf("expected mismatch_env to contradict UA vs platform/CPU, got %+v", mismatch)
	}

	hideFalse := false
	custom := ResolveProfile(ProfileSpec{
		Preset:         PresetStealthMacChrome,
		HideAutomation: &hideFalse,
		CPUCores:       16,
		CanvasMode:     "random_noise",
	})
	if custom.HideAutomation || custom.CPUCores != 16 || custom.CanvasMode != "random_noise" {
		t.Fatalf("expected overrides applied, got %+v", custom)
	}
}

func TestBuildScripts(t *testing.T) {
	obs := BuildObserverInitScript()
	if !strings.Contains(obs, "__gpTelemetry") || !strings.Contains(obs, "canvas_toDataURL") || !strings.Contains(obs, "canvas_toBlob") || !strings.Contains(obs, "webgl_unmasked_renderer") {
		t.Fatalf("observer script missing expected telemetry hooks")
	}

	p := ResolveProfile(ProfileSpec{Preset: PresetStealthWinChrome, FPSeed: "abc"})
	stealth := BuildStealthInitScript(p)
	for _, token := range []string{"hardwareConcurrency", "deviceMemory", "37445", "37446", "getImageData", "getChannelData", "webdriver", "PluginArray.prototype", "MimeTypeArray.prototype", "PermissionStatus.prototype", "defineNavGetter", "languages", "pdfViewerEnabled", "fullVersionList", "matchMedia", "window.Worker"} {
		if !strings.Contains(stealth, token) {
			t.Fatalf("stealth script missing expected hook %q", token)
		}
	}
}

func TestRewriteHostToIP(t *testing.T) {
	orig := lookupIP
	defer func() { lookupIP = orig }()

	lookupIP = func(host string) ([]net.IP, error) {
		if host == "browser" {
			return []net.IP{net.ParseIP("::1"), net.ParseIP("198.51.100.2")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host}
	}

	got, err := rewriteHostToIP("http://browser:9222")
	if err != nil || got != "http://198.51.100.2:9222" {
		t.Fatalf("expected http://198.51.100.2:9222, got %q (err=%v)", got, err)
	}

	gotWS, err := rewriteHostToIP("ws://browser:9222/devtools/browser/abc")
	if err != nil || gotWS != "ws://198.51.100.2:9222/devtools/browser/abc" {
		t.Fatalf("expected ws://198.51.100.2:9222/devtools/browser/abc, got %q (err=%v)", gotWS, err)
	}

	gotLocal, err := rewriteHostToIP("http://localhost:9222")
	if err != nil || gotLocal != "http://localhost:9222" {
		t.Fatalf("expected localhost untouched, got %q (err=%v)", gotLocal, err)
	}

	gotIP, err := rewriteHostToIP("ws://127.0.0.1:9222/devtools/browser/1")
	if err != nil || gotIP != "ws://127.0.0.1:9222/devtools/browser/1" {
		t.Fatalf("expected IP untouched, got %q (err=%v)", gotIP, err)
	}
}

func TestFormatAcceptLanguage(t *testing.T) {
	if got := formatAcceptLanguage("zh-CN"); got != "zh-CN,zh,en-US,en" {
		t.Fatalf("unexpected zh-CN accept-language: %q", got)
	}
	if got := formatAcceptLanguage("en-US"); got != "en-US,en" {
		t.Fatalf("unexpected en-US accept-language: %q", got)
	}
	if strings.Contains(formatAcceptLanguage("fr-FR"), ";q=") {
		t.Fatalf("accept-language for CDP must not include ;q= weights")
	}
}

func TestComputeWaitLoadCap(t *testing.T) {
	if got := computeWaitLoadCap(60 * time.Second); got != 10*time.Second {
		t.Fatalf("expected 10s cap for 60s timeout, got %v", got)
	}
	if got := computeWaitLoadCap(15 * time.Second); got != 5*time.Second {
		t.Fatalf("expected 5s cap for 15s timeout, got %v", got)
	}
	if got := computeWaitLoadCap(6 * time.Second); got != 3*time.Second {
		t.Fatalf("expected 3s floor for 6s timeout, got %v", got)
	}
}

func TestDetectSuspectedRiskTokens(t *testing.T) {
	tokens := DetectSuspectedRiskTokens(
		[]CookieSnapshot{
			{Name: "theme", Value: "dark"},
			{Name: "_abck", Value: "xyz"},
			{Name: "cf_clearance", Value: "123"},
		},
		map[string]string{
			"user_pref":  "1",
			"_dfp_token": "fp_999",
		},
		map[string]string{
			"csrf_nonce": "n1",
		},
	)
	joined := strings.Join(tokens, ",")
	for _, expected := range []string{"cookie:_abck", "cookie:cf_clearance", "localStorage:_dfp_token", "sessionStorage:csrf_nonce"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("expected %q in suspected tokens, got %v", expected, tokens)
		}
	}
	if strings.Contains(joined, "theme") || strings.Contains(joined, "user_pref") {
		t.Fatalf("unexpected non-risk keys flagged: %v", tokens)
	}
}

func TestManagerGracefulDegradationWhenUnavailable(t *testing.T) {
	mgr := NewManager(Config{
		CDPURL: "ws://127.0.0.1:1/unreachable",
	})
	defer mgr.Close()

	res, err := mgr.RunProbe(context.Background(), ProbeRequest{
		URL: "https://example.com/register",
	}, nil, nil, recorder.Meta{})
	if err != nil {
		t.Fatalf("expected graceful unavailable result rather than fatal error, got %v", err)
	}
	if res.Available {
		t.Fatalf("expected Available=false when CDP is unreachable")
	}
}

func TestRunProbeRejectsNonHTTPSchemes(t *testing.T) {
	mgr := NewManager(Config{
		CDPURL: "ws://127.0.0.1:1/unreachable",
	})
	defer mgr.Close()

	for _, bad := range []string{"file://localhost/etc/passwd", "chrome://version", "javascript://example.com/%0aalert(1)"} {
		if _, err := mgr.RunProbe(context.Background(), ProbeRequest{URL: bad}, nil, nil, recorder.Meta{}); err == nil {
			t.Fatalf("expected RunProbe to reject non-http(s) url %q", bad)
		}
	}
}

func TestOutOfScopeSSRFGuardAndInScopeLocalTarget(t *testing.T) {
	origLookup := lookupIP
	defer func() { lookupIP = origLookup }()
	lookupIP = func(host string) ([]net.IP, error) {
		switch host {
		case "cdn.example.com":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		case "rebind.example.com":
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		case "internal.corp.example":
			return []net.IP{net.ParseIP("10.20.30.40")}, nil
		default:
			return nil, net.UnknownNetworkError("unknown host")
		}
	}

	mgr := NewManager(Config{})
	defer mgr.Close()

	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q) failed: %v", raw, err)
		}
		return u
	}

	// 1. Public CDN static resources (image/CSS/JS/font) are allowed out-of-scope
	for _, rt := range []proto.NetworkResourceType{
		proto.NetworkResourceTypeImage,
		proto.NetworkResourceTypeStylesheet,
		proto.NetworkResourceTypeScript,
		proto.NetworkResourceTypeFont,
	} {
		if !mgr.allowOutOfScopeRequest(http.MethodGet, rt, mustURL("https://cdn.example.com/asset")) {
			t.Fatalf("expected public CDN %s to be allowed", rt)
		}
	}

	// 2. Out-of-scope XHR / Fetch / Document / POST are blocked even on public hosts
	for _, rt := range []proto.NetworkResourceType{
		proto.NetworkResourceTypeXHR,
		proto.NetworkResourceTypeFetch,
		proto.NetworkResourceTypeDocument,
		proto.NetworkResourceTypeWebSocket,
	} {
		if mgr.allowOutOfScopeRequest(http.MethodGet, rt, mustURL("https://cdn.example.com/api")) {
			t.Fatalf("expected out-of-scope %s to be blocked", rt)
		}
	}
	if mgr.allowOutOfScopeRequest(http.MethodPost, proto.NetworkResourceTypeScript, mustURL("https://cdn.example.com/app.js")) {
		t.Fatal("expected out-of-scope POST to be blocked")
	}

	// 3. Loopback, RFC1918 private, link-local/cloud metadata, CGNAT, ULA, internal service names, and DNS rebinding to private IPs are blocked
	blockedURLs := []string{
		"http://127.0.0.1:18888/api/v1/tasks",
		"http://localhost:8080/logo.png",
		"http://[::1]:8080/app.js",
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://10.0.0.1/app.css",
		"http://172.16.0.1/app.js",
		"http://192.168.1.1/logo.png",
		"http://100.64.0.1/app.js",
		"http://[fc00::1]/app.js",
		"http://browser:9222/json",
		"http://gatepilot-api:18888/app.js",
		"https://rebind.example.com/a.js",
		"https://internal.corp.example/style.css",
	}
	for _, raw := range blockedURLs {
		if mgr.allowOutOfScopeRequest(http.MethodGet, proto.NetworkResourceTypeScript, mustURL(raw)) {
			t.Fatalf("expected out-of-scope private/internal URL %q to be blocked", raw)
		}
	}

	// 4. Opt-in AllowPrivateSubresources permits private static subresources (e.g. test/air-gapped environments), still blocks XHR
	optMgr := NewManager(Config{AllowPrivateSubresources: true})
	defer optMgr.Close()
	if !optMgr.allowOutOfScopeRequest(http.MethodGet, proto.NetworkResourceTypeStylesheet, mustURL("http://127.0.0.1:9000/app.css")) {
		t.Fatal("expected AllowPrivateSubresources=true to allow loopback stylesheet")
	}
	if optMgr.allowOutOfScopeRequest(http.MethodGet, proto.NetworkResourceTypeXHR, mustURL("http://127.0.0.1:9000/api")) {
		t.Fatal("expected AllowPrivateSubresources=true to still block out-of-scope XHR")
	}

	// 5. In-scope local target (127.0.0.1 explicitly in guard.AllowedHosts) stays inScope and is NOT blocked by out-of-scope SSRF filter
	localGuard := guardrails.New(guardrails.Policy{
		Authorized:   true,
		AllowedHosts: []string{"127.0.0.1:18080"},
	})
	localReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:18080/register", nil)
	if err := localGuard.CheckScope(localReq); err != nil {
		t.Fatalf("expected in-scope local target to pass CheckScope, got %v", err)
	}
}
