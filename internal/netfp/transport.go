package netfp

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"
	"github.com/smileboywtu/gatepilot/internal/netproxy"
)

// DispatcherConfig configures a DispatcherTransport that bridges standard net/http
// (and GatePilot's recorder.Transport) with tls-client passive TLS/H2/header-order emulation.
type DispatcherConfig struct {
	Fallback           http.RoundTripper
	ProxyURL           string
	NoProxy            string
	InsecureSkipVerify bool
	Timeout            time.Duration
}

// DispatcherTransport implements http.RoundTripper.
// When a request carries netfp.Options in its context specifying a non-default TLS or header
// profile, it routes the request through a cached tls-client instance; otherwise it delegates
// directly to Fallback.
type DispatcherTransport struct {
	fallback           http.RoundTripper
	proxyURL           string
	noProxy            string
	insecureSkipVerify bool
	timeoutSec         int

	mu      sync.Mutex
	clients map[string]tls_client.HttpClient
}

// NewDispatcherTransport builds a DispatcherTransport with safe defaults.
func NewDispatcherTransport(cfg DispatcherConfig) *DispatcherTransport {
	fb := cfg.Fallback
	if fb == nil {
		fb = http.DefaultTransport
	}
	timeoutSec := int(cfg.Timeout.Seconds())
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	return &DispatcherTransport{
		fallback:           fb,
		proxyURL:           strings.TrimSpace(cfg.ProxyURL),
		noProxy:            strings.TrimSpace(cfg.NoProxy),
		insecureSkipVerify: cfg.InsecureSkipVerify,
		timeoutSec:         timeoutSec,
		clients:            make(map[string]tls_client.HttpClient),
	}
}

// RoundTrip executes req using either the fallback transport or a tls-client transport
// matching the netfp.Options attached to req.Context().
func (d *DispatcherTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	opts, hasOpts := OptionsFromContext(req.Context())
	if !hasOpts || opts.IsDefault() {
		return d.fallback.RoundTrip(req)
	}

	headerSpec, hasHeaderSpec := ResolveHeaderSpec(opts.HeaderProfile)
	resolvedTLS, clientProfile, useTLSClient := ResolveClientProfile(opts.TLSProfile)

	// Apply header profile defaults to a shallow header copy without clobbering caller overrides.
	if hasHeaderSpec {
		applyHeaderDefaults(req, headerSpec)
	}

	// If tls_profile is go_default and only header_profile was requested, delegate to fallback
	// so the caller truly gets Go's native TLS/H2 fingerprint paired with the chosen browser headers!
	if !useTLSClient {
		resp, err := d.fallback.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		if hasHeaderSpec {
			maybeDecompressResponse(resp)
		}
		return resp, nil
	}

	useProxy := d.proxyURL != "" && (req.URL == nil || !netproxy.MatchNoProxy(req.URL.Host, d.noProxy))
	cacheKey := d.clientCacheKey(resolvedTLS, useProxy)
	client, err := d.getOrCreateClient(cacheKey, clientProfile, useProxy)
	if err != nil {
		return nil, fmt.Errorf("init tls-client (%s): %w", resolvedTLS, err)
	}

	fReq, err := buildFHTTPRequest(req, headerSpec, hasHeaderSpec)
	if err != nil {
		return nil, err
	}

	fResp, err := client.Do(fReq)
	if err != nil && isRetryableStaleConnErr(err) && canReplayRequest(req) && req.Context().Err() == nil {
		d.evictClient(cacheKey, client)
		if req.Body != nil && req.GetBody != nil {
			if freshBody, gbErr := req.GetBody(); gbErr == nil {
				req.Body = freshBody
			}
		}
		if freshClient, cErr := d.getOrCreateClient(cacheKey, clientProfile, useProxy); cErr == nil {
			if retryReq, bErr := buildFHTTPRequest(req, headerSpec, hasHeaderSpec); bErr == nil {
				fResp, err = freshClient.Do(retryReq)
			}
		}
	}
	if err != nil {
		return nil, err
	}

	resp := convertFHTTPResponse(fResp, req)
	if hasHeaderSpec {
		maybeDecompressResponse(resp)
	}
	return resp, nil
}

func (d *DispatcherTransport) clientCacheKey(profileName string, useProxy bool) string {
	if useProxy {
		return profileName + "|proxy=" + d.proxyURL
	}
	return profileName + "|direct"
}

