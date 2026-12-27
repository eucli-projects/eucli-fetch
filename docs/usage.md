# 配置、抓取与安全写操作

## 1. 便携数据目录解析顺序

1. 显式参数 `--data-dir <DIR>`（最高优先级，空值或指向普通文件时快速失败，绝不回退）；
2. 环境变量 `EFETCH_DATA_DIR`（显式设置但非法时同样快速失败）；
3. 默认同级目录 `<exe目录>/efetch-data/`（零当前工作目录污染）。

## 2. 安装插件与配置凭据

```bash
efetch plugin catalog
efetch plugin install deepseek
efetch config provider-set deepseek --api-keys "YOUR_KEY"
efetch plugin help deepseek
efetch plugin guide deepseek
```

对于需要额外持久配置项的插件（如 Cloudflare 的 `accountId` 或 Bright Data 的 `zone`），可通过 `--option` 写入：

```bash
efetch config provider-set cloudflare --api-keys "CF_TOKEN" --option accountId=YOUR_ACCOUNT_ID
```

## 3. 抓取、批量与归档

```bash
efetch fetch https://example.com
efetch --json fetch --mode render --providers firecrawl,jina https://example.com
efetch fetch --option tavily.extract_depth=advanced https://a.example.com https://b.example.com
efetch fetch --save-dir ./saved-articles https://example.com
```

所有写配置命令均支持 `--expected-version <N>` 乐观锁与 `--dry-run` 预演；单次命令内最多只能有一项 `--*-file -` 消费标准输入。

## 4. 自定义调度策略与默认供应商顺位

```bash
efetch strategy list
efetch strategy set cost-first --algorithm chain --providers deepseek,anysearch --desc "省钱首选"
efetch strategy default cost-first
efetch strategy bind render tavily-only
efetch fetch --strategy cost-first https://example.com
```

完整算法对比、配置文件范例、四层优先级与 O(1) 轮询游标机制请运行 `efetch guide dispatch`（或翻阅 [调度策略体系与自定义编排指南](dispatch.md)）。
