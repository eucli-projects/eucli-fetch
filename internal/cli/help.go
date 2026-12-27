package cli

import (
	"fmt"
	"io"

	euclifetch "eucli-fetch"
	"eucli-fetch/internal/exitcode"
	"eucli-fetch/internal/identity"
)

func printRootHelp(w io.Writer) {
	_, _ = fmt.Fprintf(w, `%s %s - %s

用法:
  %s [全局选项] <命令> [子命令] [参数...]

命令:
  fetch     通过已安装的第三方供应商插件抓取单个或多个网页正文（支持自动降级与原生批量）
  plugin    管理供应商插件（list / catalog / info / help / guide / install / update / import / remove / enable / disable）
  strategy  管理自定义调度策略、默认策略、模式绑定与轮询游标（list / show / set / remove / default / bind / unbind / cursors）
  config    管理便携配置与供应商凭据（show / set / reset / provider-set / provider-remove / path）
  cooldown  查看或手动清理跨进程供应商冷却记录（list / clear）
  modes     列出权威抓取模式表与当前可服务的已安装供应商
  doctor    体检已安装插件清单、配置、离线探针及可选在线验证（--live）
  guide     阅读内嵌离线体系指南及已安装插件实战指南（无参数列目录 / <主题名> / plugin:<id> / all）
  version   输出当前版本号
  help      查看命令操作手册

全局选项:
  --data-dir <DIR>  覆盖便携数据目录（默认 <exe目录>/%s，也可用 %s）
  --json            以结构化 JSON 输出结果与错误
  -v, --version     输出版本号
  -h, --help        显示帮助信息

退出码:
  0  成功
  1  内部 I/O 错误（INTERNAL_ERROR）
  2  参数或选项非法（INVALID_ARGUMENT）
  3  配置或数据目录错误（DATA_DIR_INVALID / CONFIG_CORRUPT / CONFIG_INVALID）
  4  上游抓取、网络或插件源失败（FETCH_FAILED / REGISTRY_FETCH_FAILED / CHECKSUM_MISMATCH）
  5  目标插件、版本或指南不存在（PLUGIN_NOT_FOUND / GUIDE_NOT_FOUND）
  6  并发锁或配置版本冲突（VERSION_CONFLICT / LOCK_TIMEOUT）

查看详情:
  %s help <命令>             例如  %s help fetch
  %s plugin help <插件ID>    查看指定插件支持的参数与专属选项
  %s guide                   浏览主程序体系指南与已安装插件实战指南
`, identity.BinName, euclifetch.Version(), identity.Summary, identity.BinName,
		identity.DataDirSubfolder, identity.DataDirEnvVar,
		identity.BinName, identity.BinName, identity.BinName, identity.BinName)
}

