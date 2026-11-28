package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWebSearcherProvidersAndProxy(t *testing.T) {
	ctx := context.Background()

	t.Run("tavily", func(t *testing.T) {
		var sawAuth string
		var sawQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawAuth = r.Header.Get("Authorization")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			sawQuery, _ = payload["query"].(string)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"title":"Tavily Hit","url":"https://tavily.example/1","content":"Tavily snippet"}]}`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderTavily,
			APIKey:   "tvly-secret-key-1234",
			BaseURL:  srv.URL,
		}, "", "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "gatepilot security", 3)
		if err != nil {
			t.Fatalf("tavily search failed: %v", err)
		}
		if sawAuth != "Bearer tvly-secret-key-1234" || sawQuery != "gatepilot security" {
			t.Fatalf("unexpected tavily request: auth=%q query=%q", sawAuth, sawQuery)
		}
		if len(res) != 1 || res[0].Title != "Tavily Hit" || res[0].Source != SearchProviderTavily {
			t.Fatalf("unexpected tavily results: %+v", res)
		}
	})

	t.Run("serper", func(t *testing.T) {
		var sawKey string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawKey = r.Header.Get("X-API-KEY")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"organic":[{"title":"Serper Hit","link":"https://serper.example/1","snippet":"Serper snippet"}]}`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderSerper,
			APIKey:   "serper-key-9999",
			BaseURL:  srv.URL,
		}, "", "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "otp rate limit", 5)
		if err != nil {
			t.Fatalf("serper search failed: %v", err)
		}
		if sawKey != "serper-key-9999" || len(res) != 1 || res[0].URL != "https://serper.example/1" || res[0].Source != SearchProviderSerper {
			t.Fatalf("unexpected serper result: key=%q res=%+v", sawKey, res)
		}
	})

	t.Run("brave", func(t *testing.T) {
		var sawToken string
		var sawQ string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawToken = r.Header.Get("X-Subscription-Token")
			sawQ = r.URL.Query().Get("q")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"web":{"results":[{"title":"Brave Hit","url":"https://brave.example/1","description":"Brave desc"}]}}`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderBrave,
			APIKey:   "brave-token-abcd",
			BaseURL:  srv.URL,
		}, "", "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "captcha bypass", 5)
		if err != nil {
			t.Fatalf("brave search failed: %v", err)
		}
		if sawToken != "brave-token-abcd" || sawQ != "captcha bypass" || len(res) != 1 || res[0].Snippet != "Brave desc" || res[0].Source != SearchProviderBrave {
			t.Fatalf("unexpected brave result: token=%q q=%q res=%+v", sawToken, sawQ, res)
		}
	})

	t.Run("searxng", func(t *testing.T) {
		var sawFormat string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawFormat = r.URL.Query().Get("format")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"title":"SearXNG Hit","url":"https://searx.example/1","content":"SearXNG content"}]}`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderSearXNG,
			BaseURL:  srv.URL,
		}, "", "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "signup abuse", 5)
		if err != nil {
			t.Fatalf("searxng search failed: %v", err)
		}
		if sawFormat != "json" || len(res) != 1 || res[0].Title != "SearXNG Hit" || res[0].Source != SearchProviderSearXNG {
			t.Fatalf("unexpected searxng result: format=%q res=%+v", sawFormat, res)
		}
	})

	t.Run("duckduckgo", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`
				<div class="result">
					<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fdocs.example.com%2Fauth">Auth <b>Docs</b></a>
					<a class="result__snippet">Registration &amp; OTP guide</a>
				</div>
			`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderDuckDuckGo,
			BaseURL:  srv.URL,
		}, "", "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "auth docs", 5)
		if err != nil {
			t.Fatalf("duckduckgo search failed: %v", err)
		}
		if len(res) != 1 || res[0].URL != "https://docs.example.com/auth" || res[0].Title != "Auth Docs" || res[0].Snippet != "Registration & OTP guide" || res[0].Source != SearchProviderDuckDuckGo {
			t.Fatalf("unexpected duckduckgo result: %+v", res)
		}
	})

	t.Run("uses_search_proxy_with_fallback", func(t *testing.T) {
		var proxyHits atomic.Int32
		proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			proxyHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"title":"Proxied Hit","url":"https://proxied.example/1","content":"via search proxy"}]}`))
		}))
		defer proxySrv.Close()

		// Dedicated SearchProxyURL overrides globalProxyURL
		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:        true,
			Provider:       SearchProviderSearXNG,
			BaseURL:        "http://searx.remote.test",
			SearchProxyURL: proxySrv.URL,
		}, "http://unused-global.invalid:9999", "localhost")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		if searcher.EffectiveProxyURL() != proxySrv.URL {
			t.Fatalf("expected dedicated search proxy %q, got %q", proxySrv.URL, searcher.EffectiveProxyURL())
		}
		res, err := searcher.Search(ctx, "test proxy", 3)
		if err != nil {
			t.Fatalf("proxied search failed: %v", err)
		}
		if proxyHits.Load() != 1 || len(res) != 1 || res[0].Title != "Proxied Hit" {
			t.Fatalf("expected search routed via proxy, hits=%d res=%+v", proxyHits.Load(), res)
		}

		// Fallback to globalProxyURL when SearchProxyURL is empty
		searcherFallback, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderSearXNG,
			BaseURL:  "http://searx.remote.test",
		}, proxySrv.URL, "localhost")
		if err != nil {
			t.Fatalf("NewWebSearcher fallback failed: %v", err)
		}
		res2, err := searcherFallback.Search(ctx, "test global fallback", 3)
		if err != nil {
			t.Fatalf("fallback proxied search failed: %v", err)
		}
		if proxyHits.Load() != 2 || len(res2) != 1 || !strings.Contains(res2[0].Snippet, "via search proxy") {
			t.Fatalf("expected global proxy fallback, hits=%d res=%+v", proxyHits.Load(), res2)
		}
	})
}
