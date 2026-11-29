package netproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TLSOptions controls TLS compatibility for target-probing HTTP transports.
// It is intentionally scoped to target probes (Worker / Retester) and never applied
// to LLM, Web Search, MCP, or Cloudflare transports.
type TLSOptions struct {
	InsecureSkipVerify bool
	AllowLegacyTLS     bool
	CustomCAPEM        string
}

const (
	defaultDialTimeout = 30 * time.Second
	defaultTestTimeout = 5 * time.Second
)

// ResolveProxy returns specificURL if non-empty (after trimming), otherwise fallbackURL.
func ResolveProxy(specificURL, fallbackURL string) string {
	if s := strings.TrimSpace(specificURL); s != "" {
		return s
	}
	return strings.TrimSpace(fallbackURL)
}

// ValidateProxyURL parses and validates a proxy URL.
// Supported schemes: http, https, socks5, socks5h.
func ValidateProxyURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, errors.New("proxy URL is empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid proxy URL: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q (expected http, https, or socks5)", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return nil, errors.New("proxy URL missing host")
	}
	return u, nil
}

// MatchNoProxy reports whether hostOrAddr matches any comma-separated pattern in noProxy.
// Supports exact hosts (case-insensitive), leading-dot or domain suffixes (".local", "example.com"),
// wildcard "*", CIDR blocks ("127.0.0.0/8"), and optional "host:port" patterns.
func MatchNoProxy(hostOrAddr, noProxy string) bool {
	noProxy = strings.TrimSpace(noProxy)
	if noProxy == "" {
		return false
	}

	targetHost, targetPort := splitHostPortLoose(hostOrAddr)
	targetHost = strings.ToLower(strings.Trim(strings.TrimSpace(targetHost), "[]"))
	if targetHost == "" {
		return false
	}
	targetIP := net.ParseIP(targetHost)

	for _, rawEntry := range strings.Split(noProxy, ",") {
		entry := strings.ToLower(strings.TrimSpace(rawEntry))
		if entry == "" {
			continue
		}
		if entry == "*" {
			return true
		}

		// CIDR match (e.g., 127.0.0.0/8, 10.0.0.0/8)
		if strings.Contains(entry, "/") {
			if targetIP != nil {
				if _, ipNet, err := net.ParseCIDR(entry); err == nil && ipNet.Contains(targetIP) {
					return true
				}
			}
			continue
		}

		// Optional port in pattern (e.g., 127.0.0.1:8080)
		patHost, patPort := splitHostPortLoose(entry)
		patHost = strings.Trim(strings.TrimSpace(patHost), "[]")
		if patPort != "" && targetPort != "" && patPort != targetPort {
			continue
		}
		if patPort != "" && targetPort == "" {
			continue
		}

		// Exact match
		if targetHost == patHost {
			return true
		}

		// Leading dot suffix match (".local" matches "foo.local" and "local")
		if strings.HasPrefix(patHost, ".") {
			trimmed := strings.TrimPrefix(patHost, ".")
			if targetHost == trimmed || strings.HasSuffix(targetHost, patHost) {
				return true
			}
			continue
		}

		// Domain suffix match ("example.com" matches "sub.example.com")
		if targetIP == nil && net.ParseIP(patHost) == nil {
			if strings.HasSuffix(targetHost, "."+patHost) {
				return true
			}
		}
	}
	return false
}

func splitHostPortLoose(s string) (host, port string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		return h, p
	}
	// Bare IPv6 address without port (e.g. "::1" or "[::1]")
	if strings.Count(s, ":") > 1 {
		return strings.Trim(s, "[]"), ""
	}
	return s, ""
}

