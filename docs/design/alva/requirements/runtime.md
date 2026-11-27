# runtime

运行状态视图：Alva 现在正在运行什么（任务、智能体、引擎进程、后台命令、MCP、后台作业），可以就地打开、停止或去设置。

- 状态：2026-11-16 提案，待用户确认。
- 副本：`sp-runtime/alva.smallpen`，基于正式包 revision `1710fe35b2fa3293a2fad65bd72da2582701f7a46ca967c3162c51499e4bc2b6`（期间正式包 `changes --since` 为 0 变化）；副本最终 revision `c1b0205cd7823e95f33b6ac11d97e49027350ea8a054cc3c76d6078c4861371a`。只新增 3 个页面文件，未改 `components/`、`tokens.css`，未新增 Token／组件。
- 新模块 `pages/运行/`，canvas `01 产品界面`：58 运行状态（1440×960）、58b 确认停止任务（浮层）、58c 运行状态空闲（各分组空态）。页面由 `sp-runtime/gen_runtime.py` 生成，只为避免手抄外壳，之后可直接改页面文件。
- 事实来源：`scratchpad/page-tests/RUNTIME.md`（49 项清单与最小提案 `RuntimeSnapshot`／`RuntimeAction`）。示例数据（会话名、版本号、路径、计数、耗时）是设计示例，不是测试夹具。
- 总原则：**查看不会停止任何东西**——打开本页、刷新、点「打开」「设置」都只是导航或读取；只有「停止」「停用」会改变运行。停止一律等清理完成后才显示已停止。拿不到的事实（pid、CPU、内存、命令行、MCP 是否在运行）不画假值，显示为缺省说明。

## req_alva_runtime_entry — 侧栏运行指示

- 状态：2026-11-16 提案；实现：`runtime_status_desktop.go:buildRuntimeIndicator`（数字=`HubService.RuntimeCount`，只读内存：`TurnService.Running` + `shell.Sessions.Owned` 下运行中的 job，随既有 poll；为 0 时 IconButton，本页选中），待真实窗口验收。
- 行为：侧栏底行「本地工作台」与设置齿轮之间放一个紧凑指示。有东西在跑时是 accent 胶囊「∿ 3」（Activity 图标＋数字），数字 = 运行中的任务数 + 未退出的后台命令数（子智能体、引擎进程从属于任务，不重复计数）；没有时只剩 Activity 图标按钮。点击打开 58 运行状态；在 58／58c 上处于选中态。可访问名称「运行状态：3 项运行中」（0 时「运行状态」）。
- 数据来源：任务数取提案新增的 `Runtime.ActiveExecutions()`（今天只有 `TurnService.AnyActive()` 布尔值，无法计数）；后台命令数取各会话 `HubService.ShellJobs(id)` 中 `Reaped == false` 的项（跨会话需 `shell.Sessions.Owners()`，见 RUNTIME §4.5）。
- 操作：点击 = 导航，不触发任何运行操作。
- 现状限制：Sidebar 组件的 Footer 没有这个部件，副本里用页面级 `absolute` 元素叠放在 Footer 上（`check --render` 报 `possible_overlap`，属预期）；并入时应改 Sidebar 组件（见文末建议组件）。22 等其他使用 Sidebar 的页面本次未改。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `RuntimeIndicator › {ActivityIcon, RunningCount}`
  - `pages/运行/58c 运行状态空闲.html` → `RuntimeIndicator`（IconButton，Selected）

## req_alva_runtime_view — 运行状态页面骨架

