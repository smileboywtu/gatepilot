package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/smileboywtu/gatepilot/internal/ai"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/graph"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/playbook"
	"github.com/smileboywtu/gatepilot/internal/recorder"
	"github.com/smileboywtu/gatepilot/internal/report"
)

type startRunRequest struct {
	ProjectID   string                `json:"project_id"`
	Playbooks   []string              `json:"playbooks,omitempty"`
	Entries     []playbook.EntryPoint `json:"entries,omitempty"`
	TargetBase  string                `json:"target_base,omitempty"`
	EmailDomain string                `json:"email_domain,omitempty"`
}

// apiMatrixCell matches web/src/api/types.ts MatrixCell for ECharts WeakLinkHeatmap.vue.
type apiMatrixCell struct {
	EntryPointID  string `json:"entry_point_id"`
	EntryLabel    string `json:"entry_label"`
	PlaybookID    string `json:"playbook_id"`
	PlaybookLabel string `json:"playbook_label"`
	AuthMethod    string `json:"auth_method"`
	Status        string `json:"status"`
	Severity      string `json:"severity"`
	Score         int    `json:"score"`
	EvidenceID    string `json:"evidence_id,omitempty"`
}

type retestSummary struct {
	PreviousRunID  string `json:"previous_run_id"`
	FixedCount     int    `json:"fixed_count"`
	RegressedCount int    `json:"regressed_count"`
	OpenCount      int    `json:"open_count"`
}

// apiRunReport matches web/src/api/types.ts RunReport while also exposing structured findings & summary.
type apiRunReport struct {
	RunID           string                    `json:"run_id"`
	ProjectID       string                    `json:"project_id"`
	Status          string                    `json:"status"`
	CreatedAt       string                    `json:"created_at"`
	Results         []playbook.PlaybookResult `json:"results"`
	Matrix          []apiMatrixCell           `json:"matrix"`
	EntryScores     []playbook.MatrixCell     `json:"entry_scores,omitempty"`
	Findings        []graph.Finding           `json:"findings"`
	Score           int                       `json:"score"`
	WeakestLink     string                    `json:"weakest_link"`
	RequestsUsed    int                       `json:"requests_used"`
	Summary         string                    `json:"summary"`
	PriorityActions []string                  `json:"priority_actions,omitempty"`
	Retest          *retestSummary            `json:"retest,omitempty"`
}

