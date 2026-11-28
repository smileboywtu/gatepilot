package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/netproxy"
)

const (
	SearchProviderDuckDuckGo = "duckduckgo"
	SearchProviderSerpAPI    = "serpapi"
	SearchProviderDeepSeek   = "deepseek"

	DefaultSearchMaxResults = 5
	DefaultSearchTimeout    = 20 * time.Second

	defaultDuckDuckGoEndpoint = "https://html.duckduckgo.com/html/"
	defaultSerpAPIEndpoint    = "https://serpapi.com/search.json"
	defaultDeepSeekEndpoint   = "https://api.deepseek.com/v1"
)

// WebSearchConfig holds settings for autonomous web search tool execution.
// APIKey is excluded from JSON serialization via `json:"-"` so secrets never leak.
type WebSearchConfig struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider"` // "duckduckgo" | "serpapi" | "deepseek"
	APIKey         string `json:"-"`
	MaskedKey      string `json:"masked_key"`
	BaseURL        string `json:"base_url,omitempty"`
	MaxResults     int    `json:"max_results"` // default 5, clamped 1..20
	SearchProxyURL string `json:"search_proxy_url,omitempty"`
}

// Normalize canonicalizes provider name, max_results bounds, trimmed URLs, and masked_key.
func (c WebSearchConfig) Normalize() WebSearchConfig {
	out := c
	out.Provider = strings.ToLower(strings.TrimSpace(out.Provider))
	switch out.Provider {
	case SearchProviderDuckDuckGo, SearchProviderSerpAPI, SearchProviderDeepSeek:
	default:
		out.Provider = SearchProviderDuckDuckGo
	}
	out.APIKey = strings.TrimSpace(out.APIKey)
	out.MaskedKey = MaskAPIKey(out.APIKey)
	out.BaseURL = strings.TrimRight(strings.TrimSpace(out.BaseURL), "/")
	out.SearchProxyURL = strings.TrimSpace(out.SearchProxyURL)
	if out.MaxResults <= 0 {
		out.MaxResults = DefaultSearchMaxResults
	}
	if out.MaxResults > 20 {
		out.MaxResults = 20
	}
	return out
}

// SearchResult represents a single normalized web search hit.
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Source  string `json:"source"`
}

// WebSearcher executes real HTTP web searches through cfg.SearchProxyURL (isolated from traffic/LLM proxies).
type WebSearcher struct {
	cfg        WebSearchConfig
	proxyURL   string
	noProxy    string
	httpClient *http.Client
}

// NewWebSearcher creates a WebSearcher routed solely via cfg.SearchProxyURL with noProxy.
func NewWebSearcher(cfg WebSearchConfig, noProxy string) (*WebSearcher, error) {
	norm := cfg.Normalize()
	effectiveProxy := norm.SearchProxyURL
	tr, err := netproxy.NewHTTPTransport(effectiveProxy, noProxy)
	if err != nil {
		return nil, fmt.Errorf("configure search proxy: %w", err)
	}
	return &WebSearcher{
		cfg:      norm,
		proxyURL: effectiveProxy,
		noProxy:  noProxy,
		httpClient: &http.Client{
			Transport: tr,
			Timeout:   DefaultSearchTimeout,
		},
	}, nil
}

// Config returns the normalized WebSearchConfig used by this searcher.
func (s *WebSearcher) Config() WebSearchConfig {
	return s.cfg
}

// EffectiveProxyURL returns the resolved proxy URL used for outbound search requests.
func (s *WebSearcher) EffectiveProxyURL() string {
	return s.proxyURL
}

// Search executes a query against the configured search provider.
func (s *WebSearcher) Search(ctx context.Context, query string, maxResults int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query cannot be empty")
	}
	limit := maxResults
	if limit <= 0 {
		limit = s.cfg.MaxResults
	}
	if limit <= 0 {
		limit = DefaultSearchMaxResults
	}
	if limit > 20 {
		limit = 20
	}

	switch s.cfg.Provider {
	case SearchProviderSerpAPI:
		return s.searchSerpAPI(ctx, query, limit)
	case SearchProviderDeepSeek:
		return s.searchDeepSeek(ctx, query, limit)
	case SearchProviderDuckDuckGo:
		return s.searchDuckDuckGo(ctx, query, limit)
	default:
		return nil, fmt.Errorf("unsupported search provider: %s", s.cfg.Provider)
	}
}

