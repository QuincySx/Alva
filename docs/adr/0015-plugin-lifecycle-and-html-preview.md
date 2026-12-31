# ADR 0015 插件生命周期管理与右栏隔离 HTML 预览

- Status: Accepted
- Date: 2026-12-26
- Amends: [ADR 0013](./0013-module-freeze-and-v1-scope.md) §2（“WebView 只用于中间窗口 HTML 内容块”）

2026-12-26 根据产品需求，Alva 需要支持真实的本地/第三方插件安装、原子升级、卸载、启停，以及 Artideck / SmallPen 等协作工件的双向交互与富可视化兼容。本 ADR 确定 Hub 产品层插件生命周期模型，并有条件修订 ADR 0013 §2 以允许右栏插件提供可选的隔离离线 HTML 预览。

## 1. Hub 产品层插件包模型与单一真源

- **清单职责分离**：`extension/loader` 的 `alva.toml` 继续专用于 WASM/JS/Python 运行时 AEP 扩展；Hub 产品插件统一使用 `alva-plugin.json`（`schema_version: 1`），声明 `id`、严格 SemVer `version` / `min_alva_version`、能力集合、目标平台二进制 SHA-256、文件完整 SHA-256 表、`skill`、`mcp`、`right_panel` 与 `effects`。
- **两阶段无 TOCTOU 安装与升级**：
  1. `InspectInstall` 使用 `*os.Root` 在私有 `0700` 暂存目录校验包体积（`<=32 MiB`）、文件数（`<=256`）、零符号链接、全部 SHA-256 与版本约束，**不执行任何插件代码**，返回带过期时间的 `staging_token`、指纹及版本/能力差异回执。
  2. `CommitInstall` 仅提交该已校验暂存目录至不可变目录 `<DataDirectory>/plugins/packages/<id>/<version>/<digest>/`，在 SQLite `hub_installed_plugins` 中以 `revision` CAS 原子切换活跃代指针（失败自动回滚暂存晋升），**不使用共享可变二进制软链接**。
- **权限与数据隔离**：
  - 升级时若二进制/SKILL 指纹变化或能力扩展，自动失效旧指纹授权并要求用户显式重新确认。
  - 外部 Agent（Claude Code / Codex / DeepSeek Harness / Pi）通过稳定的 `alva-hub plugin-exec --plugin <id> --workspace <dir> -- <args...>` 入口解析活跃代并持有进程租约，升级/卸载前先排干租约。
  - 升级与卸载**绝不修改或删除**用户工作区目录中的业务数据（`.alva-deck/`、`.ailoom/`、`wiki/`、`*.smallpen/.alva-reviews.json`）。

## 2. 修订 ADR 0013 §2：右栏插件默认原生 MyGo，允许可选隔离 `html.v1` 预览

窗口外壳、消息列表、输入框、设置页、右栏标签栏以及插件底部动作栏继续 **100% 使用 MyGo 原生自绘**。已安装插件的右栏面板按以下层次渲染：

1. **原生渲染优先**：内置编译型渲染器（`artideck.v1` / `smallpen.v1` / `ailoom.v1`）与通用声明式原生渲染器（`declarative.v1` / `alva.panel.v1`）均按已安装且启用的插件包状态动态门控，作为默认零进程开销的高速路径。
2. **可选隔离 `html.v1` 预览（修订 ADR 0013 §2）**：当插件提供离线 HTML 视图（如设计稿页面预览、交互式画板/白板可视化预览）时，右栏允许用户在 `原生 / HTML` 之间显式切换，并复用现有 `html_preview_host_desktop.go` 的隔离沙箱：
   - **完全断网与零宿主访问**：必须通过 `alva-html://preview` 协议、Untrusted 页面、临时会话、`HTMLPreviewCSP` 内容断网规则与 `htmlPreviewPreload` 加载（禁用 WebRTC、文件选择器、下载、新窗口与外部导航）。
   - **禁止通用 JS→Go RPC**：WebView 内页面不得直接调用 Alva API 或向会话发送消息；所有影响草稿、磁盘或 Agent 轮次的动作按钮（`写入草稿`、`提交反馈`、`提交并发送`）必须由 Alva 宿主在 WebView **外部**使用原生 MyGo 绘制。
   - **单活 WebView 交接与稳定布局**：维持全窗口最多 1 个活跃 WebView 的内存预算——右栏激活 `html.v1` 预览时自动停止中间窗口活跃 WebView（保留其静态截图），右栏切换回 `原生`、停用或关闭时自动捕获静态截图并销毁 WebView；预览切换与自动打开均不得改动右栏分栏宽度。

## 3. 双向交互安全边界

