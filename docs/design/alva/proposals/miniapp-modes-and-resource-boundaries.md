# 全局资源池、模式边界与主舞台小程序容器（设计提案）

2026-12-31 · 状态：设计提案（涉及 WebView Bridge 部分须经正式 ADR 修订 [ADR 0015](../../../adr/0015-plugin-lifecycle-and-html-preview.md) 后落地）

相关文档：[ADR 0013](../../../adr/0013-module-freeze-and-v1-scope.md) · [ADR 0015](../../../adr/0015-plugin-lifecycle-and-html-preview.md) · [生成式界面与插件边界](./genui.md) · [三层插件契约](./unified-plugin-contract.md) · [Bot 协作共识](../bot-collaboration.md)

---

## 一、背景与验证结论

结合当前仓库代码审计与外部产品实证（Cursor 2.1 下架用户自定义 UI 模式、Roo Code 角色级工具白名单、Alma 军团/看板/自动驾驶、DeepSeek Harness 自生长模式），确定以下四条核心架构结论：

1. **不把“手工拼装顶层模式 UI”甩给用户**：顶层模式代表不同的主舞台与执行范式，由系统精雕或以完整垂直包形式提供；撤销与 Bot 心智重叠的自定义顶层模式创建器（`buildWorkspaceModeCreator`）。
2. **连接与凭据收口到全局资源池，消费方只做最小权限引用**：Provider、外部通讯平台（飞书/Telegram/GitHub）、MCP/AEP 插件、算力机器与远程通道在全局配一次；各模式、Bot 与工作流只按 ID 引用与路由绑定，绝不复制密钥或越权。
3. **复杂垂直应用采用「整块主舞台小程序」，不由宿主硬拆多槽位**：动画工作室、视频剪辑台、软件工厂看板等强耦合应用需要 60fps 内部状态同步与统一撤销栈，且受限于全窗单活 WebView 内存预算（ADR 0015）。将整块中间主区交给单活沙箱小程序自行管理内部布局，比宿主硬拆多槽更稳、外壳改动更小，也最大化释放 AI 自主创建与迭代界面的能力。
4. **严格守住安全与数据契约，视觉样式宽松不强管**：宿主默认向小程序注入设计变量（`alva-tokens.css`）和明暗主题态，供管理台/看板无缝融入；允许动画/剪辑/创意类小程序自由使用独立视觉风格。权限、文件隔离、安装升级审批和工程数据落盘则作为不可妥协的硬边界。

---

## 二、全局资源池 vs 局部消费方（所有权边界）

遵循「**全局管连接与审批，局部管角色与路由，权限只收缩不越权**」：

```text
[全局设置 · 资源池与安全底线]（集中管凭据、验活、宿主审批，只配一次）
  ├── 模型与引擎池 (host:models / host:agents)
  │     └── Provider API Key/轮换、本地外部引擎（Codex / Claude Code / Pi / Alva）
  ├── 外部平台连接器 (host:connectors)
  │     └── 飞书应用（AppID/AppSecret/SigningSecret）、Telegram Bot、GitHub、Webhook
  ├── 扩展与插件注册表 (host:plugins)
  │     └── MCP 服务器（stdio/HTTP + OAuth + 宿主审批）、AEP 插件、UI/小程序包
  ├── 算力与远程基建 (host:machines / host:remote)
  │     └── 本机/远程主机（硬件负载、工具链、CUA 桌面操控）、alva-relay / 私网直连
  └── 全局安全红线
        └── 禁止路径、高危操作审批门禁、默认费用/Token 上限、外观与数据目录

        ▼  只传递 ID 引用 + 显式白名单策略（绝不向消费方暴露原始密钥）

[消费方 · 各顶层模式与 Bot 私有配置]
  ├── 编码工作台   ──▶ 默认模型引用 + 编码类 MCP/Skills + Worktree 策略 + 输入栏轻量挡位（Plan/权限）
  ├── 极简助理     ──▶ 默认模型引用 + 联网/文档类 MCP + 个人记忆开关
  ├── Bot（可多个）──▶ 独立人设/提示词 + Skills + IsolatePlugins(MCP/AEP IDs) + 绑定外部平台双向会话
  ├── 软件工厂     ──▶ 竞速引擎池 + 独立只读审查模型 + Token/费用硬熔断 + 绑定外部平台异步通知/审批
  └── 垂直小程序   ──▶ 仅能调用在包清单中声明并获人类审批的后端工具/MCP 与受限项目数据目录
```

### 概念切分（消除用户困惑）

