package cli

import (
	"fmt"
	"sort"
	"strings"

	"eucli-fetch/internal/dispatch"
	"eucli-fetch/internal/exitcode"
	"eucli-fetch/internal/ioinput"
	"eucli-fetch/internal/protocol"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/store"
)

func (a *appContext) cmdConfig(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		return printSubcommandHelp(a.stdout, "config")
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "show":
		return a.cmdConfigShow(rest)
	case "path":
		return a.cmdConfigPath(rest)
	case "set":
		return a.cmdConfigSet(rest)
	case "reset":
		return a.cmdConfigReset(rest)
	case "provider-set":
		return a.cmdConfigProviderSet(rest)
	case "provider-remove":
		return a.cmdConfigProviderRemove(rest)
	default:
		return exitcode.InvalidArg(fmt.Sprintf("config 未知子命令 %q", sub))
	}
}

func (a *appContext) cmdConfigShow(rest []string) error {
	for i := 0; i < len(rest); i++ {
		name, inline, hasInline := splitFlag(rest[i])
		handled, wantHelp, err := a.consumeCommonFlag(rest, &i, name, inline, hasInline)
		if err != nil {
			return err
		}
		if wantHelp {
			return printSubcommandHelp(a.stdout, "config")
		}
		if !handled {
			return exitcode.InvalidArg(fmt.Sprintf("config show 不支持参数 %q", rest[i]))
		}
	}
	st, resolved, err := a.openStore()
	if err != nil {
		return err
	}
	cfg, err := st.Load()
	if err != nil {
		return err
	}
	masked := redactConfig(cfg)
	if a.jsonMode {
		return a.writeJSON(map[string]any{"dataDir": resolved, "config": masked})
	}
	_, _ = fmt.Fprintf(a.stdout, "数据目录: %s (%s)\n配置版本: %d\n日志级别: %s\n插件商店源: %s\n默认模式/格式/策略: %s / %s / %s\n默认上限: maxChars=%d concurrency=%d\n",
		resolved.Path, resolved.Source, masked.Version, masked.LogLevel, masked.EffectiveRegistrySource(),
		masked.DefaultMode, masked.DefaultFormat, masked.DefaultStrategy, masked.DefaultMaxChars, masked.DefaultConcurrency)
	if len(masked.Strategies) > 0 {
		_, _ = fmt.Fprintf(a.stdout, "自定义策略: %d 套（运行 efetch strategy list 查看明细）\n", len(masked.Strategies))
	}
	if len(masked.ModeStrategies) > 0 {
		modes := sortedKeys(masked.ModeStrategies)
		pairs := make([]string, 0, len(modes))
		for _, m := range modes {
			pairs = append(pairs, m+"->"+masked.ModeStrategies[m])
		}
		_, _ = fmt.Fprintf(a.stdout, "模式策略绑定: %s\n", strings.Join(pairs, ", "))
	}
	if len(masked.Providers) > 0 {
		ids := make([]string, 0, len(masked.Providers))
		for id := range masked.Providers {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		_, _ = fmt.Fprintln(a.stdout, "\n已配置供应商:")
		for _, id := range ids {
			p := masked.Providers[id]
			_, _ = fmt.Fprintf(a.stdout, "  %-12s enabled=%v keys=%d baseUrl=%q extra=%v\n", id, p.IsEnabled(), len(p.APIKeys), p.BaseURL, p.Extra)
		}
	}
	return nil
}

func (a *appContext) cmdConfigPath(rest []string) error {
	for i := 0; i < len(rest); i++ {
		name, inline, hasInline := splitFlag(rest[i])
		handled, wantHelp, err := a.consumeCommonFlag(rest, &i, name, inline, hasInline)
		if err != nil {
			return err
		}
		if wantHelp {
			return printSubcommandHelp(a.stdout, "config")
		}
		if !handled {
			return exitcode.InvalidArg(fmt.Sprintf("config path 不支持参数 %q", rest[i]))
		}
	}
	_, resolved, err := a.openStore()
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.writeJSON(map[string]any{"dataDir": resolved, "configPath": resolved.ConfigPath()})
	}
	_, _ = fmt.Fprintln(a.stdout, resolved.ConfigPath())
	return nil
}

