package registry

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Mode represents an authoritative web fetch mode in eucli-fetch.
type Mode string

const (
	ModeAuto     Mode = "auto"
	ModeMarkdown Mode = "markdown"
	ModeText     Mode = "text"
	ModeHTML     Mode = "html"
	ModeFast     Mode = "fast"
	ModeRender   Mode = "render"
	ModeStealth  Mode = "stealth"
	ModeBatch    Mode = "batch"
)

// ContentFormat defines the requested normalized output representation.
type ContentFormat string

const (
	FormatMarkdown ContentFormat = "markdown"
	FormatText     ContentFormat = "text"
	FormatHTML     ContentFormat = "html"
)

// DispatchStrategy governs how multiple eligible providers are attempted.
type DispatchStrategy string

const (
	StrategyChain  DispatchStrategy = "chain"
	StrategySingle DispatchStrategy = "single"
)

// ModeSpec is the single source of truth describing one fetch mode's budgets and semantics.
type ModeSpec struct {
	Mode            Mode
	DefaultStrategy DispatchStrategy
	AttemptBudget   time.Duration
	Deadline        time.Duration
	AutoEligible    bool
	Description     string
	WhenToUse       string
}

// AutoDecision records deterministic mode selection and rationale.
type AutoDecision struct {
	RequestedMode Mode
	ResolvedMode  Mode
	Reason        string
}

var modeSpecs = []ModeSpec{
	{
		Mode:            ModeAuto,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   20 * time.Second,
		Deadline:        45 * time.Second,
		AutoEligible:    false,
		Description:     "自动路由：依据 URL 数量、格式偏好与强动态域名特征自动匹配最佳抓取模式",
		WhenToUse:       "默认推荐，不确定该选哪种模式时直接使用",
	},
	{
		Mode:            ModeMarkdown,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   20 * time.Second,
		Deadline:        45 * time.Second,
		AutoEligible:    true,
		Description:     "标准 Markdown 正文提取（AI Agent 首选格式）",
		WhenToUse:       "读取文章、文档、博客并送入大模型上下文时",
	},
	{
		Mode:            ModeText,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   18 * time.Second,
		Deadline:        40 * time.Second,
		AutoEligible:    true,
		Description:     "纯文本正文提取（去标签极简输出）",
		WhenToUse:       "只需要无格式纯文本摘要或索引检索时",
	},
	{
		Mode:            ModeHTML,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   22 * time.Second,
		Deadline:        45 * time.Second,
		AutoEligible:    true,
		Description:     "渲染或清洗后的 HTML 输出",
		WhenToUse:       "需要保留 DOM 结构、链接属性或二次解析时",
	},
	{
		Mode:            ModeFast,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   12 * time.Second,
		Deadline:        25 * time.Second,
		AutoEligible:    true,
		Description:     "低延迟、低成本快速抓取",
		WhenToUse:       "静态文档页或高吞吐轻量拉取时",
	},
	{
		Mode:            ModeRender,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   30 * time.Second,
		Deadline:        60 * time.Second,
		AutoEligible:    true,
		Description:     "云端浏览器动态渲染与复杂 PDF 解析",
		WhenToUse:       "单页应用（SPA）、强动态前端站点或复杂排版 PDF 文档",
	},
	{
		Mode:            ModeStealth,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   35 * time.Second,
		Deadline:        75 * time.Second,
		AutoEligible:    true,
		Description:     "企业级强反爬破盾与住宅代理抓取",
		WhenToUse:       "遇到严苛 Cloudflare/验证码/商业反爬封锁站点时",
	},
	{
		Mode:            ModeBatch,
		DefaultStrategy: StrategyChain,
		AttemptBudget:   30 * time.Second,
		Deadline:        70 * time.Second,
		AutoEligible:    true,
		Description:     "原生多 URL 批量提取（不足或单页失败时自动单页降级补齐）",
		WhenToUse:       "一次需要抓取多个网页链接时",
	},
}