| 概念 | 负责什么 | 谁来创建 |
| --- | --- | --- |
| **顶层 Mode** | 主舞台交互形态、默认底座能力与专属设置（编码 / 助理 / Bot 团队 / 自动化·软件工厂） | 官方内置或经审批安装的完整模式包 |
| **Bot（`CompanionProfile`）** | 独立身份、系统提示词、默认模型、私有 Skills、`IsolatePlugins`、记忆边界、外部平台（如飞书群）绑定 | 用户自由新建、编排 |
| **输入栏挡位** | 单会话内的轻量执行姿态切换（如只读 `PlanMode` / 权限挡位） | 用户随时一键切换，不污染顶层导航 |
| **主舞台小程序（Mini-App）** | 垂直领域完整工作台（动画工作室、视频工作流、自定义看板/仪表盘等），自带内部布局与状态 | 官方内置、第三方包，或由 Creator AI 生成并经人类签字安装 |

---

## 三、主舞台「小程序容器」架构（ADR 0015 修订草案）

### 1. 桌面外壳保持极简 3 栏，核心高频永远纯原生

直接复用现有 `apps/hub/desktop/app_desktop.go` 的 3 栏骨架，不做复杂的多槽位拖拽重构：

```text
┌──────────┬─────────────────────────────────────┬──────────────────┐
│ 左导航栏 │             中间主舞台               │  右侧伴随栏       │
│ (可折叠) │  · 高频基础页：100% 纯 MyGo 原生     │  · 常规模式：资料 │
│          │    (对话 / Diff / 终端 / 文件 / 设置) │    / Diff / 面板 │
│          │  · 垂直小程序：单活隔离 WebView      │  · 小程序模式：   │
│          │    (内部自由分区、60fps、统一 Undo)  │    原生 AI 对话栏 │
└──────────┴─────────────────────────────────────┴──────────────────┘
```

- **原生优先红线**：聊天流、代码 Diff、终端、文件浏览、设置页、底部状态条与 Notch HUD 始终保持 100% 纯 MyGo 原生自绘（零 WebView 启动延迟与内存开销）。
- **单活 WebView 预算不变**：全窗口最多同时保持 1 个活跃 WebView；切换离开小程序时按既有机制捕获静态截图并按预算挂起/释放。
- **伴随 AI 对话**：当中间主舞台运行小程序（如动画工作室）时，右侧原生对话栏可随时保持可见，用于口述修改作品数据或直接要求 Creator AI 迭代小程序本身。
- **浮层与实时状态不占槽位**：瞬时反馈走原生 `c.Toast`；窗口内常驻进度/运行态走宿主管控的底部状态条或单队列 Live Pill（不允许小程序传任意坐标遮挡角位按钮）；跨窗口常驻态复用现有 `notch_panel_desktop.go` HUD。

### 2. 受控 `window.alva` Bridge 契约与两级 WebView 分舱

- **两级 WebView 权限严格分舱（修订 ADR 0015 §2 的前提）**：
  - **受管小程序 WebView（L2）**：仅限经人类签字安装的受管小程序包（`alva-plugin.json` `schema_version: 1` 原地扩展 `miniapp` 与 `requires` 块，无历史发版负担，不维护双版本兼容桥）获得下表受控 `window.alva` 接口。
  - **临时内容 WebView（L1）**：聊天流里的临时 `alva-visual` 卡片与右栏离线预览继续严格维持 ADR 0015 零 Bridge 断网沙箱，绝不与受管小程序混用同一权限级别。

小程序前端运行在零直接系统权限的离线隔离沙箱内（禁止直接访问宿主机文件系统、任意 Shell 或未声明公网）。宿主仅注入极窄、强类型的 `window.alva` 接口：

| 命名空间 | 能力 | 安全约束 |
| --- | --- | --- |
| `alva.state` | `read / write / watch` 小程序专属状态与工程文件 | 宿主通过 `*os.Root` 严格限制在当前工作区内的声明目录（如 `.alva/apps/<id>/` 或清单声明的 `state_dirs`），原子写入，限大小 |
| `alva.host` | `catalog(kind)` 只读枚举 `models / agents / workspaces / machines / connectors` | 只返回 ID、名称、状态、能力摘要；**绝不暴露 API Key、Token、私有凭据或无关目录** |
| `alva.tool` | `invoke(name, args)` 调用后端能力 | **仅允许调用该包 `alva-plugin.json` `requires` 中显式声明且经人类审批通过的 MCP / CLI / AEP 工具**；高危副作用仍触发宿主机审批；限定并发与返回体积上限，页面挂起/关闭时自动取消在途请求 |
| `alva.chat` | `stageDraft(text, contextRef)` | 只把结构化摘要与当前选中引用写入伴随对话草稿区，**不静默自动发送**（除非走显式授权的反馈提交契约） |
| `alva.ui` | `toast(msg)`、`setLivePill(spec)` | 仅提交纯文本与进度数据，位置与堆叠由宿主统一控制 |

