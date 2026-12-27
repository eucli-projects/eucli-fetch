package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"eucli-fetch/internal/cooldown"
	"eucli-fetch/internal/datadir"
	"eucli-fetch/internal/dispatch"
	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/registry"
)

func makeFetchManifest(id string, caps, modes []string) protocol.Manifest {
	return protocol.Manifest{
		ProtocolVersion: protocol.VersionV1,
		ID:              id,
		Name:            id,
		Version:         "1.0.0",
		Kind:            protocol.KindDeclarative,
		Capabilities:    caps,
		Modes:           modes,
		Auth:            protocol.AuthSpec{Required: false, AllowAnonymous: true},
		Limits:          protocol.LimitsSpec{MaxBatchURLs: 5},
	}
}

func TestRunner_RaceReturnsFastestReadableAndCancelsSlow(t *testing.T) {
	dir := datadir.Resolved{Path: t.TempDir(), Source: datadir.SourceFlag, IsOverride: true}
	slowStarted := make(chan struct{})
	slowCanceled := make(chan struct{})

	slow := &stubProvider{
		manifest: makeFetchManifest("alpha-slow", []string{protocol.CapFetch}, []string{"markdown"}),
		fn: func(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			close(slowStarted)
			timer := time.NewTimer(5 * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				close(slowCanceled)
				return protocol.ExecuteResult{}, &protocol.ProviderError{Category: protocol.ErrCatTimeout, Message: "canceled"}
			case <-timer.C:
				return protocol.ExecuteResult{Document: &protocol.FetchDocument{URL: req.URL, Content: "# Slow Content"}}, nil
			}
		},
	}
	fast := &stubProvider{
		manifest: makeFetchManifest("beta-fast", []string{protocol.CapFetch}, []string{"markdown"}),
		fn: func(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			select {
			case <-slowStarted:
			case <-ctx.Done():
				return protocol.ExecuteResult{}, ctx.Err()
			}
			return protocol.ExecuteResult{
				Document: &protocol.FetchDocument{URL: req.URL, Title: "Fast Doc", Content: "# Fast Doc\n\nClean readable markdown content."},
			}, nil
		},
	}

	runner := NewRunner([]Provider{slow, fast}, cooldown.New(dir), redact.New())
	start := time.Now()
	resp := runner.Run(context.Background(), RunRequest{
		URLs:         []string{"https://example.com/race"},
		Mode:         registry.ModeMarkdown,
		Format:       registry.FormatMarkdown,
		Strategy:     registry.StrategyRace,
		Sources:      2,
		Deadline:     3 * time.Second,
		AttemptLimit: 2 * time.Second,
	})
	if resp.Status != StatusOK || len(resp.Documents) != 1 || resp.Documents[0].Provider != "beta-fast" {
		t.Fatalf("expected beta-fast winner, got %+v", resp)
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("race took too long: %v", time.Since(start))
	}
	cancelTimer := time.NewTimer(1 * time.Second)
	defer cancelTimer.Stop()
	select {
	case <-slowCanceled:
	case <-cancelTimer.C:
		t.Fatalf("expected slow sibling context to be canceled after fast winner")
	}
}

func TestRunner_RaceIgnoresGarbledAndWaitsForReadableSibling(t *testing.T) {
	dir := datadir.Resolved{Path: t.TempDir(), Source: datadir.SourceFlag, IsOverride: true}

	garbled := &stubProvider{
		manifest: makeFetchManifest("alpha-garbled", []string{protocol.CapFetch}, []string{"markdown"}),
		fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			return protocol.ExecuteResult{
				Document: &protocol.FetchDocument{URL: req.URL, Content: "\uFFFD\uFFFD\uFFFD\uFFFD\uFFFD\uFFFD\uFFFD\uFFFD"},
			}, nil
		},
	}
	clean := &stubProvider{
		manifest: makeFetchManifest("beta-clean", []string{protocol.CapFetch}, []string{"markdown"}),
		fn: func(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
			timer := time.NewTimer(60 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return protocol.ExecuteResult{}, ctx.Err()
			case <-timer.C:
				return protocol.ExecuteResult{
					Document: &protocol.FetchDocument{URL: req.URL, Title: "Clean", Content: "# Clean\n\nReadable body from beta."},
				}, nil
			}
		},
	}

	runner := NewRunner([]Provider{garbled, clean}, cooldown.New(dir), redact.New())
	resp := runner.Run(context.Background(), RunRequest{
		URLs:         []string{"https://example.com/clean"},
		Mode:         registry.ModeMarkdown,
		Format:       registry.FormatMarkdown,
		Strategy:     registry.StrategyRace,
		Sources:      2,
		Deadline:     3 * time.Second,
		AttemptLimit: 2 * time.Second,
	})
	if resp.Status != StatusOK || len(resp.Documents) != 1 || resp.Documents[0].Provider != "beta-clean" {
		t.Fatalf("expected beta-clean after garbled sibling rejected, got %+v", resp)
	}
}

