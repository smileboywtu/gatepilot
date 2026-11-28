package importer

import (
	"errors"
	"fmt"
	"strings"
)

// ParseCURL parses a curl command string (-X, -H, -d/--data/--data-raw/--data-binary, URL)
// into a normalized ImportedEndpoint with inferred entry type, auth method, and defense controls.
func ParseCURL(cmd string) (ImportedEndpoint, error) {
	tokens, err := tokenizeShell(cmd)
	if err != nil {
		return ImportedEndpoint{}, fmt.Errorf("tokenize curl command: %w", err)
	}
	if len(tokens) == 0 {
		return ImportedEndpoint{}, errors.New("empty curl command")
	}

	start := 0
	if strings.EqualFold(tokens[0], "curl") {
		start = 1
	}

	var (
		method   string
		rawURL   string
		dataList []string
		headers  = make(map[string]string)
	)

	for i := start; i < len(tokens); i++ {
		tok := tokens[i]
		switch {
		case tok == "-X" || tok == "--request":
			if i+1 >= len(tokens) {
				return ImportedEndpoint{}, errors.New("missing value for -X/--request")
			}
			i++
			method = strings.ToUpper(strings.TrimSpace(tokens[i]))

		case strings.HasPrefix(tok, "-X") && len(tok) > 2:
			method = strings.ToUpper(strings.TrimSpace(tok[2:]))

		case tok == "-H" || tok == "--header":
			if i+1 >= len(tokens) {
				return ImportedEndpoint{}, errors.New("missing value for -H/--header")
			}
			i++
			addHeaderLine(headers, tokens[i])

		case tok == "-d" || tok == "--data" || tok == "--data-raw" || tok == "--data-binary" || tok == "--data-urlencode":
			if i+1 >= len(tokens) {
				return ImportedEndpoint{}, fmt.Errorf("missing value for %s", tok)
			}
			i++
			dataList = append(dataList, tokens[i])

		case strings.HasPrefix(tok, "--data="):
			dataList = append(dataList, strings.TrimPrefix(tok, "--data="))
		case strings.HasPrefix(tok, "--data-raw="):
			dataList = append(dataList, strings.TrimPrefix(tok, "--data-raw="))

		case tok == "-A" || tok == "--user-agent":
			if i+1 < len(tokens) {
				i++
				headers["User-Agent"] = tokens[i]
			}

		case tok == "-b" || tok == "--cookie":
			if i+1 < len(tokens) {
				i++
				headers["Cookie"] = tokens[i]
			}

		case tok == "--url":
			if i+1 >= len(tokens) {
				return ImportedEndpoint{}, errors.New("missing value for --url")
			}
			i++
			rawURL = tokens[i]

		case strings.HasPrefix(tok, "http://") || strings.HasPrefix(tok, "https://"):
			if rawURL == "" {
				rawURL = tok
			}

		case strings.HasPrefix(tok, "-"):
			// Skip common boolean flags (e.g. -s, -S, -k, -i, --compressed) and value flags like -m/--max-time.
			if takesArg(tok) && i+1 < len(tokens) {
				i++
			}

		default:
			if rawURL == "" && (strings.Contains(tok, "://") || strings.Contains(tok, ".")) {
				rawURL = tok
			}
		}
	}

	if rawURL == "" {
		return ImportedEndpoint{}, errors.New("no URL found in curl command")
	}

	body := strings.Join(dataList, "&")
	if method == "" {
		if body != "" {
			method = "POST"
		} else {
			method = "GET"
		}
	}

	return buildImportedEndpoint(method, rawURL, headers, body, "")
}

func addHeaderLine(headers map[string]string, line string) {
	idx := strings.IndexByte(line, ':')
	if idx <= 0 {
		return
	}
	k := strings.TrimSpace(line[:idx])
	v := strings.TrimSpace(line[idx+1:])
	if k != "" {
		headers[k] = v
	}
}

func takesArg(flag string) bool {
	switch flag {
	case "-u", "--user", "-m", "--max-time", "--connect-timeout", "-o", "--output", "-x", "--proxy", "-e", "--referer":
		return true
	default:
		return false
	}
}

// tokenizeShell splits a shell-style command line respecting single quotes, double quotes,
// backslash escapes, and backslash-newline line continuations.
func tokenizeShell(input string) ([]string, error) {
	// Normalize CRLF and remove shell line continuations.
	s := strings.ReplaceAll(input, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\\\n", " ")

	var (
		tokens   []string
		cur      strings.Builder
		inToken  bool
		inSingle bool
		inDouble bool
		escaped  bool
	)

	flush := func() {
		if inToken {
			tokens = append(tokens, cur.String())
			cur.Reset()
			inToken = false
		}
	}

	for i := 0; i < len(s); i++ {
		ch := s[i]

		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}

		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
				inToken = true
			}
			continue
		}

		if inDouble {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			} else {
				cur.WriteByte(ch)
				inToken = true
			}
			continue
		}

		switch ch {
		case '\\':
			escaped = true
			inToken = true
		case '\'':
			inSingle = true
			inToken = true
		case '"':
			inDouble = true
			inToken = true
		case ' ', '\t', '\n':
			flush()
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}

	if inSingle || inDouble {
		return nil, errors.New("unterminated quote in curl command")
	}
	flush()
	return tokens, nil
}
