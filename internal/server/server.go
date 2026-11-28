package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/recorder"
	"github.com/smileboywtu/gatepilot/internal/targetlab"
)

// Server wires GatePilot REST APIs and the optional built-in Target Lab.
type Server struct {
	cfg   config.Config
	store db.Store
	lab   *targetlab.Lab
	mux   *http.ServeMux
}

// New constructs a configured HTTP Server.
func New(cfg config.Config, store db.Store) *Server {
	s := &Server{
		cfg:   cfg,
		store: store,
		mux:   http.NewServeMux(),
	}
	if cfg.EnableTargetLab {
		s.lab = targetlab.New()
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) Lab() *targetlab.Lab {
	return s.lab
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("GET /api/v1/traffic", s.handleListTraffic)
	s.mux.HandleFunc("POST /api/v1/probe", s.handleProbe)

	if s.lab != nil {
		s.mux.Handle("/lab/", s.lab.Handler())
	}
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