type configSetFlags struct {
	req       store.UpdateRequest
	noteSet   bool
	noteVal   string
	noteFile  string
	noteFSet  bool
	hasChange bool
}

func (a *appContext) cmdConfigSet(rest []string) error {
	flags, wantHelp, err := a.parseConfigSetFlags(rest)
	if err != nil {
		return err
	}
	if wantHelp {
		return printSubcommandHelp(a.stdout, "config")
	}
	if flags.noteSet || flags.noteFSet {
		text, _, err := ioinput.ReadTextOption(flags.noteSet, flags.noteVal, flags.noteFSet, flags.noteFile, "note", a.stdin)
		if err != nil {
			return err
		}
		flags.req.Note = &text
		flags.hasChange = true
	}
	if !flags.hasChange {
		return exitcode.InvalidArg("config set 需要至少一个待修改字段")
	}
	st, _, err := a.openStore()
	if err != nil {
		return err
	}
	saved, err := st.Update(flags.req)
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.writeJSON(map[string]any{"dryRun": flags.req.DryRun, "config": redactConfig(saved)})
	}
	_, _ = fmt.Fprintf(a.stdout, "配置已更新（version=%d, dryRun=%v）\n", saved.Version, flags.req.DryRun)
	return nil
}

func (a *appContext) parseConfigSetFlags(rest []string) (configSetFlags, bool, error) {
	var f configSetFlags
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		name, inline, hasInline := splitFlag(arg)
		wantHelp, err := a.applyConfigSetFlag(rest, &i, arg, name, inline, hasInline, &f)
		if err != nil || wantHelp {
			return f, wantHelp, err
		}
	}
	return f, false, nil
}

func (a *appContext) applyConfigSetFlag(rest []string, idx *int, arg, name, inline string, hasInline bool, f *configSetFlags) (bool, error) {
	switch name {
	case "--expected-version":
		raw, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		v, err := parseNonNegInt(raw, name)
		f.req.ExpectedVersion = &v
		return false, err
	case "--dry-run":
		b, err := parseBoolFlag(name, inline, hasInline)
		f.req.DryRun = b
		return false, err
	case "--log-level":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.req.LogLevel = &v
		f.hasChange = true
		return false, err
	case "--registry-source":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.req.RegistrySource = &v
		f.hasChange = true
		return false, err
	case "--default-mode":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.req.DefaultMode = &v
		f.hasChange = true
		return false, err
	case "--default-format":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.req.DefaultFormat = &v
		f.hasChange = true
		return false, err
	case "--default-strategy":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.req.DefaultStrategy = &v
		f.hasChange = true
		return false, err
	case "--default-max-chars":
		raw, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		v, err := parseNonNegInt(raw, name)
		f.req.DefaultMaxChars = &v
		f.hasChange = true
		return false, err
	case "--default-concurrency":
		raw, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		v, err := parseNonNegInt(raw, name)
		f.req.DefaultConcurrency = &v
		f.hasChange = true
		return false, err
	case "--note":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.noteSet = true
		f.noteVal = v
		return false, err
	case "--note-file":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.noteFSet = true
		f.noteFile = v
		return false, err
	default:
		handled, wantHelp, err := a.consumeCommonFlag(rest, idx, name, inline, hasInline)
		if err != nil || wantHelp {
			return wantHelp, err
		}
		if !handled {
			return false, exitcode.InvalidArg(fmt.Sprintf("config set 不支持参数 %q", arg))
		}
		return false, nil
	}
}