func (s *WebSearcher) searchSerpAPI(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if s.cfg.APIKey == "" {
		return nil, errors.New("serpapi search requires api_key")
	}
	endpoint := defaultSerpAPIEndpoint
	if s.cfg.BaseURL != "" {
		endpoint = s.cfg.BaseURL
		if !strings.HasSuffix(endpoint, "/search.json") && !strings.HasSuffix(endpoint, "/search") {
			endpoint += "/search.json"
		}
	}

	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("api_key", s.cfg.APIKey)
	q.Set("num", strconv.Itoa(limit))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")

	body, err := s.doSearchRequest(req)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		OrganicResults []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic_results"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode serpapi response: %w", err)
	}

	out := make([]SearchResult, 0, min(limit, len(parsed.OrganicResults)))
	for _, r := range parsed.OrganicResults {
		if len(out) >= limit {
			break
		}
		out = append(out, SearchResult{
			Title:   strings.TrimSpace(r.Title),
			URL:     strings.TrimSpace(r.Link),
			Snippet: strings.TrimSpace(r.Snippet),
			Source:  SearchProviderSerpAPI,
		})
	}
	return out, nil
}

func (s *WebSearcher) searchDeepSeek(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if s.cfg.APIKey == "" {
		return nil, errors.New("deepseek search requires api_key")
	}
	base := defaultDeepSeekEndpoint
	if s.cfg.BaseURL != "" {
		base = s.cfg.BaseURL
	}
	endpoint := strings.TrimRight(base, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}

	payload := map[string]any{
		"model": "deepseek-chat",
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": fmt.Sprintf("You are a web search assistant. Provide concise, factual search findings for the user query (up to %d key points) and include reference URLs when available.", limit),
			},
			{
				"role":    "user",
				"content": query,
			},
		},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)

	body, err := s.doSearchRequest(req)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode deepseek search response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, errors.New(parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return []SearchResult{}, nil
	}
	content := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if content == "" {
		return []SearchResult{}, nil
	}
	return []SearchResult{
		{
			Title:   fmt.Sprintf("DeepSeek 搜索摘要: %s", query),
			URL:     endpoint,
			Snippet: content,
			Source:  SearchProviderDeepSeek,
		},
	}, nil
}

var (
	reDDGLink    = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	reDDGSnippet = regexp.MustCompile(`(?is)<(?:a|div|span)[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</(?:a|div|span)>`)
	reHTMLTags   = regexp.MustCompile(`(?is)<[^>]+>`)
	reWhitespace = regexp.MustCompile(`\s+`)
)

func (s *WebSearcher) searchDuckDuckGo(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	endpoint := defaultDuckDuckGoEndpoint
	if s.cfg.BaseURL != "" {
		endpoint = s.cfg.BaseURL
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; GatePilot/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	body, err := s.doSearchRequest(req)
	if err != nil {
		return nil, err
	}

	rawHTML := string(body)
	linkMatches := reDDGLink.FindAllStringSubmatch(rawHTML, limit*2)
	snippetMatches := reDDGSnippet.FindAllStringSubmatch(rawHTML, limit*2)

	out := make([]SearchResult, 0, min(limit, len(linkMatches)))
	for i, lm := range linkMatches {
		if len(out) >= limit {
			break
		}
		href := unwrapDDGURL(html.UnescapeString(strings.TrimSpace(lm[1])))
		title := cleanHTMLText(lm[2])
		snippet := ""
		if i < len(snippetMatches) {
			snippet = cleanHTMLText(snippetMatches[i][1])
		}
		if href == "" && title == "" {
			continue
		}
		out = append(out, SearchResult{
			Title:   title,
			URL:     href,
			Snippet: snippet,
			Source:  SearchProviderDuckDuckGo,
		})
	}
	return out, nil
}

func (s *WebSearcher) doSearchRequest(req *http.Request) ([]byte, error) {
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s search request failed: %w", s.cfg.Provider, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read %s search response: %w", s.cfg.Provider, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s search status %d: %s", s.cfg.Provider, resp.StatusCode, truncateString(strings.TrimSpace(string(body)), 300))
	}
	return body, nil
}

func unwrapDDGURL(raw string) string {
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err == nil {
		if uddg := u.Query().Get("uddg"); uddg != "" {
			return uddg
		}
	}
	return raw
}

func cleanHTMLText(raw string) string {
	stripped := reHTMLTags.ReplaceAllString(raw, " ")
	unescaped := html.UnescapeString(stripped)
	return strings.TrimSpace(reWhitespace.ReplaceAllString(unescaped, " "))
}
