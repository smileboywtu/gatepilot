package netfp

import (
	"context"
	"crypto/rand"
	"math/big"
	"strings"

	"github.com/bogdanfinn/tls-client/profiles"
)

// Standard L0 TLS and Header profile identifiers.
const (
	TLSProfileGoDefault     = "go_default"
	TLSProfileChromeWin     = "chrome_win"
	TLSProfileChromeMac     = "chrome_mac"
	TLSProfileSafariMac     = "safari_mac"
	TLSProfileFirefoxWin    = "firefox_win"
	TLSProfileSafariIOS     = "safari_ios"
	TLSProfileOkhttpAndroid = "okhttp_android"
	TLSProfileRandom        = "random"

	HeaderProfileRaw           = "raw"
	HeaderProfileChromeWin     = "chrome_win"
	HeaderProfileChromeMac     = "chrome_mac"
	HeaderProfileSafariMac     = "safari_mac"
	HeaderProfileFirefoxWin    = "firefox_win"
	HeaderProfileSafariIOS     = "safari_ios"
	HeaderProfileOkhttpAndroid = "okhttp_android"
)

// Options controls per-request L0 passive TLS/H2 and HTTP header fingerprinting.
type Options struct {
	TLSProfile    string `json:"tls_profile,omitempty"`
	HeaderProfile string `json:"header_profile,omitempty"`
}

// IsDefault reports whether no custom TLS or header fingerprint profile is requested.
func (o Options) IsDefault() bool {
	tp := NormalizeTLSProfile(o.TLSProfile)
	hp := NormalizeHeaderProfile(o.HeaderProfile)
	return (tp == "" || tp == TLSProfileGoDefault) && (hp == "" || hp == HeaderProfileRaw)
}

type optionsCtxKey struct{}

// WithOptions attaches per-request L0 fingerprint options to ctx.
func WithOptions(ctx context.Context, opts Options) context.Context {
	return context.WithValue(ctx, optionsCtxKey{}, opts)
}

// OptionsFromContext extracts per-request L0 fingerprint options from ctx.
func OptionsFromContext(ctx context.Context) (Options, bool) {
	if ctx == nil {
		return Options{}, false
	}
	v, ok := ctx.Value(optionsCtxKey{}).(Options)
	return v, ok
}

// HeaderSpec defines realistic ordered HTTP headers and HTTP/2 pseudo-header order for a client profile.
type HeaderSpec struct {
	Name         string
	Defaults     map[string]string
	HeaderOrder  []string
	PHeaderOrder []string
}

var rotationOrder = []string{
	TLSProfileChromeWin,
	TLSProfileChromeMac,
	TLSProfileSafariMac,
	TLSProfileFirefoxWin,
	TLSProfileSafariIOS,
	TLSProfileOkhttpAndroid,
}

// RotationProfiles returns a copy of the ordered browser/mobile profiles for repeat rotation.
func RotationProfiles() []string {
	out := make([]string, len(rotationOrder))
	copy(out, rotationOrder)
	return out
}

// SupportedTLSProfiles returns canonical TLS profile names exposed in tool schemas.
func SupportedTLSProfiles() []string {
	return []string{
		TLSProfileGoDefault,
		TLSProfileChromeWin,
		TLSProfileChromeMac,
		TLSProfileSafariMac,
		TLSProfileFirefoxWin,
		TLSProfileSafariIOS,
		TLSProfileOkhttpAndroid,
		TLSProfileRandom,
	}
}

// SupportedHeaderProfiles returns canonical header profile names exposed in tool schemas.
func SupportedHeaderProfiles() []string {
	return []string{
		HeaderProfileRaw,
		HeaderProfileChromeWin,
		HeaderProfileChromeMac,
		HeaderProfileSafariMac,
		HeaderProfileFirefoxWin,
		HeaderProfileSafariIOS,
		HeaderProfileOkhttpAndroid,
	}
}

