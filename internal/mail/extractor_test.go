package mail

import (
	"context"
	"errors"
	"testing"
)

type stubLLMExtractor struct {
	code   string
	link   string
	err    error
	called int
}

func (s *stubLLMExtractor) Extract(_ context.Context, _, _ string) (string, string, error) {
	s.called++
	return s.code, s.link, s.err
}

func TestExtractorMultilingualOTPAndLinks(t *testing.T) {
	cases := []struct {
		name     string
		subject  string
		body     string
		wantCode string
		wantLink string
	}{
		{
			name:     "chinese_verification_code_standard",
			subject:  "【GatePilot】注册验证",
			body:     "您好，您的验证码是：839201，5分钟内有效，请勿泄露给他人。",
			wantCode: "839201",
		},
		{
			name:     "chinese_code_before_keyword",
			subject:  "登录提醒",
			body:     "849201 是您的登录动态码，请在页面中输入。",
			wantCode: "849201",
		},
		{
			name:     "chinese_alphanumeric_code",
			subject:  "安全校验",
			body:     "本次操作的校验码为 AB39K2，有效期 10 分钟。",
			wantCode: "AB39K2",
		},
		{
			name:     "english_verification_code",
			subject:  "Verify your account",
			body:     "Your verification code is 654321. It expires in 10 minutes.",
			wantCode: "654321",
		},
		{
			name:     "english_otp_short_4_digit",
			subject:  "Login OTP",
			body:     "Use OTP: 9876 to complete sign-in.",
			wantCode: "9876",
		},
		{
			name:     "english_code_before_keyword",
			subject:  "One-time password",
			body:     "123456 is your one-time password for GatePilot.",
			wantCode: "123456",
		},
		{
			name:     "english_alphanumeric_security_code",
			subject:  "Security verification",
			body:     "Security Code: X9K2M4",
			wantCode: "X9K2M4",
		},
		{
			name:     "html_code_and_verify_link_ignores_css_and_unsubscribe",
			subject:  "Confirm your email",
			body:     `<style>.box{color:#1E293B;width:1024px;}</style><div class="box"><p>Your verification code is <b>741852</b>.</p><a href="https://example.com/auth/verify?token=tok_abc123&amp;next=%2Fhome">Verify Email</a><img src="https://cdn.example.com/logo.png"/><a href="https://example.com/unsubscribe?id=999999">Unsubscribe</a></div>`,
			wantCode: "741852",
			wantLink: "https://example.com/auth/verify?token=tok_abc123&next=%2Fhome",
		},
		{
			name:     "activation_link_only",
			subject:  "Activate your account",
			body:     "Welcome! Click the link below to activate your account:\nhttps://app.example.org/account/activate?code=act_998877.\nNeed help? Visit https://app.example.org/support",
			wantCode: "",
			wantLink: "https://app.example.org/account/activate?code=act_998877",
		},
		{
			name:     "standalone_six_digit_in_verify_context",
			subject:  "Verify your login",
			body:     "Enter the following digits to finish signing in:\n\n  552019  \n\nCopyright 2026 Example Inc.",
			wantCode: "552019",
		},
		{
			name:     "non_verification_message_with_year_not_matched",
			subject:  "Monthly newsletter",
			body:     "Welcome to our 2026 spring update! Read more at https://example.com/blog/spring.",
			wantCode: "",
			wantLink: "",
		},
	}

	ext := NewExtractor(nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ext.Extract(context.Background(), tc.subject, tc.body)
			if res.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", res.Code, tc.wantCode)
			}
			if res.Link != tc.wantLink {
				t.Errorf("link = %q, want %q", res.Link, tc.wantLink)
			}
		})
	}
}

func TestExtractorLLMFallback(t *testing.T) {
	t.Run("invoked_when_regex_finds_nothing", func(t *testing.T) {
		llm := &stubLLMExtractor{
			code: "778899",
			link: "https://example.com/magic/xyz",
		}
		ext := NewExtractor(llm)
		res := ext.Extract(context.Background(), "Secret handshake", "Please read the riddle and enter seven-seven-eight-eight-nine-nine.")
		if llm.called != 1 {
			t.Fatalf("expected LLM fallback to be called once, got %d", llm.called)
		}
		if res.Source != "llm" || res.Code != "778899" || res.Link != "https://example.com/magic/xyz" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("skipped_when_regex_succeeds", func(t *testing.T) {
		llm := &stubLLMExtractor{code: "000000"}
		ext := NewExtractor(llm)
		res := ext.Extract(context.Background(), "OTP", "Your verification code is 314159.")
		if llm.called != 0 {
			t.Fatalf("expected LLM fallback not to be called, got %d", llm.called)
		}
		if res.Source != "regex" || res.Code != "314159" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("handles_llm_error_gracefully", func(t *testing.T) {
		llm := &stubLLMExtractor{err: errors.New("upstream unavailable")}
		ext := NewExtractor(llm)
		res := ext.Extract(context.Background(), "Notice", "Nothing extractable here.")
		if llm.called != 1 {
			t.Fatalf("expected LLM fallback to be called once, got %d", llm.called)
		}
		if res.Code != "" || res.Link != "" || res.Source != "" {
			t.Fatalf("expected empty result on LLM error, got %+v", res)
		}
	})
}
