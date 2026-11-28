package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/smileboywtu/gatepilot/internal/ai"
	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/importer"
	"github.com/smileboywtu/gatepilot/internal/mail"
	"github.com/smileboywtu/gatepilot/internal/recorder"
	"github.com/smileboywtu/gatepilot/internal/targetlab"
)

const defaultTargetLabProjectID = "proj_target_lab"

var allowedCORSOrigins = map[string]bool{
	"http://localhost:5173": true,
	"http://127.0.0.1:5173": true,
}

// Server wires GatePilot REST APIs, M2/M3/M4 subsystems, and the optional built-in Target Lab.
type Server struct {
	cfg          config.Config
	store        db.Store
	graphStore   graph.GraphStore
	lab          *targetlab.Lab
	mailProvider *mail.CloudflareProvider
	synthesizer  *ai.Synthesizer
	mux          *http.ServeMux

	mu   sync.RWMutex
	runs map[string]*storedRun
}

// New constructs a configured HTTP Server.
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
	if gs == nil {
		gs = graph.NewMemGraphStore()
	}
	s := &Server{
		cfg:          cfg,
		store:        store,
		graphStore:   gs,
		mailProvider: mail.NewCloudflareProvider(mail.CloudflareConfig{Mode: mail.ModePull}),
		synthesizer:  ai.NewSynthesizer(ai.LoadConfig(), nil),
		mux:          http.NewServeMux(),
		runs:         make(map[string]*storedRun),
	}
	if cfg.EnableTargetLab {
		s.lab = targetlab.New()
		s.seedDefaultTargetLabProject()
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.withCORS(s.mux)
}

func (s *Server) Lab() *targetlab.Lab {
	return s.lab
}

func (s *Server) GraphStore() graph.GraphStore {
	return s.graphStore
}

