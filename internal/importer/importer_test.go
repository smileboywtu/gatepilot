package importer

import (
	"slices"
	"testing"

	"github.com/smileboywtu/gatepilot/internal/graph"
)

func TestParseHARFiltersAndExtractsDefenses(t *testing.T) {
	sampleHAR := `{
	  "log": {
	    "version": "1.2",
	    "entries": [
	      {
	        "request": {
	          "method": "GET",
	          "url": "https://demo.example.com/static/app.js",
	          "headers": [{"name": "Accept", "value": "*/*"}]
	        }
	      },
	      {
	        "request": {
	          "method": "GET",
	          "url": "https://demo.example.com/healthz",
	          "headers": []
	        }
	      },
	      {
	        "request": {
	          "method": "POST",
	          "url": "https://demo.example.com/api/app/send-code",
	          "headers": [
	            {"name": "Content-Type", "value": "application/json"},
	            {"name": "X-Device-Id", "value": "dev-abc-123"},
	            {"name": "Authorization", "value": "Bearer anon-token"}
	          ],
	          "postData": {
	            "mimeType": "application/json",
	            "text": "{\"phone\":\"13800138000\",\"captcha_token\":\"tok_123\"}"
	          }
	        }
	      },
	      {
	        "request": {
	          "method": "POST",
	          "url": "https://demo.example.com/api/app/send-code",
	          "headers": [
	            {"name": "Content-Type", "value": "application/json"}
	          ],
	          "postData": {
	            "mimeType": "application/json",
	            "text": "{\"phone\":\"13800138001\"}"
	          }
	        }
	      },
	      {
	        "request": {
	          "method": "POST",
	          "url": "https://demo.example.com/h5/register/email",
	          "headers": [
	            {"name": "Content-Type", "value": "application/json"},
	            {"name": "User-Agent", "value": "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)"}
	          ],
	          "postData": {
	            "mimeType": "application/json",
	            "text": "{\"email\":\"user@example.com\",\"code\":\"123456\"}"
	          }
	        }
	      }
	    ]
	  }
	}`

	eps, err := ParseHAR([]byte(sampleHAR))
	if err != nil {
		t.Fatalf("ParseHAR failed: %v", err)
	}
	if len(eps) != 2 {
		t.Fatalf("expected 2 deduplicated auth endpoints, got %d: %+v", len(eps), eps)
	}

	ep1 := eps[0]
	if ep1.EntryType != "app" || ep1.AuthMethod != "sms" || ep1.Role != "send_code" {
		t.Fatalf("unexpected ep1 inference: %+v", ep1)
	}
	if ep1.CaptchaField != "captcha_token" || ep1.DeviceHeader != "X-Device-Id" || ep1.AuthHeader != "Authorization" {
		t.Fatalf("unexpected ep1 defense fields: captcha=%q device=%q auth=%q", ep1.CaptchaField, ep1.DeviceHeader, ep1.AuthHeader)
	}
	for _, want := range []string{"auth_header", "captcha", "device_fingerprint"} {
		if !slices.Contains(ep1.ObservedDefenses, want) {
			t.Fatalf("expected ep1 defenses to contain %q, got %v", want, ep1.ObservedDefenses)
		}
	}

	ep2 := eps[1]
	if ep2.EntryType != "h5" || ep2.AuthMethod != "email" || ep2.Role != "register" {
		t.Fatalf("unexpected ep2 inference: %+v", ep2)
	}
	if len(ep2.ObservedDefenses) != 0 {
		t.Fatalf("expected ep2 to have 0 observed defenses, got %v", ep2.ObservedDefenses)
	}
}

func TestParseHARInvalidInputs(t *testing.T) {
	if _, err := ParseHAR(nil); err == nil {
		t.Fatal("expected error on empty HAR")
	}
	if _, err := ParseHAR([]byte(`not json`)); err == nil {
		t.Fatal("expected error on invalid JSON")
	}
}

