# Alva

Alva 是 Go 实现的 AI Agent SDK、可选扩展与桌面/CLI/HTTP 产品。桌面外壳与原生 UI 使用 MyGo 自绘，无 Rust、React 或 npm；WebView 仅用于中间窗口的离线 HTML 内容块（见 [ADR 0013](./docs/adr/0013-module-freeze-and-v1-scope.md)）。

在 Hub 桌面聊天里，助手可用 `alva-visual` 围栏返回自包含 HTML（或项目相对路径），在消息内离线运行；普通 `html` 代码块支持手动预览。

SDK、direct harness 与 Hub 保持独立职责。技术栈决策见 [ADR 0012](./docs/adr/0012-go-native-stack.md)，完整架构与领域词汇见 [ARCHITECTURE](./docs/ARCHITECTURE.md)，v1 范围与实机验收状态见 [JOURNEYS](./docs/acceptance/JOURNEYS.md)。

## 先看地图：L0 → L7

```text
sdk/          L0–L3   第三方可直接使用的可移植 SDK
extension/    L4      可选 Tool / Plugin / Middleware
harness/      L5      BaseAgent 默认配方与可选持久等待
apps/         L6/L7   direct 产品、Gateway、Hub、开发者评测与共享 UI
cmd/          入口    CLI、桌面、HTTP、MCP 桥与 WASIp1 Worker
integration/  横向    外部模型 / 协议 / 引擎适配
platform/     横向    执行 owner / OS 原语 / 存储 / WASM 沙箱
tests/        验证    依赖防火墙、长会话闸、SDK 快照、存储契约与端到端场景
examples/     接入    独立 module 的公开 SDK 示例与独立 WASIp1 插件
tools/        维护    无窗口检查、原生窗口探针与 macOS 打包安装
```

| 层级 | 目录 | 职责 |
|---|---|---|
| L0–L3 | [sdk/](./sdk/AGENTS.md) | `llm/wire`、`kernel/{bus,abi,core}`、`agent/{abi,core,context,memory,security,analytics,graph}`、`sandbox/abi` |
| L4 | [extension/](./extension/AGENTS.md) | 可独立安装的普通 Tool（`planning`、`interaction`、`utility`、`timer`）与 `native/` 会话适配 |
| L4.5 | [integration/](./integration/AGENTS.md) | `integration/engine` 根契约（L4.5）及外部 LLM 协议/Provider/MCP/AEP/引擎适配 |
| L5 | [harness/](./harness/AGENTS.md) | 默认 Plugin、引用/历史/摘要/子会话政策与可选 `durable/` 等待恢复 |
| L6/L7 | [apps/](./apps/AGENTS.md) | direct CLI/Desktop、Gateway、共享呈现 `apps/ui`、只读文件浏览 `apps/projectfiles` 与 Hub 产品 |
| 入口 | [cmd/](./cmd/AGENTS.md) | `alva`、`alva-hub`、`alva-desktop`、`alva-hub-desktop`、`alva-gateway`、`alva-hub-server`、`alva-relay`、`alva-devtools-mcp`、`alva-worker-wasm` |
| 平台 | [platform/](./platform/AGENTS.md) | `host` 执行与审批 owner、`system` 底层原语、`storage` 共享契约/实现与 `sandbox`（wazero + QuickJS-NG） |

实际依赖边界由 [boundaries_test.go](./tests/architecture/boundaries_test.go) 守护：SDK 不依赖上层/横向包、kernel 不反向依赖 agent、共享 UI 不依赖产品或执行 owner、存储选型留在外层装配。

### 可插拔扩展与第三方插件

- 普通扩展工具（`planning.NewTaskTools` / `NewPlanTool`、`interaction.NewTool`、`utility.NewConfigTool` / `NewSearchTool`、`timer.NewTool`）可直接通过 SDK `Builder.Tool` 安装，不强绑原生 Plugin 或 SQLite。
- 第三方插件支持 [Go SDK](./examples/sdk-agent/README.md)、[JavaScript SDK](./integration/protocol/aep/javascript/README.md) 或独立 [WASIp1 模块](./examples/aep-wasm/README.md)。
- 已有项目规范（Agent Skills、指定范围 `AGENTS.md`/`CLAUDE.md`/`GEMINI.md`）可通过默认关闭的 `extension/compatibility` 按需开启。
- 设计包与 Token 单源位于 `docs/design/alva/`（`alva.smallpen` + `requirements/` + `source/export_tokens.py`），同步到 Go Kit `design.json`。

## 快速开始

使用 `.tool-versions` 固定的 Go 工具链，在仓库根目录运行：

```sh
go run -mod=readonly ./cmd/alva --demo --prompt '你好，Alva'
tools/qa/check.sh ui
```

正式版 Hub 桌面需要本机安装 herdr-core（`hc`）。它托管独立的 Hub 进程，可在[关闭桌面后继续运行](./docs/USAGE.md#关闭与恢复工作台)。桌面端可[从模型选择器打开终端](./docs/USAGE.md#从模型选择器打开终端)。GUI 支持多模型。本机 Codex、Claude Code、Pi 和 Antigravity CLI 可直接打开各自的原生 TUI，沿用各自的登录。

已有 herdr 或 herdr-core 终端时，可以[从桌面或 TUI 打开工作台](./docs/USAGE.md#从桌面或终端连接-herdr-工作台)，也可以[部署独立的 Alva Relay](./tools/package/relay/README.md) 从手机浏览器跨网访问指定终端。

常用维护与验收命令见 [AGENTS.md](./AGENTS.md#开发验收与发布)，完整运行、配置、HTTP/CLI、WASM 与数据生命周期说明见 [USAGE.md](./docs/USAGE.md)。

## 许可与历史

采用 [GNU AGPL-3.0-only](./LICENSE) 开源，第三方声明见 [NOTICE](./NOTICE)（含吸收的 yetone/magpie MIT 协议转换切片与 QuickJS-NG）。旧 Rust 实现完整快照保存在 Git 标签 `archive/rust-final-2026-10-18`。
