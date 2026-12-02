package browser

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

// Preset browser environment profile names.
const (
	PresetPlainHeadless    = "plain_headless"
	PresetStealthWinChrome = "stealth_win_chrome"
	PresetStealthMacChrome = "stealth_mac_chrome"
	PresetStealthAndroidH5 = "stealth_android_h5"
	PresetMismatchEnv      = "mismatch_env"
)

// Config configures the GatePilot browser runtime manager.
type Config struct {
	CDPURL                  string
	BinPath                 string
	MaxPages                int
	DefaultTimeout          time.Duration
	SessionTTL               time.Duration
	SessionMaxAge            time.Duration
	AllowPrivateSubresources bool
	LiveFPS                  int
	LiveMaxWidth            int
	LiveMaxHeight           int
	LiveJPEGQuality         int
	LiveMaxObserversPerTask int
	LiveMaxObserversGlobal  int
	LiveKeyframesPerTask    int
	LiveKeyframeMaxBytes    int
}

// LiveConfigSummary exposes normalized read-only screencast parameters to observers.
type LiveConfigSummary struct {
	FPS                 int `json:"fps"`
	ThrottleMs          int `json:"throttle_ms"`
	MaxWidth            int `json:"max_width"`
	MaxHeight           int `json:"max_height"`
	JPEGQuality         int `json:"jpeg_quality"`
	MaxObserversPerTask int `json:"max_observers_per_task"`
	MaxObserversGlobal  int `json:"max_observers_global"`
}

// LiveSessionInfo describes an active or recently observed browser page/session for a task.
type LiveSessionInfo struct {
	ID             string    `json:"id"`
	TaskID         string    `json:"task_id"`
	URL            string    `json:"url"`
	Title          string    `json:"title,omitempty"`
	Profile        string    `json:"profile,omitempty"`
	Action         string    `json:"action,omitempty"`
	Active         bool      `json:"active"`
	Streaming      bool      `json:"streaming"`
	ViewportWidth  int       `json:"viewport_width,omitempty"`
	ViewportHeight int       `json:"viewport_height,omitempty"`
	StartedAt      time.Time `json:"started_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// LiveFrameMeta is the JSON header packed before "\n\n<raw jpeg>" in WS binary frames.
type LiveFrameMeta struct {
	Type       string    `json:"type"`
	TaskID     string    `json:"task_id"`
	SessionID  string    `json:"session_id"`
	Seq        uint64    `json:"seq"`
	Timestamp  time.Time `json:"timestamp"`
	URL        string    `json:"url,omitempty"`
	Title      string    `json:"title,omitempty"`
	Profile    string    `json:"profile,omitempty"`
	Action     string    `json:"action,omitempty"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	Format     string    `json:"format"`
	Bytes      int       `json:"bytes"`
	Live       bool      `json:"live"`
	KeyframeID string    `json:"keyframe_id,omitempty"`
}

