package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/agent"
	"github.com/smileboywtu/gatepilot/internal/browser"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/engine"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/mail"
)

const serverVersion = "0.2.0"

// Server wires GatePilot REST/SSE APIs backed by the autonomous exploration engine.
type Server struct {
	cfg          config.Config
	store        db.Store
	graphStore   graph.GraphStore
	engine       *engine.Manager
	mailProvider *mail.CloudflareProvider
	mux          *http.ServeMux

	metaMu    sync.RWMutex
	taskNames map[string]string
}

// New constructs a configured HTTP Server using the provided db.Store.
func New(cfg config.Config, store db.Store) *Server {
	var gs graph.GraphStore
	if pg, ok := store.(*db.PostgresStore); ok && pg != nil && pg.Pool() != nil {
		gs = graph.NewPostgresGraphStore(pg.Pool())
	} else {
		gs = graph.NewMemGraphStore()
	}
	return NewWithGraphStore(cfg, store, gs)
}

// NewWithGraphStore constructs a configured HTTP Server with an explicit GraphStore.
func NewWithGraphStore(cfg config.Config, store db.Store, gs graph.GraphStore) *Server {
	if store == nil {
		store = db.NewMemStore()
	}
	if gs == nil {
		gs = graph.NewMemGraphStore()
	}
	mgr := engine.NewManager(engine.ManagerConfig{
		LLMConfig:              agent.LoadLLMConfigFromEnv(),
		Store:                  store,
		GraphStore:             gs,
		DataDir:                cfg.DataDir,
		TaskDeleteDrainTimeout: time.Duration(cfg.TaskDeleteDrainTimeoutSec) * time.Second,
		BrowserConfig: browser.Config{
			CDPURL:                   cfg.BrowserCDPURL,
			BinPath:                  cfg.BrowserBinPath,
			MaxPages:                 cfg.BrowserMaxPages,
			SessionMaxAge:            time.Duration(cfg.BrowserSessionMaxAgeMin) * time.Minute,
			AllowPrivateSubresources: cfg.BrowserAllowPrivateSubresources,
			LiveFPS:                  cfg.BrowserLiveFPS,
			LiveMaxWidth:             cfg.BrowserLiveMaxWidth,
			LiveMaxHeight:            cfg.BrowserLiveMaxHeight,
			LiveJPEGQuality:          cfg.BrowserLiveJPEGQuality,
			LiveMaxObserversPerTask:  cfg.BrowserLiveMaxObsPerTask,
			LiveMaxObserversGlobal:   cfg.BrowserLiveMaxObsGlobal,
			LiveKeyframesPerTask:     cfg.BrowserLiveKeyframesPerTsk,
		},
	})
	return NewWithManager(cfg, store, gs, mgr)
}

