package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"eucli-fetch/internal/cooldown"
	"eucli-fetch/internal/dispatch"
	"eucli-fetch/internal/pluginexec"
	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/quality"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/registry"
)

// Runner orchestrates multi-provider web fetching with native batching, race, round-robin, failover, key rotation, and cooldowns.
type Runner struct {
	providers []Provider
	cooldowns *cooldown.Store
	cursors   *dispatch.CursorStore
	redactor  *redact.Redactor
}

// NewRunner constructs a fetch Runner without persistent round-robin cursors.
func NewRunner(providers []Provider, cd *cooldown.Store, redactor *redact.Redactor) *Runner {
	return NewRunnerWithCursors(providers, cd, nil, redactor)
}

// NewRunnerWithCursors constructs a fetch Runner with an optional persistent round-robin cursor store.
func NewRunnerWithCursors(providers []Provider, cd *cooldown.Store, cursors *dispatch.CursorStore, redactor *redact.Redactor) *Runner {
	if redactor == nil {
		redactor = redact.New()
	}
	return &Runner{
		providers: providers,
		cooldowns: cd,
		cursors:   cursors,
		redactor:  redactor,
	}
}

// Run executes a single or multi-URL fetch request across installed third-party provider plugins.
func (r *Runner) Run(ctx context.Context, req RunRequest) RunResponse {
	started := time.Now()
	format := req.Format
	if format == "" {
		format = registry.FormatMarkdown
	}
	decision := registry.Route(req.Mode, req.URLs, format)
	spec, _ := registry.Lookup(decision.ResolvedMode)

	strategy := req.Strategy
	if strategy == "" {
		strategy = spec.DefaultStrategy
	}

	resp := RunResponse{
		Status:           StatusUnavailable,
		UntrustedContent: true,
		Routing: RoutingInfo{
			RequestedMode:   decision.RequestedMode,
			ResolvedMode:    decision.ResolvedMode,
			Reason:          decision.Reason,
			Format:          format,
			Strategy:        strategy,
			StrategyPreset:  req.StrategyPreset,
			PinnedProviders: req.PinnedProviders,
		},
		Documents: []protocol.FetchDocument{},
		Attempts:  []AttemptRecord{},
		Warnings:  []string{},
	}

	deadline := req.Deadline
	if deadline <= 0 {
		deadline = spec.Deadline
	}
	runCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()

	req.Format = format
	succeededByURL := make(map[string]protocol.FetchDocument, len(req.URLs))
	lastErrByURL := make(map[string]protocol.FailedURL, len(req.URLs))
	triedBatchByURL := make(map[string]map[string]bool, len(req.URLs))
	pending := append([]string(nil), req.URLs...)

	if len(pending) > 1 && strategy != registry.StrategyRace {
		pending = r.runNativeBatchStage(runCtx, req, decision, spec, strategy, pending, succeededByURL, lastErrByURL, triedBatchByURL, &resp)
	}
	if len(pending) > 0 {
		r.runSingleFallbackStage(runCtx, req, decision, spec, strategy, pending, succeededByURL, lastErrByURL, triedBatchByURL, &resp)
	}

	finalizeRunResponse(req.URLs, succeededByURL, lastErrByURL, &resp, started)
	return resp
}

func (r *Runner) runNativeBatchStage(
	ctx context.Context,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	strategy registry.DispatchStrategy,
	pending []string,
	succeeded map[string]protocol.FetchDocument,
	failed map[string]protocol.FailedURL,
	triedBatch map[string]map[string]bool,
	resp *RunResponse,
) []string {
	batchProviders, warnings := r.selectEligible(protocol.CapBatch, decision.ResolvedMode, req.PinnedProviders, false)
	resp.Warnings = append(resp.Warnings, warnings...)
	if len(req.PinnedProviders) == 0 && len(req.PreferredProviders) > 0 {
		var orderWarn []string
		batchProviders, orderWarn = orderEligibleProviders(batchProviders, req.PreferredProviders, req.StrictProviders)
		resp.Warnings = append(resp.Warnings, orderWarn...)
	}
	if strategy == registry.StrategyRoundRobin {
		batchProviders = r.rotateRoundRobin(batchProviders, req.StrategyPreset, decision.ResolvedMode, resp)
	}
	if strategy == registry.StrategySingle {
		if len(req.PinnedProviders) == 0 && len(req.PreferredProviders) > 0 && len(batchProviders) > 0 {
			if batchProviders[0].Manifest().ID != strings.ToLower(strings.TrimSpace(req.PreferredProviders[0])) {
				return pending
			}
		}
		if len(batchProviders) > 1 {
			batchProviders = batchProviders[:1]
		}
	}
	if len(batchProviders) == 0 {
		return pending
	}
	resp.Routing.ResolvedProviders = providerIDs(batchProviders)

	remaining := append([]string(nil), pending...)
	for _, prov := range batchProviders {
		if len(remaining) == 0 || ctx.Err() != nil {
			break
		}
		remaining = r.runBatchForProvider(ctx, prov, req, decision, spec, remaining, succeeded, failed, triedBatch, resp)
	}
	return remaining
}