- 状态：2026-11-16 提案；实现：pane `runtime` 替换主区、保留侧栏，Header「‹ 返回工作台」；`HubService.RuntimeSnapshot` 打开期间在既有 poll 上最多每秒读一次，离开即停；读取失败分组显示「读取失败」，待真实窗口验收。
- 行为：沿用 22 的工作区外壳（Sidebar + 主区），主区被本视图替换，和设置页一样左上「‹ 返回工作台」。标题「运行状态」下一句摘要（「2 个任务和 1 条后台命令正在运行」；空闲时「现在没有正在运行的任务或后台命令。」）。内容两列：左列是你能停止的（任务、智能体、后台命令），右列是基础设施（引擎与外部进程、MCP 服务、后台作业）。每个分组：标题 + 计数 + 必要时显示带悬停与焦点提示的小叹号，下面是带边框的列表卡，行内容 = 图标、名称、状态徽标、关键事实行、归属行、行尾动作。
- 数据来源：提案 `HubService.RuntimeSnapshot(ctx)`（只读快照，`TakenAt`；读取失败的来源进 `Partial`，对应分组显示读取失败而不是空）。页面打开期间定期刷新，离开即停；刷新不调用任何控制方法。
- 操作：「返回工作台」→ 工作台/22 对话与面板。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `Main › HeaderRow › HeaderReturn`
  - `pages/运行/58 运行状态.html` → `Main › RuntimeSurface › PageTitle › {PageTitleTitle, PageTitleDescription}`
  - `pages/运行/58 运行状态.html` → `Main › RuntimeSurface › Columns › {ControlColumn, SystemColumn}`

## req_alva_runtime_turns — 正在运行的任务

- 状态：2026-11-16 提案；实现：新增 `hub.Runtime.ActiveExecutions`（`TurnService.Running`）为唯一新管线；时长取运行中 Turn 的 `CreatedAt`；停止 = 58b 确认后 `RuntimeAction(turn, stop, 执行身份)` → `TurnService.StopAndWait`（`CancelExecutionAndWait`，等 owner 退出才返回）。「正在做什么」只在等待时显示请求（「请求写入 …」/问题），工作中的当前动作没有廉价来源、不画；工作树不画。待真实窗口验收。
- 行为：跨会话列出运行中的 Turn。行：会话标题；状态徽标（工作中 Accent／等待批准 Warning／等你回答 Warning）；事实行 = 正在做什么 · 已运行时长（· 排队 N 条）；归属行 = 项目 › 工作树 · 引擎 · 模型。
- 数据来源（每行）：
  - 列表：提案新增 `Runtime.ActiveExecutions()`（对 `hub.Runtime.active` 加锁拷贝，含 executionID／engineID／nativeID／attemptID）；今天没有枚举方法，这是本分组的唯一新管线。
  - 标题／项目：`Store.Detail(id).Session.Title/Workspace`。
  - 引擎／模型：活动 `Attempt.Target`。已运行时长：`Attempt.CreatedAt`（内存里不记起始时间）。
  - 等待批准／等你回答：`PendingApprovals(id)`／`PendingQuestions(id)`／`PendingEngineInteractions(id)`；「请求写入 src/auth/session.ts」取自待处理 `ApprovalRequest`。
  - 正在做什么：`Store.Detail` 历史里最新的 `ExecutionActivity`（Name）；`RuntimeItem` 提案没有这个字段，需补 `Activity` 或由页面读 Detail。
  - 排队：`TurnService.Queued(id)` 条数。
- 操作：
  - 打开 → 导航到该会话（桌面端 `navigateWorkspaceConversation(id)`），纯导航；等待批准的任务打开到批准提示处（原型连 对话/57），面板里不直接批准。
  - 停止 → 先弹 58b 确认，再 `TurnService.Stop(id, executionID)`（executionID 作 CAS，避免误停后继任务）。今天 `Stop` 不等待；要做到「等清理完成才显示已停止」，需在 TurnService 暴露 `Runtime.CancelExecutionAndWait`，之间按钮显示加载态「停止」，行状态「正在停止…」。Codex app-server 与 Pi rpc 的 Cancel 本身会等 `run.done`；exec／Claude 只取消不等待，最终都是进程组 SIGKILL。
  - 没有「重启」：`TurnService.Continue(id)` 只对已停止的最新一轮有效，入口留在会话里（对话/51）。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `ControlColumn › Turns › SectionHeader › TitleRow › {Title, Count}`
  - `pages/运行/58 运行状态.html` → `ControlColumn › Turns › List › {LoginTurn, BoundaryTurn} › Copy › {TitleRow › {Icon, Title, Status}, Lines › {Fact, Meta}}`
  - `pages/运行/58 运行状态.html` → `ControlColumn › Turns › List › LoginTurn › {Open, Stop}`（Stop → overlay 58b，center，close-outside）
  - `pages/运行/58 运行状态.html` → `ControlColumn › Turns › List › BoundaryTurn › {Open, Stop}`（Open → 对话/57）

