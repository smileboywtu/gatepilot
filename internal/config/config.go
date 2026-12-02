package config

import (
	"os"
	"strconv"
	"strings"
)

// Config holds runtime settings for GatePilot OSS.
type Config struct {
	Env                             string
	Addr                            string
	DatabaseURL                     string
	DataDir                         string
	DyeHMACSecret                   string
	AllowedOrigins                  []string
	APIToken                        string
	BrowserCDPURL                   string
	BrowserBinPath                  string
	BrowserMaxPages                 int
	BrowserSessionMaxAgeMin         int
	BrowserAllowPrivateSubresources bool
	BrowserLiveFPS                  int
	BrowserLiveMaxWidth             int
	BrowserLiveMaxHeight            int
	BrowserLiveJPEGQuality          int
	BrowserLiveMaxObsPerTask        int
	BrowserLiveMaxObsGlobal         int
	BrowserLiveKeyframesPerTsk      int
	TaskDeleteDrainTimeoutSec       int
}

// Load reads configuration from environment variables with safe local defaults.
func Load() Config {
	return Config{
		Env:                             envOr("GATEPILOT_ENV", "dev"),
		Addr:                            envOr("GATEPILOT_ADDR", "127.0.0.1:8080"),
		DatabaseURL:                     strings.TrimSpace(os.Getenv("GATEPILOT_DATABASE_URL")),
		DataDir:                         strings.TrimSpace(os.Getenv("GATEPILOT_DATA_DIR")),
		DyeHMACSecret:                   strings.TrimSpace(os.Getenv("GATEPILOT_DYE_HMAC_SECRET")),
		AllowedOrigins:                  envCSV("GATEPILOT_ALLOWED_ORIGINS"),
		APIToken:                        strings.TrimSpace(os.Getenv("GATEPILOT_API_TOKEN")),
		BrowserCDPURL:                   strings.TrimSpace(os.Getenv("GATEPILOT_BROWSER_CDP_URL")),
		BrowserBinPath:                  strings.TrimSpace(os.Getenv("GATEPILOT_BROWSER_BIN")),
		BrowserMaxPages:                 envInt("GATEPILOT_BROWSER_MAX_PAGES", 3),
		BrowserSessionMaxAgeMin:         envInt("GATEPILOT_BROWSER_SESSION_MAX_AGE_MINUTES", 30),
		BrowserAllowPrivateSubresources: envBool("GATEPILOT_BROWSER_ALLOW_PRIVATE_SUBRESOURCES", false),
		BrowserLiveFPS:                  envInt("GATEPILOT_BROWSER_LIVE_FPS", 6),
		BrowserLiveMaxWidth:             envInt("GATEPILOT_BROWSER_LIVE_MAX_WIDTH", 1024),
		BrowserLiveMaxHeight:            envInt("GATEPILOT_BROWSER_LIVE_MAX_HEIGHT", 640),
		BrowserLiveJPEGQuality:          envInt("GATEPILOT_BROWSER_LIVE_JPEG_QUALITY", 55),
		BrowserLiveMaxObsPerTask:        envInt("GATEPILOT_BROWSER_LIVE_MAX_OBSERVERS_PER_TASK", 4),
		BrowserLiveMaxObsGlobal:         envInt("GATEPILOT_BROWSER_LIVE_MAX_OBSERVERS_GLOBAL", 12),
		BrowserLiveKeyframesPerTsk:      envInt("GATEPILOT_BROWSER_LIVE_KEYFRAMES_PER_TASK", 20),
		TaskDeleteDrainTimeoutSec:       envInt("GATEPILOT_TASK_DELETE_DRAIN_TIMEOUT_SEC", 10),
	}
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func envCSV(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