func (d *DispatcherTransport) evictClient(cacheKey string, target tls_client.HttpClient) {
	d.mu.Lock()
	if cur, ok := d.clients[cacheKey]; ok && cur == target {
		delete(d.clients, cacheKey)
	}
	d.mu.Unlock()
	if target != nil {
		target.CloseIdleConnections()
	}
}

func (d *DispatcherTransport) getOrCreateClient(
	cacheKey string,
	profile profiles.ClientProfile,
	useProxy bool,
) (tls_client.HttpClient, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if existing, ok := d.clients[cacheKey]; ok {
		return existing, nil
	}

	clientOpts := []tls_client.HttpClientOption{
		tls_client.WithTimeoutSeconds(d.timeoutSec),
		tls_client.WithClientProfile(profile),
		tls_client.WithNotFollowRedirects(),
	}
	if d.insecureSkipVerify {
		clientOpts = append(clientOpts, tls_client.WithInsecureSkipVerify())
	}
	if useProxy {
		clientOpts = append(clientOpts, tls_client.WithProxyUrl(d.proxyURL))
	}

	client, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), clientOpts...)
	if err != nil {
		return nil, err
	}
	d.clients[cacheKey] = client
	return client, nil
}

func canReplayRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

func isRetryableStaleConnErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection reset by peer") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "use of closed network connection") ||
		strings.Contains(msg, "client conn is closed") ||
		strings.Contains(msg, "eof")
}

func maybeDecompressResponse(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	ce := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	switch ce {
	case "gzip", "br", "deflate", "zstd":
		resp.Body = fhttp.DecompressBodyByType(resp.Body, ce)
		resp.Header.Del("Content-Encoding")
		resp.ContentLength = -1
		resp.Uncompressed = true
	}
}

func applyHeaderDefaults(req *http.Request, spec HeaderSpec) {
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	existingLower := make(map[string]struct{}, len(req.Header))
	for k := range req.Header {
		existingLower[strings.ToLower(k)] = struct{}{}
	}
	for k, v := range spec.Defaults {
		if _, exists := existingLower[strings.ToLower(k)]; !exists {
			req.Header.Set(k, v)
		}
	}
}

func buildFHTTPRequest(req *http.Request, headerSpec HeaderSpec, hasHeaderSpec bool) (*fhttp.Request, error) {
	fReq, err := fhttp.NewRequestWithContext(req.Context(), req.Method, req.URL.String(), req.Body)
	if err != nil {
		return nil, fmt.Errorf("build fhttp request: %w", err)
	}
	if req.Host != "" {
		fReq.Host = req.Host
	}
	fReq.ContentLength = req.ContentLength

	for k, vals := range req.Header {
		cp := make([]string, len(vals))
		copy(cp, vals)
		fReq.Header[k] = cp
	}

	if hasHeaderSpec {
		if len(headerSpec.HeaderOrder) > 0 {
			order := make([]string, 0, len(headerSpec.HeaderOrder)+len(req.Header))
			seen := make(map[string]struct{}, len(headerSpec.HeaderOrder))
			for _, h := range headerSpec.HeaderOrder {
				lh := strings.ToLower(h)
				order = append(order, lh)
				seen[lh] = struct{}{}
			}
			// Append any caller-supplied or dyeing headers (e.g. x-forwarded-for, x-gatepilot-dye)
			// after the canonical browser header order.
			for k := range req.Header {
				lk := strings.ToLower(k)
				if _, ok := seen[lk]; !ok {
					order = append(order, lk)
					seen[lk] = struct{}{}
				}
			}
			fReq.Header[fhttp.HeaderOrderKey] = order
		}
		if len(headerSpec.PHeaderOrder) > 0 {
			porder := make([]string, len(headerSpec.PHeaderOrder))
			copy(porder, headerSpec.PHeaderOrder)
			fReq.Header[fhttp.PHeaderOrderKey] = porder
		}
	}

	return fReq, nil
}

func convertFHTTPResponse(fResp *fhttp.Response, origReq *http.Request) *http.Response {
	hdr := make(http.Header, len(fResp.Header))
	for k, vals := range fResp.Header {
		if k == fhttp.HeaderOrderKey || k == fhttp.PHeaderOrderKey {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		hdr[k] = cp
	}
	return &http.Response{
		Status:        fResp.Status,
		StatusCode:    fResp.StatusCode,
		Proto:         fResp.Proto,
		ProtoMajor:    fResp.ProtoMajor,
		ProtoMinor:    fResp.ProtoMinor,
		Header:        hdr,
		Body:          fResp.Body,
		ContentLength: fResp.ContentLength,
		Uncompressed:  fResp.Uncompressed,
		Request:       origReq,
	}
}
