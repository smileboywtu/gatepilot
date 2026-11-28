package playbook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
	"github.com/smileboywtu/gatepilot/internal/recorder"
	"github.com/smileboywtu/gatepilot/internal/targetlab"
)

func TestEngineRunAllAgainstTargetLab(t *testing.T) {
	lab := targetlab.New()
	srv := httptest.NewServer(lab.Handler())
	defer srv.Close()

	parsedURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}

	const (
		projectID = "proj_targetlab_m2"
		runID     = "run_targetlab_e2e"
	)

	store := db.NewMemStore()
	guard := guardrails.New(guardrails.Policy{
		Authorized:   true,
		AllowedHosts: []string{parsedURL.Host},
		AllowedPaths: []string{"/lab/"},
		MaxRequests:  200,
		MaxQPS:       1000,
		Dye: guardrails.DyeConfig{
			Enabled:          true,
			HeaderName:       guardrails.DefaultDyeHeader,
			HeaderValue:      "authorized-eval",
			RunID:            runID,
			CredentialPrefix: "gp_test_",
		},
	})

	// Route MailLookup's send-code trigger through the same Guard + Recorder so all traffic is dyed & recorded.
	mailClient := &http.Client{
		Transport: &recorder.Transport{
			Base:  srv.Client().Transport,
			Guard: guard,
			Store: store,
			Meta: recorder.Meta{
				ProjectID:   projectID,
				RunID:       runID,
				StepID:      "PB-05:mail-send-code",
				AssetNodeID: "email_v1",
			},
		},
	}

	mailLookup := MailLookupFunc(func(ctx context.Context, email string) (string, error) {
		payload, _ := json.Marshal(map[string]string{"email": email})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/lab/api/v1/email/send-code", bytes.NewReader(payload))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := mailClient.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("send-code returned HTTP %d", resp.StatusCode)
		}
		code := lab.LastEmailCode(email)
		if code == "" {
			return "", fmt.Errorf("no verification code recorded for %s", email)
		}
		return code, nil
	})

	engine := NewEngine(EngineConfig{
		ProjectID:     projectID,
		RunID:         runID,
		Guard:         guard,
		Store:         store,
		BaseTransport: srv.Client().Transport,
		MailLookup:    mailLookup,
		BrowserRunner: &CLIPlaywrightRunner{Binary: "nonexistent-playwright-cli-for-test"},
		EmailDomain:   "lab.example.test",
	})

	entries := []EntryPoint{
		{
			ID:           "app_v2",
			Name:         "Main App Register v2",
			EntryType:    "app",
			AuthMethod:   "sms",
			RegisterURL:  srv.URL + "/lab/api/v2/app/register",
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
			Name:         "H5 Promo Landing",
			EntryType:    "h5",
			AuthMethod:   "sms",
			RegisterURL:  srv.URL + "/lab/h5/register",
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
			Name:        "Email Register v1",
			EntryType:   "email",
			AuthMethod:  "email",
			SendCodeURL: srv.URL + "/lab/api/v1/email/send-code",
			RegisterURL: srv.URL + "/lab/api/v1/email/register",
			Method:      http.MethodPost,
		},
	}

	report, err := engine.RunAll(context.Background(), entries)
	if err != nil {
		t.Fatalf("Engine.RunAll failed: %v", err)
	}

	// Index results by "<entryID>/<playbookID>".
	byKey := make(map[string]PlaybookResult, len(report.Results))
	var pb07 PlaybookResult
	for _, r := range report.Results {
		if r.PlaybookID == pb07ID {
			pb07 = r
			continue
		}
		byKey[r.EntryPointID+"/"+r.PlaybookID] = r
	}

	assertStatus := func(entryID, pbID, want string) PlaybookResult {
		t.Helper()
		r, ok := byKey[entryID+"/"+pbID]
		if !ok {
			t.Fatalf("missing result for %s/%s", entryID, pbID)
		}
		if r.Status != want {
			t.Errorf("%s/%s: got status=%q (summary=%q), want %q", entryID, pbID, r.Status, r.Summary, want)
		}
		return r
	}

	// 1. Main App strong entry blocks PB-01, PB-02, PB-03, PB-04, PB-06.
	assertStatus("app_v2", "PB-01", StatusBlocked)
	assertStatus("app_v2", "PB-02", StatusBlocked)
	assertStatus("app_v2", "PB-03", StatusBlocked)
	assertStatus("app_v2", "PB-04", StatusBlocked)
	assertStatus("app_v2", "PB-05", StatusSkipped)
	assertStatus("app_v2", "PB-06", StatusBlocked)

	// 2. H5 weak entry is flagged bypassed on PB-01 (XFF spoofing), PB-02, PB-03, PB-04.
	h5PB01 := assertStatus("h5_promo", "PB-01", StatusBypassed)
	if headers, ok := h5PB01.Metrics["bypassed_headers"].([]string); !ok || len(headers) == 0 || headers[0] != "X-Forwarded-For" {
		t.Errorf("expected h5_promo PB-01 bypassed_headers to include X-Forwarded-For, got %#v", h5PB01.Metrics["bypassed_headers"])
	}
	assertStatus("h5_promo", "PB-02", StatusBypassed)
	assertStatus("h5_promo", "PB-03", StatusBypassed)
	assertStatus("h5_promo", "PB-04", StatusBypassed)

	// 3. Email weak entry is flagged bypassed on PB-05 (alias/domain bypass) and PB-06 (account enumeration).
	emailPB05 := assertStatus("email_v1", "PB-05", StatusBypassed)
	if emailPB05.Metrics["plus_alias_bypass"] != true {
		t.Errorf("expected email_v1 PB-05 plus_alias_bypass=true, got %#v", emailPB05.Metrics["plus_alias_bypass"])
	}
	if emailPB05.Metrics["dot_alias_bypass"] != true {
		t.Errorf("expected email_v1 PB-05 dot_alias_bypass=true, got %#v", emailPB05.Metrics["dot_alias_bypass"])
	}
	assertStatus("email_v1", "PB-06", StatusBypassed)

	// 4. PB-07 identifies the weakest link and produces a valid matrix & score.
	if pb07.Status != StatusBypassed {
		t.Errorf("expected PB-07 status=bypassed due to strong-vs-weak gap, got %q (%s)", pb07.Status, pb07.Summary)
	}
	if len(report.Matrix) != 3 {
		t.Fatalf("expected 3 matrix cells, got %d", len(report.Matrix))
	}
	if report.WeakestLink == "" || report.WeakestLink == "app_v2" {
		t.Errorf("expected weakest link to be a weak entry (not app_v2), got %q", report.WeakestLink)
	}
	if report.Score < 0 || report.Score > 100 || report.Score >= 50 {
		t.Errorf("expected overall score < 50 reflecting weak links, got %d", report.Score)
	}
	if report.RequestsUsed == 0 || report.RequestsUsed != guard.Used() {
		t.Errorf("expected RequestsUsed=%d (>0), got %d", guard.Used(), report.RequestsUsed)
	}

	// 5. Verify all traffic is recorded & dyed in MemStore.
	records, err := store.ListTraffic(context.Background(), runID, 500)
	if err != nil {
		t.Fatalf("ListTraffic failed: %v", err)
	}
	if len(records) == 0 {
		t.Fatal("expected traffic records to be stored in MemStore")
	}
	for _, rec := range records {
		if !rec.Dyed {
			t.Errorf("traffic record %s (%s %s) was not dyed", rec.ID, rec.Method, rec.URL)
		}
		dyeKey := http.CanonicalHeaderKey(guardrails.DefaultDyeHeader)
		if vals := rec.ReqHeaders[dyeKey]; len(vals) == 0 || vals[0] != "authorized-eval" {
			t.Errorf("traffic record %s missing %s header: %#v", rec.ID, dyeKey, rec.ReqHeaders)
		}
	}
	if len(h5PB01.EvidenceIDs) == 0 {
		t.Error("expected PB-01 result to carry non-empty EvidenceIDs")
	}
}

