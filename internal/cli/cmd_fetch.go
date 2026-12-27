package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"eucli-fetch/internal/archive"
	"eucli-fetch/internal/dispatch"
	"eucli-fetch/internal/engine"
	"eucli-fetch/internal/exitcode"
	"eucli-fetch/internal/ioinput"
	"eucli-fetch/internal/pluginexec"
	"eucli-fetch/internal/pluginmgr"
	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/registry"
	"eucli-fetch/internal/store"
	"eucli-fetch/internal/urlguard"
)

type fetchFlags struct {
	urls         []string
	urlsFile     string
	urlsFileSet  bool
	mode         string
	format       string
	strategy     string
	providers    []string
	objective    string
	selector     string
	maxChars     int
	maxCharsSet  bool
	concurrency  int
	concSet      bool
	timeoutMs    int
	deadlineMs   int
	saveDir      string
	allowPrivate bool
	raw          bool
	options      map[string]any
}

type runtimeProvider struct {
	exec    pluginexec.Executor
	keys    []string
	baseURL string
	extra   map[string]any
}

func (p *runtimeProvider) Manifest() protocol.Manifest { return p.exec.Manifest() }
func (p *runtimeProvider) Keys() []string              { return p.keys }
func (p *runtimeProvider) BaseURL() string             { return p.baseURL }
func (p *runtimeProvider) ExtraConfig() map[string]any { return p.extra }
func (p *runtimeProvider) Execute(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
	return p.exec.Execute(ctx, req)
}

func (a *appContext) cmdFetch(args []string) error {
	flags, wantHelp, err := a.parseFetchFlags(args)
	if err != nil {
		return err
	}
	if wantHelp {
		return printSubcommandHelp(a.stdout, "fetch")
	}

	urls, err := a.collectTargetURLs(flags)
	if err != nil {
		return err
	}
	if len(urls) == 0 {
		return exitcode.InvalidArg("fetch 需要至少 1 个目标 URL（可直接传位置参数或 --urls-file <path|->）")
	}
	for _, u := range urls {
		if err := urlguard.CheckTarget(context.Background(), u, flags.allowPrivate); err != nil {
			return exitcode.InvalidArg(err.Error())
		}
	}

	st, mgr, cd, resolved, err := a.openRuntime()
	if err != nil {
		return err
	}
	cfg, err := st.Load()
	if err != nil {
		return err
	}
	runReq, err := buildFetchRunRequest(cfg, flags, urls)
	if err != nil {
		return err
	}

	providers, manifests, err := loadEnabledProviders(mgr, cfg)
	if err != nil {
		return err
	}
	if err := protocol.ValidateScopedOptionsForProviders(manifests, runReq.Options); err != nil {
		return exitcode.InvalidArg(err.Error())
	}

	redactor := redact.New(cfg.AllSecretValues(manifests)...)
	cursors := dispatch.NewCursorStore(resolved)
	runner := engine.NewRunnerWithCursors(providers, cd, cursors, redactor)
	resp := runner.Run(context.Background(), runReq)

	if strings.TrimSpace(flags.saveDir) != "" && len(resp.Documents) > 0 {
		if err := saveFetchedDocuments(flags.saveDir, &resp); err != nil {
			return err
		}
	}
	if resp.Status == engine.StatusUnavailable {
		return buildUnavailableFetchError(resp)
	}
	if a.jsonMode {
		return a.writeJSON(resp)
	}
	renderFetchResponseText(a.stdout, resp, flags.raw)
	return nil
}

func (a *appContext) parseFetchFlags(args []string) (fetchFlags, bool, error) {
	flags := fetchFlags{options: map[string]any{}}
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDoubleDash && arg == "--" {
			afterDoubleDash = true
			continue
		}
		if afterDoubleDash || !strings.HasPrefix(arg, "-") || arg == "-" {
			flags.urls = append(flags.urls, arg)
			continue
		}
		wantHelp, err := a.applyFetchFlag(args, &i, arg, &flags)
		if err != nil || wantHelp {
			return flags, wantHelp, err
		}
	}
	return flags, false, nil
}

