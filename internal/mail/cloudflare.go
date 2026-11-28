package mail

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// CloudflareOption configures optional dependencies on CloudflareProvider.
type CloudflareOption func(*CloudflareProvider)

// WithHTTPClient overrides the HTTP client used for Worker API requests.
func WithHTTPClient(client *http.Client) CloudflareOption {
	return func(p *CloudflareProvider) {
		if client != nil {
			p.httpClient = client
		}
	}
}

// WithExtractor overrides the OTP/link extractor used by CloudflareProvider.
func WithExtractor(ext *Extractor) CloudflareOption {
	return func(p *CloudflareProvider) {
		if ext != nil {
			p.extractor = ext
		}
	}
}

// WithPollInterval sets the polling interval used in KV pull mode.
func WithPollInterval(d time.Duration) CloudflareOption {
	return func(p *CloudflareProvider) {
		if d > 0 {
			p.pollInterval = d
		}
	}
}

// CloudflareProvider implements VerificationChannel backed by a Cloudflare
// Email Routing Worker in either KV pull mode or Webhook push mode.
type CloudflareProvider struct {
	mu           sync.Mutex
	cfg          CloudflareConfig
	httpClient   *http.Client
	extractor    *Extractor
	pollInterval time.Duration

	inbox   map[string][]Message
	waiters map[string][]chan Message
}

// NewCloudflareProvider constructs a CloudflareProvider.
func NewCloudflareProvider(cfg CloudflareConfig, opts ...CloudflareOption) *CloudflareProvider {
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = ModePull
	}
	p := &CloudflareProvider{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		extractor:    NewExtractor(nil),
		pollInterval: 1 * time.Second,
		inbox:        make(map[string][]Message),
		waiters:      make(map[string][]chan Message),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Config returns a copy of the current CloudflareConfig.
func (p *CloudflareProvider) Config() CloudflareConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// UpdateConfig replaces the active CloudflareConfig at runtime.
func (p *CloudflareProvider) UpdateConfig(cfg CloudflareConfig) {
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = ModePull
	}
	p.mu.Lock()
	p.cfg = cfg
	p.mu.Unlock()
}

// AllocateIdentity generates a temporary email address under the configured Cloudflare domain.
func (p *CloudflareProvider) AllocateIdentity(_ context.Context, prefix string) (string, error) {
	cfg := p.Config()
	return generateIdentity(prefix, cfg.Domain)
}

// WaitForCode waits for a verification message addressed to recipient using either
// push mode (waiting on IngestWebhook) or pull mode (polling WorkerURL/messages?to=...).
func (p *CloudflareProvider) WaitForCode(ctx context.Context, recipient string, timeout time.Duration) (Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := normalizeAddress(recipient)
	if key == "" {
		return Message{}, fmt.Errorf("%w: recipient is required", ErrInvalidConfig)
	}

	cfg := p.Config()
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = ModePull
	}

	if mode == ModePush {
		return p.waitPush(ctx, key, timeout)
	}
	return p.waitPull(ctx, cfg, key, timeout)
}

// Release removes in-memory messages cached for recipient.
func (p *CloudflareProvider) Release(recipient string) {
	key := normalizeAddress(recipient)
	if key == "" {
		return
	}
	p.mu.Lock()
	delete(p.inbox, key)
	p.mu.Unlock()
}

// IngestWebhook normalizes and stores an incoming webhook message, runs OTP/link
// extraction if needed, and notifies any goroutines waiting in WaitForCode.
func (p *CloudflareProvider) IngestWebhook(msg Message) Message {
	msg.To = normalizeAddress(msg.To)
	msg.From = normalizeAddress(msg.From)
	if strings.TrimSpace(msg.ID) == "" {
		msg.ID = generateID("cfmsg")
	}
	if msg.ReceivedAt.IsZero() {
		msg.ReceivedAt = time.Now().UTC()
	}
	if msg.ExtractedCode == "" && msg.ExtractedLink == "" {
		res := p.extractor.Extract(context.Background(), msg.Subject, msg.Body)
		msg.ExtractedCode = res.Code
		msg.ExtractedLink = res.Link
	}

	if msg.To == "" {
		return msg
	}

	p.mu.Lock()
	p.inbox[msg.To] = append(p.inbox[msg.To], msg)
	waiters := p.waiters[msg.To]
	delete(p.waiters, msg.To)
	p.mu.Unlock()

	for _, ch := range waiters {
		select {
		case ch <- msg:
		default:
		}
	}
	return msg
}

type webhookPayload struct {
	ID         string    `json:"id"`
	To         string    `json:"to"`
	From       string    `json:"from"`
	Subject    string    `json:"subject"`
	Body       string    `json:"body"`
	Text       string    `json:"text"`
	HTML       string    `json:"html"`
	ReceivedAt time.Time `json:"received_at"`
}

