# 调度策略体系与自定义编排指南

> 上级目录：[文档总索引](README.md)

`efetch` 内置完整的**多供应商网页抓取调度策略体系**，支持通过便携配置文件 `config.json` 或 `efetch strategy` 子命令，在不改代码的前提下自由编排派单算法、供应商优先顺位、按模式绑定策略以及跨调用轮询均衡。

## 一、四种内置派单算法对比

| 算法名 | 派单行为 | 成本特征 | 容灾方式 | 典型适用场景 |
| --- | --- | --- | --- | --- |
| `chain` | 按优先级依次抓取，首家返回通过可读性门禁的正文即停止（默认） | 正常仅消耗第 1 家额度 | 超时、限流、报错或乱码自动冷却并顺延下一家 | 常规推荐：主力低成本引擎优先，其余供应商无缝兜底 |
| `race` | 对每个目标 URL 同时并发派发前 `N` 家（默认 2 家），**首个返回可读正文后立即取消其余在途请求** | 并发派发 `N` 家，首达即止 | 若先响应的报错或乱码则继续等待其余候补直到成功 | 对单页延迟极度敏感的交互式抓取与高时效场景 |
| `round-robin` | 每次调用按持久化游标旋转候选顺位，由不同供应商轮流打头阵；失败后按旋转链顺延容灾（多链接并发时还会按链接顺位分散压力） | 每次正常仅消耗 1 家，跨调用均匀分摊 | 首位失败无缝顺延旋转后的下一位 | 多家都有免费或包月额度，希望均匀分摊并防单家限流 |
| `single` | 仅派发排在首位的 1 家供应商，成败均不向后续供应商切换 | 严格单次消耗 | 不切换（快速暴露单源状态） | 精准验收单家抓取质量或严格锁定配额上限 |

> 注：网页抓取每个 URL 产出一份规范正文，不涉及多搜索结果列表的排名融合，因此不设搜索专用的 `fused` 算法；其余调度模型与 `esearch` 100% 同构。

## 二、命名策略预设与四层优先级解析

你可以在 `config.json` 中定义任意套**命名策略预设**（`strategies`），每套预设由 5 个简洁字段组成：

- `strategy`（必填）：底层派单算法（`chain` / `race` / `round-robin` / `single`）
- `providers`（可选）：按优先顺位排列的供应商插件 ID 列表
- `strict`（默认 `false`）：
  - `false`（**推荐，自动容灾补位**）：优先按 `providers` 顺位尝试，未列出的其余已启用且支持当前模式的插件按字母序自动接在后面兜底；
  - `true`（**严格白名单**）：仅允许调用 `providers` 名单中的供应商，绝不越权触碰名单外的其他插件（开启时 `providers` 不可为空）。
- `sources`（可选）：`race` 算法的并发竞速源数（0 表示使用默认 2 家）
- `description`（可选）：给人与 AI Agent 阅读的策略用途说明

### 四层生效优先级（从高到低）

1. **单次 CLI 参数**：`-p/--providers` 永远强制锁定本次供应商列表；`--strategy <名称>`（可填内置算法名或自定义预设名）覆盖一切配置默认。
2. **模式专属绑定（`modeStrategies`）**：针对解析后的具体抓取模式（如 `markdown`、`render`、`stealth`、`batch`、`fast`）绑定的策略，优先生效。
3. **全局默认策略（`defaultStrategy`）**：全局兜底指向某内置算法或自定义预设。
4. **模式权威内置默认**：若以上皆未设置，自动回归 `efetch modes` 中各模式自身的内置策略（`chain`）。

## 三、配置文件范例（`config.json`）

以下示例完整展示了「省钱首选」「低延迟竞速」「多源轮询均摊」「严格单源」四套策略及按模式绑定写法（旧版 `config.json` 零改动自动兼容）：

```json
{
  "version": 5,
  "logLevel": "info",
  "defaultMode": "auto",
  "defaultFormat": "markdown",
  "defaultStrategy": "cost-first",
  "strategies": {
    "cost-first": {
      "description": "省钱主力：先跑 DeepSeek，失败切 AnySearch，其余已启用插件自动兜底",
      "strategy": "chain",
      "providers": ["deepseek", "anysearch"],
      "strict": false
    },
    "fast-race": {
      "description": "极速竞速：并发抢答前 2 家，谁先返回可读正文立刻取消另一家",
      "strategy": "race",
      "providers": ["anysearch", "deepseek", "tavily"],
      "sources": 2
    },
    "even-quota": {
      "description": "跨调用均匀轮询三家主力额度，单家故障自动顺延下一家",
      "strategy": "round-robin",
      "providers": ["anysearch", "deepseek", "tavily"]
    },
    "tavily-only": {
      "description": "严格锁定仅用 Tavily（例如复杂动态页或原生批量）",
      "strategy": "single",
      "providers": ["tavily"],
      "strict": true
    }
  },
  "modeStrategies": {
    "markdown": "cost-first",
    "render": "tavily-only"
  }
}
```

## 四、跨调用轮询游标与 O(1) 永不膨胀机制

使用 `round-robin` 时，程序会在便携数据目录下维护一份极简状态文件 `dispatch-state.json`：

- **原地覆写、绝不追加流水**：每个轮询作用域只保存 1 个取模后的整数 `nextIndex`（恒落于 `[0, N-1]`）和 1 个时间戳 `updatedAt`，无论累计调用一千次还是一亿次，文件体积始终恒定在几百字节内，**绝不会随调用次数膨胀**。
- **跨进程锁保护**：与 `cooldowns.json` 共用便携数据目录文件锁和原子落盘机制，多终端并发调用不踩踏、不损坏。
- **自动清理无残留**：执行 `efetch strategy remove <NAME>` 或 `efetch config reset` 时会自动删除对应废弃游标；也可随时运行 `efetch strategy cursors --reset` 手动归零。

## 五、常用命令速查

```bash
# 查看内置算法、当前默认、模式绑定与全部自定义策略
efetch strategy list

# 创建或更新命名策略（支持 --dry-run 预演与 --expected-version 乐观锁）
efetch strategy set cost-first --algorithm chain --providers deepseek,anysearch --desc "省钱首选"
efetch strategy set fast-race --algorithm race --providers anysearch,deepseek --sources 2
efetch strategy set even-quota --algorithm round-robin --providers anysearch,deepseek,tavily

# 查看策略详情及当前本机已启用插件的实效顺位预览
efetch strategy show cost-first

# 设为全局默认策略，或单独绑定到某个具体抓取模式
efetch strategy default cost-first
efetch strategy bind render tavily-only

# 单次抓取临时选用任意自定义策略或内置算法
efetch fetch --strategy even-quota https://example.com
efetch fetch --strategy race https://go.dev/doc/go1.24

# 解除模式绑定、删除策略（被引用时须先解绑或显式 --force）、重置轮询游标
efetch strategy unbind render
efetch strategy remove fast-race --force
efetch strategy cursors --reset
```