// NewWithManager constructs a configured HTTP Server with an explicit engine.Manager (e.g. for tests).
func NewWithManager(cfg config.Config, store db.Store, gs graph.GraphStore, mgr *engine.Manager) *Server {
	if store == nil {
		store = db.NewMemStore()
	}
	if gs == nil {
		gs = graph.NewMemGraphStore()
	}
	if mgr == nil {
		mgr = engine.NewManager(engine.ManagerConfig{
			LLMConfig:  agent.LoadLLMConfigFromEnv(),
			Store:      store,
			GraphStore: gs,
			DataDir:    cfg.DataDir,
		})
	}
	s := &Server{
		cfg:          cfg,
		store:        store,
		graphStore:   gs,
		engine:       mgr,
		mailProvider: mail.NewCloudflareProvider(mail.CloudflareConfig{Mode: mail.ModePull}),
		mux:          http.NewServeMux(),
		taskNames:    make(map[string]string),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.withCORS(s.withAuth(s.mux))
}

func (s *Server) Engine() *engine.Manager {
	return s.engine
}

func (s *Server) GraphStore() graph.GraphStore {
	return s.graphStore
}

func (s *Server) MailProvider() *mail.CloudflareProvider {
	return s.mailProvider
}

// Close flushes persisted engine state cleanly on shutdown.
func (s *Server) Close() {
	if s.engine != nil {
		s.engine.Close()
	}
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			w.Header().Add("Vary", "Origin")
			if s.isOriginAllowedForRequest(origin, r) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-GatePilot-Dye, Cache-Control, Last-Event-ID")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			} else if r.Method == http.MethodOptions {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "禁止的跨域来源 (Origin not allowed)"})
				return
			}
		} else if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := strings.TrimSpace(s.cfg.APIToken)
		if expected == "" {
			next.ServeHTTP(w, r)
			return
		}
		path := r.URL.Path
		if path == "/healthz" || path == "/api/v1/webhooks/mail" || !strings.HasPrefix(path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		provided := extractRequestToken(r)
		if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="gatepilot"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "未授权：缺少或无效的 API Token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func extractRequestToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		if tok := strings.TrimSpace(auth[7:]); tok != "" {
			return tok
		}
	}
	// Allow query token on browser EventSource/WebSocket streams where custom headers are unsupported.
	if strings.HasSuffix(r.URL.Path, "/events") || strings.HasSuffix(r.URL.Path, "/browser/ws") {
		if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
			return tok
		}
	}
	return ""
}

func (s *Server) isOriginAllowedForRequest(origin string, r *http.Request) bool {
	parsed, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || parsed.Host == "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	// Same-origin requests are always allowed.
	if r != nil && r.Host != "" && strings.EqualFold(parsed.Host, r.Host) {
		return true
	}

	normalizedOrigin := scheme + "://" + strings.ToLower(parsed.Host)
	if len(s.cfg.AllowedOrigins) > 0 {
		for _, raw := range s.cfg.AllowedOrigins {
			rule := strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
			if rule == "" {
				continue
			}
			if rule == normalizedOrigin {
				return true
			}
			// Also allow bare host or host:port entries (e.g. "localhost:5173" or "192.168.1.50:5173").
			if !strings.Contains(rule, "://") && strings.EqualFold(parsed.Host, rule) {
				return true
			}
		}
		return false
	}

	// Default when GATEPILOT_ALLOWED_ORIGINS is unset: allow loopback origins only.
	return isLoopbackOriginHost(parsed.Hostname())
}

func isLoopbackOriginHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (s *Server) wsOriginPatterns(r *http.Request) []string {
	patterns := make([]string, 0, len(s.cfg.AllowedOrigins)+8)
	if r != nil && strings.TrimSpace(r.Host) != "" {
		patterns = append(patterns, strings.ToLower(strings.TrimSpace(r.Host)))
	}
	if len(s.cfg.AllowedOrigins) == 0 {
		return append(patterns, "localhost", "localhost:*", "127.0.0.1", "127.0.0.1:*", "[::1]", "[::1]:*")
	}
	for _, raw := range s.cfg.AllowedOrigins {
		rule := strings.TrimRight(strings.TrimSpace(raw), "/")
		if rule == "" {
			continue
		}
		if strings.Contains(rule, "://") {
			if u, err := url.Parse(rule); err == nil && u.Host != "" {
				patterns = append(patterns, strings.ToLower(u.Host))
			}
		} else {
			patterns = append(patterns, strings.ToLower(rule))
		}
	}
	return patterns
}

