package recorder

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/guardrails"
)

func TestRecorderRedactsAndPersistsDyedTraffic(t *testing.T) {
	var seenDye string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenDye = r.Header.Get("X-GatePilot-Dye")
		w.Header().Set("Set-Cookie", "session=secret-cookie")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","access_token":"jwt-secret-123"}`))
	}))
	defer ts.Close()

	store := db.NewMemStore()
	guard := guardrails.New(guardrails.Policy{
		Authorized:   true,
		AllowedHosts: []string{"127.0.0.1"},
		MaxRequests:  5,
		MaxQPS:       100,
		Dye: guardrails.DyeConfig{
			Enabled:     true,
			HeaderName:  "X-GatePilot-Dye",
			HeaderValue: "lab-eval",
			RunID:       "run_42",
		},
	})

	client := &http.Client{
		Transport: &Transport{
			Guard: guard,
			Store: store,
			Meta: Meta{
				ProjectID: "proj_1",
				RunID:     "run_42",
				StepID:    "step_1",
			},
		},
	}

	reqCtx := WithProbeMeta(context.Background(), map[string]string{
		"source":         "http_probe",
		"tls_profile":    "chrome_win",
		"header_profile": "chrome_win",
	})
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodPost, ts.URL+"/promo/h5/register", bytes.NewBufferString(`{"email":"gp_test@example.com","password":"MyPassword123"}`))
	req.Header.Set("Authorization", "Bearer top-secret")
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected request error: %v", err)
	}
	_ = resp.Body.Close()

	if seenDye != "lab-eval" {
		t.Fatalf("expected target to receive dye header, got %q", seenDye)
	}

	records, err := store.ListTraffic(context.Background(), "run_42", 10)
	if err != nil || len(records) != 1 {
		t.Fatalf("expected 1 traffic record, got %d (err=%v)", len(records), err)
	}

	rec := records[0]
	if !rec.Dyed {
		t.Fatal("expected record to be marked dyed")
	}
	if got := rec.ReqHeaders["Authorization"]; len(got) != 1 || got[0] != "[REDACTED]" {
		t.Fatalf("expected Authorization redacted, got %v", got)
	}
	if got := rec.RespHeaders["Set-Cookie"]; len(got) != 1 || got[0] != "session=secret-cookie" {
		t.Fatalf("expected Set-Cookie preserved for test replay, got %v", got)
	}
	if rec.ProbeMeta["tls_profile"] != "chrome_win" || rec.ProbeMeta["source"] != "http_probe" {
		t.Fatalf("expected ProbeMeta persisted, got %+v", rec.ProbeMeta)
	}
	if strings.Contains(rec.ReqBody, "MyPassword123") {
		t.Fatalf("expected password redacted in req body, got %s", rec.ReqBody)
	}
	if strings.Contains(rec.RespBody, "jwt-secret-123") {
		t.Fatalf("expected access_token redacted in resp body, got %s", rec.RespBody)
	}
}

type brokenBodyRoundTripper struct{}

type errAfterChunkReader struct {
	sent bool
}

func (r *errAfterChunkReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, `{"partial":`)
		return n, nil
	}
	return 0, io.ErrUnexpectedEOF
}

func (r *errAfterChunkReader) Close() error { return nil }

func (brokenBodyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       &errAfterChunkReader{},
		Request:    req,
	}, nil
}

func TestRecorderPropagatesBodyReadError(t *testing.T) {
	store := db.NewMemStore()
	tr := &Transport{
		Base:  brokenBodyRoundTripper{},
		Store: store,
		Meta:  Meta{ProjectID: "proj_1", RunID: "run_err"},
	}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.com/api", nil)
	resp, err := tr.RoundTrip(req)
	if resp != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected ErrUnexpectedEOF and nil resp, got resp=%v err=%v", resp, err)
	}

	records, listErr := store.ListTraffic(context.Background(), "run_err", 10)
	if listErr != nil || len(records) != 1 {
		t.Fatalf("expected 1 saved traffic record, got %d (err=%v)", len(records), listErr)
	}
	if !strings.Contains(records[0].ErrorMessage, "unexpected EOF") {
		t.Fatalf("expected ErrorMessage to record unexpected EOF, got %q", records[0].ErrorMessage)
	}
}
