package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloudflareProviderKVPullMode(t *testing.T) {
	const secret = "cf-secret-token-123"
	var pollCount atomic.Int32

	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/messages" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		to := r.URL.Query().Get("to")
		if to == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		// Simulate message arriving on the 2nd poll.
		if pollCount.Add(1) < 2 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": []Message{}})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messages": []Message{
				{
					ID:         "cf_001",
					To:         to,
					From:       "security@target.test",
					Subject:    "Your verification code",
					Body:       "Use verification code 518294 or click https://target.test/confirm?token=xyz987",
					ReceivedAt: time.Now().UTC(),
				},
			},
		})
	}))
	defer worker.Close()

	provider := NewCloudflareProvider(CloudflareConfig{
		Domain:      "mail.example.dev",
		WorkerURL:   worker.URL,
		SecretToken: secret,
		Mode:        ModePull,
		Enabled:     true,
	}, WithPollInterval(15*time.Millisecond))

	var ch VerificationChannel = provider
	addr, err := ch.AllocateIdentity(context.Background(), "cf_pull")
	if err != nil {
		t.Fatalf("AllocateIdentity() failed: %v", err)
	}
	if !strings.HasSuffix(addr, "@mail.example.dev") {
		t.Fatalf("unexpected address: %q", addr)
	}

	msg, err := ch.WaitForCode(context.Background(), addr, 2*time.Second)
	if err != nil {
		t.Fatalf("WaitForCode() failed: %v", err)
	}
	if msg.ExtractedCode != "518294" {
		t.Errorf("ExtractedCode = %q, want 518294", msg.ExtractedCode)
	}
	if msg.ExtractedLink != "https://target.test/confirm?token=xyz987" {
		t.Errorf("ExtractedLink = %q, want https://target.test/confirm?token=xyz987", msg.ExtractedLink)
	}
	if pollCount.Load() < 2 {
		t.Errorf("expected at least 2 polls, got %d", pollCount.Load())
	}
}

func TestCloudflareProviderKVPullUnauthorized(t *testing.T) {
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer worker.Close()

	provider := NewCloudflareProvider(CloudflareConfig{
		Domain:      "mail.example.dev",
		WorkerURL:   worker.URL,
		SecretToken: "wrong-token",
		Mode:        ModePull,
		Enabled:     true,
	}, WithPollInterval(10*time.Millisecond))

	_, err := provider.WaitForCode(context.Background(), "user@mail.example.dev", 1*time.Second)
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}
}

func TestCloudflareProviderWebhookPushMode(t *testing.T) {
	const secret = "webhook-secret-xyz"
	provider := NewCloudflareProvider(CloudflareConfig{
		Domain:      "push.example.dev",
		WebhookURL:  "https://gatepilot.example.dev/api/v1/webhooks/mail",
		SecretToken: secret,
		Mode:        ModePush,
		Enabled:     true,
	})

	handler := provider.HTTPWebhookHandler(secret)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	// 1. Wrong method -> 405
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", resp.StatusCode)
	}

	// 2. Missing/wrong Bearer token -> 401
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"to":"a@push.example.dev","body":"code 123456"}`))
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST unauthorized failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want 401", resp.StatusCode)
	}

	// 3. Valid push wakes up WaitForCode
	recipient, err := provider.AllocateIdentity(context.Background(), "cf_push")
	if err != nil {
		t.Fatalf("AllocateIdentity() failed: %v", err)
	}

	msgCh := make(chan Message, 1)
	errCh := make(chan error, 1)
	go func() {
		msg, err := provider.WaitForCode(context.Background(), recipient, 3*time.Second)
		if err != nil {
			errCh <- err
			return
		}
		msgCh <- msg
	}()

	time.Sleep(25 * time.Millisecond)

	payload, _ := json.Marshal(map[string]any{
		"to":      recipient,
		"from":    "noreply@service.io",
		"subject": "【服务通知】邮箱验证",
		"body":    "您的验证码为：904128，或点击 https://service.io/auth/verify?code=904128 完成激活。",
	})
	req, _ = http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST webhook failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook status = %d, want 200", resp.StatusCode)
	}

	select {
	case err := <-errCh:
		t.Fatalf("WaitForCode() failed: %v", err)
	case msg := <-msgCh:
		if msg.ExtractedCode != "904128" {
			t.Errorf("ExtractedCode = %q, want 904128", msg.ExtractedCode)
		}
		if msg.ExtractedLink != "https://service.io/auth/verify?code=904128" {
			t.Errorf("ExtractedLink = %q, want https://service.io/auth/verify?code=904128", msg.ExtractedLink)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pushed message")
	}

	provider.Release(recipient)
	_, err = provider.WaitForCode(context.Background(), recipient, 40*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout after Release, got %v", err)
	}
}

func TestCloudflareProviderTestConnectivity(t *testing.T) {
	const secret = "health-secret"

	t.Run("healthy", func(t *testing.T) {
		worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+secret {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		defer worker.Close()

		p := NewCloudflareProvider(CloudflareConfig{
			Domain:      "mail.example.dev",
			WorkerURL:   worker.URL,
			SecretToken: secret,
		})
		if err := p.TestConnectivity(context.Background()); err != nil {
			t.Fatalf("TestConnectivity() unexpected error: %v", err)
		}
	})

	t.Run("unauthorized", func(t *testing.T) {
		worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer worker.Close()

		p := NewCloudflareProvider(CloudflareConfig{
			Domain:      "mail.example.dev",
			WorkerURL:   worker.URL,
			SecretToken: "bad",
		})
		if err := p.TestConnectivity(context.Background()); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
	})

	t.Run("missing_worker_url", func(t *testing.T) {
		p := NewCloudflareProvider(CloudflareConfig{Domain: "mail.example.dev"})
		if err := p.TestConnectivity(context.Background()); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig, got %v", err)
		}
	})
}