func (s *Server) routes() {
	// Health
	s.mux.HandleFunc("GET /healthz", s.handleHealth)

	// Templates & Presets
	s.mux.HandleFunc("GET /api/v1/templates", s.handleGetTemplates)

	// Autonomous Exploration Tasks & Real-Time SSE
	s.mux.HandleFunc("GET /api/v1/tasks", s.handleListTasks)
	s.mux.HandleFunc("POST /api/v1/tasks", s.handleCreateTask)
	s.mux.HandleFunc("POST /api/v1/tasks/delete-preview/batch", s.handlePreviewBatchTaskDelete)
	s.mux.HandleFunc("POST /api/v1/tasks/delete/batch", s.handleDeleteTasksBatch)
	s.mux.HandleFunc("GET /api/v1/tasks/delete-audit", s.handleListTaskDeleteAudits)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}", s.handleGetTask)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/delete-preview", s.handlePreviewTaskDelete)
	s.mux.HandleFunc("DELETE /api/v1/tasks/{id}", s.handleDeleteTask)
	s.mux.HandleFunc("GET /api/v1/conversations", s.handleListConversations)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/start", s.handleStartTask)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/pause", s.handlePauseTask)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/resume", s.handleResumeTask)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/stop", s.handleStopTask)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/hint", s.handleTaskHint)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/ask", s.handleAskSideQuestion)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/qa", s.handleListSideQA)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/chat", s.handleTaskChat)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/chat", s.handleListTaskChat)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/goals", s.handleGetTaskGoals)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/goals", s.handleAddTaskGoal)
	s.mux.HandleFunc("PUT /api/v1/tasks/{id}/goals/{goalId}", s.handleEditTaskGoal)
	s.mux.HandleFunc("DELETE /api/v1/tasks/{id}/goals/{goalId}", s.handleDeleteTaskGoal)
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/constraints", s.handleAddTaskConstraint)
	s.mux.HandleFunc("DELETE /api/v1/tasks/{id}/constraints/{constraintId}", s.handleDeleteTaskConstraint)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/approvals", s.handleListTaskApprovals)
	s.mux.HandleFunc("PUT /api/v1/tasks/{id}/intercept", s.handleUpdateTaskIntercept)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/events", s.handleTaskEventsSSE)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/browser/state", s.handleGetTaskBrowserState)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/browser/keyframes/{keyframeId}", s.handleGetTaskBrowserKeyframe)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/browser/ws", s.handleTaskBrowserWS)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/graph", s.handleGetTaskGraph)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/findings", s.handleGetTaskFindings)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/history-context", s.handleGetTaskHistoryContext)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/agent-traces", s.handleGetTaskAgentTraces)
	s.mux.HandleFunc("GET /api/v1/tasks/{id}/report", s.handleGetTaskReport)
	s.mux.HandleFunc("GET /api/tasks/{id}/report", s.handleGetTaskReport)

	// Target Workspace & Centralized Findings (Plan B / Route A+)
	s.mux.HandleFunc("GET /api/v1/targets", s.handleListTargets)
	s.mux.HandleFunc("GET /api/v1/targets/{key}", s.handleGetTargetWorkspace)
	s.mux.HandleFunc("GET /api/v1/findings", s.handleListCentralFindings)
	s.mux.HandleFunc("PATCH /api/v1/findings/{id}", s.handlePatchFinding)

	// High-Risk Intercept Approvals (Global Audit Log, Decision & Rule/Custody Config)
	s.mux.HandleFunc("GET /api/v1/approvals", s.handleListAllApprovals)
	s.mux.HandleFunc("POST /api/v1/approvals/{id}/decide", s.handleDecideApproval)
	s.mux.HandleFunc("GET /api/v1/intercept/config", s.handleGetInterceptConfig)
	s.mux.HandleFunc("PUT /api/v1/intercept/config", s.handleUpdateInterceptConfig)

	// Finding Retest
	s.mux.HandleFunc("POST /api/v1/findings/{id}/retest", s.handleRetestFinding)

	// Global Asset Graph & HAR/cURL Import
	s.mux.HandleFunc("GET /api/v1/assets/graph", s.handleGetAssetGraph)
	s.mux.HandleFunc("POST /api/v1/assets/import", s.handleImportAssets)

	// Recorded Traffic Replay (supports ?task_id= and ?run_id=)
	s.mux.HandleFunc("GET /api/v1/traffic", s.handleListTraffic)

	// LLM Configuration, Multi-Profile Pool, Routing, Usage & Connectivity Test
	s.mux.HandleFunc("GET /api/v1/llm/config", s.handleGetLLMConfig)
	s.mux.HandleFunc("PUT /api/v1/llm/config", s.handleUpdateLLMConfig)
	s.mux.HandleFunc("POST /api/v1/llm/test", s.handleTestLLMConfig)
	s.mux.HandleFunc("GET /api/v1/llm/profiles", s.handleListLLMProfiles)
	s.mux.HandleFunc("POST /api/v1/llm/profiles", s.handleCreateLLMProfile)
	s.mux.HandleFunc("PUT /api/v1/llm/profiles/{id}", s.handleUpdateLLMProfile)
	s.mux.HandleFunc("DELETE /api/v1/llm/profiles/{id}", s.handleDeleteLLMProfile)
	s.mux.HandleFunc("POST /api/v1/llm/profiles/{id}/activate", s.handleActivateLLMProfile)
	s.mux.HandleFunc("POST /api/v1/llm/profiles/{id}/test", s.handleTestLLMProfile)
	s.mux.HandleFunc("PUT /api/v1/llm/routing", s.handleUpdateLLMRouting)
	s.mux.HandleFunc("GET /api/v1/llm/usage", s.handleGetLLMUsage)
	s.mux.HandleFunc("POST /api/v1/llm/models", s.handleListLLMModels)

	// System Settings & Global Broadcast Board
	s.mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/v1/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("POST /api/v1/settings/test-proxy", s.handleTestProxy)
	s.mux.HandleFunc("POST /api/v1/settings/test-search", s.handleTestSearch)
	s.mux.HandleFunc("GET /api/v1/broadcasts", s.handleListBroadcasts)

	// Agent, Tool & Skill Management
	s.mux.HandleFunc("GET /api/v1/agents", s.handleListAgents)
	s.mux.HandleFunc("PUT /api/v1/agents/{id}", s.handleUpdateAgent)
	s.mux.HandleFunc("GET /api/v1/tools", s.handleListTools)
	s.mux.HandleFunc("PUT /api/v1/tools/{name}", s.handleUpdateTool)
	s.mux.HandleFunc("GET /api/v1/skills", s.handleListSkills)
	s.mux.HandleFunc("POST /api/v1/skills", s.handleCreateSkill)
	s.mux.HandleFunc("PUT /api/v1/skills/{id}", s.handleUpdateSkill)
	s.mux.HandleFunc("DELETE /api/v1/skills/{id}", s.handleDeleteSkill)

	// MCP Server Management
	s.mux.HandleFunc("GET /api/v1/mcp/servers", s.handleListMCPServers)
	s.mux.HandleFunc("POST /api/v1/mcp/servers", s.handleCreateMCPServer)
	s.mux.HandleFunc("PUT /api/v1/mcp/servers/{id}", s.handleUpdateMCPServer)
	s.mux.HandleFunc("DELETE /api/v1/mcp/servers/{id}", s.handleDeleteMCPServer)
	s.mux.HandleFunc("POST /api/v1/mcp/servers/{id}/sync", s.handleSyncMCPServer)
	s.mux.HandleFunc("POST /api/v1/mcp/servers/{id}/test", s.handleTestMCPServer)

	// Mail Verification Channel Config, Test & Webhook
	s.mux.HandleFunc("GET /api/v1/mail/config", s.handleGetMailConfig)
	s.mux.HandleFunc("PUT /api/v1/mail/config", s.handleUpdateMailConfig)
	s.mux.HandleFunc("POST /api/v1/mail/test", s.handleTestMailConfig)
	s.mux.HandleFunc("POST /api/v1/webhooks/mail", s.handleMailWebhook)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"service":        "gatepilot-oss",
		"version":        serverVersion,
		"llm_configured": s.engine.HasConfiguredLLM(),
		"timestamp":      time.Now().UTC().Format(time.RFC3339),
	})
}

