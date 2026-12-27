package engine

import (
	"context"
	"time"

	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/registry"
)

const (
	StatusOK          = "ok"
	StatusPartial     = "partial"
	StatusUnavailable = "unavailable"

	defaultConcurrency = 4
)

// Provider is the minimal runtime contract for one installed, enabled fetch provider plugin.
type Provider interface {
	Manifest() protocol.Manifest
	Keys() []string
	BaseURL() string
	ExtraConfig() map[string]any
	Execute(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error)
}

// RunRequest carries all normalized inputs for a single or multi-URL fetch run.
type RunRequest struct {
	URLs               []string
	Mode               registry.Mode
	Format             registry.ContentFormat
	Strategy           registry.DispatchStrategy
	StrategyPreset     string
	PinnedProviders    []string
	PreferredProviders []string
	StrictProviders    bool
	Sources            int
	Objective          string
	Selector           string
	MaxChars           int
	Concurrency        int
	AttemptLimit       time.Duration
	Deadline           time.Duration
	AllowPrivate       bool
	Options            map[string]any
}

// RoutingInfo captures deterministic mode routing metadata.
type RoutingInfo struct {
	RequestedMode     registry.Mode             `json:"requestedMode"`
	ResolvedMode      registry.Mode             `json:"resolvedMode"`
	Reason            string                    `json:"reason"`
	Format            registry.ContentFormat    `json:"format"`
	Strategy          registry.DispatchStrategy `json:"strategy"`
	StrategyPreset    string                    `json:"strategyPreset,omitempty"`
	PinnedProviders   []string                  `json:"pinnedProviders,omitempty"`
	ResolvedProviders []string                  `json:"resolvedProviders,omitempty"`
}

// AttemptRecord records one transparent provider attempt (secrets strictly redacted).
type AttemptRecord struct {
	Provider       string   `json:"provider"`
	Operation      string   `json:"operation"`
	URL            string   `json:"url,omitempty"`
	KeyIndex       *int     `json:"keyIndex,omitempty"`
	Keyed          bool     `json:"keyed"`
	Transport      string   `json:"transport"`
	OK             bool     `json:"ok"`
	DocumentsCount int      `json:"documentsCount,omitempty"`
	ErrorCategory  string   `json:"errorCategory,omitempty"`
	Error          string   `json:"error,omitempty"`
	DurationMs     int64    `json:"durationMs"`
	CostUSD        *float64 `json:"costUsd,omitempty"`
	Credits        *float64 `json:"credits,omitempty"`
}

// RunResponse is the canonical structured output of a fetch run.
type RunResponse struct {
	Status           string                   `json:"status"`
	UntrustedContent bool                     `json:"untrustedContent"`
	Routing          RoutingInfo              `json:"routing"`
	Documents        []protocol.FetchDocument `json:"documents"`
	Failed           []protocol.FailedURL     `json:"failed,omitempty"`
	Attempts         []AttemptRecord          `json:"attempts"`
	Warnings         []string                 `json:"warnings,omitempty"`
	TotalCost        float64                  `json:"totalCostUsd,omitempty"`
	DurationMs       int64                    `json:"durationMs"`
}
