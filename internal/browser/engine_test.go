package browser

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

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
