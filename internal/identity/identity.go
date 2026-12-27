package identity

// Single source of truth for CLI naming, portable storage identifiers, and default plugin registry.
const (
	BinName               = "efetch"
	Summary               = "插件化多供应商 AI 网页抓取 CLI（零内置供应商，双模插件协议、批量并发与故障转移）"
	DataDirSubfolder      = "efetch-data"
	DataDirEnvVar         = "EFETCH_DATA_DIR"
	LockFileName          = ".efetch.lock"
	ConfigFileName        = "config.json"
	CooldownsFileName     = "cooldowns.json"
	DispatchStateFileName = "dispatch-state.json"
	PluginsDirName        = "plugins"
	PluginDataDirName     = "plugin-data"
	DefaultRegistrySource = "https://raw.githubusercontent.com/eucli-projects/eucli-fetch-plugins/main/registry/index.json"
	ProtocolVersion       = 1
)