func TestRunner_RoundRobinRotatesAcrossInvocationsAndFailsOver(t *testing.T) {
	dir := datadir.Resolved{Path: t.TempDir(), Source: datadir.SourceFlag, IsOverride: true}
	cursors := dispatch.NewCursorStore(dir)

	var failBeta atomic.Bool
	mk := func(id string) Provider {
		return &stubProvider{
			manifest: makeFetchManifest(id, []string{protocol.CapFetch}, []string{"markdown"}),
			fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
				if id == "beta" && failBeta.Load() {
					return protocol.ExecuteResult{}, &protocol.ProviderError{Category: protocol.ErrCatUpstream, Message: "beta down"}
				}
				return protocol.ExecuteResult{
					Document: &protocol.FetchDocument{URL: req.URL, Title: "from-" + id, Content: "# Body from " + id + "\n\nClean content."},
				}, nil
			},
		}
	}

	runner := NewRunnerWithCursors([]Provider{mk("alpha"), mk("beta"), mk("gamma")}, cooldown.New(dir), cursors, redact.New())
	for i, want := range []string{"alpha", "beta", "gamma", "alpha"} {
		resp := runner.Run(context.Background(), RunRequest{
			URLs:           []string{"https://example.com/rr"},
			Mode:           registry.ModeMarkdown,
			Format:         registry.FormatMarkdown,
			Strategy:       registry.StrategyRoundRobin,
			StrategyPreset: "balanced",
			Deadline:       3 * time.Second,
		})
		if resp.Status != StatusOK || len(resp.Documents) != 1 || resp.Documents[0].Provider != want {
			t.Fatalf("call %d: expected %s, got %+v", i, want, resp)
		}
		if resp.Routing.StrategyPreset != "balanced" {
			t.Fatalf("expected strategyPreset=balanced, got %+v", resp.Routing)
		}
	}

	// Next turn starts at beta -> beta fails -> seamlessly fails over to gamma!
	failBeta.Store(true)
	resp := runner.Run(context.Background(), RunRequest{
		URLs:           []string{"https://example.com/rr-fail"},
		Mode:           registry.ModeMarkdown,
		Format:         registry.FormatMarkdown,
		Strategy:       registry.StrategyRoundRobin,
		StrategyPreset: "balanced",
		Deadline:       3 * time.Second,
	})
	if resp.Status != StatusOK || len(resp.Documents) != 1 || resp.Documents[0].Provider != "gamma" {
		t.Fatalf("expected failover to gamma, got %+v", resp)
	}
}

func TestRunner_CustomPresetOrderAndStrictAllowlist(t *testing.T) {
	dir := datadir.Resolved{Path: t.TempDir(), Source: datadir.SourceFlag, IsOverride: true}
	var called []string
	mk := func(id string, fail bool) Provider {
		return &stubProvider{
			manifest: makeFetchManifest(id, []string{protocol.CapFetch}, []string{"markdown"}),
			fn: func(_ context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
				called = append(called, id)
				if fail {
					return protocol.ExecuteResult{}, &protocol.ProviderError{Category: protocol.ErrCatUpstream, Message: "down"}
				}
				return protocol.ExecuteResult{
					Document: &protocol.FetchDocument{URL: req.URL, Title: "from-" + id, Content: "# Body\n\nValid readable markdown."},
				}, nil
			},
		}
	}

	runner := NewRunner([]Provider{mk("alpha", false), mk("beta", false), mk("gamma", true)}, cooldown.New(dir), redact.New())
	resp := runner.Run(context.Background(), RunRequest{
		URLs:               []string{"https://example.com/order"},
		Mode:               registry.ModeMarkdown,
		Format:             registry.FormatMarkdown,
		Strategy:           registry.StrategyChain,
		StrategyPreset:     "gamma-first",
		PreferredProviders: []string{"gamma"},
		StrictProviders:    false,
		Deadline:           3 * time.Second,
	})
	if resp.Status != StatusOK || len(called) != 2 || called[0] != "gamma" || called[1] != "alpha" {
		t.Fatalf("expected gamma then fallback alpha, got status=%s called=%v", resp.Status, called)
	}

	called = nil
	respStrict := runner.Run(context.Background(), RunRequest{
		URLs:               []string{"https://example.com/strict"},
		Mode:               registry.ModeMarkdown,
		Format:             registry.FormatMarkdown,
		Strategy:           registry.StrategyChain,
		StrategyPreset:     "gamma-only",
		PreferredProviders: []string{"gamma"},
		StrictProviders:    true,
		Deadline:           3 * time.Second,
	})
	if respStrict.Status != StatusUnavailable || len(called) != 1 || called[0] != "gamma" {
		t.Fatalf("strict mode must never call unlisted providers: status=%s called=%v", respStrict.Status, called)
	}
}
