package pluginexec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eucli-fetch/internal/protocol"
)

func TestDeclarative_SingleJSONAndPipeFallbackTemplate(t *testing.T) {
	var seenPath, seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":"# Cloudflare Rendered\n\nClean body"}`))
	}))
	defer srv.Close()

	m := protocol.Manifest{
		ProtocolVersion: protocol.VersionV1,
		ID:              "cloudflare",
		Name:            "Cloudflare Browser Rendering",
		Version:         "1.0.0",
		Kind:            protocol.KindDeclarative,
		Capabilities:    []string{protocol.CapFetch},
		Modes:           []string{"markdown", "render"},
		Auth:            protocol.AuthSpec{Required: true},
		Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
	}
	spec := protocol.DeclarativeSpec{
		BaseURL: srv.URL,
		Operations: map[string]protocol.HTTPOperation{
			protocol.CapFetch: {
				Method:       "POST",
				Path:         "/client/v4/accounts/{option.account_id|config.accountId}/browser-rendering/markdown",
				AuthHeader:   &protocol.AuthHeaderSpec{Name: "Authorization", Prefix: "Bearer "},
				BodyTemplate: map[string]any{"url": "{url}"},
				Response: protocol.ResponseSpec{
					SuccessField:       "success",
					ExtractContentPath: []string{"result"},
				},
			},
		},
	}

	exec := NewDeclarative(m, spec, srv.Client())
	res, err := exec.Execute(context.Background(), protocol.ExecuteRequest{
		Operation:    protocol.CapFetch,
		URL:          "https://example.com/post",
		APIKey:       "cf-token-xyz",
		PluginConfig: map[string]any{"accountId": "acct-123"},
		TimeoutMs:    5000,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if seenPath != "/client/v4/accounts/acct-123/browser-rendering/markdown" {
		t.Fatalf("unexpected path: %q", seenPath)
	}
	if seenAuth != "Bearer cf-token-xyz" {
		t.Fatalf("unexpected auth header: %q", seenAuth)
	}
	if res.Document == nil || !strings.Contains(res.Document.Content, "Cloudflare Rendered") {
		t.Fatalf("unexpected document: %#v", res.Document)
	}
}

func TestDeclarative_BasicAuthAndBatchWithPartialFailure(t *testing.T) {
	var seenBasic string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenBasic = r.Header.Get("Authorization")
		if r.URL.Path == "/basic" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"url":"https://example.com","markdown":"# From Zyte"}`))
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [{"url":"https://a.example.com","raw_content":"# Page A"}],
			"failed_results": [{"url":"https://b.example.com","error":"403 blocked"}]
		}`))
	}))
	defer srv.Close()

	// 1. Basic auth test (Zyte pattern: key as username, empty password).
	zyteM := protocol.Manifest{
		ProtocolVersion: protocol.VersionV1,
		ID:              "zyte",
		Name:            "Zyte",
		Version:         "1.0.0",
		Kind:            protocol.KindDeclarative,
		Capabilities:    []string{protocol.CapFetch},
		Modes:           []string{"markdown"},
		Auth:            protocol.AuthSpec{Required: true},
		Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
	}
	zyteSpec := protocol.DeclarativeSpec{
		BaseURL: srv.URL,
		Operations: map[string]protocol.HTTPOperation{
			protocol.CapFetch: {
				Method:        "POST",
				Path:          "/basic",
				AuthBasicUser: true,
				BodyTemplate:  map[string]any{"url": "{url}", "markdown": true},
				Response:      protocol.ResponseSpec{ExtractContentPath: []string{"markdown"}},
			},
		},
	}
	res, err := NewDeclarative(zyteM, zyteSpec, srv.Client()).Execute(context.Background(), protocol.ExecuteRequest{
		Operation: protocol.CapFetch,
		URL:       "https://example.com",
		APIKey:    "zyte-secret-key",
		TimeoutMs: 5000,
	})
	if err != nil {
		t.Fatalf("basic auth execute failed: %v", err)
	}
	wantBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("zyte-secret-key:"))
	if seenBasic != wantBasic {
		t.Fatalf("got auth %q, want %q", seenBasic, wantBasic)
	}
	if res.Document == nil || res.Document.Content != "# From Zyte" {
		t.Fatalf("unexpected zyte doc: %#v", res.Document)
	}

	// 2. Native batch with partial failures test (Tavily pattern).
	tavilyM := protocol.Manifest{
		ProtocolVersion: protocol.VersionV1,
		ID:              "tavily",
		Name:            "Tavily",
		Version:         "1.0.0",
		Kind:            protocol.KindDeclarative,
		Capabilities:    []string{protocol.CapFetch, protocol.CapBatch},
		Modes:           []string{"markdown", "batch"},
		Auth:            protocol.AuthSpec{Required: true},
		Limits:          protocol.LimitsSpec{MaxBatchURLs: 20},
	}
	tavilySpec := protocol.DeclarativeSpec{
		BaseURL: srv.URL,
		Operations: map[string]protocol.HTTPOperation{
			protocol.CapFetch: {
				Method:       "POST",
				Path:         "/extract",
				BodyTemplate: map[string]any{"urls": "$urls"},
				Response:     protocol.ResponseSpec{ExtractContentPath: []string{"results.0.raw_content"}},
			},
			protocol.CapBatch: {
				Method:       "POST",
				Path:         "/extract",
				BodyTemplate: map[string]any{"urls": "$urls"},
				Response: protocol.ResponseSpec{
					DocumentsPath: []string{"results"},
					DocFields: protocol.DocumentFieldMapping{
						URL:     []string{"url"},
						Content: []string{"raw_content"},
					},
					FailedPath: []string{"failed_results"},
					FailedFields: protocol.FailedFieldMapping{
						URL:   []string{"url"},
						Error: []string{"error"},
					},
				},
			},
		},
	}
	batchRes, err := NewDeclarative(tavilyM, tavilySpec, srv.Client()).Execute(context.Background(), protocol.ExecuteRequest{
		Operation: protocol.CapBatch,
		URLs:      []string{"https://a.example.com", "https://b.example.com"},
		APIKey:    "tvly-test",
		TimeoutMs: 5000,
	})
	if err != nil {
		t.Fatalf("batch execute failed: %v", err)
	}
	if len(batchRes.Documents) != 1 || batchRes.Documents[0].URL != "https://a.example.com" {
		t.Fatalf("unexpected batch docs: %#v", batchRes.Documents)
	}
	if len(batchRes.Failed) != 1 || batchRes.Failed[0].URL != "https://b.example.com" {
		t.Fatalf("unexpected batch failed list: %#v", batchRes.Failed)
	}
}