type storedRun struct {
	req           startRunRequest
	usingLab      bool
	resolvedBase  string
	apiReport     apiRunReport
	reportSummary report.Summary
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	var req startRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	if req.ProjectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "project_id is required"})
		return
	}

	proj, err := s.store.GetProject(r.Context(), req.ProjectID)
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "project not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	stored, statusCode, err := s.executeAssessmentRun(r.Context(), r, proj, req, nil)
	if err != nil {
		writeJSON(w, statusCode, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, stored.apiReport)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	runs, err := s.graphStore.ListRuns(r.Context(), projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	out := make([]apiRunReport, 0, len(runs))
	for _, run := range runs {
		if rep, ok := s.loadAPIRunReport(r.Context(), run); ok {
			out = append(out, rep)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("id"))
	if runID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run id is required"})
		return
	}

	run, err := s.graphStore.GetRun(r.Context(), runID)
	if errors.Is(err, graph.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "run not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	rep, _ := s.loadAPIRunReport(r.Context(), run)
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleRetestRun(w http.ResponseWriter, r *http.Request) {
	prevRunID := strings.TrimSpace(r.PathValue("id"))
	if prevRunID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run id is required"})
		return
	}

	prevRun, err := s.graphStore.GetRun(r.Context(), prevRunID)
	if errors.Is(err, graph.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "run not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	proj, err := s.store.GetProject(r.Context(), prevRun.ProjectID)
	if errors.Is(err, db.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "project not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	s.mu.RLock()
	prevStored := s.runs[prevRunID]
	s.mu.RUnlock()

	var retestReq startRunRequest
	if prevStored != nil {
		retestReq = prevStored.req
		if retestReq.TargetBase == "" {
			retestReq.TargetBase = prevStored.resolvedBase
		}
	} else {
		retestReq = startRunRequest{ProjectID: prevRun.ProjectID}
	}

	prevFindings, _ := s.graphStore.ListFindings(r.Context(), prevRunID)
	stored, statusCode, err := s.executeAssessmentRun(r.Context(), r, proj, retestReq, prevFindings)
	if err != nil {
		writeJSON(w, statusCode, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, stored.apiReport)
}

func (s *Server) handleRunReport(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("id"))
	if runID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run id is required"})
		return
	}

	summary, err := s.loadReportSummary(r.Context(), runID)
	if errors.Is(err, graph.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "run not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "markdown" || format == "md" {
		md := report.RenderMarkdown(summary)
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(md))
		return
	}

	raw, err := report.RenderJSON(summary)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) executeAssessmentRun(
	ctx context.Context,
	r *http.Request,
	proj db.Project,
	req startRunRequest,
	prevFindings []graph.Finding,
) (*storedRun, int, error) {
	runID := newID("run")
	startedAt := time.Now().UTC()

	targetBase := strings.TrimRight(strings.TrimSpace(req.TargetBase), "/")
	if targetBase == "" {
		scheme := "http"
		if r != nil && r.TLS != nil {
			scheme = "https"
		}
		host := ""
		if r != nil && strings.TrimSpace(r.Host) != "" {
			host = strings.TrimSpace(r.Host)
		} else if strings.TrimSpace(s.cfg.Addr) != "" {
			host = strings.TrimSpace(s.cfg.Addr)
		} else {
			host = "127.0.0.1:8080"
		}
		targetBase = scheme + "://" + host
	}

	entries := req.Entries
	usingLab := false
	if len(entries) == 0 {
		if s.lab == nil {
			return nil, http.StatusBadRequest, errors.New("entries are required when built-in Target Lab is disabled")
		}
		usingLab = true
		entries = builtInTargetLabEntries(targetBase)
		// Reset built-in Target Lab counters so every assessment and retest starts cleanly.
		s.lab.Reset()
	}

	allowedHosts := append([]string(nil), proj.AllowedHosts...)
	if usingLab && proj.ID == defaultTargetLabProjectID {
		if u, err := url.Parse(targetBase); err == nil && u.Host != "" {
			allowedHosts = appendUniqueFold(allowedHosts, u.Host)
		}
	}

	maxRequests := proj.MaxRequests
	if maxRequests <= 0 {
		maxRequests = 200
	}
	maxQPS := proj.MaxQPS
	if maxQPS <= 0 {
		maxQPS = 100
	}

	guard := guardrails.New(guardrails.Policy{
		Authorized:   proj.Authorized,
		AllowedHosts: allowedHosts,
		AllowedPaths: proj.AllowedPaths,
		MaxRequests:  maxRequests,
		MaxQPS:       maxQPS,
		Dye: guardrails.DyeConfig{
			Enabled:          true,
			HeaderName:       proj.DyeHeader,
			HeaderValue:      proj.DyeValue,
			RunID:            runID,
			CredentialPrefix: proj.CredentialPref,
			HMACSecret:       s.cfg.DyeHMACSecret,
		},
	})

	if err := s.graphStore.CreateRun(ctx, graph.AssessmentRun{
		ID:        runID,
		ProjectID: proj.ID,
		Status:    graph.RunStatusRunning,
		StartedAt: startedAt,
	}); err != nil {
		return nil, http.StatusInternalServerError, err
	}

	baseTransport := s.buildBaseTransport(targetBase)
	mailLookup, emailDomain := s.buildMailLookup(proj.ID, runID, targetBase, entries, guard, baseTransport, req.EmailDomain)

	engine := playbook.NewEngine(playbook.EngineConfig{
		ProjectID:     proj.ID,
		RunID:         runID,
		Guard:         guard,
		Store:         s.store,
		BaseTransport: baseTransport,
		MailLookup:    mailLookup,
		EmailDomain:   emailDomain,
		Timeout:       10 * time.Second,
	})

	pbReport, err := engine.RunAll(ctx, entries)
	if err != nil {
		finished := time.Now().UTC()
		_ = s.graphStore.UpdateRun(ctx, graph.AssessmentRun{
			ID:           runID,
			ProjectID:    proj.ID,
			Status:       graph.RunStatusFailed,
			RequestsUsed: guard.Used(),
			StartedAt:    startedAt,
			FinishedAt:   &finished,
		})
		return nil, http.StatusInternalServerError, err
	}

	// Persist exploration steps and findings into GraphStore.
	findings := make([]graph.Finding, 0, len(pbReport.Results))
	steps := make([]graph.ExplorationStep, 0, len(pbReport.Results))
	findingInputs := make([]report.FindingInput, 0, len(pbReport.Results))

	for idx, res := range pbReport.Results {
		stepID := fmt.Sprintf("step_%s_%02d", runID, idx+1)
		step := graph.ExplorationStep{
			ID:          stepID,
			RunID:       runID,
			AssetNodeID: res.EntryPointID,
			PlaybookID:  res.PlaybookID,
			Intent:      res.PlaybookName,
			Outcome:     mapPlaybookStatusToOutcome(res.Status),
			Summary:     res.Summary,
			CreatedAt:   time.Now().UTC(),
		}
		_ = s.graphStore.AddExplorationStep(ctx, step)
		steps = append(steps, step)

		fID := fmt.Sprintf("fnd_%s_%02d", runID, idx+1)
		evIDs := res.EvidenceIDs
		if evIDs == nil {
			evIDs = []string{}
		}
		f := graph.Finding{
			ID:           fID,
			ProjectID:    proj.ID,
			RunID:        runID,
			PlaybookID:   res.PlaybookID,
			EntryPoint:   res.EntryPointID,
			AuthMethod:   res.AuthMethod,
			Severity:     res.Severity,
			Title:        res.PlaybookName,
			Remediation:  res.Remediation,
			EvidenceIDs:  evIDs,
			RetestStatus: graph.RetestStatusOpen,
			CreatedAt:    time.Now().UTC(),
		}
		findings = append(findings, f)
		findingInputs = append(findingInputs, report.FindingInput{
			ID:           f.ID,
			PlaybookID:   res.PlaybookID,
			PlaybookName: res.PlaybookName,
			EntryPoint:   res.EntryPointID,
			AuthMethod:   res.AuthMethod,
			Status:       res.Status,
			Severity:     res.Severity,
			Title:        res.PlaybookName,
			Summary:      res.Summary,
			Remediation:  res.Remediation,
			EvidenceIDs:  evIDs,
			RetestStatus: f.RetestStatus,
		})
	}

	// If this is a retest, compare against previous findings and mark fixed/regressed.
	var retestInfo *retestSummary
	if len(prevFindings) > 0 {
		retestInfo = s.applyRetestComparison(ctx, prevFindings, findings, findingInputs, pbReport.Results)
	}

	for _, f := range findings {
		_ = s.graphStore.SaveFinding(ctx, f)
	}

	// Run AI synthesizer (with deterministic fallback when LLM key is unset) and build structured report.
	synth, _ := s.synthesizer.SynthesizeReport(ctx, ai.SynthesisInput{
		ProjectName: proj.Name,
		Score:       pbReport.Score,
		WeakestLink: pbReport.WeakestLink,
		Findings:    findings,
		Steps:       steps,
	})

	repSummary := report.BuildSummary(
		proj.ID,
		proj.Name,
		runID,
		findingInputs,
		synth.ExecutiveSummary,
		synth.PriorityActions,
	)
	// Keep the barrel-theory score and weakest link consistent between RunReport and Summary.
	repSummary.Score = pbReport.Score
	repSummary.Grade = report.ScoreGrade(pbReport.Score)
	if pbReport.WeakestLink != "" {
		repSummary.WeakestLink = pbReport.WeakestLink
	}

	finishedAt := time.Now().UTC()
	_ = s.graphStore.UpdateRun(ctx, graph.AssessmentRun{
		ID:           runID,
		ProjectID:    proj.ID,
		Status:       graph.RunStatusCompleted,
		Score:        pbReport.Score,
		RequestsUsed: pbReport.RequestsUsed,
		StartedAt:    startedAt,
		FinishedAt:   &finishedAt,
	})

	apiRep := apiRunReport{
		RunID:           runID,
		ProjectID:       proj.ID,
		Status:          graph.RunStatusCompleted,
		CreatedAt:       startedAt.Format(time.RFC3339),
		Results:         pbReport.Results,
		Matrix:          buildAPIMatrixCells(entries, pbReport.Results),
		EntryScores:     pbReport.Matrix,
		Findings:        findings,
		Score:           pbReport.Score,
		WeakestLink:     pbReport.WeakestLink,
		RequestsUsed:    pbReport.RequestsUsed,
		Summary:         synth.ExecutiveSummary,
		PriorityActions: synth.PriorityActions,
		Retest:          retestInfo,
	}

	sr := &storedRun{
		req:           req,
		usingLab:      usingLab,
		resolvedBase:  targetBase,
		apiReport:     apiRep,
		reportSummary: repSummary,
	}
	s.mu.Lock()
	s.runs[runID] = sr
	s.mu.Unlock()

	return sr, http.StatusCreated, nil
}

func (s *Server) applyRetestComparison(
	ctx context.Context,
	prevFindings []graph.Finding,
	newFindings []graph.Finding,
	newInputs []report.FindingInput,
	newResults []playbook.PlaybookResult,
) *retestSummary {
	newStatusByKey := make(map[string]string, len(newResults))
	for _, r := range newResults {
		newStatusByKey[r.PlaybookID+"|"+r.EntryPointID] = r.Status
	}

	prevWasWeakOrBypassed := make(map[string]bool, len(prevFindings))
	prevRunID := ""
	fixedCount, regressedCount, openCount := 0, 0, 0

	for _, pf := range prevFindings {
		if prevRunID == "" {
			prevRunID = pf.RunID
		}
		key := pf.PlaybookID + "|" + pf.EntryPoint
		wasVulnerable := pf.Severity != graph.SeverityInfo
		prevWasWeakOrBypassed[key] = wasVulnerable

		newSt := newStatusByKey[key]
		switch {
		case wasVulnerable && newSt == playbook.StatusBlocked:
			_ = s.graphStore.UpdateFindingRetestStatus(ctx, pf.ID, graph.RetestStatusFixed)
			fixedCount++
		case !wasVulnerable && (newSt == playbook.StatusBypassed || newSt == playbook.StatusWeak):
			_ = s.graphStore.UpdateFindingRetestStatus(ctx, pf.ID, graph.RetestStatusRegressed)
			regressedCount++
		default:
			if newSt == playbook.StatusBypassed || newSt == playbook.StatusWeak {
				openCount++
			}
		}
	}

	for i := range newFindings {
		key := newFindings[i].PlaybookID + "|" + newFindings[i].EntryPoint
		newSt := newStatusByKey[key]
		wasVulnerable, existed := prevWasWeakOrBypassed[key]
		switch {
		case existed && wasVulnerable && newSt == playbook.StatusBlocked:
			newFindings[i].RetestStatus = graph.RetestStatusFixed
		case existed && !wasVulnerable && (newSt == playbook.StatusBypassed || newSt == playbook.StatusWeak):
			newFindings[i].RetestStatus = graph.RetestStatusRegressed
		default:
			newFindings[i].RetestStatus = graph.RetestStatusOpen
		}
		if i < len(newInputs) {
			newInputs[i].RetestStatus = newFindings[i].RetestStatus
		}
	}

	return &retestSummary{
		PreviousRunID:  prevRunID,
		FixedCount:     fixedCount,
		RegressedCount: regressedCount,
		OpenCount:      openCount,
	}
}

func (s *Server) loadAPIRunReport(ctx context.Context, run graph.AssessmentRun) (apiRunReport, bool) {
	s.mu.RLock()
	cached := s.runs[run.ID]
	s.mu.RUnlock()
	if cached != nil {
		return cached.apiReport, true
	}

	findings, _ := s.graphStore.ListFindings(ctx, run.ID)
	results := make([]playbook.PlaybookResult, 0, len(findings))
	for _, f := range findings {
		status := playbook.StatusBlocked
		if f.Severity != graph.SeverityInfo {
			status = playbook.StatusBypassed
		}
		results = append(results, playbook.PlaybookResult{
			PlaybookID:   f.PlaybookID,
			PlaybookName: f.Title,
			EntryPointID: f.EntryPoint,
			AuthMethod:   f.AuthMethod,
			Status:       status,
			Severity:     f.Severity,
			Remediation:  f.Remediation,
			EvidenceIDs:  f.EvidenceIDs,
		})
	}
	return apiRunReport{
		RunID:        run.ID,
		ProjectID:    run.ProjectID,
		Status:       run.Status,
		CreatedAt:    run.StartedAt.UTC().Format(time.RFC3339),
		Results:      results,
		Matrix:       buildAPIMatrixCells(nil, results),
		Findings:     findings,
		Score:        run.Score,
		RequestsUsed: run.RequestsUsed,
	}, true
}

func (s *Server) loadReportSummary(ctx context.Context, runID string) (report.Summary, error) {
	s.mu.RLock()
	cached := s.runs[runID]
	s.mu.RUnlock()
	if cached != nil {
		return cached.reportSummary, nil
	}

	run, err := s.graphStore.GetRun(ctx, runID)
	if err != nil {
		return report.Summary{}, err
	}
	findings, _ := s.graphStore.ListFindings(ctx, runID)
	projName := run.ProjectID
	if p, err := s.store.GetProject(ctx, run.ProjectID); err == nil && p.Name != "" {
		projName = p.Name
	}

	inputs := make([]report.FindingInput, 0, len(findings))
	for _, f := range findings {
		st := playbook.StatusBlocked
		if f.Severity != graph.SeverityInfo {
			st = playbook.StatusBypassed
		}
		inputs = append(inputs, report.FindingInput{
			ID:           f.ID,
			PlaybookID:   f.PlaybookID,
			PlaybookName: f.Title,
			EntryPoint:   f.EntryPoint,
			AuthMethod:   f.AuthMethod,
			Status:       st,
			Severity:     f.Severity,
			Title:        f.Title,
			Remediation:  f.Remediation,
			EvidenceIDs:  f.EvidenceIDs,
			RetestStatus: f.RetestStatus,
		})
	}
	summary := report.BuildSummary(run.ProjectID, projName, run.ID, inputs, "", nil)
	summary.Score = run.Score
	summary.Grade = report.ScoreGrade(run.Score)
	return summary, nil
}

func (s *Server) buildBaseTransport(targetBase string) http.RoundTripper {
	if s.lab == nil {
		return http.DefaultTransport
	}
	var labHost string
	if u, err := url.Parse(targetBase); err == nil {
		labHost = strings.ToLower(u.Host)
	}
	return &labDispatchTransport{
		labHandler: s.lab.Handler(),
		labHost:    labHost,
		fallback:   http.DefaultTransport,
	}
}

type labDispatchTransport struct {
	labHandler http.Handler
	labHost    string
	fallback   http.RoundTripper
}

func (t *labDispatchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.labHandler != nil &&
		strings.HasPrefix(req.URL.Path, "/lab/") &&
		(t.labHost == "" || strings.EqualFold(req.URL.Host, t.labHost)) {
		cloned := req.Clone(req.Context())
		if cloned.RemoteAddr == "" {
			cloned.RemoteAddr = "127.0.0.1:50000"
		}
		rec := httptest.NewRecorder()
		t.labHandler.ServeHTTP(rec, cloned)
		return rec.Result(), nil
	}
	return t.fallback.RoundTrip(req)
}

func (s *Server) buildMailLookup(
	projectID, runID, targetBase string,
	entries []playbook.EntryPoint,
	guard *guardrails.Guard,
	baseTransport http.RoundTripper,
	requestedDomain string,
) (playbook.MailLookup, string) {
	sendCodeURL := targetBase + "/lab/api/v1/email/send-code"
	emailEntryID := "email_v1"
	for _, ep := range entries {
		if strings.EqualFold(ep.AuthMethod, "email") || strings.EqualFold(ep.EntryType, "email") {
			if strings.TrimSpace(ep.SendCodeURL) != "" {
				sendCodeURL = ep.SendCodeURL
			}
			if ep.ID != "" {
				emailEntryID = ep.ID
			}
			break
		}
	}

	mailClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &recorder.Transport{
			Base:  baseTransport,
			Guard: guard,
			Store: s.store,
			Meta: recorder.Meta{
				ProjectID:   projectID,
				RunID:       runID,
				StepID:      "PB-05:mail-send-code",
				AssetNodeID: emailEntryID,
			},
		},
	}

	triggerSendCode := func(ctx context.Context, email string) error {
		payload, _ := json.Marshal(map[string]string{"email": email})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, sendCodeURL, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := mailClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("send-code returned HTTP %d", resp.StatusCode)
		}
		return nil
	}

	cfCfg := s.mailProvider.Config()
	if cfCfg.Enabled && strings.TrimSpace(cfCfg.Domain) != "" &&
		(strings.TrimSpace(cfCfg.WorkerURL) != "" || strings.EqualFold(cfCfg.Mode, "push")) {
		domain := strings.TrimSpace(requestedDomain)
		if domain == "" {
			domain = strings.TrimSpace(cfCfg.Domain)
		}
		return playbook.MailLookupFunc(func(ctx context.Context, email string) (string, error) {
			if err := triggerSendCode(ctx, email); err != nil {
				return "", err
			}
			if s.lab != nil && strings.Contains(sendCodeURL, "/lab/") {
				if code := s.lab.LastEmailCode(email); code != "" {
					return code, nil
				}
			}
			msg, err := s.mailProvider.WaitForCode(ctx, email, 15*time.Second)
			if err != nil {
				return "", err
			}
			if msg.ExtractedCode == "" {
				return "", fmt.Errorf("no verification code extracted for %s", email)
			}
			return msg.ExtractedCode, nil
		}), domain
	}

	domain := strings.TrimSpace(requestedDomain)
	if domain == "" {
		domain = "lab.example.test"
	}
	if s.lab != nil {
		return playbook.MailLookupFunc(func(ctx context.Context, email string) (string, error) {
			if err := triggerSendCode(ctx, email); err != nil {
				return "", err
			}
			code := s.lab.LastEmailCode(email)
			if code == "" {
				return "", fmt.Errorf("no verification code recorded for %s", email)
			}
			return code, nil
		}), domain
	}

	return nil, domain
}