// NewHTTPTransport returns a configured *http.Transport supporting http://, https://,
// and socks5:// (including socks5h://) proxies while honoring comma-separated noProxy rules.
// When proxyURL is empty, it returns a direct-connection transport (Proxy: nil).
func NewHTTPTransport(proxyURL, noProxy string) (*http.Transport, error) {
	tr := cloneDefaultTransport()
	dialer := &net.Dialer{
		Timeout:   defaultDialTimeout,
		KeepAlive: 30 * time.Second,
	}

	trimmed := strings.TrimSpace(proxyURL)
	if trimmed == "" {
		tr.Proxy = nil
		tr.DialContext = dialer.DialContext
		return tr, nil
	}

	parsed, err := ValidateProxyURL(trimmed)
	if err != nil {
		return nil, err
	}

	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https":
		tr.DialContext = dialer.DialContext
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil && MatchNoProxy(req.URL.Host, noProxy) {
				return nil, nil
			}
			return parsed, nil
		}
		return tr, nil

	case "socks5", "socks5h":
		proxyAddr := parsed.Host
		if _, _, splitErr := net.SplitHostPort(proxyAddr); splitErr != nil {
			proxyAddr = net.JoinHostPort(strings.Trim(proxyAddr, "[]"), "1080")
		}
		var username, password string
		if parsed.User != nil {
			username = parsed.User.Username()
			password, _ = parsed.User.Password()
		}
		tr.Proxy = nil
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if MatchNoProxy(addr, noProxy) {
				return dialer.DialContext(ctx, network, addr)
			}
			return dialSOCKS5(ctx, dialer, proxyAddr, username, password, network, addr)
		}
		return tr, nil

	default:
		return nil, fmt.Errorf("unsupported proxy scheme: %s", parsed.Scheme)
	}
}

// NewProbeHTTPTransport returns an *http.Transport for target-probing HTTP requests
// (Worker & Retester), combining proxy/noProxy routing with optional TLS compatibility
// (self-signed certificates, legacy TLS 1.0/1.1 + insecure cipher suites, and custom CA PEM).
func NewProbeHTTPTransport(proxyURL, noProxy string, tlsOpts TLSOptions) (*http.Transport, error) {
	tr, err := NewHTTPTransport(proxyURL, noProxy)
	if err != nil {
		return nil, err
	}

	var tlsCfg *tls.Config
	if tr.TLSClientConfig != nil {
		tlsCfg = tr.TLSClientConfig.Clone()
	} else {
		tlsCfg = &tls.Config{}
	}

	if tlsOpts.InsecureSkipVerify {
		tlsCfg.InsecureSkipVerify = true
	}

	if tlsOpts.AllowLegacyTLS {
		tlsCfg.MinVersion = tls.VersionTLS10
		tlsCfg.CipherSuites = allTLSCipherSuiteIDs()
	}

	if trimmedPEM := strings.TrimSpace(tlsOpts.CustomCAPEM); trimmedPEM != "" {
		pool, poolErr := x509.SystemCertPool()
		if poolErr != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if ok := pool.AppendCertsFromPEM([]byte(trimmedPEM)); !ok {
			return nil, errors.New("invalid custom CA PEM certificate")
		}
		tlsCfg.RootCAs = pool
	}

	tr.TLSClientConfig = tlsCfg
	return tr, nil
}

func allTLSCipherSuiteIDs() []uint16 {
	secure := tls.CipherSuites()
	insecure := tls.InsecureCipherSuites()
	seen := make(map[uint16]struct{}, len(secure)+len(insecure))
	ids := make([]uint16, 0, len(secure)+len(insecure))
	for _, cs := range secure {
		if _, ok := seen[cs.ID]; !ok {
			seen[cs.ID] = struct{}{}
			ids = append(ids, cs.ID)
		}
	}
	for _, cs := range insecure {
		if _, ok := seen[cs.ID]; !ok {
			seen[cs.ID] = struct{}{}
			ids = append(ids, cs.ID)
		}
	}
	return ids
}

// TestProxy validates proxyURL's scheme and dials the proxy TCP endpoint with a timeout.
func TestProxy(ctx context.Context, proxyURL string) error {
	parsed, err := ValidateProxyURL(proxyURL)
	if err != nil {
		return err
	}

	addr := parsed.Host
	if _, _, splitErr := net.SplitHostPort(addr); splitErr != nil {
		defaultPort := "80"
		switch strings.ToLower(parsed.Scheme) {
		case "https":
			defaultPort = "443"
		case "socks5", "socks5h":
			defaultPort = "1080"
		}
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), defaultPort)
	}

	dialCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dialCtx, cancel = context.WithTimeout(ctx, defaultTestTimeout)
		defer cancel()
	}

	dialer := &net.Dialer{Timeout: defaultTestTimeout}
	conn, err := dialer.DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("dial proxy %s failed: %w", addr, err)
	}
	_ = conn.Close()
	return nil
}

