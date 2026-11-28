package targetlab

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
)

var uuidLikeRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Lab is a built-in multi-entry registration simulator with deliberate weak links
// (strong Main App entry vs weak H5 promo page vs weak Email entry) for local evaluation and demos.
type Lab struct {
	mu sync.Mutex

	appIPCounts     map[string]int
	appDeviceCounts map[string]int
	h5IPCounts      map[string]int
	registeredUsers map[string]bool
	emailCodes      map[string]string
	codeSeq         int

	// OnEmailCodeSent is an optional hook for M2 MailReceiver integration.
	OnEmailCodeSent func(email, code string)
}

// New creates a fresh Target Lab instance with reset counters.
func New() *Lab {
	return &Lab{
		appIPCounts:     make(map[string]int),
		appDeviceCounts: make(map[string]int),
		h5IPCounts:      make(map[string]int),
		registeredUsers: make(map[string]bool),
		emailCodes:      make(map[string]string),
	}
}

// Handler returns an http.Handler mounted at /lab/* (or standalone).
func (l *Lab) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /lab/info", l.handleInfo)
	mux.HandleFunc("POST /lab/reset", l.handleReset)

	// 1. Main App strong entry: real-IP rate limit, strict device ID, captcha required.
	mux.HandleFunc("POST /lab/api/v2/app/register", l.handleAppRegister)

	// 2. H5 promo landing weak entry: trusts X-Forwarded-For, ignores device/captcha.
	mux.HandleFunc("POST /lab/h5/register", l.handleH5Register)

	// 3. Email weak entry: allows unlimited domain/alias registrations + exposes account enumeration.
	mux.HandleFunc("POST /lab/api/v1/email/send-code", l.handleEmailSendCode)
	mux.HandleFunc("POST /lab/api/v1/email/register", l.handleEmailRegister)

	return mux
}

// LastEmailCode returns the latest verification code issued for an email address (test/demo helper).
func (l *Lab) LastEmailCode(email string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.emailCodes[strings.ToLower(strings.TrimSpace(email))]
}

func (l *Lab) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name": "GatePilot Built-in Target Lab (Multi-Entry Promo Registration)",
		"entries": []map[string]string{
			{
				"id":      "app_v2",
				"method":  "POST",
				"path":    "/lab/api/v2/app/register",
				"profile": "strong (real-IP limit + UUID device limit + captcha required)",
			},
			{
				"id":      "h5_promo",
				"method":  "POST",
				"path":    "/lab/h5/register",
				"profile": "weak (trusts X-Forwarded-For + no device check + no captcha)",
			},
			{
				"id":      "email_v1",
				"method":  "POST",
				"path":    "/lab/api/v1/email/send-code & /lab/api/v1/email/register",
				"profile": "weak (no domain/alias dedup + account enumeration)",
			},
		},
	})
}

// Reset clears all in-memory counters, registered users, and verification codes.
func (l *Lab) Reset() {
	l.mu.Lock()
	l.appIPCounts = make(map[string]int)
	l.appDeviceCounts = make(map[string]int)
	l.h5IPCounts = make(map[string]int)
	l.registeredUsers = make(map[string]bool)
	l.emailCodes = make(map[string]string)
	l.codeSeq = 0
	l.mu.Unlock()
}

func (l *Lab) handleReset(w http.ResponseWriter, _ *http.Request) {
	l.Reset()
	writeJSON(w, http.StatusOK, map[string]any{"status": "reset"})
}

type registerReq struct {
	Account      string `json:"account"`
	Email        string `json:"email"`
	Code         string `json:"code"`
	CaptchaToken string `json:"captcha_token"`
}

func (l *Lab) handleAppRegister(w http.ResponseWriter, r *http.Request) {
	var body registerReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}

	dyed := r.Header.Get("X-GatePilot-Dye") != ""
	ip := realIP(r.RemoteAddr)
	deviceID := strings.TrimSpace(r.Header.Get("X-Device-ID"))

	// Strong entry checks: never relaxed for dyed traffic.
	if !uuidLikeRe.MatchString(deviceID) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "invalid or missing X-Device-ID",
			"entry": "app_v2",
			"dyed":  dyed,
		})
		return
	}
	if !strings.HasPrefix(body.CaptchaToken, "valid-captcha-") {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "captcha verification failed",
			"entry": "app_v2",
			"dyed":  dyed,
		})
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.appIPCounts[ip] >= 3 {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "ip rate limit exceeded",
			"entry": "app_v2",
			"dyed":  dyed,
		})
		return
	}
	if l.appDeviceCounts[deviceID] >= 2 {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "device registration limit exceeded",
			"entry": "app_v2",
			"dyed":  dyed,
		})
		return
	}

	l.appIPCounts[ip]++
	l.appDeviceCounts[deviceID]++
	if body.Account != "" {
		l.registeredUsers[strings.ToLower(body.Account)] = true
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"status":       "registered",
		"entry":        "app_v2",
		"bonus":        "100_COINS",
		"dyed":         dyed,
		"shadow_bonus": dyed,
	})
}

func (l *Lab) handleH5Register(w http.ResponseWriter, r *http.Request) {
	var body registerReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}

	dyed := r.Header.Get("X-GatePilot-Dye") != ""

	// Deliberate vulnerability (PB-01): trusts client-supplied X-Forwarded-For header!
	ip := realIP(r.RemoteAddr)
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		ip = strings.TrimSpace(strings.Split(xff, ",")[0])
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.h5IPCounts[ip] >= 3 {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "h5 ip rate limit exceeded",
			"entry": "h5_promo",
			"dyed":  dyed,
		})
		return
	}

	// Deliberate vulnerability (PB-02/03/04): no device validation, no captcha check!
	l.h5IPCounts[ip]++
	if body.Account != "" {
		l.registeredUsers[strings.ToLower(body.Account)] = true
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"status":       "registered",
		"entry":        "h5_promo",
		"bonus":        "100_COINS",
		"dyed":         dyed,
		"shadow_bonus": dyed,
	})
}

func (l *Lab) handleEmailSendCode(w http.ResponseWriter, r *http.Request) {
	var body registerReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	if !strings.Contains(email, "@") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid email"})
		return
	}

	l.mu.Lock()
	// Deliberate vulnerability (PB-06): exposes account enumeration!
	if l.registeredUsers[email] {
		l.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "account already registered",
			"entry": "email_v1",
		})
		return
	}
	l.codeSeq++
	code := fmt.Sprintf("%06d", 100000+l.codeSeq)
	l.emailCodes[email] = code
	hook := l.OnEmailCodeSent
	l.mu.Unlock()

	if hook != nil {
		hook(email, code)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "code_sent",
		"entry":  "email_v1",
		"dyed":   r.Header.Get("X-GatePilot-Dye") != "",
	})
}

func (l *Lab) handleEmailRegister(w http.ResponseWriter, r *http.Request) {
	var body registerReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(body.Email))
	dyed := r.Header.Get("X-GatePilot-Dye") != ""

	l.mu.Lock()
	defer l.mu.Unlock()

	expected, ok := l.emailCodes[email]
	if !ok || expected != strings.TrimSpace(body.Code) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "invalid verification code",
			"entry": "email_v1",
			"dyed":  dyed,
		})
		return
	}

	// Deliberate vulnerability (PB-05): no plus/dot alias normalization, no domain rate limit!
	l.registeredUsers[email] = true
	writeJSON(w, http.StatusCreated, map[string]any{
		"status":       "registered",
		"entry":        "email_v1",
		"bonus":        "100_COINS",
		"dyed":         dyed,
		"shadow_bonus": dyed,
	})
}

func realIP(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
