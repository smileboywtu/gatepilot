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
		}, "")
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

	t.Run("serpapi", func(t *testing.T) {
		var sawKey, sawQ, sawNum string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawKey = r.URL.Query().Get("api_key")
			sawQ = r.URL.Query().Get("q")
			sawNum = r.URL.Query().Get("num")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"organic_results":[{"title":"SerpAPI Hit","link":"https://serpapi.example/1","snippet":"SerpAPI snippet"}]}`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderSerpAPI,
			APIKey:   "serpapi-key-9999",
			BaseURL:  srv.URL,
		}, "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "otp rate limit", 5)
		if err != nil {
			t.Fatalf("serpapi search failed: %v", err)
		}
		if sawKey != "serpapi-key-9999" || sawQ != "otp rate limit" || sawNum != "5" {
			t.Fatalf("unexpected serpapi query params: key=%q q=%q num=%q", sawKey, sawQ, sawNum)
		}
		if len(res) != 1 || res[0].Title != "SerpAPI Hit" || res[0].URL != "https://serpapi.example/1" || res[0].Snippet != "SerpAPI snippet" || res[0].Source != SearchProviderSerpAPI {
			t.Fatalf("unexpected serpapi result: %+v", res)
		}
	})

	t.Run("deepseek", func(t *testing.T) {
		var sawAuth, sawModel string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawAuth = r.Header.Get("Authorization")
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			sawModel, _ = payload["model"].(string)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"1. Use rate limiting on /register\n2. Validate OTP expiry"}}]}`))
		}))
		defer srv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderDeepSeek,
			APIKey:   "ds-secret-key-1234",
			BaseURL:  srv.URL,
		}, "")
		if err != nil {
			t.Fatalf("NewWebSearcher failed: %v", err)
		}
		res, err := searcher.Search(ctx, "registration security", 3)
		if err != nil {
			t.Fatalf("deepseek search failed: %v", err)
		}
		if sawAuth != "Bearer ds-secret-key-1234" || sawModel != "deepseek-chat" {
			t.Fatalf("unexpected deepseek request: auth=%q model=%q", sawAuth, sawModel)
		}
		if len(res) != 1 || res[0].Source != SearchProviderDeepSeek || !strings.Contains(res[0].Snippet, "rate limiting") {
			t.Fatalf("unexpected deepseek results: %+v", res)
		}
	})

	t.Run("uses_only_own_search_proxy_url", func(t *testing.T) {
		var proxyHits atomic.Int32
		proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			proxyHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"organic_results":[{"title":"Proxied Hit","link":"https://proxied.example/1","snippet":"via search proxy"}]}`))
		}))
		defer proxySrv.Close()

		searcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:        true,
			Provider:       SearchProviderSerpAPI,
			APIKey:         "serpapi-proxy-key",
			BaseURL:        "http://serpapi.remote.test/search.json",
			SearchProxyURL: proxySrv.URL,
		}, "localhost")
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

		// When SearchProxyURL is empty, EffectiveProxyURL is empty (direct connection, no fallback).
		directSearcher, err := NewWebSearcher(WebSearchConfig{
			Enabled:  true,
			Provider: SearchProviderDuckDuckGo,
		}, "localhost")
		if err != nil {
			t.Fatalf("NewWebSearcher direct failed: %v", err)
		}
		if directSearcher.EffectiveProxyURL() != "" {
			t.Fatalf("expected empty EffectiveProxyURL when SearchProxyURL is unset, got %q", directSearcher.EffectiveProxyURL())
		}
	})
}
