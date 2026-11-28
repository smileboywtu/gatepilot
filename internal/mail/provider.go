package mail

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// ModePull polls a Cloudflare Worker backed by KV for incoming messages.
	ModePull = "pull"
	// ModePush receives incoming messages via HTTP webhook callbacks.
	ModePush = "push"
)

var (
	// ErrTimeout indicates WaitForCode expired before a matching message arrived.
	ErrTimeout = errors.New("mail: timed out waiting for verification message")
	// ErrInvalidConfig indicates required provider configuration fields are missing or invalid.
	ErrInvalidConfig = errors.New("mail: invalid provider configuration")
	// ErrUnauthorized indicates authentication with the remote mail worker or webhook failed.
	ErrUnauthorized = errors.New("mail: unauthorized")
)

// Message represents a received verification email and its extracted artifacts.
type Message struct {
	ID            string    `json:"id"`
	To            string    `json:"to"`
	From          string    `json:"from"`
	Subject       string    `json:"subject"`
	Body          string    `json:"body"`
	ExtractedCode string    `json:"extracted_code,omitempty"`
	ExtractedLink string    `json:"extracted_link,omitempty"`
	ReceivedAt    time.Time `json:"received_at"`
}

// VerificationChannel allocates temporary recipient addresses and waits for verification emails.
type VerificationChannel interface {
	AllocateIdentity(ctx context.Context, prefix string) (string, error)
	WaitForCode(ctx context.Context, recipient string, timeout time.Duration) (Message, error)
	Release(recipient string)
}

// CloudflareConfig configures Cloudflare Email Routing Worker integration.
type CloudflareConfig struct {
	Domain      string `json:"domain"`
	WorkerURL   string `json:"worker_url"`
	WebhookURL  string `json:"webhook_url"`
	SecretToken string `json:"secret_token"`
	Mode        string `json:"mode"` // "pull" | "push"
	Enabled     bool   `json:"enabled"`
}

func normalizeAddress(addr string) string {
	s := strings.TrimSpace(addr)
	if idx := strings.LastIndex(s, "<"); idx != -1 {
		if end := strings.Index(s[idx+1:], ">"); end != -1 {
			s = s[idx+1 : idx+1+end]
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func generateID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func generateIdentity(prefix, domain string) (string, error) {
	dom := strings.ToLower(strings.TrimSpace(domain))
	dom = strings.TrimPrefix(dom, "@")
	if dom == "" {
		return "", fmt.Errorf("%w: domain is required", ErrInvalidConfig)
	}
	cleanPrefix := sanitizeLocalPart(prefix)
	if cleanPrefix == "" {
		cleanPrefix = "gp"
	}
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s_%s@%s", cleanPrefix, hex.EncodeToString(b), dom), nil
}

func sanitizeLocalPart(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "._-")
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}
