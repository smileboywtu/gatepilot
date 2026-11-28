package mail

import (
	"context"
	"html"
	"regexp"
	"strings"
)

// LLMExtractor is an optional fallback interface invoked when deterministic
// regex extraction cannot locate a verification code or activation link.
type LLMExtractor interface {
	Extract(ctx context.Context, subject, body string) (code string, link string, err error)
}

// ExtractResult holds the extracted OTP code and verification link along with
// the extraction layer that produced them ("regex", "llm", or "").
type ExtractResult struct {
	Code   string
	Link   string
	Source string
}

// Extractor performs layered OTP code and verification URL extraction:
// 1. Deterministic multilingual regex rules (CN/EN).
// 2. Optional LLMExtractor fallback when deterministic rules find nothing.
type Extractor struct {
	LLM LLMExtractor
}

// NewExtractor constructs an Extractor with an optional LLM fallback.
func NewExtractor(llm LLMExtractor) *Extractor {
	return &Extractor{LLM: llm}
}

// ExtractCodeAndLink runs deterministic regex extraction on subject and body.
func ExtractCodeAndLink(subject, body string) (code string, link string) {
	res := NewExtractor(nil).Extract(context.Background(), subject, body)
	return res.Code, res.Link
}

// Extract extracts an OTP code and/or verification URL from an email subject and body.
func (e *Extractor) Extract(ctx context.Context, subject, body string) ExtractResult {
	plainBody := stripHTML(body)
	combined := strings.TrimSpace(subject + "\n" + plainBody)

	code := extractCodeRegex(combined)
	link := extractLinkRegex(subject + "\n" + body)

	if code != "" || link != "" {
		return ExtractResult{
			Code:   code,
			Link:   link,
			Source: "regex",
		}
	}

	if e != nil && e.LLM != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		llmCode, llmLink, err := e.LLM.Extract(ctx, subject, body)
		if err == nil {
			llmCode = strings.TrimSpace(llmCode)
			llmLink = strings.TrimSpace(llmLink)
			if llmCode != "" || llmLink != "" {
				return ExtractResult{
					Code:   llmCode,
					Link:   llmLink,
					Source: "llm",
				}
			}
		}
	}

	return ExtractResult{}
}

var (
	reHTMLScriptStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reHTMLTag         = regexp.MustCompile(`(?s)<[^>]+>`)
	reMultiSpace      = regexp.MustCompile(`[ \t\r\f\v]+`)

	// Keyword-before-code patterns (CN & EN).
	reKeywordBeforeCode = regexp.MustCompile(
		`(?i)(?:验证码|校验码|安全码|动态码|确认码|登录码|激活码|注册码|口令|` +
			`verification\s+code|verify\s+code|security\s+code|confirmation\s+code|` +
			`one[- ]?time\s+(?:password|passcode|code)|passcode|login\s+code|` +
			`auth(?:entication)?\s+code|activation\s+code|\botp\b|\bpin\b|\bcode\b)` +
			`(?:\s*(?:is|for\b[^:\n]{0,24})?)` +
			`[\s:：=为是\-\[\]【】"'` + "`" + `]*` +
			`([A-Za-z0-9]{4,8})\b`,
	)

	// Code-before-keyword patterns, e.g. "123456 is your verification code" or "849201 是您的验证码".
	reCodeBeforeKeyword = regexp.MustCompile(
		`(?i)\b([A-Za-z0-9]{4,8})\b` +
			`[\s"'` + "`" + `\]】]*` +
			`(?:is\s+your|是您的|为您的|是你的|为你的)` +
			`[\s\w\p{Han}]{0,24}?` +
			`(?:验证码|校验码|安全码|动态码|确认码|登录码|激活码|注册码|` +
			`verification\s+code|verify\s+code|security\s+code|confirmation\s+code|` +
			`one[- ]?time\s+(?:password|passcode|code)|passcode|otp|code)`,
	)

	// Verification context detector for standalone digit fallback.
	reVerifyContext = regexp.MustCompile(
		`(?i)(?:验证|校验|动态码|安全码|登录|注册|激活|verify|verification|otp|passcode|one[- ]?time|confirm|login|sign[- ]?in|sign[- ]?up|activate)`,
	)

	// Standalone 6-digit code (most common OTP length) or 4-8 digit code.
	reStandaloneSixDigits = regexp.MustCompile(`(?m)(?:^|[\s:：\[【(（"'` + "`" + `])(\d{6})(?:$|[\s.,;，。！？\]】)）"'` + "`" + `])`)
	reStandaloneDigits    = regexp.MustCompile(`(?m)(?:^|[\s:：\[【(（"'` + "`" + `])(\d{4,8})(?:$|[\s.,;，。！？\]】)）"'` + "`" + `])`)

	// URL extraction.
	reURL = regexp.MustCompile(`https?://[^\s<>"'()\]】}]+`)
)