func (r *Runner) runBatchForProvider(
	ctx context.Context,
	prov Provider,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	remaining []string,
	succeeded map[string]protocol.FetchDocument,
	failed map[string]protocol.FailedURL,
	triedBatch map[string]map[string]bool,
	resp *RunResponse,
) []string {
	chunkSize := prov.Manifest().Limits.MaxBatchURLs
	if chunkSize <= 0 {
		chunkSize = 10
	}
	nextRemaining := make([]string, 0, len(remaining))
	for start := 0; start < len(remaining); start += chunkSize {
		end := min(start+chunkSize, len(remaining))
		chunk := remaining[start:end]
		leftover := r.runBatchChunk(ctx, prov, req, decision, spec, chunk, succeeded, failed, triedBatch, resp)
		nextRemaining = append(nextRemaining, leftover...)
	}
	return nextRemaining
}

func (r *Runner) runBatchChunk(
	ctx context.Context,
	prov Provider,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	chunk []string,
	succeeded map[string]protocol.FetchDocument,
	failed map[string]protocol.FailedURL,
	triedBatch map[string]map[string]bool,
	resp *RunResponse,
) []string {
	provID := prov.Manifest().ID
	for _, u := range chunk {
		if triedBatch[u] == nil {
			triedBatch[u] = map[string]bool{}
		}
		triedBatch[u][provID] = true
	}

	res, attempts, ok := r.callProviderWithRotation(ctx, prov, req, decision, spec, protocol.CapBatch, "", chunk)
	resp.Attempts = append(resp.Attempts, attempts...)
	accumulateCosts(resp, attempts)
	if !ok {
		return chunk
	}

	chunkDone := make(map[string]bool, len(chunk))
	for _, doc := range res.Documents {
		if err := quality.CheckReadable(doc.Content); err != nil {
			if doc.URL != "" {
				failed[doc.URL] = protocol.FailedURL{URL: doc.URL, Provider: provID, Error: err.Error()}
			}
			continue
		}
		applyDocBudget(&doc, req.MaxChars)
		doc.Provider = provID
		if doc.URL != "" {
			succeeded[doc.URL] = doc
			chunkDone[doc.URL] = true
		}
	}
	for _, f := range res.Failed {
		if f.URL != "" {
			failed[f.URL] = protocol.FailedURL{URL: f.URL, Provider: provID, Error: r.redactor.Text(f.Error)}
		}
	}

	var leftover []string
	for _, u := range chunk {
		if !chunkDone[u] {
			leftover = append(leftover, u)
		}
	}
	return leftover
}

func (r *Runner) runSingleFallbackStage(
	ctx context.Context,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	strategy registry.DispatchStrategy,
	pending []string,
	succeeded map[string]protocol.FetchDocument,
	failed map[string]protocol.FailedURL,
	triedBatch map[string]map[string]bool,
	resp *RunResponse,
) {
	fallbackMode := decision.ResolvedMode
	if fallbackMode == registry.ModeBatch {
		fallbackMode = formatToSingleMode(req.Format)
	}
	fetchProviders, warnings := r.selectEligible(protocol.CapFetch, fallbackMode, req.PinnedProviders, true)
	resp.Warnings = append(resp.Warnings, warnings...)
	if len(req.PinnedProviders) == 0 && len(req.PreferredProviders) > 0 {
		var orderWarn []string
		fetchProviders, orderWarn = orderEligibleProviders(fetchProviders, req.PreferredProviders, req.StrictProviders)
		resp.Warnings = append(resp.Warnings, orderWarn...)
	}
	if strategy == registry.StrategyRoundRobin {
		fetchProviders = r.rotateRoundRobin(fetchProviders, req.StrategyPreset, fallbackMode, resp)
	}
	if strategy == registry.StrategySingle && len(fetchProviders) > 1 {
		fetchProviders = fetchProviders[:1]
	}
	if len(fetchProviders) == 0 {
		if len(succeeded) == 0 {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("当前没有可用于模式 %q 的已安装供应商插件（请先运行 efetch plugin install 或检查密钥、冷却与策略白名单）", decision.ResolvedMode))
		}
		for _, u := range pending {
			if _, exists := failed[u]; !exists {
				failed[u] = protocol.FailedURL{URL: u, Error: "无可用抓取供应商插件"}
			}
		}
		return
	}
	if len(resp.Routing.ResolvedProviders) == 0 {
		resp.Routing.ResolvedProviders = providerIDs(fetchProviders)
	}
	r.runSingleURLs(ctx, req, decision, spec, strategy, fetchProviders, pending, succeeded, failed, triedBatch, resp)
}