func cloneDefaultTransport() *http.Transport {
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		return base.Clone()
	}
	return &http.Transport{
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// dialSOCKS5 implements a clean-room RFC 1928 (and RFC 1929 user/pass) SOCKS5 TCP CONNECT dialer.
func dialSOCKS5(
	ctx context.Context,
	dialer *net.Dialer,
	proxyAddr string,
	username string,
	password string,
	network string,
	targetAddr string,
) (net.Conn, error) {
	if !strings.HasPrefix(network, "tcp") {
		return nil, fmt.Errorf("socks5: unsupported network %q", network)
	}

	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("socks5: invalid target address %q: %w", targetAddr, err)
	}
	portNum, err := strconv.Atoi(targetPortStr)
	if err != nil || portNum < 0 || portNum > 65535 {
		return nil, fmt.Errorf("socks5: invalid target port %q", targetPortStr)
	}

	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("socks5: dial proxy %s: %w", proxyAddr, err)
	}

	// Enforce context deadline during handshake.
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(defaultDialTimeout))
	}

	// 1. Greeting: VER(0x05), NMETHODS, METHODS
	methods := []byte{0x00} // NO AUTH
	if username != "" {
		methods = []byte{0x00, 0x02} // NO AUTH + USERNAME/PASSWORD
	}
	greeting := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: write greeting: %w", err)
	}

	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: read method selection: %w", err)
	}
	if methodResp[0] != 0x05 {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: unexpected version %d", methodResp[0])
	}

	switch methodResp[1] {
	case 0x00:
		// No authentication required.
	case 0x02:
		if username == "" {
			_ = conn.Close()
			return nil, errors.New("socks5: proxy requires authentication")
		}
		if len(username) > 255 || len(password) > 255 {
			_ = conn.Close()
			return nil, errors.New("socks5: credentials too long")
		}
		authReq := make([]byte, 0, 3+len(username)+len(password))
		authReq = append(authReq, 0x01, byte(len(username)))
		authReq = append(authReq, username...)
		authReq = append(authReq, byte(len(password)))
		authReq = append(authReq, password...)
		if _, err := conn.Write(authReq); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("socks5: write auth: %w", err)
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("socks5: read auth response: %w", err)
		}
		if authResp[1] != 0x00 {
			_ = conn.Close()
			return nil, errors.New("socks5: authentication failed")
		}
	case 0xff:
		_ = conn.Close()
		return nil, errors.New("socks5: no acceptable authentication methods")
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: unsupported auth method %d", methodResp[1])
	}

	// 2. CONNECT request: VER(0x05), CMD(0x01), RSV(0x00), ATYP, DST.ADDR, DST.PORT
	reqBuf := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(targetHost); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			reqBuf = append(reqBuf, 0x01)
			reqBuf = append(reqBuf, ip4...)
		} else {
			reqBuf = append(reqBuf, 0x04)
			reqBuf = append(reqBuf, ip.To16()...)
		}
	} else {
		if len(targetHost) > 255 {
			_ = conn.Close()
			return nil, errors.New("socks5: target hostname too long")
		}
		reqBuf = append(reqBuf, 0x03, byte(len(targetHost)))
		reqBuf = append(reqBuf, targetHost...)
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(portNum))
	reqBuf = append(reqBuf, portBytes[:]...)

	if _, err := conn.Write(reqBuf); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: write connect request: %w", err)
	}

	// 3. CONNECT reply: VER, REP, RSV, ATYP, BND.ADDR, BND.PORT
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: read connect reply: %w", err)
	}
	if header[0] != 0x05 {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: unexpected reply version %d", header[0])
	}
	if header[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: connect failed with reply code %d", header[1])
	}

	var discardLen int
	switch header[3] {
	case 0x01: // IPv4
		discardLen = 4 + 2
	case 0x03: // Domain
		var lenByte [1]byte
		if _, err := io.ReadFull(conn, lenByte[:]); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("socks5: read domain length: %w", err)
		}
		discardLen = int(lenByte[0]) + 2
	case 0x04: // IPv6
		discardLen = 16 + 2
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: unknown address type %d", header[3])
	}
	if _, err := io.CopyN(io.Discard, conn, int64(discardLen)); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks5: read bind address: %w", err)
	}

	// Clear handshake deadline so normal HTTP timeouts govern the connection.
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}
