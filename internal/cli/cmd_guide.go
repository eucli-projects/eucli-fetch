package cli

import (
	"fmt"
	"strings"

	"eucli-fetch/internal/exitcode"
	"eucli-fetch/internal/guide"
)

func (a *appContext) cmdGuide(args []string) error {
	var pos []string
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDoubleDash && arg == "--" {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(arg, "-") && arg != "-" {
			name, inline, hasInline := splitFlag(arg)
			handled, wantHelp, err := a.consumeCommonFlag(args, &i, name, inline, hasInline)
			if err != nil {
				return err
			}
			if wantHelp {
				return printSubcommandHelp(a.stdout, "guide")
			}
			if !handled {
				return exitcode.InvalidArg(fmt.Sprintf("guide 不支持参数 %q", arg))
			}
			continue
		}
		pos = append(pos, arg)
	}
	if len(pos) > 1 {
		return exitcode.InvalidArg("guide 最多接受 1 个主题参数（<主题名> | plugin:<id> | all）")
	}
	if len(pos) == 0 {
		return a.renderGuideIndex()
	}

	target := strings.TrimSpace(pos[0])
	if strings.EqualFold(target, "all") {
		body, err := guide.ReadAll()
		if err != nil {
			return err
		}
		if a.jsonMode {
			return a.writeJSON(map[string]any{"topic": "all", "content": body})
		}
		_, _ = fmt.Fprint(a.stdout, body)
		return nil
	}
	if strings.HasPrefix(strings.ToLower(target), "plugin:") {
		pluginID := strings.TrimSpace(target[len("plugin:"):])
		return a.renderPluginGuide(pluginID)
	}

	topic, body, err := guide.Read(target)
	if err != nil {
		return err
	}
	if a.jsonMode {
		return a.writeJSON(map[string]any{"topic": topic, "content": body})
	}
	_, _ = fmt.Fprint(a.stdout, body)
	return nil
}

func (a *appContext) renderGuideIndex() error {
	coreTopics := guide.List()
	pluginTopics := a.listInstalledPluginGuides()
	if a.jsonMode {
		return a.writeJSON(map[string]any{
			"topics":       coreTopics,
			"pluginGuides": pluginTopics,
		})
	}
	_, _ = fmt.Fprintln(a.stdout, "主程序离线指南目录（运行 efetch guide <主题名> 或 efetch guide all 阅读）:")
	for _, t := range coreTopics {
		_, _ = fmt.Fprintf(a.stdout, "  %-14s %s — %s\n", t.Name, t.Title, t.Summary)
	}
	if len(pluginTopics) > 0 {
		_, _ = fmt.Fprintln(a.stdout, "\n已安装插件实战指南（运行 efetch guide plugin:<id> 或 efetch plugin guide <id> 阅读）:")
		for _, pt := range pluginTopics {
			_, _ = fmt.Fprintf(a.stdout, "  %-18s %s — %s\n", pt.Name, pt.Title, pt.Summary)
		}
	}
	return nil
}