## req_alva_runtime_subagents — 智能体

- 状态：2026-11-16 提案；实现：`TurnService.Subagents` + `ProjectSubagents`（只列 running/waiting）；停止不弹确认、等子智能体清理；打开落到 55b 子智能体视图，待真实窗口验收。
- 行为：运行中任务的子智能体，一行一个。行：任务名；状态徽标（工作中／等待批准，文案沿用 `workspace_subagents_desktop.go`：工作中、等待批准、已完成、失败、已停止）；事实行 = 当前动作 · token · 时长；归属行「来自「父任务」」。分组提示「子智能体随所属任务运行；停止其中一个不会停止任务。」
- 数据来源：对 `ActiveExecutions()` 的每个任务调 `TurnService.Subagents(id)` → `LiveSubagents`／`engine.ChildRun{SessionID, CallID, Task, State, Activity, In/Out Tokens, StartedAt, EndedAt}`。子智能体在进程内运行，没有独立进程／pid。
- 操作：
  - 打开 → 子智能体会话（对话/55b，只读视图，与 55 子智能体条一致）。
  - 停止 → `TurnService.StopSubagent(id, execID, child)`：停止这一个子智能体并等它清理完，父任务继续。沿用 55 现状，不弹确认（待确认）。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `ControlColumn › Subagents › SectionHeader › TitleRow › Help`
  - `pages/运行/58 运行状态.html` → `ControlColumn › Subagents › List › {TestsAgent, DocsAgent} › {Copy, Open, Stop}`（Open → 对话/55b 子智能体会话）

## req_alva_runtime_shell_jobs — 后台命令

- 状态：2026-11-16 提案；实现：新增 `shell.Sessions.Owned()` 列出所持 owner；命令行仍不可得，标题为「后台命令 <job id>」；停止不弹确认、等 reap；已结束只保留最近 8 条（总 ≤32）；查看输出打开会话并定位到启动它的工具块（在已加载窗口内时），待真实窗口验收。
- 行为：模型以 `run_in_background` 启动、在任务结束后仍存活的 Shell 任务（唯一跨 Turn 存活的进程）。行：命令；状态徽标（运行中 Accent；已退出时显示「退出码 N」，0 为 Neutral、非 0 为 Danger）；归属与时长行「来自「会话」 · 12 分 40 秒」或「运行 2 分 05 秒后退出」。分组提示「任务结束后继续运行，直到退出或被你停止。」
- 数据来源：各会话 `HubService.ShellJobs(id)` → `JobStatus{Task.ID/Status/StartedAt/EndedAt, ExitCode, Reaped, OutputComplete, origin RunID, Frames}`；跨会话需要 `shell.Sessions.Owners()`（RUNTIME §4.5），或扫描运行中与最近会话。**命令不在 `JobStatus` 里**（Title 固定为 "Explicit host shell job"）：取自启动它的 `execute_shell` 调用记录，或在 `JobStatus` 补脱敏字段；补上之前行标题退回「后台命令 Task.ID」。工作目录、pid 都拿不到，不画。
- 操作：
  - 查看输出 → 打开所属会话并定位到该工具块（Frames）；纯查看。
  - 停止 → `HubService.StopShellJob(id, branch, job)`：写 operator_stop_intent → 取消 → 进程组 SIGKILL（无宽限期）→ 等 reap 完成后行变为已退出；`Reaped` 后不再提供停止。是否也要 58b 式确认待用户确认。
  - `ResetShellOwner`（停止全部并退役 owner，Turn 运行中会拒绝）不放在本页。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `ControlColumn › ShellJobs › SectionHeader › TitleRow › Help`
  - `pages/运行/58 运行状态.html` → `ControlColumn › ShellJobs › List › DevServerJob › {Copy, ViewOutput, Stop}`
  - `pages/运行/58 运行状态.html` → `ControlColumn › ShellJobs › List › E2EJob › {Copy, ViewOutput}`