// LiveKeyframeSummary describes a stored in-memory keyframe snapshot without raw image bytes.
type LiveKeyframeSummary struct {
	ID         string    `json:"id"`
	TaskID     string    `json:"task_id"`
	SessionID  string    `json:"session_id"`
	URL        string    `json:"url,omitempty"`
	Title      string    `json:"title,omitempty"`
	Profile    string    `json:"profile,omitempty"`
	Action     string    `json:"action,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	Bytes      int       `json:"bytes"`
	CapturedAt time.Time `json:"captured_at"`
}

// LiveStateSnapshot is returned by GET /api/v1/tasks/{id}/browser/state and WS text state updates.
type LiveStateSnapshot struct {
	Type              string                `json:"type,omitempty"`
	TaskID            string                `json:"task_id"`
	SelectedSessionID string                `json:"selected_session_id,omitempty"`
	Paused            bool                  `json:"paused,omitempty"`
	Config            LiveConfigSummary     `json:"config"`
	Sessions          []LiveSessionInfo     `json:"sessions"`
	Keyframes         []LiveKeyframeSummary `json:"keyframes"`
	Observers         int                   `json:"observers"`
	DroppedFrames     uint64                `json:"dropped_frames,omitempty"`
	LastError         string                `json:"last_error,omitempty"`
}

// ProfileSpec specifies L1 browser environment & fingerprint spoofing parameters.
type ProfileSpec struct {
	Preset            string  `json:"preset,omitempty"`
	HideAutomation    *bool   `json:"hide_automation,omitempty"`
	AntiDebug         *bool   `json:"anti_debug,omitempty"`
	CanvasMode        string  `json:"canvas_mode,omitempty"` // native | seeded_noise | random_noise
	WebGLMode         string  `json:"webgl_mode,omitempty"`  // native | spoof_gpu
	AudioMode         string  `json:"audio_mode,omitempty"`  // native | seeded_noise
	FPSeed            string  `json:"fp_seed,omitempty"`
	UserAgent         string  `json:"user_agent,omitempty"`
	Platform          string  `json:"platform,omitempty"`
	CPUCores          int     `json:"cpu_cores,omitempty"`
	DeviceMemory      int     `json:"device_memory,omitempty"`
	ViewportWidth     int     `json:"viewport_width,omitempty"`
	ViewportHeight    int     `json:"viewport_height,omitempty"`
	DeviceScaleFactor float64 `json:"device_scale_factor,omitempty"`
	Timezone          string  `json:"timezone,omitempty"`
	Locale            string  `json:"locale,omitempty"`
	WebGLVendor       string  `json:"webgl_vendor,omitempty"`
	WebGLRenderer     string  `json:"webgl_renderer,omitempty"`
}

// ResolvedProfile is the concrete materialized profile applied to a browser page.
type ResolvedProfile struct {
	Name              string
	HideAutomation    bool
	AntiDebug         bool
	CanvasMode        string
	WebGLMode         string
	AudioMode         string
	FPSeed            string
	UserAgent         string
	Platform          string
	UAPlatform        string
	Mobile            bool
	CPUCores          int
	DeviceMemory      int
	ViewportWidth     int
	ViewportHeight    int
	DeviceScaleFactor float64
	Timezone          string
	Locale            string
	WebGLVendor       string
	WebGLRenderer     string
}

// SupportedPresets returns the canonical preset names for tool schemas.
func SupportedPresets() []string {
	return []string{
		PresetPlainHeadless,
		PresetStealthWinChrome,
		PresetStealthMacChrome,
		PresetStealthAndroidH5,
		PresetMismatchEnv,
	}
}

// ResolveProfile merges a preset with explicit field overrides into a concrete ResolvedProfile.
func ResolveProfile(spec ProfileSpec) ResolvedProfile {
	preset := strings.ToLower(strings.TrimSpace(spec.Preset))
	if preset == "" {
		preset = PresetStealthWinChrome
	}

	var p ResolvedProfile
	switch preset {
	case PresetPlainHeadless:
		p = ResolvedProfile{
			Name:              PresetPlainHeadless,
			HideAutomation:    false,
			AntiDebug:         false,
			CanvasMode:        "native",
			WebGLMode:         "native",
			AudioMode:         "native",
			ViewportWidth:     1280,
			ViewportHeight:    800,
			DeviceScaleFactor: 1,
			Timezone:          "Asia/Shanghai",
			Locale:            "zh-CN",
		}
	case PresetStealthMacChrome:
		p = ResolvedProfile{
			Name:              PresetStealthMacChrome,
			HideAutomation:    true,
			AntiDebug:         true,
			CanvasMode:        "seeded_noise",
			WebGLMode:         "spoof_gpu",
			AudioMode:         "seeded_noise",
			UserAgent:         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
			Platform:          "MacIntel",
			UAPlatform:        "macOS",
			Mobile:            false,
			CPUCores:          8,
			DeviceMemory:      16,
			ViewportWidth:     1440,
			ViewportHeight:    900,
			DeviceScaleFactor: 2,
			Timezone:          "Asia/Shanghai",
			Locale:            "zh-CN",
			WebGLVendor:       "Google Inc. (Apple)",
			WebGLRenderer:     "ANGLE (Apple, ANGLE Metal Renderer: Apple M2, Unspecified Version)",
		}
	case PresetStealthAndroidH5:
		p = ResolvedProfile{
			Name:              PresetStealthAndroidH5,
			HideAutomation:    true,
			AntiDebug:         true,
			CanvasMode:        "seeded_noise",
			WebGLMode:         "spoof_gpu",
			AudioMode:         "seeded_noise",
			UserAgent:         "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Mobile Safari/537.36",
			Platform:          "Linux armv81",
			UAPlatform:        "Android",
			Mobile:            true,
			CPUCores:          8,
			DeviceMemory:      8,
			ViewportWidth:     393,
			ViewportHeight:    851,
			DeviceScaleFactor: 2.75,
			Timezone:          "Asia/Shanghai",
			Locale:            "zh-CN",
			WebGLVendor:       "Qualcomm",
			WebGLRenderer:     "Adreno (TM) 740",
		}
	case PresetMismatchEnv:
		// Deliberately contradictory profile: macOS Chrome UA + Win32 platform + 2 cores + SwiftShader WebGL.
		p = ResolvedProfile{
			Name:              PresetMismatchEnv,
			HideAutomation:    true,
			AntiDebug:         true,
			CanvasMode:        "random_noise",
			WebGLMode:         "native",
			AudioMode:         "native",
			UserAgent:         "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
			Platform:          "Win32",
			UAPlatform:        "Windows",
			Mobile:            false,
			CPUCores:          2,
			DeviceMemory:      2,
			ViewportWidth:     1366,
			ViewportHeight:    768,
			DeviceScaleFactor: 1,
			Timezone:          "UTC",
			Locale:            "en-US",
		}
	default: // stealth_win_chrome
		p = ResolvedProfile{
			Name:              PresetStealthWinChrome,
			HideAutomation:    true,
			AntiDebug:         true,
			CanvasMode:        "seeded_noise",
			WebGLMode:         "spoof_gpu",
			AudioMode:         "seeded_noise",
			UserAgent:         "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
			Platform:          "Win32",
			UAPlatform:        "Windows",
			Mobile:            false,
			CPUCores:          8,
			DeviceMemory:      16,
			ViewportWidth:     1920,
			ViewportHeight:    1080,
			DeviceScaleFactor: 1,
			Timezone:          "Asia/Shanghai",
			Locale:            "zh-CN",
			WebGLVendor:       "Google Inc. (NVIDIA)",
			WebGLRenderer:     "ANGLE (NVIDIA, NVIDIA GeForce RTX 3060 Direct3D11 vs_5_0 ps_5_0, D3D11)",
		}
	}

	if spec.HideAutomation != nil {
		p.HideAutomation = *spec.HideAutomation
	}
	if spec.AntiDebug != nil {
		p.AntiDebug = *spec.AntiDebug
	}
	if v := strings.ToLower(strings.TrimSpace(spec.CanvasMode)); v != "" {
		p.CanvasMode = v
	}
	if v := strings.ToLower(strings.TrimSpace(spec.WebGLMode)); v != "" {
		p.WebGLMode = v
	}
	if v := strings.ToLower(strings.TrimSpace(spec.AudioMode)); v != "" {
		p.AudioMode = v
	}
	if v := strings.TrimSpace(spec.FPSeed); v != "" {
		p.FPSeed = v
	} else {
		p.FPSeed = randomSeed()
	}
	if v := strings.TrimSpace(spec.UserAgent); v != "" {
		p.UserAgent = v
	}
	if v := strings.TrimSpace(spec.Platform); v != "" {
		p.Platform = v
	}
	if spec.CPUCores > 0 {
		p.CPUCores = spec.CPUCores
	}
	if spec.DeviceMemory > 0 {
		p.DeviceMemory = spec.DeviceMemory
	}
	if spec.ViewportWidth > 0 {
		p.ViewportWidth = spec.ViewportWidth
	}
	if spec.ViewportHeight > 0 {
		p.ViewportHeight = spec.ViewportHeight
	}
	if spec.DeviceScaleFactor > 0 {
		p.DeviceScaleFactor = spec.DeviceScaleFactor
	}
	if v := strings.TrimSpace(spec.Timezone); v != "" {
		p.Timezone = v
	}
	if v := strings.TrimSpace(spec.Locale); v != "" {
		p.Locale = v
	}
	if v := strings.TrimSpace(spec.WebGLVendor); v != "" {
		p.WebGLVendor = v
	}
	if v := strings.TrimSpace(spec.WebGLRenderer); v != "" {
		p.WebGLRenderer = v
	}
	return p
}

// CookieInput represents a browser cookie to inject.
type CookieInput struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain,omitempty"`
	Path     string `json:"path,omitempty"`
	HTTPOnly bool   `json:"http_only,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
}

// StorageOps controls L1 client-side security state manipulation (Cookie/LocalStorage/SessionStorage/IndexedDB).
type StorageOps struct {
	ClearBefore          string            `json:"clear_before,omitempty"` // none | all | cookies | storage
	InjectCookies        []CookieInput     `json:"inject_cookies,omitempty"`
	StripCookies         []string          `json:"strip_cookies,omitempty"`
	InjectLocalStorage   map[string]string `json:"inject_local_storage,omitempty"`
	StripLocalStorage    []string          `json:"strip_local_storage,omitempty"`
	InjectSessionStorage map[string]string `json:"inject_session_storage,omitempty"`
	StripSessionStorage  []string          `json:"strip_session_storage,omitempty"`
}

// Action describes a single L2 declarative browser interaction step.
type Action struct {
	Type     string `json:"type"` // goto | wait | fill | click | press | eval
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
	Key      string `json:"key,omitempty"`
	WaitMs   int    `json:"wait_ms,omitempty"`
	Script   string `json:"script,omitempty"`
}

// ProbeRequest is the input payload for browser_probe.
type ProbeRequest struct {
	URL                 string      `json:"url"`
	SessionID           string      `json:"session_id,omitempty"`
	Profile             ProfileSpec `json:"profile,omitempty"`
	ObserveFingerprints *bool       `json:"observe_fingerprints,omitempty"`
	InitScript          string      `json:"init_script,omitempty"`
	EvalScript          string      `json:"eval_script,omitempty"`
	StorageOps          StorageOps  `json:"storage_ops,omitempty"`
	InteractionMode     string      `json:"interaction_mode,omitempty"` // instant | human_like
	Actions             []Action    `json:"actions,omitempty"`
	TimeoutSeconds      int         `json:"timeout_seconds,omitempty"`
}

// CookieSnapshot captures a raw (unredacted) browser cookie for L1/L0 token analysis and replay.
type CookieSnapshot struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain,omitempty"`
	Path     string `json:"path,omitempty"`
	HTTPOnly bool   `json:"http_only,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
	SameSite string `json:"same_site,omitempty"`
}

// SecurityState holds the captured client-side security state after page load and actions.
type SecurityState struct {
	Cookies             []CookieSnapshot  `json:"cookies,omitempty"`
	LocalStorage        map[string]string `json:"local_storage,omitempty"`
	SessionStorage      map[string]string `json:"session_storage,omitempty"`
	SuspectedRiskTokens []string          `json:"suspected_risk_tokens,omitempty"`
	CookieHeader        string            `json:"cookie_header,omitempty"`
}

// FingerprintTelemetry records which environment/fingerprint APIs and storage keys the target JS accessed.
type FingerprintTelemetry struct {
	APICalls            map[string]int `json:"api_calls,omitempty"`
	StorageKeysRead     []string       `json:"storage_keys_read,omitempty"`
	StorageKeysWritten  []string       `json:"storage_keys_written,omitempty"`
	AntiDebugDetected   bool           `json:"anti_debug_detected,omitempty"`
	DebuggerPausesCount int            `json:"debugger_pauses_count,omitempty"`
}

// CapturedTrafficSummary summarizes an authorized target request captured via CDP and persisted to recorder.
type CapturedTrafficSummary struct {
	TrafficID    string `json:"traffic_id"`
	Method       string `json:"method"`
	URL          string `json:"url"`
	ResourceType string `json:"resource_type,omitempty"`
	StatusCode   int    `json:"status_code,omitempty"`
	BodySnippet  string `json:"body_snippet,omitempty"`
}

// ProbeResult is the structured JSON response returned by browser_probe.
type ProbeResult struct {
	Available            bool                     `json:"available"`
	Message              string                   `json:"message,omitempty"`
	SessionID            string                   `json:"session_id,omitempty"`
	ResolvedProfile      string                   `json:"resolved_profile,omitempty"`
	FinalURL             string                   `json:"final_url,omitempty"`
	PageTitle            string                   `json:"page_title,omitempty"`
	VisibleTextSnippet   string                   `json:"visible_text_snippet,omitempty"`
	EvalResult           any                      `json:"eval_result,omitempty"`
	FingerprintTelemetry *FingerprintTelemetry    `json:"fingerprint_telemetry,omitempty"`
	SecurityState        *SecurityState           `json:"security_state,omitempty"`
	CapturedTraffic      []CapturedTrafficSummary `json:"captured_traffic,omitempty"`
	ActionLogs           []string                 `json:"action_logs,omitempty"`
}

func randomSeed() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var riskTokenKeywords = []string{
	"_abck", "bm_sz", "ak_bmsc", "cf_clearance", "__cf_bm",
	"acw_sc", "_uab_collina", "x5sec", "bx_et",
	"fp", "dfp", "device", "risk", "token", "sign", "csrf", "xsrf", "captcha", "session", "sid",
}

// DetectSuspectedRiskTokens flags cookie and storage keys likely carrying anti-bot / fingerprint tokens.
func DetectSuspectedRiskTokens(cookies []CookieSnapshot, ls, ss map[string]string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	check := func(prefix, name string) {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" {
			return
		}
		for _, kw := range riskTokenKeywords {
			if strings.Contains(lower, kw) {
				label := prefix + ":" + name
				if _, ok := seen[label]; !ok {
					seen[label] = struct{}{}
					out = append(out, label)
				}
				return
			}
		}
	}
	for _, c := range cookies {
		check("cookie", c.Name)
	}
	for k := range ls {
		check("localStorage", k)
	}
	for k := range ss {
		check("sessionStorage", k)
	}
	return out
}
