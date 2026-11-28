package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// ImportedEndpoint represents a normalized registration/auth HTTP endpoint extracted from HAR or cURL.
type ImportedEndpoint struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	EntryType        string            `json:"entry_type"`                  // app | h5 | web | api
	AuthMethod       string            `json:"auth_method"`                 // sms | email | password | oauth | unknown
	Role             string            `json:"role"`                        // send_code | register | verify | login | other
	Method           string            `json:"method"`                      // GET | POST | PUT ...
	URL              string            `json:"url"`
	Host             string            `json:"host"`
	Path             string            `json:"path"`
	ContentType      string            `json:"content_type,omitempty"`
	Headers          map[string]string `json:"headers"`
	BodyTemplate     string            `json:"body_template,omitempty"`
	ObservedDefenses []string          `json:"observed_defenses"`
	CaptchaField     string            `json:"captcha_field,omitempty"`
	DeviceHeader     string            `json:"device_header,omitempty"`
	AuthHeader       string            `json:"auth_header,omitempty"`
}

var staticExtensions = []string{
	".js", ".mjs", ".css", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico",
	".webp", ".woff", ".woff2", ".ttf", ".eot", ".map", ".mp4", ".mp3", ".pdf",
}

var authPathKeywords = []string{
	"register", "signup", "sign-up", "sign_up",
	"send-code", "send_code", "sendcode", "send-sms", "sendsms", "sms",
	"verify", "otp", "code", "captcha", "challenge",
	"auth", "login", "signin", "sign-in", "token", "oauth", "email", "account",
}

var authBodyKeys = []string{
	"phone", "mobile", "email", "mail", "code", "otp", "sms_code", "verify_code",
	"captcha", "captcha_token", "turnstile", "recaptcha", "password", "username",
}

var captchaKeywords = []string{
	"captcha", "recaptcha", "hcaptcha", "turnstile", "geetest", "cf_turnstile", "challenge_token", "verify_token",
}

var deviceHeaderNames = []string{
	"x-device-id", "x-device-fingerprint", "x-device-fp", "x-fp", "x-client-fp",
	"x-install-id", "x-app-device", "device-id",
}

var authHeaderNames = []string{
	"authorization", "x-auth-token", "x-api-key", "x-access-token", "x-session-token",
}

var csrfHeaderNames = []string{
	"x-csrf-token", "x-xsrf-token", "csrf-token",
}

var signatureHeaderNames = []string{
	"x-signature", "x-sign", "x-req-sign", "x-hmac-signature",
}