func (a *appContext) applyFetchFlag(args []string, idx *int, arg string, flags *fetchFlags) (bool, error) {
	name, inline, hasInline := splitFlag(arg)
	switch name {
	case "-m", "--mode":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.mode = v
		return false, err
	case "-f", "--format":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.format = v
		return false, err
	case "--strategy":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.strategy = v
		return false, err
	case "-p", "--providers":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		flags.providers = append(flags.providers, store.SplitCommaKeys(v)...)
		return false, nil
	case "--urls-file":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.urlsFile = v
		flags.urlsFileSet = true
		return false, err
	case "--objective":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.objective = v
		return false, err
	case "--selector":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.selector = v
		return false, err
	case "--save-dir":
		v, err := consumeFlagValue(args, idx, name, inline, hasInline)
		flags.saveDir = v
		return false, err
	default:
		return a.applyFetchNumericOrBoolFlag(args, idx, arg, name, inline, hasInline, flags)
	}
}

func (a *appContext) applyFetchNumericOrBoolFlag(args []string, idx *int, arg, name, inline string, hasInline bool, flags *fetchFlags) (bool, error) {
	switch name {
	case "--max-chars":
		raw, err := consumeFlagValue(args, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		n, err := parseNonNegInt(raw, name)
		flags.maxChars = n
		flags.maxCharsSet = true
		return false, err
	case "--concurrency":
		raw, err := consumeFlagValue(args, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		n, err := parseNonNegInt(raw, name)
		flags.concurrency = n
		flags.concSet = true
		return false, err
	case "--timeout":
		raw, err := consumeFlagValue(args, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		n, err := parseNonNegInt(raw, name)
		flags.timeoutMs = n
		return false, err
	case "--deadline":
		raw, err := consumeFlagValue(args, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		n, err := parseNonNegInt(raw, name)
		flags.deadlineMs = n
		return false, err
	case "--allow-private":
		b, err := parseBoolFlag(name, inline, hasInline)
		flags.allowPrivate = b
		return false, err
	case "--raw":
		b, err := parseBoolFlag(name, inline, hasInline)
		flags.raw = b
		return false, err
	case "--option":
		raw, err := consumeFlagValue(args, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		k, v, ok := strings.Cut(raw, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return false, exitcode.InvalidArg(fmt.Sprintf("--option 格式须为 key=value（推荐 plugin.key=value），收到 %q", raw))
		}
		flags.options[strings.TrimSpace(k)] = v
		return false, nil
	default:
		handled, wantHelp, err := a.consumeCommonFlag(args, idx, name, inline, hasInline)
		if err != nil || wantHelp {
			return wantHelp, err
		}
		if !handled {
			return false, exitcode.InvalidArg(fmt.Sprintf("fetch 不支持参数 %q", arg))
		}
		return false, nil
	}
}

func (a *appContext) collectTargetURLs(flags fetchFlags) ([]string, error) {
	out := make([]string, 0, len(flags.urls))
	seen := make(map[string]struct{}, len(flags.urls))
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			return
		}
		if _, dup := seen[trimmed]; dup {
			return
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	for _, u := range flags.urls {
		add(u)
	}
	if flags.urlsFileSet {
		text, _, err := ioinput.ReadTextOption(false, "", true, flags.urlsFile, "urls", a.stdin)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			add(line)
		}
	}
	return out, nil
}

func buildFetchRunRequest(cfg store.Config, flags fetchFlags, urls []string) (engine.RunRequest, error) {
	modeRaw := flags.mode
	if modeRaw == "" {
		modeRaw = cfg.DefaultMode
	}
	mode, err := registry.ParseMode(modeRaw)
	if err != nil {
		return engine.RunRequest{}, exitcode.InvalidArg(err.Error())
	}
	formatRaw := flags.format
	if formatRaw == "" {
		formatRaw = cfg.DefaultFormat
	}
	format, err := registry.ParseFormat(formatRaw)
	if err != nil {
		return engine.RunRequest{}, exitcode.InvalidArg(err.Error())
	}
	decision := registry.Route(mode, urls, format)
	plan, err := dispatch.ResolvePlan(dispatch.ResolveInput{
		RequestedStrategy: flags.strategy,
		ResolvedMode:      decision.ResolvedMode,
		DefaultStrategy:   cfg.DefaultStrategy,
		ModeStrategies:    cfg.ModeStrategies,
		Profiles:          cfg.Strategies,
	})
	if err != nil {
		return engine.RunRequest{}, exitcode.InvalidArg(err.Error())
	}
	maxChars := cfg.DefaultMaxChars
	if flags.maxCharsSet {
		maxChars = flags.maxChars
	}
	concurrency := cfg.DefaultConcurrency
	if flags.concSet {
		concurrency = flags.concurrency
	}
	req := engine.RunRequest{
		URLs:            urls,
		Mode:            mode,
		Format:          format,
		Strategy:        plan.Algorithm,
		StrategyPreset:  plan.PresetName,
		PinnedProviders: flags.providers,
		Sources:         plan.Sources,
		Objective:       flags.objective,
		Selector:        flags.selector,
		MaxChars:        maxChars,
		Concurrency:     concurrency,
		AttemptLimit:    time.Duration(flags.timeoutMs) * time.Millisecond,
		Deadline:        time.Duration(flags.deadlineMs) * time.Millisecond,
		AllowPrivate:    flags.allowPrivate,
		Options:         flags.options,
	}
	if len(flags.providers) == 0 {
		req.PreferredProviders = plan.PreferredProviders
		req.StrictProviders = plan.Strict
	}
	return req, nil
}

func loadEnabledProviders(mgr *pluginmgr.Manager, cfg store.Config) ([]engine.Provider, []protocol.Manifest, error) {
	installed, err := mgr.ListInstalled()
	if err != nil {
		return nil, nil, err
	}
	providers := make([]engine.Provider, 0, len(installed))
	manifests := make([]protocol.Manifest, 0, len(installed))
	for _, inst := range installed {
		pcfg := cfg.ProviderConfig(inst.Manifest.ID)
		if !pcfg.IsEnabled() {
			continue
		}
		exec, err := mgr.ExecutorFor(inst)
		if err != nil {
			return nil, nil, err
		}
		providers = append(providers, &runtimeProvider{
			exec:    exec,
			keys:    cfg.ResolveAPIKeys(inst.Manifest),
			baseURL: pcfg.BaseURL,
			extra:   pcfg.Extra,
		})
		manifests = append(manifests, inst.Manifest)
	}
	return providers, manifests, nil
}

func saveFetchedDocuments(saveDir string, resp *engine.RunResponse) error {
	now := time.Now().UTC()
	for i := range resp.Documents {
		doc := &resp.Documents[i]
		saved, err := archive.SaveMarkdown(saveDir, archive.Entry{
			SourceURL: doc.URL,
			FinalURL:  doc.FinalURL,
			Title:     doc.Title,
			Provider:  doc.Provider,
			Content:   doc.Content,
			FetchedAt: now,
		})
		if err != nil {
			return exitcode.InternalErr("写入归档 Markdown 失败", err)
		}
		doc.SavedPath = saved
	}
	return nil
}

func buildUnavailableFetchError(resp engine.RunResponse) error {
	msg := "全部候选抓取供应商均不可用或调用失败"
	if len(resp.Warnings) > 0 {
		msg = resp.Warnings[len(resp.Warnings)-1]
	} else if len(resp.Failed) > 0 {
		msg = resp.Failed[0].Error
	}
	return exitcode.SourceErr("FETCH_FAILED", msg, nil).
		WithDetail("routing", resp.Routing).
		WithDetail("failed", resp.Failed).
		WithDetail("attempts", resp.Attempts).
		WithDetail("warnings", resp.Warnings)
}