type apiTrafficRecord struct {
	ID              string            `json:"id"`
	TaskID          string            `json:"task_id,omitempty"`
	ProjectID       string            `json:"project_id,omitempty"`
	Method          string            `json:"method"`
	URL             string            `json:"url"`
	RequestHeaders  map[string]string `json:"request_headers"`
	RequestBody     string            `json:"request_body"`
	StatusCode      int               `json:"status_code"`
	ResponseHeaders map[string]string `json:"response_headers"`
	ResponseBody    string            `json:"response_body"`
	LatencyMs       int64             `json:"latency_ms"`
	DyeHeader       string            `json:"dye_header,omitempty"`
	DyeValue        string            `json:"dye_value,omitempty"`
	Dyed            bool              `json:"dyed"`
	Redacted        bool              `json:"redacted"`
	ProbeMeta       map[string]string `json:"probe_meta,omitempty"`
	CreatedAt       string            `json:"created_at"`
}

func (s *Server) handleListTraffic(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	taskID := strings.TrimSpace(q.Get("task_id"))
	if taskID == "" {
		taskID = strings.TrimSpace(q.Get("run_id"))
	}
	limit := 100
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	offset := 0
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		if n, err := strconv.Atoi(rawOffset); err == nil && n >= 0 {
			offset = n
		}
	} else if rawPage := strings.TrimSpace(q.Get("page")); rawPage != "" {
		if p, err := strconv.Atoi(rawPage); err == nil && p >= 1 {
			offset = (p - 1) * limit
		}
	}
	records, total, err := s.store.QueryTraffic(r.Context(), db.TrafficQuery{
		RunID:  taskID,
		Search: strings.TrimSpace(q.Get("search")),
		Method: strings.TrimSpace(q.Get("method")),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]apiTrafficRecord, 0, len(records))
	for _, rec := range records {
		out = append(out, toAPITrafficRecord(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"records": out,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}

func toAPITrafficRecord(rec db.TrafficRecord) apiTrafficRecord {
	reqHdrs, reqRedacted, dyeHdr, dyeVal := flattenTrafficHeaders(rec.ReqHeaders)
	respHdrs, respRedacted, _, _ := flattenTrafficHeaders(rec.RespHeaders)
	redacted := reqRedacted || respRedacted ||
		strings.Contains(rec.ReqBody, "[REDACTED]") ||
		strings.Contains(rec.RespBody, "[REDACTED]")

	return apiTrafficRecord{
		ID:              rec.ID,
		TaskID:          rec.RunID,
		ProjectID:       rec.ProjectID,
		Method:          rec.Method,
		URL:             rec.URL,
		RequestHeaders:  reqHdrs,
		RequestBody:     rec.ReqBody,
		StatusCode:      rec.StatusCode,
		ResponseHeaders: respHdrs,
		ResponseBody:    rec.RespBody,
		LatencyMs:       rec.DurationMs,
		DyeHeader:       dyeHdr,
		DyeValue:        dyeVal,
		Dyed:            rec.Dyed,
		Redacted:        redacted,
		ProbeMeta:       rec.ProbeMeta,
		CreatedAt:       rec.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func flattenTrafficHeaders(in map[string][]string) (flat map[string]string, redacted bool, dyeHeader string, dyeValue string) {
	flat = make(map[string]string, len(in))
	for k, vals := range in {
		joined := strings.Join(vals, ", ")
		flat[k] = joined
		if strings.Contains(joined, "[REDACTED]") {
			redacted = true
		}
		if strings.HasPrefix(strings.ToLower(k), "x-gatepilot-dye") {
			dyeHeader = k
			dyeValue = joined
		}
	}
	return flat, redacted, dyeHeader, dyeValue
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