func builtInTargetLabEntries(baseURL string) []playbook.EntryPoint {
	return []playbook.EntryPoint{
		{
			ID:           "app_v2",
			Name:         "Main App v2",
			EntryType:    "app",
			AuthMethod:   "sms",
			RegisterURL:  baseURL + "/lab/api/v2/app/register",
			Method:       http.MethodPost,
			DeviceHeader: "X-Device-ID",
			CaptchaField: "captcha_token",
			DefaultHeaders: map[string]string{
				"X-Device-ID": "11111111-2222-4333-8444-555555555555",
			},
			BodyTemplate: map[string]any{
				"captcha_token": "valid-captcha-baseline",
			},
		},
		{
			ID:           "h5_promo",
			Name:         "H5 Promo",
			EntryType:    "h5",
			AuthMethod:   "sms",
			RegisterURL:  baseURL + "/lab/h5/register",
			Method:       http.MethodPost,
			DeviceHeader: "X-Device-ID",
			CaptchaField: "captcha_token",
			DefaultHeaders: map[string]string{
				"X-Device-ID": "11111111-2222-4333-8444-555555555555",
			},
			BodyTemplate: map[string]any{
				"captcha_token": "valid-captcha-baseline",
			},
		},
		{
			ID:          "email_v1",
			Name:        "Email v1",
			EntryType:   "email",
			AuthMethod:  "email",
			SendCodeURL: baseURL + "/lab/api/v1/email/send-code",
			RegisterURL: baseURL + "/lab/api/v1/email/register",
			Method:      http.MethodPost,
		},
	}
}

