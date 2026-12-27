package dispatch

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"eucli-fetch/internal/datadir"
	"eucli-fetch/internal/registry"
)

func TestValidateNameAndProfile(t *testing.T) {
	validNames := []string{"cost-first", "fast_race", "rr01", "cn-priority"}
	for _, name := range validNames {
		if err := ValidateName(name); err != nil {
			t.Fatalf("expected valid strategy name %q, got %v", name, err)
		}
	}

	invalidNames := []string{"", " ", "chain", "race", "round-robin", "single", "BadName", "-lead", "has space", "a/b"}
	for _, name := range invalidNames {
		if err := ValidateName(name); err == nil {
			t.Fatalf("expected invalid/reserved strategy name %q to be rejected", name)
		}
	}

	good := Profile{
		Description: "省钱优先",
		Strategy:    string(registry.StrategyChain),
		Providers:   []string{"deepseek", "anysearch"},
		Strict:      false,
		Sources:     2,
	}
	if err := good.Validate(); err != nil {
		t.Fatalf("expected valid profile, got %v", err)
	}

	badCases := []struct {
		name string
		prof Profile
	}{
		{"empty strategy", Profile{Strategy: ""}},
		{"unsupported fused on fetch", Profile{Strategy: "fused"}},
		{"unknown strategy", Profile{Strategy: "magic"}},
		{"strict without providers", Profile{Strategy: string(registry.StrategyChain), Strict: true}},
		{"duplicate providers", Profile{Strategy: string(registry.StrategyChain), Providers: []string{"deepseek", "deepseek"}}},
		{"bad provider id", Profile{Strategy: string(registry.StrategyChain), Providers: []string{"../evil"}}},
		{"negative sources", Profile{Strategy: string(registry.StrategyRace), Sources: -1}},
	}
	for _, tc := range badCases {
		if err := tc.prof.Validate(); err == nil {
			t.Fatalf("case %q: expected validation error, got nil", tc.name)
		}
	}
}

func TestResolvePlanPrecedence(t *testing.T) {
	profiles := map[string]Profile{
		"cost-first": {Strategy: string(registry.StrategyChain), Providers: []string{"deepseek", "anysearch"}},
		"fast-race":  {Strategy: string(registry.StrategyRace), Providers: []string{"tavily", "deepseek"}, Sources: 2},
		"rr-pool":    {Strategy: string(registry.StrategyRoundRobin), Providers: []string{"anysearch", "deepseek", "tavily"}},
	}
	modeBindings := map[string]string{
		"render": "fast-race",
	}

	plan, err := ResolvePlan(ResolveInput{
		RequestedStrategy: "rr-pool",
		ResolvedMode:      registry.ModeRender,
		DefaultStrategy:   "cost-first",
		ModeStrategies:    modeBindings,
		Profiles:          profiles,
	})
	if err != nil || plan.Algorithm != registry.StrategyRoundRobin || plan.PresetName != "rr-pool" {
		t.Fatalf("expected cli override rr-pool, got plan=%+v err=%v", plan, err)
	}

	plan, err = ResolvePlan(ResolveInput{
		ResolvedMode:    registry.ModeRender,
		DefaultStrategy: "cost-first",
		ModeStrategies:  modeBindings,
		Profiles:        profiles,
	})
	if err != nil || plan.Algorithm != registry.StrategyRace || plan.PresetName != "fast-race" || plan.Sources != 2 {
		t.Fatalf("expected mode binding fast-race, got plan=%+v err=%v", plan, err)
	}

	plan, err = ResolvePlan(ResolveInput{
		ResolvedMode:    registry.ModeMarkdown,
		DefaultStrategy: "cost-first",
		ModeStrategies:  modeBindings,
		Profiles:        profiles,
	})
	if err != nil || plan.Algorithm != registry.StrategyChain || plan.PresetName != "cost-first" {
		t.Fatalf("expected global default cost-first, got plan=%+v err=%v", plan, err)
	}

	plan, err = ResolvePlan(ResolveInput{
		ResolvedMode: registry.ModeMarkdown,
		Profiles:     profiles,
	})
	if err != nil || plan.Algorithm != registry.StrategyChain || plan.PresetName != "" {
		t.Fatalf("expected mode default chain, got plan=%+v err=%v", plan, err)
	}

	if _, err := ResolvePlan(ResolveInput{RequestedStrategy: "missing", ResolvedMode: registry.ModeMarkdown, Profiles: profiles}); err == nil {
		t.Fatalf("expected unknown preset to fail fast")
	}
}

func TestOrderIDsStrictVsFallback(t *testing.T) {
	available := []string{"anysearch", "deepseek", "jina", "tavily"}
	ordered, warnings := OrderIDs(available, []string{"deepseek", "ghost", "tavily"}, false)
	want := []string{"deepseek", "tavily", "anysearch", "jina"}
	if !equalStrings(ordered, want) || len(warnings) != 1 {
		t.Fatalf("fallback order mismatch: got=%v warnings=%v", ordered, warnings)
	}

	strictOrdered, strictWarn := OrderIDs(available, []string{"deepseek", "tavily"}, true)
	if !equalStrings(strictOrdered, []string{"deepseek", "tavily"}) || len(strictWarn) != 0 {
		t.Fatalf("strict order mismatch: got=%v warnings=%v", strictOrdered, strictWarn)
	}
}

func TestCursorStoreBoundedNoBloatAndConcurrency(t *testing.T) {
	dir := datadir.Resolved{Path: filepath.Join(t.TempDir(), "data"), Source: datadir.SourceFlag, IsOverride: true}
	now := time.Date(2026, 12, 28, 4, 0, 0, 0, time.UTC)
	cs := NewCursorStoreWithClock(dir, func() time.Time { return now })

	for i := 0; i < 200; i++ {
		off, err := cs.NextOffset("preset:rr-fetch", 3)
		if err != nil || off != i%3 {
			t.Fatalf("step %d: off=%d err=%v", i, off, err)
		}
	}
	info, err := os.Stat(dir.DispatchStatePath())
	if err != nil || info.Size() > 512 {
		t.Fatalf("expected O(1) bounded dispatch-state.json (<512B), err=%v size=%v", err, info)
	}

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := cs.NextOffset("preset:concurrent", 4); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent NextOffset error: %v", err)
	}

	if removed, err := cs.Delete("preset:rr-fetch"); err != nil || !removed {
		t.Fatalf("delete cursor failed: removed=%v err=%v", removed, err)
	}
	if n, err := cs.Clear(""); err != nil || n != 1 {
		t.Fatalf("clear cursors failed: n=%d err=%v", n, err)
	}

	if err := os.WriteFile(dir.DispatchStatePath(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.List(); err == nil {
		t.Fatalf("expected corrupt cursor state to fail fast")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
