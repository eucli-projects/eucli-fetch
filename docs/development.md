# 构建、验证与发布

## 1. 本地确定性构建

```bash
go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o dist/efetch.exe ./cmd/efetch
```

## 2. 分层自动化验证

通过统一动作执行器运行：

- 快速本地门禁：`go -C .dev-tools run ./cmd/run-actions --root .. verify-fast`
- 全量离线验收：`go -C .dev-tools run ./cmd/run-actions --root .. verify-all-local`
- 可复现构建校验：`go -C .dev-tools run ./cmd/run-actions --root .. atom-verify-repro-build`
- 同步云端日志档案：`go -C .dev-tools run ./cmd/run-actions --root .. ci-logs-sync`（`ci-route` 跑完亦会自动归档；单仓落 `.ci-logs/`，多分支开发空间落外层 `runtime/ci-logs/`）

## 3. 云端发布

主程序本体通过 `.github/workflows/release.yml` 构建三平台静态二进制并接入 `eucli-cli-release` 静态索引；第三方抓取插件源码、静态商店索引与各插件 Release 独立托管于 `eucli-projects/eucli-fetch-plugins`。