func stripHTML(raw string) string {
	cleaned := reHTMLScriptStyle.ReplaceAllString(raw, " ")
	cleaned = reHTMLTag.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)
	cleaned = reMultiSpace.ReplaceAllString(cleaned, " ")
	return cleaned
}

func extractCodeRegex(text string) string {
	// 1. Keyword before code.
	for _, m := range reKeywordBeforeCode.FindAllStringSubmatch(text, -1) {
		if len(m) >= 2 && isValidOTP(m[1]) {
			return m[1]
		}
	}

	// 2. Code before keyword.
	for _, m := range reCodeBeforeKeyword.FindAllStringSubmatch(text, -1) {
		if len(m) >= 2 && isValidOTP(m[1]) {
			return m[1]
		}
	}

	// 3. Standalone numeric OTP when the message clearly mentions verification.
	if reVerifyContext.MatchString(text) {
		for _, m := range reStandaloneSixDigits.FindAllStringSubmatch(text, -1) {
			if len(m) >= 2 && isValidOTP(m[1]) {
				return m[1]
			}
		}
		for _, m := range reStandaloneDigits.FindAllStringSubmatch(text, -1) {
			if len(m) >= 2 && isValidOTP(m[1]) && !looksLikeYear(m[1]) {
				return m[1]
			}
		}
	}

	return ""
}

func isValidOTP(candidate string) bool {
	if len(candidate) < 4 || len(candidate) > 8 {
		return false
	}
	hasDigit := false
	for _, r := range candidate {
		if r >= '0' && r <= '9' {
			hasDigit = true
		} else if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return false
		}
	}
	return hasDigit
}

func looksLikeYear(s string) bool {
	if len(s) != 4 {
		return false
	}
	return strings.HasPrefix(s, "19") || strings.HasPrefix(s, "20")
}

var verifyURLKeywords = []string{
	"verify",
	"confirm",
	"activate",
	"activation",
	"validate",
	"magic",
	"email-verify",
	"verify-email",
	"auth",
	"token=",
	"code=",
	"otp=",
	"signin",
	"sign-in",
	"signup",
	"sign-up",
	"login",
	"register",
	"reset",
	"callback",
}

var excludedURLFragments = []string{
	"unsubscribe",
	"optout",
	"opt-out",
	"privacy",
	"terms",
	"support",
	"help",
	"twitter.com",
	"x.com",
	"facebook.com",
	"linkedin.com",
	"instagram.com",
}

var excludedAssetExtensions = []string{
	".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".css", ".js", ".woff", ".woff2",
}

func extractLinkRegex(raw string) string {
	unescaped := html.UnescapeString(raw)
	matches := reURL.FindAllString(unescaped, -1)
	if len(matches) == 0 {
		return ""
	}

	bestURL := ""
	bestScore := -1

	for _, u := range matches {
		u = strings.TrimRight(u, ".,;:!?")
		if u == "" {
			continue
		}
		lower := strings.ToLower(u)
		if isExcludedURL(lower) {
			continue
		}
		score := scoreVerifyURL(lower)
		if score > bestScore {
			bestScore = score
			bestURL = u
		}
	}

	// Only return a URL if it matched at least one verification/activation signal.
	if bestScore > 0 {
		return bestURL
	}
	return ""
}

func isExcludedURL(lower string) bool {
	pathPart := lower
	if idx := strings.IndexAny(pathPart, "?#"); idx != -1 {
		pathPart = pathPart[:idx]
	}
	for _, ext := range excludedAssetExtensions {
		if strings.HasSuffix(pathPart, ext) {
			return true
		}
	}
	for _, frag := range excludedURLFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

func scoreVerifyURL(lower string) int {
	score := 0
	for _, kw := range verifyURLKeywords {
		if strings.Contains(lower, kw) {
			score++
		}
	}
	return score
}