func (s *Server) MailProvider() *mail.CloudflareProvider {
	return s.mailProvider
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if allowedCORSOrigins[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-GatePilot-Dye")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	// Health & M1 endpoints
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("GET /api/v1/traffic", s.handleListTraffic)
	s.mux.HandleFunc("POST /api/v1/probe", s.handleProbe)

	// M3 Asset / Exploration Graph & Traffic Import endpoints
	s.mux.HandleFunc("POST /api/v1/projects/{id}/import", s.handleImportProject)
	s.mux.HandleFunc("GET /api/v1/projects/{id}/graph", s.handleGetProjectGraph)

	// M2/M3 Assessment Run, Retest & Report endpoints
	s.mux.HandleFunc("POST /api/v1/runs", s.handleStartRun)
	s.mux.HandleFunc("GET /api/v1/runs", s.handleListRuns)
	s.mux.HandleFunc("GET /api/v1/runs/{id}", s.handleGetRun)
	s.mux.HandleFunc("POST /api/v1/runs/{id}/retest", s.handleRetestRun)
	s.mux.HandleFunc("GET /api/v1/runs/{id}/report", s.handleRunReport)

	// M2 Cloudflare Mail Config, Test & Webhook endpoints
	s.mux.HandleFunc("GET /api/v1/mail/config", s.handleGetMailConfig)
	s.mux.HandleFunc("PUT /api/v1/mail/config", s.handleUpdateMailConfig)
	s.mux.HandleFunc("POST /api/v1/mail/test", s.handleTestMailConfig)
	s.mux.HandleFunc("POST /api/v1/webhooks/mail", s.handleMailWebhook)

	if s.lab != nil {
		s.mux.Handle("/lab/", s.lab.Handler())
	}
}

func (s *Server) seedDefaultTargetLabProject() {
	ctx := context.Background()
	if _, err := s.store.GetProject(ctx, defaultTargetLabProjectID); err == nil {
		return
	}

	hosts := []string{"127.0.0.1:8080", "localhost:8080"}
	if addr := strings.TrimSpace(s.cfg.Addr); addr != "" {
		found := false
		for _, h := range hosts {
			if strings.EqualFold(h, addr) {
				found = true
				break
			}
		}
		if !found {
			hosts = append(hosts, addr)
		}
	}

	proj := db.Project{
		ID:             defaultTargetLabProjectID,
		Name:           "Built-in Target Lab",
		Description:    "Built-in multi-entry registration simulator comparing strong Main App v2 against weak H5 promo landing and Email v1 registration flows.",
		Authorized:     true,
		AllowedHosts:   hosts,
		AllowedPaths:   []string{"/lab/"},
		MaxQPS:         100,
		MaxRequests:    200,
		DyeHeader:      guardrails.DefaultDyeHeader,
		DyeValue:       "authorized-eval",
		CredentialPref: "gp_test_",
	}
	_ = s.store.CreateProject(ctx, proj)

	// Seed baseline Asset Graph for the built-in Target Lab so the Dual Graph view works immediately.
	baseAddr := strings.TrimSpace(s.cfg.Addr)
	if baseAddr == "" {
		baseAddr = "127.0.0.1:8080"
	}
	baseURL := "http://" + baseAddr
	seedEndpoints := []importer.ImportedEndpoint{
		{
			ID:               "ep_app_v2_register",
			Name:             "POST /lab/api/v2/app/register",
			EntryType:        "app",
			AuthMethod:       "sms",
			Role:             "register",
			Method:           http.MethodPost,
			URL:              baseURL + "/lab/api/v2/app/register",
			Host:             baseAddr,
			Path:             "/lab/api/v2/app/register",
			DeviceHeader:     "X-Device-ID",
			CaptchaField:     "captcha_token",
			ObservedDefenses: []string{"captcha", "device_fingerprint"},
		},
		{
			ID:               "ep_h5_promo_register",
			Name:             "POST /lab/h5/register",
			EntryType:        "h5",
			AuthMethod:       "sms",
			Role:             "register",
			Method:           http.MethodPost,
			URL:              baseURL + "/lab/h5/register",
			Host:             baseAddr,
			Path:             "/lab/h5/register",
			ObservedDefenses: []string{},
		},
		{
			ID:               "ep_email_v1_send_code",
			Name:             "POST /lab/api/v1/email/send-code",
			EntryType:        "web",
			AuthMethod:       "email",
			Role:             "send_code",
			Method:           http.MethodPost,
			URL:              baseURL + "/lab/api/v1/email/send-code",
			Host:             baseAddr,
			Path:             "/lab/api/v1/email/send-code",
			ObservedDefenses: []string{},
		},
		{
			ID:               "ep_email_v1_register",
			Name:             "POST /lab/api/v1/email/register",
			EntryType:        "web",
			AuthMethod:       "email",
			Role:             "register",
			Method:           http.MethodPost,
			URL:              baseURL + "/lab/api/v1/email/register",
			Host:             baseAddr,
			Path:             "/lab/api/v1/email/register",
			ObservedDefenses: []string{},
		},
	}
	ag := importer.BuildAssetGraph(defaultTargetLabProjectID, seedEndpoints)
	_ = s.graphStore.SaveAssetGraph(ctx, ag)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"service":    "gatepilot-oss",
		"target_lab": s.lab != nil,
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.ListProjects(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if projects == nil {
		projects = []db.Project{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var p db.Project
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}
	if strings.TrimSpace(p.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name is required"})
		return
	}
	if strings.TrimSpace(p.ID) == "" {
		p.ID = newID("proj")
	}
	if p.MaxQPS <= 0 {
		p.MaxQPS = 5
	}
	if p.MaxRequests <= 0 {
		p.MaxRequests = 100
	}
	if strings.TrimSpace(p.DyeHeader) == "" {
		p.DyeHeader = guardrails.DefaultDyeHeader
	}
	if strings.TrimSpace(p.DyeValue) == "" {
		p.DyeValue = "authorized-eval"
	}
	if strings.TrimSpace(p.CredentialPref) == "" {
		p.CredentialPref = "gp_test_"
	}

	if err := s.store.CreateProject(r.Context(), p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleListTraffic(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.URL.Query().Get("run_id"))
	limit := 50
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	records, err := s.store.ListTraffic(r.Context(), runID, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if records == nil {
		records = []db.TrafficRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": records})
}

type probeRequest struct {
	ProjectID string            `json:"project_id"`
	RunID     string            `json:"run_id"`
	StepID    string            `json:"step_id"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	var in probeRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}
	if strings.TrimSpace(in.ProjectID) == "" || strings.TrimSpace(in.URL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "project_id and url are required"})
		return
	}

	proj, err := s.store.GetProject(r.Context(), in.ProjectID)
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "project not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = http.MethodPost
	}
	runID := strings.TrimSpace(in.RunID)
	if runID == "" {
		runID = newID("run")
	}

	guard := guardrails.New(guardrails.Policy{
		Authorized:   proj.Authorized,
		AllowedHosts: proj.AllowedHosts,
		AllowedPaths: proj.AllowedPaths,
		MaxRequests:  proj.MaxRequests,
		MaxQPS:       proj.MaxQPS,
		Dye: guardrails.DyeConfig{
			Enabled:          true,
			HeaderName:       proj.DyeHeader,
			HeaderValue:      proj.DyeValue,
			RunID:            runID,
			CredentialPrefix: proj.CredentialPref,
			HMACSecret:       s.cfg.DyeHMACSecret,
		},
	})

	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &recorder.Transport{
			Guard: guard,
			Store: s.store,
			Meta: recorder.Meta{
				ProjectID: proj.ID,
				RunID:     runID,
				StepID:    in.StepID,
			},
		},
	}

	req, err := http.NewRequestWithContext(r.Context(), method, in.URL, bytes.NewBufferString(in.Body))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	for k, v := range in.Headers {
		req.Header.Set(k, v)
	}
	if in.Body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, guardrails.ErrUnauthorizedTarget) ||
			errors.Is(err, guardrails.ErrEmptyScope) ||
			errors.Is(err, guardrails.ErrOutOfScopeHost) ||
			errors.Is(err, guardrails.ErrOutOfScopePath) ||
			errors.Is(err, guardrails.ErrBudgetExceeded) ||
			errors.Is(err, guardrails.ErrStopLossTriggered) {
			status = http.StatusForbidden
		}
		writeJSON(w, status, map[string]any{
			"run_id": runID,
			"error":  err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":      runID,
		"status_code": resp.StatusCode,
		"body":        string(respBody),
	})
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
