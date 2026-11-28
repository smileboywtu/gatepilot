package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type harArchive struct {
	Log harLog `json:"log"`
}

type harLog struct {
	Version string     `json:"version"`
	Entries []harEntry `json:"entries"`
}

type harEntry struct {
	Request harRequest `json:"request"`
}

type harRequest struct {
	Method   string        `json:"method"`
	URL      string        `json:"url"`
	Headers  []harNameVal  `json:"headers"`
	PostData *harPostData  `json:"postData,omitempty"`
}

type harNameVal struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harPostData struct {
	MimeType string       `json:"mimeType"`
	Text     string       `json:"text"`
	Params   []harNameVal `json:"params,omitempty"`
}

// ParseHAR parses a standard HAR 1.2 JSON payload, filters likely registration/send-code/verify
// HTTP endpoints, and extracts normalized ImportedEndpoint definitions with inferred defense controls.
func ParseHAR(data []byte) ([]ImportedEndpoint, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, errors.New("empty HAR payload")
	}

	var archive harArchive
	if err := json.Unmarshal(data, &archive); err != nil {
		return nil, fmt.Errorf("parse HAR json: %w", err)
	}
	if len(archive.Log.Entries) == 0 {
		return []ImportedEndpoint{}, nil
	}

	seen := make(map[string]struct{})
	out := make([]ImportedEndpoint, 0)

	for _, entry := range archive.Log.Entries {
		req := entry.Request
		rawURL := strings.TrimSpace(req.URL)
		if rawURL == "" {
			continue
		}
		parsedURL, err := url.Parse(rawURL)
		if err != nil || parsedURL.Host == "" {
			continue
		}

		body := ""
		mime := ""
		if req.PostData != nil {
			mime = strings.TrimSpace(req.PostData.MimeType)
			body = req.PostData.Text
			if body == "" && len(req.PostData.Params) > 0 {
				vals := url.Values{}
				for _, p := range req.PostData.Params {
					vals.Add(p.Name, p.Value)
				}
				body = vals.Encode()
			}
		}

		if !isLikelyAuthEndpoint(req.Method, parsedURL.Path, body) {
			continue
		}

		headers := make(map[string]string, len(req.Headers))
		for _, h := range req.Headers {
			name := strings.TrimSpace(h.Name)
			if name == "" || strings.HasPrefix(name, ":") {
				continue
			}
			headers[name] = strings.TrimSpace(h.Value)
		}

		ep, err := buildImportedEndpoint(req.Method, rawURL, headers, body, mime)
		if err != nil {
			continue
		}
		if _, dup := seen[ep.ID]; dup {
			continue
		}
		seen[ep.ID] = struct{}{}
		out = append(out, ep)
	}

	return out, nil
}