var subcommandHelp = map[string]string{
	"fetch": `用法: efetch fetch [选项] <URL>...

通过已安装的第三方供应商插件抓取一个或多个网页正文。

选项:
  -m, --mode <MODE>            抓取模式：auto(默认) | markdown | text | html | fast | render | stealth | batch
  -f, --format <FMT>           输出格式：markdown(默认) | text | html
  -p, --providers <ID,...>     显式指定供应商插件优先级列表（逗号分隔）
  --strategy <NAME>            内置算法（chain | race | round-robin | single）或自定义策略预设名
  --urls-file <PATH|->         从文件或 stdin(-) 按行读取目标 URL 列表
  --objective <TEXT>           目标导向提取说明（供 Parallel 等支持的插件精准摘录）
  --selector <CSS>             CSS 目标区域选择器（供 Jina 等支持的插件局部提取）
  --max-chars <N>              单文档正文字符上限（超限截断并标记 truncated=true）
  --concurrency <N>            多 URL 单页降级时的最大并发数（默认 4）
  --timeout <MS>               单供应商尝试超时预算（毫秒）
  --deadline <MS>              整次抓取总预算（毫秒）
  --save-dir <DIR>             将抓取结果以 YAML Frontmatter + Markdown 原子落盘到指定目录
  --allow-private              允许抓取本机或内网解析地址（默认 SSRF 守卫拦截，TUN Fake-IP 自动放行）
  --option <plugin.k=v>        传递插件专属选项（可重复，推荐带插件名前缀避免串味）
  --raw                        纯文本模式下仅输出正文内容，省略头部元信息`,
	"plugin": `用法: efetch plugin <子命令> [参数...]

子命令:
  list                       列出已安装插件、版本、启用态与凭据就绪状态
  catalog [--source <SRC>]   浏览插件商店静态索引清单
  info <id>                  查看已安装插件元数据与目录
  help <id>                  查看已安装插件支持的参数、专属选项与调用格式
  guide <id>                 阅读已安装插件附带的离线实战指南
  install <id> [--version V] [--source SRC] [--dry-run]  校验 SHA-256 并安全安装插件
  update [id...] [--all] [--source SRC] [--dry-run]      原子升级并失败自动回滚
  import <zip路径> [--dry-run]                           离线导入本地插件 ZIP 包
  remove <id>                卸载已安装插件
  enable <id>                启用插件
  disable <id>               停用插件`,
	"strategy": `用法: efetch strategy <子命令> [参数...]

子命令:
  list                       展示内置算法、全局默认、模式绑定与全部自定义策略
  show <NAME>                查看策略详情与当前本机已启用插件的实效顺位预览
  set <NAME> --algorithm <chain|race|round-robin|single>
             [--providers <ID1,ID2,...>] [--strict[=true|false]] [--sources <N>]
             [--desc <TEXT>] [--expected-version <N>] [--dry-run]
  remove <NAME> [--force] [--expected-version <N>] [--dry-run]
  default [<NAME> | --clear] [--expected-version <N>] [--dry-run]
  bind <MODE> <NAME> [--expected-version <N>] [--dry-run]
  unbind <MODE> [--expected-version <N>] [--dry-run]
  cursors [--reset [<NAME>]] 查看或重置 O(1) 持久化轮询游标

完整教程与配置范例请运行: efetch guide dispatch`,
	"config": `用法: efetch config <子命令> [选项]

子命令:
  show                       展示当前便携配置（所有密钥自动打码）
  path                       打印当前生效的数据目录与配置文件路径
  set [选项]                 修改全局默认配置（支持 --expected-version 乐观锁与 --dry-run）
    --log-level <LVL>        debug | info | warn | error
    --registry-source <SRC>  自定义插件商店索引地址
    --default-mode <MODE>    默认抓取模式
    --default-format <FMT>   默认输出格式
    --default-strategy <S>   默认调度策略（chain | race | round-robin | single 或自定义策略名）
    --default-max-chars <N>  默认单文档最大字符数
    --default-concurrency N  默认并发数
    --note <TEXT>            备注文本（也可用 --note-file <PATH|->）
  provider-set <id> [选项]   为指定供应商配置 API Key、自定义端点或持久插件选项
    --api-keys <K1,K2>       逗号分隔的单个或多个 API Key（轮换使用）
    --api-keys-file <PATH|-> 从文件或 stdin(-) 读取密钥
    --base-url <URL>         覆盖插件默认 API 端点
    --enabled <true|false>   设置启用状态
    --option <k=v>           设置持久化插件配置项（如 cloudflare 的 accountId 或 brightdata 的 zone）
  provider-remove <id>       删除该供应商本地配置记录
  reset                      重置全部配置为初始默认值`,
	"cooldown": `用法: efetch cooldown [list | clear [plugin-id]]

查看或手动清理跨进程共享的供应商阶梯冷却状态。`,
	"modes": `用法: efetch modes

展示权威抓取模式注册表及各模式下当前已安装且启用的服务供应商。`,
	"doctor": `用法: efetch doctor [--live] [-p <id,...>] [--timeout <MS>]

体检已安装插件的清单、凭据、冷却态与离线探针；传 --live 时对 https://example.com 执行真实在线连通测试。`,
	"guide": `用法: efetch guide [<主题名> | plugin:<id> | all]

阅读内嵌离线体系文档与已安装插件实战指南（无参数显示完整目录）。`,
	"version": `用法: efetch version

输出当前 CLI 版本号（支持 --json）。`,
	"help": `用法: efetch help [子命令]

查看主程序或指定子命令的操作手册。`,
}

func printSubcommandHelp(w io.Writer, sub string) error {
	text, ok := subcommandHelp[sub]
	if !ok {
		return exitcode.InvalidArg(fmt.Sprintf("未知帮助主题 %q（运行 %s --help 查看可用命令）", sub, identity.BinName))
	}
	_, _ = fmt.Fprintln(w, text)
	return nil
}