func TestParseCURL(t *testing.T) {
	cmd := `curl -X POST 'https://lab.example.com/h5/auth/send-code' \
	  -H 'Content-Type: application/json' \
	  -H 'X-Device-Fingerprint: fp_999' \
	  -H 'X-CSRF-Token: csrf_abc' \
	  --data-raw '{"phone":"13900001111","turnstile_token":"cf_tok"}'`

	ep, err := ParseCURL(cmd)
	if err != nil {
		t.Fatalf("ParseCURL failed: %v", err)
	}
	if ep.Method != "POST" || ep.Host != "lab.example.com" || ep.Path != "/h5/auth/send-code" {
		t.Fatalf("unexpected parsed endpoint: %+v", ep)
	}
	if ep.EntryType != "h5" || ep.AuthMethod != "sms" || ep.Role != "send_code" {
		t.Fatalf("unexpected inferred metadata: %+v", ep)
	}
	if ep.CaptchaField != "turnstile_token" || ep.DeviceHeader != "X-Device-Fingerprint" {
		t.Fatalf("unexpected defense extraction: captcha=%q device=%q", ep.CaptchaField, ep.DeviceHeader)
	}
	if !slices.Contains(ep.ObservedDefenses, "csrf_token") {
		t.Fatalf("expected csrf_token in defenses: %v", ep.ObservedDefenses)
	}

	// Default POST when -d is provided without -X
	epImplicit, err := ParseCURL(`curl https://lab.example.com/api/email/verify -d '{"email":"a@b.com","code":"999999"}'`)
	if err != nil {
		t.Fatalf("ParseCURL implicit POST failed: %v", err)
	}
	if epImplicit.Method != "POST" || epImplicit.AuthMethod != "email" || epImplicit.Role != "verify" {
		t.Fatalf("unexpected implicit POST endpoint: %+v", epImplicit)
	}

	if _, err := ParseCURL(`curl -H "Accept: */*"`); err == nil {
		t.Fatal("expected error when URL is missing")
	}
	if _, err := ParseCURL(`curl 'https://unterminated.example.com`); err == nil {
		t.Fatal("expected error on unterminated quote")
	}
}

func TestBuildAssetGraph(t *testing.T) {
	ep1, err := ParseCURL(`curl -X POST https://lab.example.com/app/send-code -H 'X-Device-Id: d1' -d '{"phone":"13800000000","captcha":"ok"}'`)
	if err != nil {
		t.Fatalf("ParseCURL ep1: %v", err)
	}
	ep2, err := ParseCURL(`curl -X POST https://lab.example.com/h5/register -d '{"email":"test@example.com","password":"pw"}'`)
	if err != nil {
		t.Fatalf("ParseCURL ep2: %v", err)
	}

	ag := BuildAssetGraph("proj_demo", []ImportedEndpoint{ep1, ep2})
	if ag.ProjectID != "proj_demo" {
		t.Fatalf("unexpected project_id: %s", ag.ProjectID)
	}

	counts := map[string]int{}
	for _, n := range ag.Nodes {
		counts[n.NodeType]++
	}
	if counts[graph.NodeTypeCompany] != 1 {
		t.Fatalf("expected 1 company node, got %d", counts[graph.NodeTypeCompany])
	}
	if counts[graph.NodeTypeDomain] != 1 {
		t.Fatalf("expected 1 domain node, got %d", counts[graph.NodeTypeDomain])
	}
	if counts[graph.NodeTypeURL] != 2 {
		t.Fatalf("expected 2 url nodes, got %d", counts[graph.NodeTypeURL])
	}
	if counts[graph.NodeTypeDefenseControl] != 2 {
		t.Fatalf("expected 2 defense_control nodes (captcha + device_fingerprint), got %d", counts[graph.NodeTypeDefenseControl])
	}

	// Verify edges: 1 owns (company->domain) + 2 exposes (domain->url) + 2 protected_by (url->defense) = 5
	if len(ag.Edges) != 5 {
		t.Fatalf("expected 5 edges, got %d: %+v", len(ag.Edges), ag.Edges)
	}
}