// NormalizeTLSProfile canonicalizes a TLS profile name.
func NormalizeTLSProfile(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return TLSProfileGoDefault
	}
	return s
}

// NormalizeHeaderProfile canonicalizes a header profile name.
func NormalizeHeaderProfile(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return HeaderProfileRaw
	}
	return s
}

// PickRandomTLSProfile returns a random concrete browser/mobile TLS profile from RotationProfiles.
func PickRandomTLSProfile() string {
	idx := 0
	if n, err := rand.Int(rand.Reader, big.NewInt(int64(len(rotationOrder)))); err == nil {
		idx = int(n.Int64())
	}
	return rotationOrder[idx]
}

// ResolveClientProfile maps a logical TLSProfile name to a concrete tls-client ClientProfile.
// Returns (resolvedName, profile, useTLSClient).
func ResolveClientProfile(raw string) (string, profiles.ClientProfile, bool) {
	name := NormalizeTLSProfile(raw)
	if name == TLSProfileGoDefault {
		return TLSProfileGoDefault, profiles.DefaultClientProfile, false
	}
	if name == TLSProfileRandom {
		name = PickRandomTLSProfile()
	}

	switch name {
	case TLSProfileChromeWin:
		return TLSProfileChromeWin, profiles.Chrome_133, true
	case TLSProfileChromeMac:
		return TLSProfileChromeMac, profiles.Chrome_133, true
	case TLSProfileSafariMac:
		return TLSProfileSafariMac, profiles.Safari_16_0, true
	case TLSProfileFirefoxWin:
		return TLSProfileFirefoxWin, profiles.Firefox_135, true
	case TLSProfileSafariIOS:
		return TLSProfileSafariIOS, profiles.Safari_IOS_18_5, true
	case TLSProfileOkhttpAndroid:
		return TLSProfileOkhttpAndroid, profiles.Okhttp4Android13, true
	default:
		if direct, ok := profiles.MappedTLSClients[name]; ok {
			return name, direct, true
		}
		return TLSProfileChromeWin, profiles.Chrome_133, true
	}
}