- 插件与 Agent 的双向反馈通过项目目录 `.alva-deck/` 的 `*os.Root` 约束事件日志与并发可取消 stdio MCP（`deck_wait_feedback` / `deck_ack_feedback` / `deck_apply_feedback`）闭环。
- 面向 Agent 的自动送达使用宿主构造的结构化 `artideck.feedback.v2` 信封（仅含选项 ID、有界用户批注与工件修订指纹，不直接拼接不可信的工件标题/标签），经由产品层单一原子 `SubmitArtifactFeedback` 路由，且绝不自动解除无关的审批或问答等待。

## 4. 两级 WebView 分舱：L1 零 Bridge 临时预览 vs L2 受管主舞台小程序（2026-12-31 修订）

为支持动画工作室、视频工作流、自定义看板等需要 60fps 内部状态同步与统一撤销栈的垂直应用，同时守住临时内容沙箱与原生优先红线，本节确立严格的两级 WebView 权限分舱：

| 分舱级别 | 协议与来源 | 权限与 Bridge 边界 | 适用场景 |
| --- | --- | --- | --- |
| **L1（临时/离线只读预览）** | `alva-html://preview` | 延续 §2 完全断网与**零 Bridge**（`HTMLPreviewCSP` + 禁用 WebRTC/文件选择器，禁止暴露 `window.alva` 或任何 JS→Go RPC） | 聊天流 `alva-visual` 临时卡片、右栏 `html.v1` 离线预览 |
| **L2（受管主舞台小程序）** | `alva-app://<plugin-id>` | 仅限经两阶段校验并获人类显式签字安装的受管插件包（`alva-plugin.json` `schema_version: 1` 原地扩展 `stage:miniapp`、`miniapp` 与 `requires`）；注入冻结的极窄 `window.alva` Bridge | 占据中间主舞台的受管垂直小程序（右侧保留原生伴随 AI 对话栏） |

L2 受管主舞台小程序强制满足以下硬边界：

- **声明式静态资源与主题注入**：`GET /app/<relpath>` 严格通过 `*os.Root` 读取已安装不可变 `PackageDir` 且校验路径存在于 `manifest.files`（拒绝未声明文件、符号链接与路径穿越），附加 L2 `MiniappCSP`、`X-Content-Type-Options: nosniff` 与 `Cache-Control: no-store`；`GET /alva-tokens.css` 注入明暗主题 CSS 自定义变量（`--alva-*`），不强制拦截创意类小程序自有样式。
- **只读本地媒体 Range 直出（零 base64 过桥）**：`GET /media/<relpath>` 严格通过 `*os.Root` 限制在工作区内清单声明的 `state_dirs` 与 `media_dirs`（拒绝 `.git`、符号链接与越界路径），经 `http.ServeContent` 原生支持 HTTP `Range`（`206 Partial Content`）。
- **极窄受控 `window.alva` Bridge（`POST /_alva/*`）**：每次调用强制校验每会话随机 `X-Alva-Bridge-Token`（常量时间比对）、`application/json` 与请求体上限，并在预加载脚本中冻结 `window.alva` 及移除 WebRTC / 文件选择器逃生通道：
  - `alva.state`（`read` / `write` / `list`）：通过 `*os.Root` 严格限定在工作区 `state_dirs`（默认 `.alva/apps/<id>`），采用临时文件 + 原子重命名写入并限制体积（`<= 4 MiB`）。
  - `alva.host.catalog`：只读返回去敏资源摘要（`ID` / `Name` / `Kind` / `Status` / `Capabilities`），**绝不暴露 API Key、Token 或凭据**。
  - `alva.tool.invoke`：严格对照 `manifest.requires.tools` / `manifest.requires.mcp` 白名单门控（未声明一律 `403`），强制并发上限、会话关闭自动取消与输出体积上限（`<= 512 KiB`）。
  - `alva.chat.stageDraft`：仅将有界文本（`<= 32 KiB`）与可选引用写入原生伴随对话草稿区，**绝不静默自动发送**。
  - `alva.ui`（`toast` / `setLivePill`）：仅接收有界纯文本与进度（`0..100`），禁止传入任意屏幕坐标。
- **升级扩权强制重签与单活 WebView 预算**：升级时若 `miniapp`（`entry` / `state_dirs` / `media_dirs`）或 `requires`（`mcp` / `connectors` / `tools`）发生扩展，自动失效旧授权并强制用户重新确认。L1 与 L2 共享**全窗口最多 1 个活跃 WebView**的内存预算；聊天流、Diff、终端、文件、设置、逃生舱顶栏与右侧伴随对话栏继续 100% 保持纯 MyGo 原生自绘。