## req_alva_runtime_engines — 引擎与外部进程

- 状态：2026-11-16 提案；实现：`LocalEnginesService.Snapshot` 中 enabled/restart/failed/startup 行；「进程运行中」= 有运行 owner 的引擎 ID 等于该 vendor；停用走 `Disable(revision)`；设置进 23，待真实窗口验收。
- 行为：已启用的本机引擎（Codex／Claude Code／Pi），一行一个。行：名称；徽标 = 本轮进程状态「进程运行中」（Accent）／「空闲」（Neutral），配置待生效时「重启后生效」（Warning），失败时「无法启用」（Danger）；事实行 = 来源 · 版本 · 可执行路径（重启后生效时改为「已保存另一份配置，重启 Alva 后使用」）。由启动参数配置的引擎显示「由启动参数配置」且不显示路径。分组提示「进程随任务启动、随任务结束；要结束进程，请停止对应任务。停用只影响之后的新任务。」
- 数据来源：`LocalEnginesService.Snapshot()` → `LocalEngineRow{State, Problem, Candidate(Command/Version/Path), Saved}`；能力描述 `TurnService.Engines()`。「进程运行中」= `ActiveExecutions()` 中有 engineID 等于该 vendor 的任务（Codex app-server／exec、Claude stream-json、Pi rpc／exec 都是每个 Turn 启动一次、Turn 结束 join）。pid、内存、命令行参数拿不到（`process.Process.cmd` 未导出），不画。
- 操作：
  - 停用 → `LocalEnginesService.Disable(rev, vendor)`：只移除新任务的路由，adapter 留到应用退出，正在运行的任务不受影响。不弹确认。
  - 设置 → 设置/23 模型与连接（「检测到本机 CLI」）。
  - 没有「重启」「停止进程」：注册不可替换（`ErrLocalEngineRestart`），进程只能随所属任务停止。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `SystemColumn › Engines › SectionHeader › TitleRow › Help`
  - `pages/运行/58 运行状态.html` → `SystemColumn › Engines › List › {CodexEngine, ClaudeEngine, PiEngine} › {Copy › TitleRow › Status, Disable, Settings}`

## req_alva_runtime_mcp — MCP 服务

- 状态：2026-11-16 提案；实现：应用级 MCP 配置 + 本次运行内最近一次检查（任一任务范围的应用级检查）；作用域统一写「全局」，未启用写「未启用」；设置进 32，待真实窗口验收。
- 行为：已配置的 MCP 服务，一行一个。行：名称；事实行 = 作用域（当前项目／全局）· 本次运行内最近一次「检查连接」的结果（可用 · N 个工具；或「本次运行尚未检查」）。不显示「运行中」：分组提示「在任务需要时启动、任务结束时停止；目前无法显示哪些正在运行。」
- 数据来源：设置里的 MCP 配置列表（静态配置）；`SettingsService.Probe(scope, id)` → `MCPProbe{State, Tools, TotalTools, CheckedAt}`（只在内存，重启后清空）。运行期进程只在 Turn 内存在，`managedmcp.Plugin.Stats()` 未接到产品层（RUNTIME §4.4），所以运行状态缺省。
- 操作：设置 → 设置/32 插件与工具。没有停止（MCP 只随任务结束或停止而停）。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `SystemColumn › McpServers › SectionHeader › TitleRow › Help`
  - `pages/运行/58 运行状态.html` → `SystemColumn › McpServers › List › {DocsMcp, DevToolsMcp} › {Copy, Settings}`

## req_alva_runtime_background — 后台作业

