package mail

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"strings"
	"sync"
	"time"
)

// SMTPConfig configures the built-in catch-all SMTP server.
type SMTPConfig struct {
	Addr            string
	Domain          string
	Extractor       *Extractor
	MaxMessageBytes int
	ReadTimeout     time.Duration
}

// SMTPServer is a lightweight pure-Go catch-all SMTP receiver that stores
// messages in memory and implements VerificationChannel.
type SMTPServer struct {
	cfg       SMTPConfig
	extractor *Extractor

	mu       sync.Mutex
	listener net.Listener
	closed   bool
	wg       sync.WaitGroup

	inbox   map[string][]Message
	waiters map[string][]chan Message
}

// NewSMTPServer creates a new SMTPServer with safe defaults.
func NewSMTPServer(cfg SMTPConfig) *SMTPServer {
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = "127.0.0.1:2525"
	}
	if strings.TrimSpace(cfg.Domain) == "" {
		cfg.Domain = "lab.gatepilot.local"
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = 1 << 20 // 1 MiB
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = 15 * time.Second
	}
	ext := cfg.Extractor
	if ext == nil {
		ext = NewExtractor(nil)
	}
	return &SMTPServer{
		cfg:       cfg,
		extractor: ext,
		inbox:     make(map[string][]Message),
		waiters:   make(map[string][]chan Message),
	}
}

// Start binds the configured TCP address and begins accepting SMTP connections.
func (s *SMTPServer) Start() error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return errors.New("mail: smtp server already closed")
	}
	s.listener = ln
	s.mu.Unlock()

	s.wg.Add(1)
	go s.acceptLoop(ln)
	return nil
}

// Addr returns the bound listener address, or the configured address if not yet started.
func (s *SMTPServer) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return s.cfg.Addr
}

// Close stops accepting new connections and waits for active handlers to finish.
func (s *SMTPServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.listener
	s.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	s.wg.Wait()
	return err
}

// AllocateIdentity creates a unique recipient address under the server's domain.
func (s *SMTPServer) AllocateIdentity(_ context.Context, prefix string) (string, error) {
	return generateIdentity(prefix, s.cfg.Domain)
}

// WaitForCode waits for a verification message addressed to recipient.
// If a message for recipient has already been received, it is returned immediately.
func (s *SMTPServer) WaitForCode(ctx context.Context, recipient string, timeout time.Duration) (Message, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := normalizeAddress(recipient)
	if key == "" {
		return Message{}, fmt.Errorf("%w: recipient is required", ErrInvalidConfig)
	}

	s.mu.Lock()
	if msgs := s.inbox[key]; len(msgs) > 0 {
		msg := msgs[len(msgs)-1]
		s.mu.Unlock()
		return msg, nil
	}
	ch := make(chan Message, 1)
	s.waiters[key] = append(s.waiters[key], ch)
	s.mu.Unlock()

	defer s.removeWaiter(key, ch)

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

// Release deletes stored messages for recipient.
func (s *SMTPServer) Release(recipient string) {
	key := normalizeAddress(recipient)
	if key == "" {
		return
	}
	s.mu.Lock()
	delete(s.inbox, key)
	s.mu.Unlock()
}

// Messages returns a copy of all stored messages for recipient.
func (s *SMTPServer) Messages(recipient string) []Message {
	key := normalizeAddress(recipient)
	s.mu.Lock()
	defer s.mu.Unlock()
	msgs := s.inbox[key]
	if len(msgs) == 0 {
		return nil
	}
	out := make([]Message, len(msgs))
	copy(out, msgs)
	return out
}

func (s *SMTPServer) removeWaiter(key string, target chan Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[key]
	for i, ch := range list {
		if ch == target {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(s.waiters, key)
	} else {
		s.waiters[key] = list
	}
}

func (s *SMTPServer) storeMessage(msg Message) {
	key := normalizeAddress(msg.To)
	if key == "" {
		return
	}
	s.mu.Lock()
	s.inbox[key] = append(s.inbox[key], msg)
	waiters := s.waiters[key]
	delete(s.waiters, key)
	s.mu.Unlock()

	for _, ch := range waiters {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (s *SMTPServer) acceptLoop(ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.handleConn(c)
		}(conn)
	}
}

func (s *SMTPServer) handleConn(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)

	writeLine := func(line string) error {
		if _, err := writer.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return writer.Flush()
	}

	if err := writeLine(fmt.Sprintf("220 %s GatePilot ESMTP ready", s.cfg.Domain)); err != nil {
		return
	}

	var (
		mailFrom string
		rcptTo   []string
	)

	for {
		_ = conn.SetReadDeadline(time.Now().Add(s.cfg.ReadTimeout))
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)

		switch {
		case strings.HasPrefix(upper, "EHLO "):
			if err := writeLine(fmt.Sprintf("250-%s", s.cfg.Domain)); err != nil {
				return
			}
			if err := writeLine(fmt.Sprintf("250-SIZE %d", s.cfg.MaxMessageBytes)); err != nil {
				return
			}
			if err := writeLine("250 8BITMIME"); err != nil {
				return
			}
		case strings.HasPrefix(upper, "HELO "):
			if err := writeLine(fmt.Sprintf("250 %s", s.cfg.Domain)); err != nil {
				return
			}
		case strings.HasPrefix(upper, "MAIL FROM:"):
			mailFrom = normalizeAddress(strings.TrimSpace(line[len("MAIL FROM:"):]))
			rcptTo = nil
			if err := writeLine("250 OK"); err != nil {
				return
			}
		case strings.HasPrefix(upper, "RCPT TO:"):
			addr := normalizeAddress(strings.TrimSpace(line[len("RCPT TO:"):]))
			if addr != "" {
				rcptTo = append(rcptTo, addr)
			}
			if err := writeLine("250 OK"); err != nil {
				return
			}
		case upper == "DATA":
			if err := writeLine("354 End data with <CR><LF>.<CR><LF>"); err != nil {
				return
			}
			raw, err := s.readData(conn, reader)
			if err != nil {
				_ = writeLine("552 Message exceeds size limit or read failed")
				return
			}
			s.deliverRaw(mailFrom, rcptTo, raw)
			mailFrom = ""
			rcptTo = nil
			if err := writeLine("250 OK"); err != nil {
				return
			}
		case upper == "RSET":
			mailFrom = ""
			rcptTo = nil
			if err := writeLine("250 OK"); err != nil {
				return
			}
		case upper == "NOOP":
			if err := writeLine("250 OK"); err != nil {
				return
			}
		case upper == "QUIT":
			_ = writeLine("221 Bye")
			return
		default:
			if err := writeLine("500 Command not recognized"); err != nil {
				return
			}
		}
	}
}