var modeIndex = func() map[Mode]ModeSpec {
	m := make(map[Mode]ModeSpec, len(modeSpecs))
	for _, s := range modeSpecs {
		m[s.Mode] = s
	}
	return m
}()

var dynamicRenderHosts = []string{
	"mp.weixin.qq.com",
	"zhihu.com",
	"x.com",
	"twitter.com",
	"xiaohongshu.com",
	"bilibili.com",
	"weibo.com",
	"linkedin.com",
	"medium.com",
}

// AllModes returns all authoritative fetch modes in canonical display order.
func AllModes() []ModeSpec {
	out := make([]ModeSpec, len(modeSpecs))
	copy(out, modeSpecs)
	return out
}

// Lookup returns the authoritative ModeSpec for mode.
func Lookup(mode Mode) (ModeSpec, bool) {
	s, ok := modeIndex[mode]
	return s, ok
}

// ParseMode parses and validates a fetch mode name.
func ParseMode(raw string) (Mode, error) {
	clean := Mode(strings.ToLower(strings.TrimSpace(raw)))
	if clean == "" {
		return ModeAuto, nil
	}
	if _, ok := modeIndex[clean]; !ok {
		return "", fmt.Errorf("不支持的抓取模式 %q（可选: auto | markdown | text | html | fast | render | stealth | batch）", raw)
	}
	return clean, nil
}

// ParseFormat parses and validates a content output format.
func ParseFormat(raw string) (ContentFormat, error) {
	clean := ContentFormat(strings.ToLower(strings.TrimSpace(raw)))
	if clean == "" {
		return FormatMarkdown, nil
	}
	switch clean {
	case FormatMarkdown, FormatText, FormatHTML:
		return clean, nil
	default:
		return "", fmt.Errorf("不支持的输出格式 %q（可选: markdown | text | html）", raw)
	}
}

// ParseStrategy parses and validates a provider dispatch strategy.
func ParseStrategy(raw string) (DispatchStrategy, error) {
	clean := DispatchStrategy(strings.ToLower(strings.TrimSpace(raw)))
	if clean == "" {
		return StrategyChain, nil
	}
	switch clean {
	case StrategyChain, StrategySingle:
		return clean, nil
	default:
		return "", fmt.Errorf("不支持的调度策略 %q（可选: chain | single）", raw)
	}
}

// Route deterministically resolves ModeAuto into a concrete fetch mode based on URLs and format.
func Route(requested Mode, urls []string, format ContentFormat) AutoDecision {
	if requested == "" {
		requested = ModeAuto
	}
	if requested != ModeAuto {
		return AutoDecision{
			RequestedMode: requested,
			ResolvedMode:  requested,
			Reason:        fmt.Sprintf("按显式指定模式 %s 执行", requested),
		}
	}
	if len(urls) > 1 {
		return AutoDecision{
			RequestedMode: ModeAuto,
			ResolvedMode:  ModeBatch,
			Reason:        fmt.Sprintf("检测到 %d 条目标 URL，优先路由至批量提取模式", len(urls)),
		}
	}
	if format == FormatHTML {
		return AutoDecision{
			RequestedMode: ModeAuto,
			ResolvedMode:  ModeHTML,
			Reason:        "按 --format=html 路由至 HTML 提取模式",
		}
	}
	if format == FormatText {
		return AutoDecision{
			RequestedMode: ModeAuto,
			ResolvedMode:  ModeText,
			Reason:        "按 --format=text 路由至纯文本提取模式",
		}
	}
	if len(urls) == 1 && needsDynamicRender(urls[0]) {
		return AutoDecision{
			RequestedMode: ModeAuto,
			ResolvedMode:  ModeRender,
			Reason:        "目标属于强动态渲染或 PDF 站点，优先路由至云端渲染模式",
		}
	}
	return AutoDecision{
		RequestedMode: ModeAuto,
		ResolvedMode:  ModeMarkdown,
		Reason:        "默认路由至标准 Markdown 正文提取模式",
	}
}

func needsDynamicRender(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range dynamicRenderHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return strings.HasSuffix(strings.ToLower(u.Path), ".pdf")
}