- 状态：2026-11-16 提案；实现：消息索引（`Search.Progress`，token 绘制的进度条）、改动保存点（`WorkspaceFeatures.Snapshot().TurnChanges`）、最近一次连接测试（`Connections.LastTest` 取最新）、运行中的开发者任务（`Developer.Snapshot`）；各自打开对应设置，待真实窗口验收。
- 行为：应用级的后台工作，只观察，不提供停止类操作。
  - 消息索引：进度条 + 「已扫描 / 总数 · 百分比」+ 说明（文案沿用 `workspace_search_messages_desktop.go`：「正在为已有消息建立索引，较早的消息可能暂时搜不到」；出错暂停时「消息索引已暂停，下次打开会继续」；完成后「24,180 条 · 已完成」）。
  - 改动保存点：已开启／已关闭；说明「每轮开始时记录，不在后台运行」。
  - 连接测试与模型目录：只显示最近一次结果（「只在你操作时运行 · 最近一次 OpenAI 测试成功，320 ms」）。
  - 接入测试（开发者任务，有运行时才出现）：运行中 · 已发起 N 次调用。
- 数据来源：`Search.Progress()`（Scanned／Total／Done + problem）；`WorkspaceFeaturesService.Snapshot()`／`TurnChangesService.Recording()`；`ConnectionsService.LastTest(id)`（进行中的获取没有产品级状态，不画进行中）；`Developer.Snapshot(){ID, State, StartedCalls, Report}`。
- 操作：保存点「设置」→ 设置/34 数据与存储；连接「打开」→ 设置/23；接入测试「打开」→ 设置/37（`Developer.Cancel` 与重新运行留在原页）。消息索引没有操作（`StartIndexing` 只能调一次，没有重启 API）。
- 绑定位置：
  - `pages/运行/58 运行状态.html` → `SystemColumn › BackgroundJobs › List › MessageIndex › IndexCopy › {IndexProgress, IndexNote}`
  - `pages/运行/58 运行状态.html` → `SystemColumn › BackgroundJobs › List › Savepoints › {Copy, Settings}`
  - `pages/运行/58 运行状态.html` → `SystemColumn › BackgroundJobs › List › Catalog › {Copy, Open}`
  - `pages/运行/58 运行状态.html` → `SystemColumn › BackgroundJobs › List › DeveloperRun › {Copy, Open}`

## req_alva_runtime_stop_confirm — 停止任务确认

- 状态：2026-11-16 提案；实现：`buildRuntimeStopDialog`（kit.Dialog 480）；第一条事实按外部引擎进程/未结束子智能体数/本轮 MCP 拼句；取消、关闭、点外部什么都不停，待真实窗口验收。
- 行为：点任务行「停止」弹出 480 宽确认框。标题「停止「会话名」？」，副标题 = 归属 · 引擎 · 已运行时长。三条事实：会结束什么（这个任务及它的引擎进程、N 个子智能体、本轮启动的 MCP 服务——随 Turn 关闭的资源，见 RUNTIME C 节）；Alva 会等进程退出、清理完成后再显示「已停止」；无法撤销，已生成的内容保留，可在会话里「继续」。按钮「取消」与 Danger「停止任务」。
- 数据来源：标题／归属／引擎／时长同任务行；子智能体数 = `TurnService.Subagents(id)` 中未结束的数量；MCP 只写「本轮启动的 MCP 服务」，不写数量（拿不到）。
- 操作：取消、关闭、点外部 → 关闭浮层，什么都不停。停止任务 → `TurnService.Stop`（等待版见 req_alva_runtime_turns），关闭浮层，任务行进入「正在停止…」直到清理完成。
- 绑定位置：
  - `pages/运行/58b 确认停止任务.html` → `StopTurnDialog › DialogHeader › {Copy › {Title, Description}, Close}`
  - `pages/运行/58b 确认停止任务.html` → `StopTurnDialog › StopFacts › {WhatStops, WaitsCleanup, CannotUndo} › {FactIcon, FactText}`
  - `pages/运行/58b 确认停止任务.html` → `StopTurnDialog › DialogFooter › {Cancel, Save}`（均 close-overlay）
  - `pages/运行/58 运行状态.html` → `ControlColumn › Turns › List › LoginTurn › Stop`（入口）

## req_alva_runtime_empty — 空态