func isStaticAsset(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range staticExtensions {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func isLikelyAuthEndpoint(method, rawPath, body string) bool {
	if isStaticAsset(rawPath) {
		return false
	}
	lowerPath := strings.ToLower(rawPath)
	for _, kw := range authPathKeywords {
		if strings.Contains(lowerPath, kw) {
			return true
		}
	}
	if strings.EqualFold(method, "POST") || strings.EqualFold(method, "PUT") {
		lowerBody := strings.ToLower(body)
		for _, kw := range authBodyKeys {
			if strings.Contains(lowerBody, `"`+kw+`"`) || strings.Contains(lowerBody, kw+"=") {
				return true
			}
		}
	}
	return false
}

func buildImportedEndpoint(method, rawURL string, headers map[string]string, body, contentType string) (ImportedEndpoint, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ImportedEndpoint{}, err
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		if strings.TrimSpace(body) != "" {
			method = "POST"
		} else {
			method = "GET"
		}
	}

	cleanHeaders := make(map[string]string, len(headers))
	for k, v := range headers {
		k = strings.TrimSpace(k)
		if k == "" || strings.HasPrefix(k, ":") {
			continue
		}
		if contentType == "" && strings.EqualFold(k, "content-type") {
			contentType = strings.TrimSpace(v)
		}
		cleanHeaders[k] = strings.TrimSpace(v)
	}

	path := u.Path
	if path == "" {
		path = "/"
	}

	ep := ImportedEndpoint{
		ID:           deterministicID("ep", method+"|"+strings.ToLower(u.Host)+"|"+path),
		Name:         method + " " + path,
		Method:       method,
		URL:          u.String(),
		Host:         u.Host,
		Path:         path,
		ContentType:  contentType,
		Headers:      cleanHeaders,
		BodyTemplate: strings.TrimSpace(body),
	}

	ep.EntryType = inferEntryType(path, cleanHeaders)
	ep.Role = inferRole(path, body)
	ep.AuthMethod = inferAuthMethod(path, body, cleanHeaders)
	ep.ObservedDefenses, ep.CaptchaField, ep.DeviceHeader, ep.AuthHeader = inferDefenses(cleanHeaders, body)
	return ep, nil
}

func inferEntryType(path string, headers map[string]string) string {
	lowerPath := strings.ToLower(path)
	switch {
	case strings.Contains(lowerPath, "/h5/") || strings.Contains(lowerPath, "/m/") || strings.Contains(lowerPath, "/mobile/"):
		return "h5"
	case strings.Contains(lowerPath, "/app/") || strings.Contains(lowerPath, "/ios/") || strings.Contains(lowerPath, "/android/"):
		return "app"
	case strings.Contains(lowerPath, "/web/") || strings.Contains(lowerPath, "/pc/"):
		return "web"
	}

	for k, v := range headers {
		lk := strings.ToLower(k)
		lv := strings.ToLower(v)
		if lk == "x-app-version" || lk == "x-app-id" || lk == "x-device-id" || lk == "x-platform" && (strings.Contains(lv, "ios") || strings.Contains(lv, "android") || strings.Contains(lv, "app")) {
			return "app"
		}
		if lk == "user-agent" {
			if strings.Contains(lv, "iphone") || strings.Contains(lv, "android") || strings.Contains(lv, "mobile") {
				return "h5"
			}
		}
	}
	if strings.Contains(lowerPath, "/api/") {
		return "web"
	}
	return "web"
}

func inferRole(path, body string) string {
	lowerPath := strings.ToLower(path)
	switch {
	case strings.Contains(lowerPath, "send-code") || strings.Contains(lowerPath, "send_code") || strings.Contains(lowerPath, "sendcode") || strings.Contains(lowerPath, "send-sms") || strings.Contains(lowerPath, "otp/send"):
		return "send_code"
	case strings.Contains(lowerPath, "register") || strings.Contains(lowerPath, "signup") || strings.Contains(lowerPath, "sign-up") || strings.Contains(lowerPath, "sign_up"):
		return "register"
	case strings.Contains(lowerPath, "verify") || strings.Contains(lowerPath, "confirm") || strings.Contains(lowerPath, "activate"):
		return "verify"
	case strings.Contains(lowerPath, "login") || strings.Contains(lowerPath, "signin") || strings.Contains(lowerPath, "sign-in"):
		return "login"
	}
	lowerBody := strings.ToLower(body)
	if strings.Contains(lowerBody, "otp") || strings.Contains(lowerBody, "verify_code") {
		return "verify"
	}
	return "other"
}

func inferAuthMethod(path, body string, headers map[string]string) string {
	lowerPath := strings.ToLower(path)
	lowerBody := strings.ToLower(body)
	switch {
	case strings.Contains(lowerPath, "oauth") || strings.Contains(lowerPath, "sso") || strings.Contains(lowerPath, "oidc"):
		return "oauth"
	case strings.Contains(lowerPath, "email") || strings.Contains(lowerPath, "mail") || strings.Contains(lowerBody, `"email"`) || strings.Contains(lowerBody, "email="):
		return "email"
	case strings.Contains(lowerPath, "sms") || strings.Contains(lowerPath, "phone") || strings.Contains(lowerPath, "mobile") || strings.Contains(lowerBody, `"phone"`) || strings.Contains(lowerBody, `"mobile"`) || strings.Contains(lowerBody, "phone="):
		return "sms"
	case strings.Contains(lowerBody, `"password"`) || strings.Contains(lowerBody, "password="):
		return "password"
	}
	for k := range headers {
		if strings.EqualFold(k, "authorization") {
			return "oauth"
		}
	}
	return "unknown"
}

func inferDefenses(headers map[string]string, body string) (defenses []string, captchaField, deviceHeader, authHeader string) {
	seen := make(map[string]struct{})
	add := func(d string) {
		if _, ok := seen[d]; !ok {
			seen[d] = struct{}{}
			defenses = append(defenses, d)
		}
	}

	// Inspect headers in deterministic order.
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	for _, k := range keys {
		lk := strings.ToLower(k)
		if slices.Contains(deviceHeaderNames, lk) {
			if deviceHeader == "" {
				deviceHeader = k
			}
			add("device_fingerprint")
		}
		if slices.Contains(authHeaderNames, lk) {
			if authHeader == "" {
				authHeader = k
			}
			add("auth_header")
		}
		if slices.Contains(csrfHeaderNames, lk) {
			add("csrf_token")
		}
		if slices.Contains(signatureHeaderNames, lk) {
			add("request_signature")
		}
		for _, ck := range captchaKeywords {
			if strings.Contains(lk, ck) {
				if captchaField == "" {
					captchaField = k
				}
				add("captcha")
				break
			}
		}
	}

	// Inspect JSON or form body for captcha fields.
	trimmed := strings.TrimSpace(body)
	if trimmed != "" {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			objKeys := make([]string, 0, len(obj))
			for k := range obj {
				objKeys = append(objKeys, k)
			}
			slices.Sort(objKeys)
			for _, k := range objKeys {
				lk := strings.ToLower(k)
				for _, ck := range captchaKeywords {
					if strings.Contains(lk, ck) {
						if captchaField == "" {
							captchaField = k
						}
						add("captcha")
						break
					}
				}
			}
		} else {
			if vals, err := url.ParseQuery(trimmed); err == nil {
				qKeys := make([]string, 0, len(vals))
				for k := range vals {
					qKeys = append(qKeys, k)
				}
				slices.Sort(qKeys)
				for _, k := range qKeys {
					lk := strings.ToLower(k)
					for _, ck := range captchaKeywords {
						if strings.Contains(lk, ck) {
							if captchaField == "" {
								captchaField = k
							}
							add("captcha")
							break
						}
					}
				}
			}
		}
	}

	if defenses == nil {
		defenses = make([]string, 0)
	}
	slices.Sort(defenses)
	return defenses, captchaField, deviceHeader, authHeader
}

func deterministicID(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return prefix + "_" + hex.EncodeToString(sum[:6])
}