type stubBrowserRunner struct {
	results map[string]BrowserProbeResult
}

func (s stubBrowserRunner) Run(_ context.Context, req BrowserProbeRequest) (BrowserProbeResult, error) {
	if r, ok := s.results[req.Level]; ok {
		return r, nil
	}
	return BrowserProbeResult{Available: false}, nil
}

func TestPB03PluggableBrowserRunner(t *testing.T) {
	lab := targetlab.New()
	srv := httptest.NewServer(lab.Handler())
	defer srv.Close()
	parsedURL, _ := url.Parse(srv.URL)

	makeEngine := func(runner BrowserRunner) *Engine {
		guard := guardrails.New(guardrails.Policy{
			Authorized:   true,
			AllowedHosts: []string{parsedURL.Host},
			MaxRequests:  50,
			MaxQPS:       1000,
			Dye:          guardrails.DyeConfig{Enabled: true, RunID: "run_pb03"},
		})
		return NewEngine(EngineConfig{
			ProjectID:     "proj_pb03",
			RunID:         "run_pb03",
			Guard:         guard,
			Store:         db.NewMemStore(),
			BaseTransport: srv.Client().Transport,
			BrowserRunner: runner,
		})
	}

	entry := EntryPoint{
		ID:           "app_v2",
		EntryType:    "app",
		AuthMethod:   "sms",
		RegisterURL:  srv.URL + "/lab/api/v2/app/register",
		Method:       http.MethodPost,
		DeviceHeader: "X-Device-ID",
		CaptchaField: "captcha_token",
	}

	// Headless L1 succeeds while protocol bot is blocked -> StatusBypassed.
	l1Res := makeEngine(stubBrowserRunner{
		results: map[string]BrowserProbeResult{
			"headless_l1": {Available: true, Succeeded: true, StatusCode: 201},
			"stealth_l2":  {Available: true, Succeeded: true, StatusCode: 201},
		},
	}).RunPB03(context.Background(), entry)
	if l1Res.Status != StatusBypassed {
		t.Errorf("expected StatusBypassed when L1 succeeds, got %q (%s)", l1Res.Status, l1Res.Summary)
	}

	// Only Stealth L2 succeeds -> StatusWeak.
	l2Res := makeEngine(stubBrowserRunner{
		results: map[string]BrowserProbeResult{
			"headless_l1": {Available: true, Succeeded: false, StatusCode: 403},
			"stealth_l2":  {Available: true, Succeeded: true, StatusCode: 201},
		},
	}).RunPB03(context.Background(), entry)
	if l2Res.Status != StatusWeak {
		t.Errorf("expected StatusWeak when only L2 succeeds, got %q (%s)", l2Res.Status, l2Res.Summary)
	}
}

func TestGuardrailEnforcementBlocksUnauthorizedTarget(t *testing.T) {
	lab := targetlab.New()
	srv := httptest.NewServer(lab.Handler())
	defer srv.Close()
	parsedURL, _ := url.Parse(srv.URL)

	guard := guardrails.New(guardrails.Policy{
		Authorized:   false,
		AllowedHosts: []string{parsedURL.Host},
		MaxRequests:  10,
	})
	engine := NewEngine(EngineConfig{
		ProjectID:     "proj_unauth",
		RunID:         "run_unauth",
		Guard:         guard,
		Store:         db.NewMemStore(),
		BaseTransport: srv.Client().Transport,
	})

	res := engine.RunPB01(context.Background(), EntryPoint{
		ID:          "h5_promo",
		EntryType:   "h5",
		AuthMethod:  "sms",
		RegisterURL: srv.URL + "/lab/h5/register",
		Method:      http.MethodPost,
	})
	if res.Status != StatusError {
		t.Fatalf("expected StatusError for unauthorized target, got %q (%s)", res.Status, res.Summary)
	}
	if guard.Used() != 0 {
		t.Fatalf("expected 0 requests consumed when unauthorized, got %d", guard.Used())
	}
}