- 状态：2026-11-16 提案；实现：`runtimeEmptyRow`，空分组计数 0、隐藏说明；引擎/MCP 带「去设置」；后台作业按 owner 有无显示，待真实窗口验收。
- 行为：每个分组没有内容时保留标题和计数 0，列表卡里一行图标 + 说明：「没有正在运行的任务」「没有正在运行的智能体」「没有后台命令」「还没有启用本机引擎。」+ 去设置（→ 23）「还没有配置 MCP 服务。」+ 去设置（→ 32）。后台作业不会整体为空：消息索引完成后显示已完成，保存点显示已开启／已关闭，开发者任务没在跑就不出现。快照里某来源读取失败（`Partial`）时显示「读取失败」而不是空态。
- 绑定位置：
  - `pages/运行/58c 运行状态空闲.html` → `ControlColumn › {Turns, Subagents, ShellJobs} › List › Empty › {EmptyIcon, EmptyText}`
  - `pages/运行/58c 运行状态空闲.html` → `SystemColumn › {Engines, McpServers} › List › Empty › {EmptyIcon, EmptyText, Settings}`
  - `pages/运行/58c 运行状态空闲.html` → `SystemColumn › BackgroundJobs › List › {MessageIndex, Savepoints}`

## 有意不画的内容

- pid、CPU、内存、命令行参数：没有任何对象能给出（`process.Process` 无 `Pid()`，`MemoryBytes()` 只有 PDF 在用）。
- 「重启」按钮：引擎注册不可替换、消息索引不能重启、Turn 只能「继续」；唯一真实的重跑是开发者任务，留在 37。
- 待批准／待回答的全局列表、持久等待（Waiting 会话）、排队输入单独成行：分别只按会话可查或缺跨会话来源；本页只在任务行显示「等待批准」「排队 N 条」，处理入口在会话里。
- 浏览器（Chrome/CDP）、AEP、ffmpeg、PDF 解码、Git 子进程：都随 Turn 或单次操作生灭且无列举接口，归在「引擎与外部进程」的说明里。
- 开发仓库／工作树：磁盘资源，不是运行中对象。
- 调试监听、窗口级播放／听写／HTML 预览、各种 ticker：不在 HubService 上或只属于单个窗口。
- 延后范围：伙伴／群聊、自动化、Team、Gateway。侧栏里的「自动化」入口属于 Sidebar 组件本身，本次未动。

## 建议组件（本次用页面组合代替，未改组件）

1. **Sidebar.Footer › RuntimeIndicator**：计数胶囊（Activity + 数字，accent-soft）／空闲时的 IconButton，带 Selected。现为页面级 absolute 叠放。
2. **RuntimeRow**（或 TaskRow 新结构变体）：图标 + 标题 + 紧跟标题的状态 Badge + 1–2 行说明 + 行尾 1–2 个 Ghost 按钮。TaskRow 只有一行说明、状态固定在右侧、只有一个 IconButton，且副本不能覆盖 whitespace，无法换行。
3. **RuntimeSection**：分组标题 + 计数 + 说明 + 带边框列表卡（58／58c 六处同构）。
4. **EmptyState 紧凑变体**：单行图标 + 文字 + 可选动作，高度对齐 control-height。
5. **Progress 行**：前置图标 + 进度 + 说明（消息索引）。
6. **确认框事实列表**：图标 + 正文的短句列表（58b）。

## 检查记录

- `smallpen check`（副本）：0 错误，3 条既有 `repeated_raw_value` 提醒（Sidebar 2px、41 的 6px、22 的 20px，均非本次新增）。
- `check --render`，58／58b／58c 各 light + `appearance/dark`：无越界、无文字溢出；58／58c 的 `RuntimeIndicator possible_overlap`（有意叠放）；58b 的 Cancel、58c 空闲 IconButton 为描边类 `low_ui_contrast`（按既定取舍接受）。
- 链接：58／58b／58c 的全部 `data-click` 目标均为同 canvas 现有页面；58b 三处 close-overlay。
- PNG 在 `sp-runtime/png/`（58／58b／58c 明暗，58 附 spec／wireframe／evidence），已目视；不是 App 打开验收。