func (a *appContext) cmdConfigReset(rest []string) error {
	var expected *int
	dryRun := false
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		name, inline, hasInline := splitFlag(arg)
		switch name {
		case "--expected-version":
			raw, err := consumeFlagValue(rest, &i, name, inline, hasInline)
			if err != nil {
				return err
			}
			v, err := parseNonNegInt(raw, name)
			if err != nil {
				return err
			}
			expected = &v
		case "--dry-run":
			b, err := parseBoolFlag(name, inline, hasInline)
			if err != nil {
				return err
			}
			dryRun = b
		default:
			handled, wantHelp, err := a.consumeCommonFlag(rest, &i, name, inline, hasInline)
			if err != nil {
				return err
			}
			if wantHelp {
				return printSubcommandHelp(a.stdout, "config")
			}
			if !handled {
				return exitcode.InvalidArg(fmt.Sprintf("config reset 不支持参数 %q", arg))
			}
		}
	}
	st, resolved, err := a.openStore()
	if err != nil {
		return err
	}
	saved, err := st.Reset(expected, dryRun)
	if err != nil {
		return err
	}
	if !dryRun {
		_, _ = dispatch.NewCursorStore(resolved).Clear("")
	}
	if a.jsonMode {
		return a.writeJSON(map[string]any{"dryRun": dryRun, "config": redactConfig(saved)})
	}
	_, _ = fmt.Fprintf(a.stdout, "配置已重置（version=%d, dryRun=%v）\n", saved.Version, dryRun)
	return nil
}

type providerSetFlags struct {
	pluginID    string
	keysSet     bool
	keysVal     string
	keysFileSet bool
	keysFile    string
	baseURLSet  bool
	baseURL     string
	enabledSet  bool
	enabled     bool
	extra       map[string]any
	expected    *int
	dryRun      bool
}

func (a *appContext) cmdConfigProviderSet(rest []string) error {
	flags, wantHelp, err := a.parseProviderSetFlags(rest)
	if err != nil {
		return err
	}
	if wantHelp {
		return printSubcommandHelp(a.stdout, "config")
	}
	cleanID := strings.ToLower(strings.TrimSpace(flags.pluginID))
	if err := protocol.ValidatePluginID(cleanID); err != nil {
		return exitcode.InvalidArg(err.Error())
	}

	var keys []string
	hasKeys := flags.keysSet || flags.keysFileSet
	if hasKeys {
		rawKeys, _, err := ioinput.ReadTextOption(flags.keysSet, flags.keysVal, flags.keysFileSet, flags.keysFile, "api-keys", a.stdin)
		if err != nil {
			return err
		}
		rawKeys = strings.ReplaceAll(rawKeys, "\r\n", ",")
		rawKeys = strings.ReplaceAll(rawKeys, "\n", ",")
		keys = store.SplitCommaKeys(rawKeys)
	}
	if !hasKeys && !flags.baseURLSet && !flags.enabledSet && len(flags.extra) == 0 {
		return exitcode.InvalidArg("config provider-set 需要至少一个待修改字段（--api-keys / --base-url / --enabled / --option）")
	}

	st, mgr, _, _, err := a.openRuntime()
	if err != nil {
		return err
	}
	coercedExtra := flags.extra
	if len(flags.extra) > 0 {
		if inst, gerr := mgr.Get(cleanID); gerr == nil {
			coercedExtra, err = protocol.ValidateConfigOptions(inst.Manifest, flags.extra)
			if err != nil {
				return exitcode.InvalidArg(err.Error())
			}
		}
	}

	saved, err := st.Update(store.UpdateRequest{
		ExpectedVersion: flags.expected,
		DryRun:          flags.dryRun,
		MutateProviders: func(m map[string]store.ProviderSettings) error {
			cur := m[cleanID]
			if hasKeys {
				cur.APIKeys = keys
			}
			if flags.baseURLSet {
				cur.BaseURL = strings.TrimSpace(flags.baseURL)
			}
			if flags.enabledSet {
				b := flags.enabled
				cur.Enabled = &b
			}
			if len(coercedExtra) > 0 {
				if cur.Extra == nil {
					cur.Extra = map[string]any{}
				}
				for k, v := range coercedExtra {
					cur.Extra[k] = v
				}
			}
			m[cleanID] = cur
			return nil
		},
	})
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.writeJSON(map[string]any{"dryRun": flags.dryRun, "pluginId": cleanID, "config": redactConfig(saved)})
	}
	_, _ = fmt.Fprintf(a.stdout, "已更新供应商 %s 配置（version=%d, dryRun=%v）\n", cleanID, saved.Version, flags.dryRun)
	return nil
}

