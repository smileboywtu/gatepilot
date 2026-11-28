package recorder

import (
	"bytes"
	"context"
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

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/lab/h5/register", bytes.NewBufferString(`{"email":"gp_test@example.com","password":"MyPassword123"}`))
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
	if got := rec.RespHeaders["Set-Cookie"]; len(got) != 1 || got[0] != "[REDACTED]" {
		t.Fatalf("expected Set-Cookie redacted, got %v", got)
	}
	if strings.Contains(rec.ReqBody, "MyPassword123") {
		t.Fatalf("expected password redacted in req body, got %s", rec.ReqBody)
	}
	if strings.Contains(rec.RespBody, "jwt-secret-123") {
		t.Fatalf("expected access_token redacted in resp body, got %s", rec.RespBody)
	}
}