type singleOutcome struct {
	url      string
	doc      *protocol.FetchDocument
	fail     *protocol.FailedURL
	attempts []AttemptRecord
}

func (r *Runner) runSingleURLs(
	ctx context.Context,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	strategy registry.DispatchStrategy,
	providers []Provider,
	urls []string,
	succeeded map[string]protocol.FetchDocument,
	failed map[string]protocol.FailedURL,
	triedBatch map[string]map[string]bool,
	resp *RunResponse,
) {
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = defaultConcurrency
	}
	if concurrency > len(urls) {
		concurrency = len(urls)
	}

	sem := make(chan struct{}, concurrency)
	outcomes := make([]singleOutcome, len(urls))
	var wg sync.WaitGroup

	for i, targetURL := range urls {
		wg.Add(1)
		go func(idx int, u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			urlProviders := providers
			if strategy == registry.StrategyRoundRobin && len(providers) > 1 && idx > 0 {
				urlProviders = dispatch.RotateSlice(providers, idx)
			}
			if strategy == registry.StrategyRace {
				outcomes[idx] = r.fetchOneWithRace(ctx, req, decision, spec, urlProviders, u, triedBatch[u])
			} else {
				outcomes[idx] = r.fetchOneWithFailover(ctx, req, decision, spec, urlProviders, u, triedBatch[u])
			}
		}(i, targetURL)
	}
	wg.Wait()

	for _, oc := range outcomes {
		resp.Attempts = append(resp.Attempts, oc.attempts...)
		accumulateCosts(resp, oc.attempts)
		if oc.doc != nil {
			succeeded[oc.url] = *oc.doc
			delete(failed, oc.url)
		} else if oc.fail != nil {
			failed[oc.url] = *oc.fail
		}
	}
}

func (r *Runner) fetchOneWithFailover(
	ctx context.Context,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	providers []Provider,
	targetURL string,
	alreadyTried map[string]bool,
) singleOutcome {
	oc := singleOutcome{url: targetURL}
	lastErr := "全部候选抓取供应商均调用失败"
	lastProv := ""

	for _, prov := range providers {
		if alreadyTried[prov.Manifest().ID] {
			continue
		}
		if ctx.Err() != nil {
			lastErr = "抓取总预算超时"
			break
		}
		res, attempts, ok := r.callProviderWithRotation(ctx, prov, req, decision, spec, protocol.CapFetch, targetURL, []string{targetURL})
		oc.attempts = append(oc.attempts, attempts...)
		if !ok {
			if len(attempts) > 0 && attempts[len(attempts)-1].Error != "" {
				lastErr = attempts[len(attempts)-1].Error
				lastProv = prov.Manifest().ID
			}
			continue
		}
		doc := extractSingleDoc(res, targetURL)
		if doc == nil {
			lastErr = "上游返回空文档"
			lastProv = prov.Manifest().ID
			continue
		}
		if qErr := quality.CheckReadable(doc.Content); qErr != nil {
			markLastAttemptUnreadable(oc.attempts, qErr.Error())
			lastErr = qErr.Error()
			lastProv = prov.Manifest().ID
			continue
		}
		applyDocBudget(doc, req.MaxChars)
		doc.Provider = prov.Manifest().ID
		if doc.URL == "" {
			doc.URL = targetURL
		}
		oc.doc = doc
		return oc
	}
	oc.fail = &protocol.FailedURL{URL: targetURL, Provider: lastProv, Error: lastErr}
	return oc
}