func (a *appContext) parseProviderSetFlags(rest []string) (providerSetFlags, bool, error) {
	f := providerSetFlags{extra: map[string]any{}}
	var pos []string
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			pos = append(pos, arg)
			continue
		}
		wantHelp, err := a.applyProviderSetFlag(rest, &i, arg, &f)
		if err != nil || wantHelp {
			return f, wantHelp, err
		}
	}
	if len(pos) != 1 {
		return f, false, exitcode.InvalidArg("config provider-set 需要且仅需 1 个插件 ID")
	}
	f.pluginID = pos[0]
	return f, false, nil
}

func (a *appContext) applyProviderSetFlag(rest []string, idx *int, arg string, f *providerSetFlags) (bool, error) {
	name, inline, hasInline := splitFlag(arg)
	switch name {
	case "--api-keys":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.keysSet = true
		f.keysVal = v
		return false, err
	case "--api-keys-file":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.keysFileSet = true
		f.keysFile = v
		return false, err
	case "--base-url":
		v, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		f.baseURLSet = true
		f.baseURL = v
		return false, err
	case "--enabled":
		b, err := parseBoolFlag(name, inline, hasInline)
		f.enabledSet = true
		f.enabled = b
		return false, err
	case "--option":
		raw, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		k, v, ok := strings.Cut(raw, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return false, exitcode.InvalidArg(fmt.Sprintf("--option 格式须为 key=value，收到 %q", raw))
		}
		f.extra[strings.TrimSpace(k)] = v
		return false, nil
	case "--expected-version":
		raw, err := consumeFlagValue(rest, idx, name, inline, hasInline)
		if err != nil {
			return false, err
		}
		v, err := parseNonNegInt(raw, name)
		f.expected = &v
		return false, err
	case "--dry-run":
		b, err := parseBoolFlag(name, inline, hasInline)
		f.dryRun = b
		return false, err
	default:
		handled, wantHelp, err := a.consumeCommonFlag(rest, idx, name, inline, hasInline)
		if err != nil || wantHelp {
			return wantHelp, err
		}
		if !handled {
			return false, exitcode.InvalidArg(fmt.Sprintf("config provider-set 不支持参数 %q", arg))
		}
		return false, nil
	}
}

func (a *appContext) cmdConfigProviderRemove(rest []string) error {
	id, wantHelp, err := a.parseSinglePositional(rest, "config provider-remove")
	if err != nil {
		return err
	}
	if wantHelp {
		return printSubcommandHelp(a.stdout, "config")
	}
	cleanID := strings.ToLower(strings.TrimSpace(id))
	if err := protocol.ValidatePluginID(cleanID); err != nil {
		return exitcode.InvalidArg(err.Error())
	}
	st, _, err := a.openStore()
	if err != nil {
		return err
	}
	saved, err := st.Update(store.UpdateRequest{
		MutateProviders: func(m map[string]store.ProviderSettings) error {
			delete(m, cleanID)
			return nil
		},
	})
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.writeJSON(map[string]any{"removed": cleanID, "configVersion": saved.Version})
	}
	_, _ = fmt.Fprintf(a.stdout, "已删除供应商 %s 本地配置（version=%d）\n", cleanID, saved.Version)
	return nil
}

func redactConfig(cfg store.Config) store.Config {
	out := cfg
	if len(cfg.Providers) == 0 {
		return out
	}
	out.Providers = make(map[string]store.ProviderSettings, len(cfg.Providers))
	for id, p := range cfg.Providers {
		cp := p
		if len(p.APIKeys) > 0 {
			masked := make([]string, len(p.APIKeys))
			for i, k := range p.APIKeys {
				masked[i] = redact.MaskKey(k)
			}
			cp.APIKeys = masked
		}
		out.Providers[id] = cp
	}
	return out
}
