package netfp

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestResolveProfiles(t *testing.T) {
	name, _, useTLS := ResolveClientProfile("")
	if name != TLSProfileGoDefault || useTLS {
		t.Fatalf("expected go_default fallback, got name=%s useTLS=%v", name, useTLS)
	}

	name, _, useTLS = ResolveClientProfile("chrome_win")
	if name != TLSProfileChromeWin || !useTLS {
		t.Fatalf("expected chrome_win tls-client, got name=%s useTLS=%v", name, useTLS)
	}

	name, _, useTLS = ResolveClientProfile("random")
	if name == TLSProfileRandom || !useTLS {
		t.Fatalf("expected random to resolve to concrete profile, got name=%s useTLS=%v", name, useTLS)
	}

	spec, ok := ResolveHeaderSpec("chrome_win")
	if !ok || spec.Defaults["user-agent"] == "" || len(spec.HeaderOrder) == 0 {
		t.Fatalf("expected valid chrome_win header spec, got ok=%v spec=%+v", ok, spec)
	}
	for _, prof := range []string{HeaderProfileChromeWin, HeaderProfileChromeMac} {
		s, ok := ResolveHeaderSpec(prof)
		if !ok {
			t.Fatalf("missing header spec for %s", prof)
		}
		idxUA := slices.Index(s.HeaderOrder, "user-agent")
		idxCh := slices.Index(s.HeaderOrder, "sec-ch-ua")
		idxMob := slices.Index(s.HeaderOrder, "sec-ch-ua-mobile")
		idxPlat := slices.Index(s.HeaderOrder, "sec-ch-ua-platform")
		if idxCh < 0 || idxMob != idxCh+1 || idxPlat != idxMob+1 || idxPlat >= idxUA {
			t.Fatalf("%s invalid chrome header order: sec-ch-ua=%d mobile=%d platform=%d ua=%d order=%v",
				prof, idxCh, idxMob, idxPlat, idxUA, s.HeaderOrder)
		}
	}
}

func TestDispatcherTransport_FallbackAndTLSProfiles(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Set-Cookie", "risk_fp=abc123; Path=/; HttpOnly")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ua":          r.Header.Get("User-Agent"),
			"sec_ch_ua":   r.Header.Get("Sec-Ch-Ua"),
			"xff":         r.Header.Get("X-Forwarded-For"),
			"proto":       r.Proto,
			"custom_head": r.Header.Get("X-Test-Override"),
		})
	}))
	defer srv.Close()

	dt := NewDispatcherTransport(DispatcherConfig{
		Fallback:           srv.Client().Transport,
		InsecureSkipVerify: true,
	})
	client := &http.Client{
		Transport: dt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Default (no options) -> fallback transport
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/test", nil)
	req.Header.Set("X-Test-Override", "fallback")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("fallback request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"custom_head":"fallback"`) {
		t.Fatalf("unexpected fallback response: %d %s", resp.StatusCode, string(body))
	}

	// 2. Chrome TLS + Chrome headers + caller override X-Forwarded-For & custom UA override
	ctx := WithOptions(context.Background(), Options{
		TLSProfile:    TLSProfileChromeWin,
		HeaderProfile: HeaderProfileChromeWin,
	})
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/test", nil)
	req2.Header.Set("X-Forwarded-For", "1.2.3.4")
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("chrome_win request failed: %v", err)
	}
	var payload map[string]string
	_ = json.NewDecoder(resp2.Body).Decode(&payload)
	_ = resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp2.StatusCode)
	}
	if !strings.Contains(payload["ua"], "Chrome/133") {
		t.Fatalf("expected Chrome/133 UA, got %q", payload["ua"])
	}
	if payload["sec_ch_ua"] == "" {
		t.Fatalf("expected Sec-Ch-Ua header to be populated")
	}
	if payload["xff"] != "1.2.3.4" {
		t.Fatalf("expected X-Forwarded-For preserved, got %q", payload["xff"])
	}

	// 3. Cross-layer mismatch: safari_mac TLS + chrome_win headers
	ctx3 := WithOptions(context.Background(), Options{
		TLSProfile:    TLSProfileSafariMac,
		HeaderProfile: HeaderProfileChromeWin,
	})
	req3, _ := http.NewRequestWithContext(ctx3, http.MethodGet, srv.URL+"/redirect", nil)
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("safari_mac request failed: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusFound {
		t.Fatalf("expected non-followed 302 redirect, got %d", resp3.StatusCode)
	}

	// 4. Cross-layer mismatch: chrome_win TLS + firefox_win headers
	ctx4 := WithOptions(context.Background(), Options{
		TLSProfile:    TLSProfileChromeWin,
		HeaderProfile: HeaderProfileFirefoxWin,
	})
	req4, _ := http.NewRequestWithContext(ctx4, http.MethodGet, srv.URL+"/test", nil)
	resp4, err := client.Do(req4)
	if err != nil {
		t.Fatalf("chrome_win + firefox_win request failed: %v", err)
	}
	var payload4 map[string]string
	_ = json.NewDecoder(resp4.Body).Decode(&payload4)
	_ = resp4.Body.Close()
	if resp4.StatusCode != 200 || !strings.Contains(payload4["ua"], "Firefox/135") {
		t.Fatalf("expected 200 with Firefox/135 UA, got %d %+v", resp4.StatusCode, payload4)
	}
}

func TestDispatcherTransport_FallbackDecompressesGzip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte(`{"ok":true,"ua":"` + r.Header.Get("User-Agent") + `"}`))
		_ = gz.Close()
	}))
	defer srv.Close()

	dt := NewDispatcherTransport(DispatcherConfig{Fallback: srv.Client().Transport})
	client := &http.Client{Transport: dt}

	ctx := WithOptions(context.Background(), Options{
		TLSProfile:    TLSProfileGoDefault,
		HeaderProfile: HeaderProfileChromeWin,
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/gzip", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("go_default + chrome_win gzip request failed: %v", err)
	}
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read decompressed body failed: %v", err)
	}
	if !strings.Contains(string(raw), `"ok":true`) || !strings.Contains(string(raw), "Chrome/133") {
		t.Fatalf("expected decompressed JSON with Chrome/133 UA, got %q", string(raw))
	}
}
