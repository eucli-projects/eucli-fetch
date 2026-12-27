package guide

import (
	"fmt"
	"strings"

	euclifetch "eucli-fetch"
	"eucli-fetch/internal/exitcode"
)

// Topic describes one bundled offline documentation guide entry.
type Topic struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	When    string `json:"when"`
	path    string
}

var topics = []Topic{
	{
		Name:    "overview",
		Title:   "体系概览与职责边界",
		Summary: "独立单体零内置供应商设计、权威抓取模式表与核心治理机制",
		When:    "首次接触 efetch 或理解整体架构心智时",
		path:    "docs/overview.md",
	},
	{
		Name:    "usage",
		Title:   "配置、抓取、批量与安全写操作",
		Summary: "便携数据目录、多 Key 配置、批量抓取、归档落盘、专属选项与退出码",
		When:    "调用 CLI、接入 AI Agent 或配置供应商凭据时",
		path:    "docs/usage.md",
	},
	{
		Name:    "dispatch",
		Title:   "调度策略体系与自定义编排指南",
		Summary: "四种内置派单算法、命名策略预设、供应商顺位/白名单、模式绑定与 O(1) 轮询游标",
		When:    "想自定义默认供应商顺位、按场景编排省钱/竞速/轮询策略时",
		path:    "docs/dispatch.md",
	},
	{
		Name:    "protocol",
		Title:   "双模网页抓取供应商插件协议（v1）",
		Summary: "声明式 spec.json、可执行插件 stdio NDJSON 协议与静态商店安全安装契约",
		When:    "开发、调试或打包外部网页抓取供应商插件时",
		path:    "docs/plugin-protocol.md",
	},
	{
		Name:    "development",
		Title:   "构建、验证与发布",
		Summary: "静态可复现编译、分层验证动作与三平台云端发布流程",
		When:    "本地编译、跑全量门禁或准备发版时",
		path:    "docs/development.md",
	},
}

// List returns all built-in guide topics in canonical reading order.
func List() []Topic {
	out := make([]Topic, len(topics))
	copy(out, topics)
	return out
}

// Read returns the bundled Markdown body for one topic name.
func Read(name string) (Topic, string, error) {
	target := strings.ToLower(strings.TrimSpace(name))
	for _, t := range topics {
		if t.Name == target {
			raw, err := euclifetch.EmbeddedDocs.ReadFile(t.path)
			if err != nil {
				return Topic{}, "", exitcode.InternalErr(fmt.Sprintf("读取内嵌指南 %q 失败", target), err)
			}
			text := strings.ReplaceAll(string(raw), "\r\n", "\n")
			return t, strings.TrimSpace(text) + "\n", nil
		}
	}
	return Topic{}, "", exitcode.NotFoundErr("GUIDE_NOT_FOUND", fmt.Sprintf("未知指南主题 %q（运行 efetch guide 查看目录）", name))
}

// ReadAll concatenates all bundled core guide topics.
func ReadAll() (string, error) {
	parts := make([]string, 0, len(topics))
	for _, t := range topics {
		_, body, err := Read(t.Name)
		if err != nil {
			return "", err
		}
		parts = append(parts, body)
	}
	return strings.Join(parts, "\n---\n\n"), nil
}