- **大媒体直出流与宿主机逃生舱**：
  - 动画/视频/音频等大体积本地素材严禁通过 JSON RPC base64 过桥，统一经只读自定义协议（如 `alva-app://<id>/media/...` 经 `*os.Root` 支持 HTTP `Range` 切片）直出。
  - 宿主原生顶栏始终保留逃生舱操作（**重载 / 退出小程序 / 查看原始工程文件 / 回滚上一版本**），小程序白屏或卡死不影响主窗口运行。
- **清单契约与导航入口收口**：
  - 直接在现有 `alva-plugin.json`（`schema_version: 1`）原地新增 `miniapp`（入口、图标、标题、`state_dirs`、默认伴随对话态）与 `requires`（显式依赖的全局 `mcp / connectors / tools` ID）；升级扩权继续沿用 ADR 0015 指纹失效强制重签。
  - 顶栏模式条固定只留核心官方顶层形态（`编码 / 助理 / 团队 / 值守`），不塞入自定义新建按钮也不被多小程序撑裂；已安装的主舞台小程序统一收进左侧栏轻量「应用 / 工作台」分组（最多允许置顶 1–2 个），历史遗留自定义 `mode.json` 仍做兼容读取兜底。

### 3. 主题注入与自由度

- 宿主默认注入源自 [tokens.css](../../alva.smallpen/tokens.css) 的 CSS 变量与 `data-theme="light|dark"` 属性，并在系统切换明暗主题时同步更新。
- 提示词鼓励管理台、表单、看板类小程序直接使用 `var(--alva-*)` 以融入主壳；**不强制拦截自定义 CSS**，允许动画工作室、暗色剪辑台、创意画布保留自身视觉语言。

### 4. UI 与业务数据彻底分离

- 小程序仅作为视图和交互编辑器；所有业务事实（如 `.alva/boards.json`、动画工程 `timeline.json`、分镜状态）必须以结构化文件落盘在项目目录中。
- 后端 Coding Agent（Alva / Claude Code / Codex）与前端小程序读写同一份工程文件并监听变更；AI 任意次重写升级小程序 UI 均不丢失业务数据。

---

## 四、AI 自生长（Creator）与软件工厂闭环

### 1. Creator 模式：AI 自动创造与迭代小程序/模式包

复用现有 [product/plugins.go](../../../../apps/hub/product/plugins.go) 的两阶段安装与不可变代际切换机制：

1. **需求表达**：用户用自然语言描述工作流（例：“建一个短视频工作流，接 ffmpeg、素材目录、飞书审片通知，做一个带时间轴和分镜看板的工作台”）。
2. **只读感知**：Creator 读取 `host.catalog` 摘要了解本机已配好的模型、引擎、飞书连接器、MCP 与算力机器（零密钥可见）。
3. **生成与自检**：AI 产出版本化包（`alva-plugin.json` `schema_version: 1` + `mode.json` + `SKILL.md` + 后端 MCP/AEP 脚本 + 小程序前端），并在隔离临时目录执行宿主机 dry-run 自检（**零真实凭据、零公网、强制超时杀进程组**，防止缺陷包在审批前污染宿主机）。
4. **人类签字闸门（防权限自举）**：调用 `InspectInstall` 展示精确的权限差异、将绑定的外部连接器与文件 SHA-256 指纹；**人类显式确认后**执行 `CommitInstall` 原子生效，支持一键回滚到上一代。
5. **持续迭代**：用户在使用中直接于侧边对话栏口述改进需求（增删功能、修体验、改校验规则），重复步骤 3→4 即可原地演化。

### 2. 外部连接器安全边界（IM 入站与远程审批）

- **`AllowedSenders` 默认 Fail-Closed**：绑定外部平台（飞书/Telegram）时，发送者白名单为空绝不放行全群，仅允许显式配置的发送者或已绑定 Owner 触发执行。
- **远程高危动作审批闭环**：外部 IM 入站触发写文件、执行命令或部署等副作用时，绝不静默升级为自动全权，统一挂起并向对应渠道下发带防重放签名与有效期的审批卡片（或按配置默认降级只读）。
- **连接器吊销级联**：全局禁用或删除连接器时，下游 Bot 与软件工厂绑定立即置灰报错，不静默回落。

### 3. 软件工厂模式（过夜自动验证 / 演化搜索）

作为官方标杆模式之一，复用全局资源池 + 隔离 Worktree + 看板数据文件：