func buildAPIMatrixCells(entries []playbook.EntryPoint, results []playbook.PlaybookResult) []apiMatrixCell {
	entryLabels := make(map[string]string, len(entries))
	for _, ep := range entries {
		if ep.Name != "" {
			entryLabels[ep.ID] = ep.Name
		} else {
			entryLabels[ep.ID] = ep.ID
		}
	}

	cells := make([]apiMatrixCell, 0, len(results))
	for _, r := range results {
		if r.PlaybookID == "PB-07" {
			continue
		}
		label := entryLabels[r.EntryPointID]
		if label == "" {
			label = r.EntryPointID
		}
		evID := ""
		if len(r.EvidenceIDs) > 0 {
			evID = r.EvidenceIDs[0]
		}
		cells = append(cells, apiMatrixCell{
			EntryPointID:  r.EntryPointID,
			EntryLabel:    label,
			PlaybookID:    r.PlaybookID,
			PlaybookLabel: shortPlaybookLabel(r.PlaybookID),
			AuthMethod:    r.AuthMethod,
			Status:        r.Status,
			Severity:      r.Severity,
			Score:         statusToCellScore(r.Status, r.Severity),
			EvidenceID:    evID,
		})
	}
	return cells
}

func shortPlaybookLabel(pbID string) string {
	switch pbID {
	case "PB-01":
		return "PB-01 IP/XFF"
	case "PB-02":
		return "PB-02 Device"
	case "PB-03":
		return "PB-03 Bot/Proto"
	case "PB-04":
		return "PB-04 Captcha"
	case "PB-05":
		return "PB-05 Email"
	case "PB-06":
		return "PB-06 Enum"
	case "PB-07":
		return "PB-07 Parity"
	default:
		return pbID
	}
}

func statusToCellScore(status, severity string) int {
	switch status {
	case playbook.StatusBlocked:
		return 95
	case playbook.StatusSkipped:
		return 80
	case playbook.StatusWeak:
		return 45
	case playbook.StatusBypassed:
		if severity == playbook.SeverityCritical {
			return 10
		}
		return 20
	default:
		return 50
	}
}

func mapPlaybookStatusToOutcome(status string) string {
	switch status {
	case playbook.StatusBlocked:
		return graph.OutcomeBlocked
	case playbook.StatusBypassed:
		return graph.OutcomeBypassed
	case playbook.StatusWeak:
		return graph.OutcomeWeak
	case playbook.StatusError:
		return graph.OutcomeError
	default:
		return graph.OutcomeBlocked
	}
}

func appendUniqueFold(list []string, val string) []string {
	for _, existing := range list {
		if strings.EqualFold(existing, val) {
			return list
		}
	}
	return append(list, val)
}