// HTTPWebhookHandler returns an http.Handler for POST /api/v1/webhooks/mail.
// If secret is non-empty, requests must carry "Authorization: Bearer <secret>".
func (p *CloudflareProvider) HTTPWebhookHandler(secret string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeMailJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}

		expected := strings.TrimSpace(secret)
		if expected == "" {
			expected = strings.TrimSpace(p.Config().SecretToken)
		}
		if expected != "" && !validBearerToken(r.Header.Get("Authorization"), expected) {
			writeMailJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}

		var payload webhookPayload
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&payload); err != nil {
			writeMailJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
			return
		}
		if normalizeAddress(payload.To) == "" {
			writeMailJSON(w, http.StatusBadRequest, map[string]any{"error": "to address is required"})
			return
		}

		body := payload.Body
		if body == "" {
			parts := make([]string, 0, 2)
			if payload.Text != "" {
				parts = append(parts, payload.Text)
			}
			if payload.HTML != "" {
				parts = append(parts, payload.HTML)
			}
			body = strings.Join(parts, "\n")
		}

		stored := p.IngestWebhook(Message{
			ID:         payload.ID,
			To:         payload.To,
			From:       payload.From,
			Subject:    payload.Subject,
			Body:       body,
			ReceivedAt: payload.ReceivedAt,
		})

		writeMailJSON(w, http.StatusOK, map[string]any{
			"status":         "ok",
			"id":             stored.ID,
			"to":             stored.To,
			"extracted_code": stored.ExtractedCode,
			"extracted_link": stored.ExtractedLink,
		})
	})
}

// TestConnectivity verifies that the configured Cloudflare Worker responds to GET <WorkerURL>/health.
func (p *CloudflareProvider) TestConnectivity(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := p.Config()
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.WorkerURL), "/")
	if baseURL == "" {
		return fmt.Errorf("%w: worker_url is required", ErrInvalidConfig)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/health", nil)
	if err != nil {
		return err
	}
	if tok := strings.TrimSpace(cfg.SecretToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("mail: worker health check returned status %d", resp.StatusCode)
	}
	return nil
}

func (p *CloudflareProvider) waitPush(ctx context.Context, key string, timeout time.Duration) (Message, error) {
	p.mu.Lock()
	if msgs := p.inbox[key]; len(msgs) > 0 {
		msg := msgs[len(msgs)-1]
		p.mu.Unlock()
		return msg, nil
	}
	ch := make(chan Message, 1)
	p.waiters[key] = append(p.waiters[key], ch)
	p.mu.Unlock()

	defer p.removeWaiter(key, ch)

	var timer *time.Timer
	var timerCh <-chan time.Time
	if timeout > 0 {
		timer = time.NewTimer(timeout)
		defer timer.Stop()
		timerCh = timer.C
	}

	select {
	case msg := <-ch:
		return msg, nil
	case <-timerCh:
		return Message{}, ErrTimeout
	case <-ctx.Done():
		return Message{}, ctx.Err()
	}
}

func (p *CloudflareProvider) waitPull(ctx context.Context, cfg CloudflareConfig, key string, timeout time.Duration) (Message, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.WorkerURL), "/")
	if baseURL == "" {
		return Message{}, fmt.Errorf("%w: worker_url is required for pull mode", ErrInvalidConfig)
	}

	p.mu.Lock()
	if msgs := p.inbox[key]; len(msgs) > 0 {
		msg := msgs[len(msgs)-1]
		p.mu.Unlock()
		return msg, nil
	}
	p.mu.Unlock()

	deadline := time.Time{}
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}

	for {
		msg, found, err := p.fetchLatestFromWorker(ctx, baseURL, cfg.SecretToken, key)
		if err != nil {
			if errors.Is(err, ErrUnauthorized) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return Message{}, err
			}
		} else if found {
			if msg.ExtractedCode == "" && msg.ExtractedLink == "" {
				res := p.extractor.Extract(ctx, msg.Subject, msg.Body)
				msg.ExtractedCode = res.Code
				msg.ExtractedLink = res.Link
			}
			if msg.ReceivedAt.IsZero() {
				msg.ReceivedAt = time.Now().UTC()
			}
			if msg.ID == "" {
				msg.ID = generateID("cfmsg")
			}
			msg.To = normalizeAddress(msg.To)
			if msg.To == "" {
				msg.To = key
			}
			return msg, nil
		}

		if !deadline.IsZero() && time.Now().After(deadline) {
			return Message{}, ErrTimeout
		}

		wait := p.pollInterval
		if !deadline.IsZero() {
			if rem := time.Until(deadline); rem < wait {
				wait = rem
			}
		}
		if wait <= 0 {
			return Message{}, ErrTimeout
		}

		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return Message{}, ctx.Err()
		}
	}
}

func (p *CloudflareProvider) fetchLatestFromWorker(ctx context.Context, baseURL, secretToken, recipient string) (Message, bool, error) {
	endpoint := baseURL + "/messages?to=" + url.QueryEscape(recipient)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Message{}, false, err
	}
	if tok := strings.TrimSpace(secretToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return Message{}, false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return Message{}, false, ErrUnauthorized
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
		return Message{}, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Message{}, false, fmt.Errorf("mail: worker returned status %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return Message{}, false, err
	}
	if len(bytesTrimSpace(raw)) == 0 {
		return Message{}, false, nil
	}

	// Support either {"messages": [...]} or a bare JSON array [...] or a single Message object.
	var envelope struct {
		Messages []Message `json:"messages"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.Messages) > 0 {
		return envelope.Messages[len(envelope.Messages)-1], true, nil
	}

	var list []Message
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		return list[len(list)-1], true, nil
	}

	var single Message
	if err := json.Unmarshal(raw, &single); err == nil && (single.Body != "" || single.Subject != "" || single.ExtractedCode != "" || single.ExtractedLink != "") {
		return single, true, nil
	}

	return Message{}, false, nil
}

func (p *CloudflareProvider) removeWaiter(key string, target chan Message) {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := p.waiters[key]
	for i, ch := range list {
		if ch == target {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(p.waiters, key)
	} else {
		p.waiters[key] = list
	}
}

func validBearerToken(authHeader, expected string) bool {
	parts := strings.SplitN(strings.TrimSpace(authHeader), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	got := strings.TrimSpace(parts[1])
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func writeMailJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