func formatToSingleMode(format registry.ContentFormat) registry.Mode {
	switch format {
	case registry.FormatHTML:
		return registry.ModeHTML
	case registry.FormatText:
		return registry.ModeText
	default:
		return registry.ModeMarkdown
	}
}

func extractSingleDoc(res protocol.ExecuteResult, fallbackURL string) *protocol.FetchDocument {
	if res.Document != nil {
		cp := *res.Document
		if cp.URL == "" {
			cp.URL = fallbackURL
		}
		return &cp
	}
	if len(res.Documents) > 0 {
		cp := res.Documents[0]
		if cp.URL == "" {
			cp.URL = fallbackURL
		}
		return &cp
	}
	return nil
}

func markLastAttemptUnreadable(attempts []AttemptRecord, reason string) {
	if len(attempts) == 0 {
		return
	}
	last := &attempts[len(attempts)-1]
	last.OK = false
	last.DocumentsCount = 0
	last.ErrorCategory = protocol.ErrCatUpstream
	last.Error = reason
}

func (r *Runner) selectEligible(capName string, mode registry.Mode, pinned []string, allowModeFallback bool) ([]Provider, []string) {
	candidates, warnings := r.collectCandidates(capName, mode, pinned, allowModeFallback)
	eligible := make([]Provider, 0, len(candidates))
	for _, p := range candidates {
		m := p.Manifest()
		keys := p.Keys()
		keyed := len(keys) > 0
		if m.Auth.Required && !keyed && !m.Auth.AllowAnonymous {
			warnings = append(warnings, fmt.Sprintf("跳过 %s：缺少 API Key", m.ID))
			continue
		}
		if len(pinned) == 0 && r.cooldowns != nil {
			if cooling, entry, err := r.cooldowns.IsCooling(m.ID, keyed); err == nil && cooling {
				warnings = append(warnings, fmt.Sprintf("跳过 %s：处于冷却期至 %s（原因: %s）", m.ID, entry.Until.Format(time.RFC3339), entry.Reason))
				continue
			}
		}
		eligible = append(eligible, p)
	}
	return eligible, warnings
}

func (r *Runner) collectCandidates(capName string, mode registry.Mode, pinned []string, allowModeFallback bool) ([]Provider, []string) {
	if len(pinned) > 0 {
		return r.selectPinned(capName, pinned)
	}
	var candidates []Provider
	for _, p := range r.providers {
		m := p.Manifest()
		if m.HasCapability(capName) && m.SupportsMode(string(mode)) {
			candidates = append(candidates, p)
		}
	}
	if len(candidates) == 0 && allowModeFallback {
		for _, p := range r.providers {
			if p.Manifest().HasCapability(capName) {
				candidates = append(candidates, p)
			}
		}
	}
	return candidates, nil
}

func (r *Runner) selectPinned(capName string, pinned []string) ([]Provider, []string) {
	byID := make(map[string]Provider, len(r.providers))
	for _, p := range r.providers {
		byID[p.Manifest().ID] = p
	}
	var out []Provider
	var warnings []string
	for _, rawID := range pinned {
		id := strings.ToLower(strings.TrimSpace(rawID))
		p, ok := byID[id]
		if !ok {
			warnings = append(warnings, fmt.Sprintf("指定的供应商插件 %q 未安装或已停用", id))
			continue
		}
		if !p.Manifest().HasCapability(capName) {
			if capName == protocol.CapFetch {
				warnings = append(warnings, fmt.Sprintf("指定的供应商插件 %q 不支持能力 %q", id, capName))
			}
			continue
		}
		out = append(out, p)
	}
	return out, warnings
}

