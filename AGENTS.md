@/Users/smallraw/.codex/RTK.md

# Alva
> Go AI Agent SDK、可选扩展与独立产品。

## 地位

Go 是唯一受维护的实现，module path 为 `github.com/QuincySx/Alva`（根目录 `go.mod`）。
进入代码前先看 [README.md](./README.md#先看地图l0--l7) 和 [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md)。
旧 Rust 实现已归档于标签 `archive/rust-final-2026-10-18`，不重新引入兼容桥或旧路径 alias。

## 逻辑

保留细分职责与依赖方向：稳定 SDK 内核只拥有通用机制，可选行为通过 Tool、Plugin、Middleware 注入。AgentLoop、Graph、EngineRuntime 是不同执行模型，不合成统一 runtime。

- Tool 是模型可调用的能力；Plugin 提供工具、中间件、服务、提示词与命令贡献；Middleware 拦截执行流程。
- SDK 入口在 `sdk/agent/core`，默认 harness 在 `harness`；同名 Plugin 替换对应默认项。
- **按版本装配工具和提示词**。原生 `alva --live` 默认选用 [L5 编程配方](./harness/coding/coding.go)。其他版本按各自任务选择工具和系统提示词。共享实现可以复用，编程策略不加入通用 Builder。[编码评测样例](./examples/prompts/coding.md)仅在显式指定时使用。
- Bus 仅保留类型化能力注册与显式独立 Topic；已知依赖优先构造传参，服务生命周期由 owner 负责。
- direct CLI/desktop 直连 harness/host；Hub core 仅看 `integration/engine` 根契约，具体 adapter 在 `apps/hub/bootstrap` 装配。
- 原始 native facts 与 Hub 产品事实分别持久化；UI/Inspector 是观察者，退订不等于 Stop。
- 共享存储契约贯穿内外：消费者只接端口，选型留在程序/插件装配，禁止具体后端 downcast、SQL 错误协议或失败后默认库 fallback。

## 约束

- **模型请求、上下文与重试策略的强制优先级**：第一，保证任务正确性；第二，保持模型请求前缀的缓存稳定性；第三，节省 Token。目标冲突时按此顺序取舍。
- **依赖边界**：SDK 不得直接或传递依赖 `integration`/`platform`/`extension`/`harness`/`apps`、MyGo 或具体 Provider；kernel 不反向依赖 agent。由 [boundaries_test.go](./tests/architecture/boundaries_test.go) 守护。
- **内核克制**：不将产品默认、权限、凭据、存储后端或可选能力塞入内核；不增加 ad-hoc 默认能力 setter。
- **取消与副作用**：取消须传播并等待真实收尾；未完成进程/回调清理仍由原 owner 持有，不伪报完成、不自动重放副作用。
- **引用与长会话**：文件、媒体、大工具结果、MCP 与历史引用优先；禁止新增全量会话读取（由 [reads_test.go](./tests/architecture/reads_test.go) 守护）。
- **零隐式发现与数据安全**：不隐式发现旧配置、凭据或会话，不删用户数据或外部共享缓存。例外：允许探测本机已安装 Agent CLI（如 `codex`）与 Git 路径和 `--version`，不读其配置/登录/会话，用户显式确认后才启用；macOS 未装命令行工具时不调用 `/usr/bin/git` 占位程序。
- **可选兼容**：`extension/compatibility` 默认关闭，不导入厂商授权/执行政策，不改 SDK 内核。
- **界面文案禁令（Alva 全部产品界面及 SmallPen）**：禁止常驻解释性文案（操作教程、重复按钮含义、实现机制、草稿保留说明、例行免责声明）。优先删掉；必要说明放控件悬停/键盘焦点提示，无合适控件时才用小叹号。常用工具栏用可辨认图标并保留可访问名称与提示。不为了装文案堆卡片、描边或胶囊。字段名、实际数据、待处理错误和需确认后果要清晰可辨。
- **桌面栈边界**：桌面外壳与原生 UI 采用固定 MyGo 自绘；WebView 仅允许作为中间窗口的 HTML 内容块（[ADR 0013](./docs/adr/0013-module-freeze-and-v1-scope.md)），无 Rust/React/npm。保留 QuickJS-NG 固定 WASM 资产的来源、哈希与许可。
- **公开 SDK 面**：仅对外稳定的 `sdk/*` 核心包维护签名快照（`ALVA_UPDATE_GO_SURFACE=1 go test ./tests/architecture` 显式更新）。
- **汇报与提交**：测试、构建、截图、真实窗口与真实模型/外部账户验收分别报告，不互代。小步提交，使用 `feat:`/`fix:`/`refactor:`/`chore:`。维护 AGPL-3.0-only 与第三方许可（见 `LICENSE`、`NOTICE`）。

## 开发、验收与发布

真实模型对比评测逐题设置累计 Token 中断线，默认取开跑前同题、同模型和工具权限下最近一次成功 Pi 对照的两倍；首次测量使用预先记录的探索预算。按输入（含缓存）加输出计量。达到中断线后拒绝该试次的下一次模型请求，保留 Session、用量与独立判卷，记录中断并通知用户。对异常试次先离线检查，避免自动加预算或重跑。

日常开发默认无窗口，测试/造数/首次启动使用临时目录，绝不污染用户正式数据目录。

| 场景 | 命令 |
|---|---|
| 快速按包回归（带缓存，Hub 桌面 6 分片） | `tools/qa/check.sh test ./受影响的包...` |
| 按包竞态回归（`-race -count=1`） | `tools/qa/check.sh race ./受影响的包...` |
| 快速无窗口 UI 回归（带缓存） | `tools/qa/check.sh ui` |
| 生成 8 张工作台明暗/宽窄截图 | `tools/qa/check.sh screenshots`（输出至 `build/qa/screenshots/`） |
| 全界面明/暗/窄窗视觉自检截图 | `ALVA_ADE_AUDIT_DIR=build/qa/ade-audit go test -mod=readonly -tags desktop -count=1 -run TestADEVisualAuditScreenshots ./apps/hub/desktop` |
| 静默原地热更桌面开发预览（不抢焦点） | `bash tools/qa/dev_preview.sh {start\|reload\|status\|stop}`（独立数据目录 `build/qa/dev-preview/data`，保留原窗口坐标/尺寸与页面，改完 UI 用 `reload` 后台平滑替换） |
| 隔离冷启动冒烟 | `tools/qa/check.sh smoke` |
| 全仓 race（分片 Hub 桌面）+ vet + QA 脚本测试 | `tools/qa/check.sh full` |
| 本机更新 Debug 客户端 | `tools/package/macos/install.sh debug`（原子更新 `~/Applications/Alva Debug.app`，不覆盖正式版） |
| 显式 macOS 原生窗口探针 | `python3 tools/qa/native_window.py --run --app hub`（自建临时包并回收） |
| macOS 正式发行打包 | `ALVA_CHANNEL=release tools/package/macos/build.sh`（产物写入 `build/macos/`） |

## 顶层目录地图

| 路径 | 职责 |
|---|---|
| [`sdk/`](./sdk/AGENTS.md) | L0–L3 第三方可直接使用的可移植 SDK（wire/bus/sandbox ABI、kernel、agent、graph） |
| [`extension/`](./extension/AGENTS.md) | L4 可选 Tool / Plugin / Middleware |
| [`harness/`](./harness/AGENTS.md) | L5 BaseAgent 默认配方、引用/历史/摘要策略与可选 `durable/` |
| [`apps/`](./apps/AGENTS.md) | L6 direct / Gateway / 共享 UI（`apps/ui`）与 L7 Hub 产品 |
| [`cmd/`](./cmd/AGENTS.md) | 十六个可执行程序入口及 `cmd/internal` 启动辅助 |
| [`integration/`](./integration/AGENTS.md) | 外部 LLM 协议/Provider、MCP/AEP/CDP 与引擎适配（根 `integration/engine` 为 L4.5 契约） |
| [`platform/`](./platform/AGENTS.md) | 执行/审批 owner、工作区文件、系统原语、共享存储契约/实现与 WASM 沙箱 |
| `tests/` | `architecture`（边界/OOM/SDK 快照）、`storagecontract`、`scenarios`、`extensibility` |
| `tools/` | `qa/`（无窗口检查与原生探针）与 `package/macos/`（Debug 安装与 Release 打包） |
| `docs/` | [ARCHITECTURE](./docs/ARCHITECTURE.md)、[USAGE](./docs/USAGE.md)、[ADR](./docs/adr/README.md)、[JOURNEYS](./docs/acceptance/JOURNEYS.md)、`design/alva/` |