func (s *SMTPServer) readData(conn net.Conn, reader *bufio.Reader) ([]byte, error) {
	var buf bytes.Buffer
	for {
		_ = conn.SetReadDeadline(time.Now().Add(s.cfg.ReadTimeout))
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "." {
			break
		}
		// RFC 5321 dot-unstuffing.
		if strings.HasPrefix(trimmed, "..") {
			trimmed = trimmed[1:]
		}
		if buf.Len()+len(trimmed)+1 > s.cfg.MaxMessageBytes {
			return nil, errors.New("message exceeds maximum size")
		}
		buf.WriteString(trimmed)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

func (s *SMTPServer) deliverRaw(envelopeFrom string, envelopeTo []string, raw []byte) {
	subject, headerFrom, headerTo, body := parseRawEmail(raw)
	from := envelopeFrom
	if from == "" {
		from = normalizeAddress(headerFrom)
	}
	recipients := envelopeTo
	if len(recipients) == 0 && headerTo != "" {
		recipients = []string{normalizeAddress(headerTo)}
	}

	extracted := s.extractor.Extract(context.Background(), subject, body)
	now := time.Now().UTC()

	for _, rcpt := range recipients {
		msg := Message{
			ID:            generateID("msg"),
			To:            rcpt,
			From:          from,
			Subject:       subject,
			Body:          body,
			ExtractedCode: extracted.Code,
			ExtractedLink: extracted.Link,
			ReceivedAt:    now,
		}
		s.storeMessage(msg)
	}
}

func parseRawEmail(raw []byte) (subject, from, to, body string) {
	parsed, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return "", "", "", string(raw)
	}
	dec := new(mime.WordDecoder)
	if rawSubj := parsed.Header.Get("Subject"); rawSubj != "" {
		if decoded, err := dec.DecodeHeader(rawSubj); err == nil {
			subject = decoded
		} else {
			subject = rawSubj
		}
	}
	from = parsed.Header.Get("From")
	to = parsed.Header.Get("To")

	contentType := parsed.Header.Get("Content-Type")
	transferEncoding := parsed.Header.Get("Content-Transfer-Encoding")
	body = extractMIMEBody(parsed.Body, contentType, transferEncoding)
	return subject, from, to, body
}

func extractMIMEBody(r io.Reader, contentType, transferEncoding string) string {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err == nil && strings.HasPrefix(strings.ToLower(mediaType), "multipart/") {
		if boundary := params["boundary"]; boundary != "" {
			mr := multipart.NewReader(r, boundary)
			var plainParts, htmlParts []string
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				partCT := part.Header.Get("Content-Type")
				partCTE := part.Header.Get("Content-Transfer-Encoding")
				text := extractMIMEBody(part, partCT, partCTE)
				_ = part.Close()
				if strings.Contains(strings.ToLower(partCT), "text/html") {
					htmlParts = append(htmlParts, text)
				} else {
					plainParts = append(plainParts, text)
				}
			}
			// Combine plain and HTML parts so both OTP text and HTML href links are preserved.
			all := append(plainParts, htmlParts...)
			return strings.TrimSpace(strings.Join(all, "\n"))
		}
	}

	data, err := decodeTransferEncoding(r, transferEncoding)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func decodeTransferEncoding(r io.Reader, encoding string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		return io.ReadAll(quotedprintable.NewReader(r))
	case "base64":
		raw, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		cleaned := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, string(raw))
		decoded, err := base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			return raw, nil
		}
		return decoded, nil
	default:
		return io.ReadAll(r)
	}
}
