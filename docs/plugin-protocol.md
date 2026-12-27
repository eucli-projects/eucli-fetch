# 双模网页抓取供应商插件协议（v1）

`eucli-fetch` 与 `eucli-search` 共享同构的双模插件架构：

## 1. 插件包结构

- **`declarative`（声明式包）**：包含 `manifest.json`、`spec.json` 与 `guide.md`，跨平台零编译，由宿主统一执行 HTTP 渲染、鉴权注入、业务码校验与响应映射。
- **`executable`（原生可执行包）**：包含 `manifest.json`、平台二进制（`bin/...`）与 `guide.md`，通过 stdin/stdout 单行 NDJSON（`hello` → `ready` → `fetch`/`batch` → `result` → `stop`）通信。

## 2. 声明式扩展能力

- **鉴权方式**：支持 `authHeader`（如 `Bearer` / `x-api-key`）、`authBasicUser: true`（HTTP Basic Auth 以 API Key 作用户名）、`authQueryParam` 与 `authBodyField`。
- **模板插值**：支持 `{url}`、`{urlEncoded}`、`{mode}`、`{format}`、`{objective}`、`{selector}`、`{maxChars}`、`{timeoutSec}`、`{option.<k>}`、`{config.<k>}` 及管道回退表达式 `{option.zone|config.zone}`；JSON 体支持类型化令牌 `$urls`、`$format`、`$objective`、`$selector`、`$maxChars`、`$timeoutSec`、`$option:<k>`、`$config:<k>`。
- **单页与批量响应**：单页支持 `plainTextBody` 或 `extractContentPath` / `extractTitlePath` 等点路径；批量支持 `documentsPath` + `docFields` 与 `failedPath` + `failedFields` 显式上报单条失败。

## 3. 统一两级说明书

- 一级参数速查：`efetch plugin help <id>` 由宿主从 `manifest.json`（含 `options[]`）与 `spec.json` 统一渲染，杜绝插件自造格式。
- 二级实战指南：`efetch plugin guide <id>` 或 `efetch guide plugin:<id>` 原样输出插件内嵌的四节标准 `guide.md`。