func (r *Runner) callProviderWithRotation(
	ctx context.Context,
	prov Provider,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	op string,
	targetURL string,
	batchURLs []string,
) (protocol.ExecuteResult, []AttemptRecord, bool) {
	m := prov.Manifest()
	keys := prov.Keys()
	keyed := len(keys) > 0
	keySlots := keys
	if len(keySlots) == 0 {
		keySlots = []string{""}
	}

	attemptBudget := req.AttemptLimit
	if attemptBudget <= 0 {
		attemptBudget = spec.AttemptBudget
	}

	var attempts []AttemptRecord
	var lastCooldownErr *protocol.ProviderError

	for idx, key := range keySlots {
		if ctx.Err() != nil {
			break
		}
		started := time.Now()
		execReq := buildExecuteRequest(req, decision, op, targetURL, batchURLs, m, prov.BaseURL(), prov.ExtraConfig(), key, attemptBudget)
		res, err := prov.Execute(ctx, execReq)
		dur := time.Since(started).Milliseconds()

		rec := AttemptRecord{
			Provider:   m.ID,
			Operation:  op,
			URL:        targetURL,
			Keyed:      keyed,
			Transport:  m.Kind,
			DurationMs: dur,
		}
		if len(keys) > 1 {
			kIdx := idx
			rec.KeyIndex = &kIdx
		}
		if err == nil {
			rec.OK = true
			if op == protocol.CapBatch {
				rec.DocumentsCount = len(res.Documents)
			} else if res.Document != nil || len(res.Documents) > 0 {
				rec.DocumentsCount = 1
			}
			rec.CostUSD = res.CostUSD
			rec.Credits = res.Credits
			attempts = append(attempts, rec)
			return res, attempts, true
		}

		pe := pluginexec.AsProviderError(err)
		if pe != nil {
			rec.ErrorCategory = pe.Category
		} else {
			rec.ErrorCategory = protocol.ErrCatUpstream
		}
		rec.Error = r.redactor.Text(err.Error())
		attempts = append(attempts, rec)

		if pe != nil && pe.ShouldCooldown() {
			lastCooldownErr = pe
		}
		if pe == nil || !pe.ShouldRotateKey() || idx+1 >= len(keySlots) {
			break
		}
	}

	if lastCooldownErr != nil && r.cooldowns != nil {
		hint := time.Duration(lastCooldownErr.RetryAfter) * time.Second
		_, _ = r.cooldowns.RecordWithHint(m.ID, keyed, r.redactor.Text(lastCooldownErr.Message), hint)
	}
	return protocol.ExecuteResult{}, attempts, false
}

func buildExecuteRequest(
	req RunRequest,
	decision registry.AutoDecision,
	op string,
	targetURL string,
	batchURLs []string,
	m protocol.Manifest,
	baseURL string,
	extraCfg map[string]any,
	apiKey string,
	budget time.Duration,
) protocol.ExecuteRequest {
	scopedOpts, _ := protocol.ResolveRequestOptions(m, req.Options)
	mergedCfg := mergePluginConfig(m.ConfigDefaults, extraCfg)
	return protocol.ExecuteRequest{
		Operation:    op,
		URL:          targetURL,
		URLs:         batchURLs,
		Mode:         string(decision.ResolvedMode),
		Format:       string(req.Format),
		Objective:    req.Objective,
		Selector:     req.Selector,
		MaxChars:     req.MaxChars,
		TimeoutMs:    budget.Milliseconds(),
		APIKey:       apiKey,
		BaseURL:      baseURL,
		Options:      scopedOpts,
		PluginConfig: mergedCfg,
	}
}

func mergePluginConfig(defaults, overrides map[string]any) map[string]any {
	if len(defaults) == 0 && len(overrides) == 0 {
		return nil
	}
	out := make(map[string]any, len(defaults)+len(overrides))
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

func applyDocBudget(doc *protocol.FetchDocument, maxChars int) {
	if doc == nil || maxChars <= 0 {
		return
	}
	runes := []rune(doc.Content)
	if len(runes) <= maxChars {
		return
	}
	doc.Content = string(runes[:maxChars])
	doc.Truncated = true
}

func accumulateCosts(resp *RunResponse, attempts []AttemptRecord) {
	for _, a := range attempts {
		if a.CostUSD != nil {
			resp.TotalCost += *a.CostUSD
		}
	}
}

func finalizeRunResponse(
	inputURLs []string,
	succeeded map[string]protocol.FetchDocument,
	failed map[string]protocol.FailedURL,
	resp *RunResponse,
	started time.Time,
) {
	for _, u := range inputURLs {
		if doc, ok := succeeded[u]; ok {
			resp.Documents = append(resp.Documents, doc)
			continue
		}
		if f, ok := failed[u]; ok {
			resp.Failed = append(resp.Failed, f)
		} else {
			resp.Failed = append(resp.Failed, protocol.FailedURL{URL: u, Error: "未能从任何供应商提取有效正文"})
		}
	}
	switch {
	case len(resp.Documents) == len(inputURLs) && len(inputURLs) > 0:
		resp.Status = StatusOK
	case len(resp.Documents) > 0:
		resp.Status = StatusPartial
	default:
		resp.Status = StatusUnavailable
	}
	resp.DurationMs = time.Since(started).Milliseconds()
}
