package engine

import (
	"context"
	"fmt"
	"sync"

	"eucli-fetch/internal/dispatch"
	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/quality"
	"eucli-fetch/internal/registry"
)

func orderEligibleProviders(eligible []Provider, preferred []string, strict bool) ([]Provider, []string) {
	if len(preferred) == 0 || len(eligible) == 0 {
		return eligible, nil
	}
	byID := make(map[string]Provider, len(eligible))
	availIDs := make([]string, 0, len(eligible))
	for _, p := range eligible {
		id := p.Manifest().ID
		byID[id] = p
		availIDs = append(availIDs, id)
	}
	orderedIDs, warnings := dispatch.OrderIDs(availIDs, preferred, strict)
	ordered := make([]Provider, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		if p, ok := byID[id]; ok {
			ordered = append(ordered, p)
		}
	}
	return ordered, warnings
}

func providerIDs(providers []Provider) []string {
	out := make([]string, 0, len(providers))
	for _, p := range providers {
		out = append(out, p.Manifest().ID)
	}
	return out
}

func (r *Runner) rotateRoundRobin(eligible []Provider, presetName string, mode registry.Mode, resp *RunResponse) []Provider {
	if len(eligible) <= 1 || r.cursors == nil {
		return eligible
	}
	scope := dispatch.ScopeKey(presetName, mode)
	offset, err := r.cursors.NextOffset(scope, len(eligible))
	if err != nil {
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("读取轮询游标失败，本次按当前顺位执行: %v", err))
		return eligible
	}
	return dispatch.RotateSlice(eligible, offset)
}

type raceCandidateResult struct {
	providerID string
	doc        *protocol.FetchDocument
	errText    string
	attempts   []AttemptRecord
}

func (r *Runner) fetchOneWithRace(
	ctx context.Context,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	providers []Provider,
	targetURL string,
	alreadyTried map[string]bool,
) singleOutcome {
	oc := singleOutcome{url: targetURL}
	candidates := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if !alreadyTried[p.Manifest().ID] {
			candidates = append(candidates, p)
		}
	}
	if len(candidates) == 0 {
		oc.fail = &protocol.FailedURL{URL: targetURL, Error: "无可用抓取供应商插件"}
		return oc
	}

	fanout := req.Sources
	if fanout <= 0 {
		fanout = dispatch.DefaultRaceFanout
	}
	if len(req.PinnedProviders) > 0 {
		fanout = len(candidates)
	}
	if fanout > len(candidates) {
		fanout = len(candidates)
	}
	selected := candidates[:fanout]

	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	outCh := make(chan raceCandidateResult, len(selected))
	var wg sync.WaitGroup
	for _, p := range selected {
		wg.Add(1)
		go func(prov Provider) {
			defer wg.Done()
			outCh <- r.probeRaceCandidate(raceCtx, prov, req, decision, spec, targetURL)
		}(p)
	}
	go func() {
		wg.Wait()
		close(outCh)
	}()

	lastErr := "全部并发竞速供应商均调用失败"
	lastProv := ""
	remaining := len(selected)
	for remaining > 0 {
		select {
		case res, open := <-outCh:
			if !open {
				remaining = 0
				break
			}
			remaining--
			oc.attempts = append(oc.attempts, res.attempts...)
			if res.doc != nil {
				raceCancel()
				oc.doc = res.doc
				return oc
			}
			if res.errText != "" {
				lastErr = res.errText
				lastProv = res.providerID
			}
		case <-ctx.Done():
			lastErr = "抓取总预算超时"
			remaining = 0
		}
	}
	oc.fail = &protocol.FailedURL{URL: targetURL, Provider: lastProv, Error: lastErr}
	return oc
}

func (r *Runner) probeRaceCandidate(
	ctx context.Context,
	prov Provider,
	req RunRequest,
	decision registry.AutoDecision,
	spec registry.ModeSpec,
	targetURL string,
) raceCandidateResult {
	id := prov.Manifest().ID
	res, attempts, ok := r.callProviderWithRotation(ctx, prov, req, decision, spec, protocol.CapFetch, targetURL, []string{targetURL})
	if !ok {
		errText := "调用失败"
		if len(attempts) > 0 && attempts[len(attempts)-1].Error != "" {
			errText = attempts[len(attempts)-1].Error
		}
		return raceCandidateResult{providerID: id, errText: errText, attempts: attempts}
	}
	doc := extractSingleDoc(res, targetURL)
	if doc == nil {
		return raceCandidateResult{providerID: id, errText: "上游返回空文档", attempts: attempts}
	}
	if qErr := quality.CheckReadable(doc.Content); qErr != nil {
		markLastAttemptUnreadable(attempts, qErr.Error())
		return raceCandidateResult{providerID: id, errText: qErr.Error(), attempts: attempts}
	}
	applyDocBudget(doc, req.MaxChars)
	doc.Provider = id
	if doc.URL == "" {
		doc.URL = targetURL
	}
	return raceCandidateResult{providerID: id, doc: doc, attempts: attempts}
}
