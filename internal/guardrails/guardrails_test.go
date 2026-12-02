package guardrails

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestGuardScopeAndBudget(t *testing.T) {
	// Unauthorized must fail closed.
	unauth := New(Policy{Authorized: false, AllowedHosts: []string{"127.0.0.1"}})
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/promo/h5/register", nil)
	if err := unauth.CheckAndConsume(context.Background(), req); !errors.Is(err, ErrUnauthorizedTarget) {
		t.Fatalf("expected ErrUnauthorizedTarget, got %v", err)
	}

	// Scope + budget + stop-loss checks.
	g := New(Policy{
		Authorized:   true,
		AllowedHosts: []string{"127.0.0.1", "*.staging.example.com"},
		AllowedPaths: []string{"/promo/", "/api/"},
		MaxRequests:  2,
		MaxQPS:       1000,
	})

	// Out-of-scope host blocked.
	badHostReq, _ := http.NewRequest(http.MethodGet, "https://evil.com/promo/h5/register", nil)
	if err := g.CheckAndConsume(context.Background(), badHostReq); !errors.Is(err, ErrOutOfScopeHost) {
		t.Fatalf("expected ErrOutOfScopeHost, got %v", err)
	}

	// Out-of-scope path blocked.
	badPathReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:8080/admin/delete", nil)
	if err := g.CheckAndConsume(context.Background(), badPathReq); !errors.Is(err, ErrOutOfScopePath) {
		t.Fatalf("expected ErrOutOfScopePath, got %v", err)
	}

	// Wildcard subdomain allowed.
	subReq, _ := http.NewRequest(http.MethodPost, "https://auth.staging.example.com/api/register", nil)
	if err := g.CheckAndConsume(context.Background(), subReq); err != nil {
		t.Fatalf("expected wildcard subdomain allowed, got %v", err)
	}

	// Second request consumes remaining budget.
	if err := g.CheckAndConsume(context.Background(), req); err != nil {
		t.Fatalf("expected second request allowed, got %v", err)
	}

	// Third request exceeds budget.
	if err := g.CheckAndConsume(context.Background(), req); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}

	// Stop-loss blocks even when budget remains.
	g2 := New(Policy{Authorized: true, AllowedHosts: []string{"127.0.0.1"}, MaxRequests: 10, MaxQPS: 1000})
	g2.TriggerStopLoss("bypass confirmed")
	if err := g2.CheckAndConsume(context.Background(), req); !errors.Is(err, ErrStopLossTriggered) {
		t.Fatalf("expected ErrStopLossTriggered, got %v", err)
	}
}

func TestTrafficDyeingAndHMAC(t *testing.T) {
	g := New(Policy{
		Authorized:   true,
		AllowedHosts: []string{"127.0.0.1"},
		Dye: DyeConfig{
			Enabled:          true,
			HeaderName:       "X-GatePilot-Dye",
			HeaderValue:      "redteam-eval",
			RunID:            "run_001",
			CookieName:       "gp_dye",
			QueryParam:       "gp_dye",
			CredentialPrefix: "gp_test_",
			HMACSecret:       "super-secret-key",
		},
	})

	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:8080/promo/h5/register", nil)
	if !g.ApplyDye(req) {
		t.Fatal("expected ApplyDye to return true")
	}

	if got := req.Header.Get("X-GatePilot-Dye"); got != "redteam-eval" {
		t.Fatalf("unexpected dye header: %q", got)
	}
	if got := req.Header.Get(DefaultDyeRunHeader); got != "run_001" {
		t.Fatalf("unexpected run id header: %q", got)
	}
	if got := req.URL.Query().Get("gp_dye"); got != "redteam-eval" {
		t.Fatalf("unexpected query dye param: %q", got)
	}
	c, err := req.Cookie("gp_dye")
	if err != nil || c.Value != "redteam-eval" {
		t.Fatalf("unexpected dye cookie: %v %v", c, err)
	}

	ts := req.Header.Get(DefaultDyeTimeHeader)
	sig := req.Header.Get(DefaultDyeSigHeader)
	if !VerifyDyeSignature("redteam-eval", "run_001", ts, sig, "super-secret-key") {
		t.Fatal("expected HMAC signature verification to succeed")
	}
	if VerifyDyeSignature("redteam-eval", "run_001", ts, sig, "wrong-secret") {
		t.Fatal("expected HMAC signature verification to fail with wrong secret")
	}

	if cred := g.FormatTestCredential("01@example.com"); cred != "gp_test_run_001_01@example.com" {
		t.Fatalf("unexpected credential: %q", cred)
	}
}
