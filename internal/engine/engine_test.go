package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"eucli-fetch/internal/cooldown"
	"eucli-fetch/internal/datadir"
	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/registry"
)

type stubProvider struct {
	manifest protocol.Manifest
	keys     []string
	baseURL  string
	extra    map[string]any
	fn       func(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error)
}

func (s *stubProvider) Manifest() protocol.Manifest { return s.manifest }
func (s *stubProvider) Keys() []string              { return s.keys }
func (s *stubProvider) BaseURL() string             { return s.baseURL }
func (s *stubProvider) ExtraConfig() map[string]any { return s.extra }
func (s *stubProvider) Execute(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
	return s.fn(ctx, req)
}

func TestRunner_KeyRotationCooldownAndChainFailover(t *testing.T) {
	dir := datadir.Resolved{Path: t.TempDir(), Source: datadir.SourceFlag, IsOverride: true}
	cd := cooldown.NewWithClock(dir, func() time.Time { return time.Date(2026, 12, 28, 4, 0, 0, 0, time.UTC) })

	p1Calls := 0
	p1 := &stubProvider{
		manifest: protocol.Manifest{
			ProtocolVersion: protocol.VersionV1,
			ID:              "alpha",
			Name:            "Alpha",
			Version:         "1.0.0",
			Kind:            protocol.KindDeclarative,
			Capabilities:    []string{protocol.CapFetch},
			Modes:           []string{"markdown"},
			Auth:            protocol.AuthSpec{Required: true},
			Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
		},
		keys: []string{"secret-key-alpha-1", "secret-key-alpha-2"},
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			p1Calls++
			return protocol.ExecuteResult{}, &protocol.ProviderError{
				Category: protocol.ErrCatRateLimit,
				Message:  "429 exceeded for " + req.APIKey,
			}
		},
	}

	p2 := &stubProvider{
		manifest: protocol.Manifest{
			ProtocolVersion: protocol.VersionV1,
			ID:              "beta",
			Name:            "Beta",
			Version:         "1.0.0",
			Kind:            protocol.KindDeclarative,
			Capabilities:    []string{protocol.CapFetch},
			Modes:           []string{"markdown"},
			Auth:            protocol.AuthSpec{Required: true},
			Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
		},
		keys: []string{"secret-key-beta-1"},
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			return protocol.ExecuteResult{
				Document: &protocol.FetchDocument{
					URL:     req.URL,
					Title:   "Recovered Page",
					Content: "# Recovered\n\nValid clean content.",
				},
			}, nil
		},
	}

	red := redact.New("secret-key-alpha-1", "secret-key-alpha-2", "secret-key-beta-1")
	r := NewRunner([]Provider{p1, p2}, cd, red)
	resp := r.Run(context.Background(), RunRequest{
		URLs:   []string{"https://example.com/article"},
		Mode:   registry.ModeMarkdown,
		Format: registry.FormatMarkdown,
	})

	if resp.Status != StatusOK {
		t.Fatalf("expected StatusOK after failover, got %s (warnings=%v)", resp.Status, resp.Warnings)
	}
	if p1Calls != 2 {
		t.Fatalf("expected p1 to rotate through both keys, got %d calls", p1Calls)
	}
	if len(resp.Documents) != 1 || resp.Documents[0].Provider != "beta" {
		t.Fatalf("expected document from beta, got %#v", resp.Documents)
	}
	for _, a := range resp.Attempts {
		if strings.Contains(a.Error, "secret-key-alpha") {
			t.Fatalf("secret leaked in attempt error: %q", a.Error)
		}
	}
	cooling, _, err := cd.IsCooling("alpha", true)
	if err != nil || !cooling {
		t.Fatalf("expected alpha:keyed to enter cooldown after all keys rate-limited, cooling=%v err=%v", cooling, err)
	}
}