- **自然语言验收 → 宿主机 dry-run 校验器**：由 LLM 读仓库推导校验命令并在宿主机干跑自检通过后锁定；
- **多引擎并行隔离 Worktree**：从全局引擎池并发调度 Coding Agent，主分支全程零写入；
- **双裁判门禁**：宿主机真实校验退出码（硬门禁）+ 独立只读盲审评估代码简洁度（软门禁）；
- **Git 机械棘轮**：更优且更简洁的改动推进前沿，失败或退步自动回退并归档至隐藏 Git ref（`refs/alva/attempts/<id>`），失败教训写回下一轮上下文；
- **看门狗 + 三道硬止损 + 飞书通知**：每次运行强制设定 **最大迭代轮次 + 累计 Token/费用中断线 + 单轮超时** 三道硬闸，触发任一道立刻停机、保留 `refs/alva/attempts/<id>` 现场并通过全局已配置的飞书/Telegram 连接器向用户发异步摘要与审批回执，绝不过夜空转。

---

## 五、当前仓库底座审计断层与分阶段落地顺序

### 当前已核实的 5 处底层断层（实施前须优先修补）

| 序号 | 位置 | 现状问题 | 修复方向 |
| --- | --- | --- | --- |
| 1 | [assembly.go:743-786](../../../../apps/hub/bootstrap/assembly.go#L743-L786) | `modeID == hub.ModeIDCoding` 仍与非编码模式走双分支，尚未完全合并为同一套策略解析，且 `ValidateWaitRecipe` 需同步校验 Mode 侧隔离策略 | 统一所有模式（含 `coding`）走同一策略路径，并与 `ValidateWaitRecipe` 保持配方一致 |
| 2 | [product/modes.go:75-97](../../../../apps/hub/product/modes.go#L75-L97) | 已新增 `IsolatePlugins` 开关，但非编码模式仍保留 `!policy.EnableCoding \|\| policy.IsolatePlugins` 兼容分支 | 给内置非编码模式显式设 `IsolatePlugins: true`，收敛为单一 `if policy.IsolatePlugins` 判断 |
| 3 | [modes.go:53-60](../../../../apps/hub/modes.go#L53-L60) & [workspace_modes_desktop.go:772](../../../../apps/hub/desktop/workspace_modes_desktop.go#L772) | `RightPanels`、`ComposerControls` 在 UI 中 0 处读取；`buildWorkspaceModeCreator` 与 Bot 概念重叠 | 清理未接线的冗余 UI 声明字段，下线手工拼装顶层模式创建器（保留历史 `mode.json` 兼容兜底），插件隔离收口至 Bot 设置 |
| 4 | [extension/toolcalling/tool_search.go](../../../../extension/toolcalling/tool_search.go) & [assembly.go](../../../../apps/hub/bootstrap/assembly.go) | `ToolSearchOnly` 尚未接入平铺可选工具；且实测证实**绝不可对自调 `Guard.Authorize` 的 `aep_<hex>` / `mcp` 二次套壳 `call_tool`**（会在持久化审批下触发 3 连审批弹窗） | 仅针对不自调 `Guard.Authorize` 的平铺可选工具（或同工具名延迟展开）接入延迟发现；`aep_<hex>` / `mcp` 保持自身原生两阶段网关 |
| 5 | [extension/imbridge/bridge.go](../../../../extension/imbridge/bridge.go) | 飞书/Telegram 协议适配已完成，但全仓 `apps/`、`cmd/` 0 处挂载，且 `ChannelBinding` 缺少路由目标（Bot / 群 / 工厂）与 Fail-Closed 发送者约束 | 接入 Hub 全局连接器管理，扩展 `ChannelBinding` 支持 `TargetKind` + `TargetID` 与默认 Fail-Closed 发送者校验 |

### 推荐分阶段推进顺序

- **Phase 0（底座清障）**：修复上述 1–4 项代码断层，保证 `ModeProfile`、`CompanionProfile`、MCP/AEP 隔离与延迟工具目录在运行期 100% 成为单一真源并通过回归测试。
- **Phase 1（全局连接器与路由绑定）**：把 `extension/imbridge`（飞书/Telegram）与算力/远程主机接入全局资源目录（`host.catalog`），打通 Bot 私有通道绑定与软件工厂通知通道绑定。
- **Phase 2（ADR 0015 修订 + 主舞台小程序容器）**：正式落地 `window.alva` Bridge、单活主舞台 WebView 托管、默认 `alva-tokens.css` 注入与侧边伴随原生对话栏。
- **Phase 3（Creator 自生长 + 标杆验证）**：接通 Creator 打包→dry-run→`InspectInstall`/`CommitInstall` 闭环，并用 **① 软件工厂（含自动验收与看板）** 和 **② 动画/视频工作室小程序** 两个异构样板完成端到端验收。