// ResolveHeaderSpec returns the HeaderSpec for the given profile name.
// Returns (spec, true) for non-raw profiles, or (zero, false) for raw.
func ResolveHeaderSpec(raw string) (HeaderSpec, bool) {
	name := NormalizeHeaderProfile(raw)
	switch name {
	case HeaderProfileRaw:
		return HeaderSpec{}, false
	case HeaderProfileChromeWin:
		return HeaderSpec{
			Name: HeaderProfileChromeWin,
			Defaults: map[string]string{
				"sec-ch-ua":          `"Not(A:Brand";v="99", "Google Chrome";v="133", "Chromium";v="133"`,
				"sec-ch-ua-mobile":   "?0",
				"sec-ch-ua-platform": `"Windows"`,
				"user-agent":         "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
				"accept":             "application/json, text/plain, */*",
				"sec-fetch-site":     "same-origin",
				"sec-fetch-mode":     "cors",
				"sec-fetch-dest":     "empty",
				"accept-encoding":    "gzip, deflate, br, zstd",
				"accept-language":    "zh-CN,zh;q=0.9,en;q=0.8",
			},
			HeaderOrder: []string{
				"host", "content-length", "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform",
				"upgrade-insecure-requests", "user-agent", "content-type", "accept", "origin",
				"sec-fetch-site", "sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest", "referer",
				"accept-encoding", "accept-language", "cookie", "priority",
			},
			PHeaderOrder: []string{":method", ":authority", ":scheme", ":path"},
		}, true
	case HeaderProfileChromeMac:
		return HeaderSpec{
			Name: HeaderProfileChromeMac,
			Defaults: map[string]string{
				"sec-ch-ua":          `"Not(A:Brand";v="99", "Google Chrome";v="133", "Chromium";v="133"`,
				"sec-ch-ua-mobile":   "?0",
				"sec-ch-ua-platform": `"macOS"`,
				"user-agent":         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
				"accept":             "application/json, text/plain, */*",
				"sec-fetch-site":     "same-origin",
				"sec-fetch-mode":     "cors",
				"sec-fetch-dest":     "empty",
				"accept-encoding":    "gzip, deflate, br, zstd",
				"accept-language":    "zh-CN,zh;q=0.9,en-US;q=0.8,en;q=0.7",
			},
			HeaderOrder: []string{
				"host", "content-length", "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform",
				"upgrade-insecure-requests", "user-agent", "content-type", "accept", "origin",
				"sec-fetch-site", "sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest", "referer",
				"accept-encoding", "accept-language", "cookie", "priority",
			},
			PHeaderOrder: []string{":method", ":authority", ":scheme", ":path"},
		}, true
	case HeaderProfileSafariMac:
		return HeaderSpec{
			Name: HeaderProfileSafariMac,
			Defaults: map[string]string{
				"accept":          "application/json, text/plain, */*",
				"sec-fetch-site":  "same-origin",
				"accept-language": "zh-CN,zh-Hans;q=0.9",
				"accept-encoding": "gzip, deflate, br",
				"sec-fetch-mode":  "cors",
				"user-agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Safari/605.1.15",
				"sec-fetch-dest":  "empty",
			},
			HeaderOrder: []string{
				"host", "accept", "sec-fetch-site", "accept-language", "accept-encoding",
				"sec-fetch-mode", "content-type", "origin", "user-agent", "referer",
				"content-length", "sec-fetch-dest", "cookie",
			},
			PHeaderOrder: []string{":method", ":scheme", ":path", ":authority"},
		}, true
	case HeaderProfileFirefoxWin:
		return HeaderSpec{
			Name: HeaderProfileFirefoxWin,
			Defaults: map[string]string{
				"user-agent":      "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:135.0) Gecko/20100101 Firefox/135.0",
				"accept":          "application/json, text/plain, */*",
				"accept-language": "zh-CN,zh;q=0.8,en-US;q=0.5,en;q=0.3",
				"accept-encoding": "gzip, deflate, br, zstd",
				"sec-fetch-dest":  "empty",
				"sec-fetch-mode":  "cors",
				"sec-fetch-site":  "same-origin",
			},
			HeaderOrder: []string{
				"host", "user-agent", "accept", "accept-language", "accept-encoding",
				"referer", "content-type", "content-length", "origin", "connection",
				"cookie", "sec-fetch-dest", "sec-fetch-mode", "sec-fetch-site",
			},
			PHeaderOrder: []string{":method", ":path", ":authority", ":scheme"},
		}, true
	case HeaderProfileSafariIOS:
		return HeaderSpec{
			Name: HeaderProfileSafariIOS,
			Defaults: map[string]string{
				"accept":          "application/json, text/plain, */*",
				"sec-fetch-site":  "same-origin",
				"accept-language": "zh-CN,zh-Hans;q=0.9",
				"accept-encoding": "gzip, deflate, br",
				"sec-fetch-mode":  "cors",
				"user-agent":      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1",
				"sec-fetch-dest":  "empty",
			},
			HeaderOrder: []string{
				"host", "accept", "sec-fetch-site", "accept-language", "accept-encoding",
				"sec-fetch-mode", "content-type", "origin", "user-agent", "referer",
				"content-length", "sec-fetch-dest", "cookie",
			},
			PHeaderOrder: []string{":method", ":scheme", ":path", ":authority"},
		}, true
	case HeaderProfileOkhttpAndroid:
		return HeaderSpec{
			Name: HeaderProfileOkhttpAndroid,
			Defaults: map[string]string{
				"user-agent":      "okhttp/4.12.0",
				"accept":          "application/json",
				"accept-encoding": "gzip",
			},
			HeaderOrder: []string{
				"host", "content-type", "content-length", "accept", "user-agent",
				"accept-encoding", "cookie",
			},
			PHeaderOrder: []string{":method", ":path", ":scheme", ":authority"},
		}, true
	default:
		return HeaderSpec{}, false
	}
}