func TestRunner_RejectsGarbledResponseAndFailsOver(t *testing.T) {
	p1 := &stubProvider{
		manifest: protocol.Manifest{
			ProtocolVersion: protocol.VersionV1,
			ID:              "garbled",
			Name:            "Garbled",
			Version:         "1.0.0",
			Kind:            protocol.KindDeclarative,
			Capabilities:    []string{protocol.CapFetch},
			Modes:           []string{"markdown"},
			Auth:            protocol.AuthSpec{AllowAnonymous: true},
			Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
		},
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			return protocol.ExecuteResult{
				Document: &protocol.FetchDocument{URL: req.URL, Content: "broken\x00binary"},
			}, nil
		},
	}
	p2 := &stubProvider{
		manifest: protocol.Manifest{
			ProtocolVersion: protocol.VersionV1,
			ID:              "clean",
			Name:            "Clean",
			Version:         "1.0.0",
			Kind:            protocol.KindDeclarative,
			Capabilities:    []string{protocol.CapFetch},
			Modes:           []string{"markdown"},
			Auth:            protocol.AuthSpec{AllowAnonymous: true},
			Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
		},
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			return protocol.ExecuteResult{
				Document: &protocol.FetchDocument{URL: req.URL, Title: "Clean", Content: "# Clean Markdown"},
			}, nil
		},
	}

	r := NewRunner([]Provider{p1, p2}, nil, nil)
	resp := r.Run(context.Background(), RunRequest{URLs: []string{"https://example.com"}})
	if resp.Status != StatusOK || len(resp.Documents) != 1 || resp.Documents[0].Provider != "clean" {
		t.Fatalf("expected garbled provider to fail over to clean provider, got %#v", resp)
	}
}

func TestRunner_NativeBatchWithFallbackForFailedURLs(t *testing.T) {
	batchCalls := 0
	pBatch := &stubProvider{
		manifest: protocol.Manifest{
			ProtocolVersion: protocol.VersionV1,
			ID:              "tavily",
			Name:            "Tavily",
			Version:         "1.0.0",
			Kind:            protocol.KindDeclarative,
			Capabilities:    []string{protocol.CapFetch, protocol.CapBatch},
			Modes:           []string{"markdown", "batch"},
			Auth:            protocol.AuthSpec{Required: true},
			Limits:          protocol.LimitsSpec{MaxBatchURLs: 20},
		},
		keys: []string{"tvly-k1"},
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			batchCalls++
			return protocol.ExecuteResult{
				Documents: []protocol.FetchDocument{{URL: "https://a.example.com", Title: "A", Content: "# Page A"}},
				Failed:    []protocol.FailedURL{{URL: "https://b.example.com", Error: "blocked"}},
			}, nil
		},
	}
	pFallback := &stubProvider{
		manifest: protocol.Manifest{
			ProtocolVersion: protocol.VersionV1,
			ID:              "firecrawl",
			Name:            "Firecrawl",
			Version:         "1.0.0",
			Kind:            protocol.KindDeclarative,
			Capabilities:    []string{protocol.CapFetch},
			Modes:           []string{"markdown"},
			Auth:            protocol.AuthSpec{Required: true},
			Limits:          protocol.LimitsSpec{MaxBatchURLs: 1},
		},
		keys: []string{"fc-k1"},
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			return protocol.ExecuteResult{
				Document: &protocol.FetchDocument{URL: req.URL, Title: "B", Content: "# Page B recovered"},
			}, nil
		},
	}

	r := NewRunner([]Provider{pBatch, pFallback}, nil, nil)
	resp := r.Run(context.Background(), RunRequest{
		URLs: []string{"https://a.example.com", "https://b.example.com"},
		Mode: registry.ModeAuto,
	})
	if batchCalls != 1 {
		t.Fatalf("expected 1 native batch call, got %d", batchCalls)
	}
	if resp.Status != StatusOK || len(resp.Documents) != 2 || len(resp.Failed) != 0 {
		t.Fatalf("expected both URLs recovered via batch + fallback, got status=%s docs=%d failed=%#v",
			resp.Status, len(resp.Documents), resp.Failed)
	}
}
