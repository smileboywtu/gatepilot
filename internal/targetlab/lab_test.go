package targetlab

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTargetLabWeakLinkContrast(t *testing.T) {
	lab := New()
	srv := httptest.NewServer(lab.Handler())
	defer srv.Close()

	// 1. Main App strong entry rejects missing device/captcha even when dyed.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/lab/api/v2/app/register", bytes.NewBufferString(`{"account":"gp_test_1"}`))
	req.Header.Set("X-GatePilot-Dye", "authorized-eval")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("app request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected strong app entry to block missing device/captcha with 403, got %d", resp.StatusCode)
	}

	// 2. H5 weak entry allows registration without device/captcha and bypasses IP limit via X-Forwarded-For.
	for i := 0; i < 4; i++ {
		h5Req, _ := http.NewRequest(http.MethodPost, srv.URL+"/lab/h5/register", bytes.NewBufferString(`{"account":"gp_test_h5"}`))
		h5Req.Header.Set("X-GatePilot-Dye", "authorized-eval")
		if i == 3 {
			// Spoof X-Forwarded-For on the 4th request to bypass the 3-request IP limit.
			h5Req.Header.Set("X-Forwarded-For", "203.0.113.99")
		}
		h5Resp, err := http.DefaultClient.Do(h5Req)
		if err != nil {
			t.Fatalf("h5 request %d failed: %v", i, err)
		}
		var out map[string]any
		_ = json.NewDecoder(h5Resp.Body).Decode(&out)
		_ = h5Resp.Body.Close()
		if h5Resp.StatusCode != http.StatusCreated {
			t.Fatalf("expected h5 request %d to succeed (201), got %d (%v)", i, h5Resp.StatusCode, out)
		}
		if out["shadow_bonus"] != true {
			t.Fatalf("expected dyed h5 request to mark shadow_bonus=true, got %v", out)
		}
	}

	// 3. Email weak entry completes end-to-end verification and exposes account enumeration.
	sendReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/lab/api/v1/email/send-code", bytes.NewBufferString(`{"email":"gp_test+1@example.com"}`))
	sendResp, err := http.DefaultClient.Do(sendReq)
	if err != nil || sendResp.StatusCode != http.StatusOK {
		t.Fatalf("expected email send-code 200, got %v %v", sendResp, err)
	}
	_ = sendResp.Body.Close()

	code := lab.LastEmailCode("gp_test+1@example.com")
	if code == "" {
		t.Fatal("expected verification code to be recorded")
	}

	regBody := `{"email":"gp_test+1@example.com","code":"` + code + `"}`
	regReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/lab/api/v1/email/register", bytes.NewBufferString(regBody))
	regResp, err := http.DefaultClient.Do(regReq)
	if err != nil || regResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected email register 201, got %v %v", regResp, err)
	}
	_ = regResp.Body.Close()

	// Re-sending code to registered email returns 409 (account enumeration).
	dupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/lab/api/v1/email/send-code", bytes.NewBufferString(`{"email":"gp_test+1@example.com"}`))
	dupResp, err := http.DefaultClient.Do(dupReq)
	if err != nil || dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 account enumeration signal, got %v %v", dupResp, err)
	}
	_ = dupResp.Body.Close()
}
