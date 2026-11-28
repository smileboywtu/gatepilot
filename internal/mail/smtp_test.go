package mail

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/smtp"
	"strings"
	"testing"
	"time"
)

func TestSMTPServerEndToEnd(t *testing.T) {
	srv := NewSMTPServer(SMTPConfig{
		Addr:   "127.0.0.1:0",
		Domain: "lab.gatepilot.local",
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("Start() failed: %v", err)
	}
	defer func() {
		if err := srv.Close(); err != nil {
			t.Errorf("Close() failed: %v", err)
		}
	}()

	var ch VerificationChannel = srv

	ctx := context.Background()
	recipient, err := ch.AllocateIdentity(ctx, "pb05")
	if err != nil {
		t.Fatalf("AllocateIdentity() failed: %v", err)
	}
	if !strings.HasPrefix(recipient, "pb05_") || !strings.HasSuffix(recipient, "@lab.gatepilot.local") {
		t.Fatalf("unexpected allocated identity: %q", recipient)
	}

	// Start waiting before the email arrives to verify waiter notification.
	resultCh := make(chan Message, 1)
	errCh := make(chan error, 1)
	go func() {
		msg, err := ch.WaitForCode(ctx, recipient, 3*time.Second)
		if err != nil {
			errCh <- err
			return
		}
		resultCh <- msg
	}()

	// Give waiter a moment to register.
	time.Sleep(25 * time.Millisecond)

	rawMsg := strings.Join([]string{
		"From: noreply@target.example.com",
		"To: " + recipient,
		"Subject: Verify your GatePilot test account",
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=UTF-8",
		"",
		`<p>Your verification code is <strong>492817</strong>.</p><p>Or click <a href="https://target.example.com/verify?token=t_492817">here</a>.</p>`,
	}, "\r\n")

	if err := smtp.SendMail(srv.Addr(), nil, "noreply@target.example.com", []string{recipient}, []byte(rawMsg)); err != nil {
		t.Fatalf("smtp.SendMail() failed: %v", err)
	}

	select {
	case err := <-errCh:
		t.Fatalf("WaitForCode() failed: %v", err)
	case msg := <-resultCh:
		if msg.To != recipient {
			t.Errorf("To = %q, want %q", msg.To, recipient)
		}
		if msg.From != "noreply@target.example.com" {
			t.Errorf("From = %q, want noreply@target.example.com", msg.From)
		}
		if msg.ExtractedCode != "492817" {
			t.Errorf("ExtractedCode = %q, want 492817", msg.ExtractedCode)
		}
		if msg.ExtractedLink != "https://target.example.com/verify?token=t_492817" {
			t.Errorf("ExtractedLink = %q, want https://target.example.com/verify?token=t_492817", msg.ExtractedLink)
		}
		if msg.ID == "" || msg.ReceivedAt.IsZero() {
			t.Errorf("expected non-empty ID and ReceivedAt, got %+v", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for WaitForCode goroutine")
	}

	// Verify Release clears stored messages.
	if len(srv.Messages(recipient)) != 1 {
		t.Fatalf("expected 1 stored message before Release, got %d", len(srv.Messages(recipient)))
	}
	ch.Release(recipient)
	if len(srv.Messages(recipient)) != 0 {
		t.Fatalf("expected 0 stored messages after Release, got %d", len(srv.Messages(recipient)))
	}
}

func TestSMTPServerPreDeliveredAndMultipartBase64(t *testing.T) {
	srv := NewSMTPServer(SMTPConfig{
		Addr:   "127.0.0.1:0",
		Domain: "lab.gatepilot.local",
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("Start() failed: %v", err)
	}
	defer srv.Close()

	recipient, err := srv.AllocateIdentity(context.Background(), "cn_user")
	if err != nil {
		t.Fatalf("AllocateIdentity() failed: %v", err)
	}

	cnBody := base64.StdEncoding.EncodeToString([]byte("您好，您的注册验证码是：603948，请在5分钟内使用。"))
	boundary := "gp-boundary-123"
	rawMsg := fmt.Sprintf(
		"From: auth@demo.cn\r\n"+
			"To: %s\r\n"+
			"Subject: =?UTF-8?B?5rOo5YaM6aqM6K+B56CB?=\r\n"+
			"MIME-Version: 1.0\r\n"+
			"Content-Type: multipart/alternative; boundary=%q\r\n\r\n"+
			"--%s\r\n"+
			"Content-Type: text/plain; charset=UTF-8\r\n"+
			"Content-Transfer-Encoding: base64\r\n\r\n"+
			"%s\r\n"+
			"--%s--\r\n",
		recipient, boundary, boundary, cnBody, boundary,
	)

	// Send BEFORE calling WaitForCode.
	if err := smtp.SendMail(srv.Addr(), nil, "auth@demo.cn", []string{recipient}, []byte(rawMsg)); err != nil {
		t.Fatalf("smtp.SendMail() failed: %v", err)
	}

	msg, err := srv.WaitForCode(context.Background(), recipient, 1*time.Second)
	if err != nil {
		t.Fatalf("WaitForCode() failed: %v", err)
	}
	if msg.Subject != "注册验证码" {
		t.Errorf("Subject = %q, want 注册验证码", msg.Subject)
	}
	if msg.ExtractedCode != "603948" {
		t.Errorf("ExtractedCode = %q, want 603948", msg.ExtractedCode)
	}
}

func TestSMTPServerWaitTimeout(t *testing.T) {
	srv := NewSMTPServer(SMTPConfig{Addr: "127.0.0.1:0"})
	if err := srv.Start(); err != nil {
		t.Fatalf("Start() failed: %v", err)
	}
	defer srv.Close()

	_, err := srv.WaitForCode(context.Background(), "nobody@lab.gatepilot.local", 60*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout, got %v", err)
	}
}
