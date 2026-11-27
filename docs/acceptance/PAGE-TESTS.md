# Alva「一图一测试」矩阵

**范围**
- 审计对象：`feat/m1-message-stream` 分支的当前工作树，包括未提交的改动；时间 2026-11-16。
- 只读审计：没有改仓库，没有启动 App。所有结论都基于读代码，还没有经过真实窗口验证。
- 2026-11-21 更新 22 页的菜单验收步骤。汇总保留原审计口径。

**设计侧**
- 正式包：`docs/design/alva/alva.smallpen` 共 26 页、27 个版本（含 22 窄窗版）。
- 对话补稿：47–57 共 15 个文件，在副本 `scratchpad/sp-chat/alva.smallpen/pages/对话/` 中。尚未合入正式包，页面仍可能被修改。

**方法**
1. 用 `tools/extract.py` 把每页解析到组件内部，列出可见的交互节点（Button、IconButton、NavItem、MenuItem、Switch、Tab、Input、Select、各类 Row、带 data-click 的区域）。
   - 结果在 `controls.txt`（正式包 27 个版本，574 个节点）和 `controls-spchat.txt`（47–57 共 474 个节点，去掉侧栏和输入区后 196 个，见 `controls-chat.txt`）。
   - 侧栏、输入区、设置导航在多页重复出现，只在 S1 / S2 / S3 中各写一次，其余页写「见 S1/S2/S3」。
2. 分 6 个区逐个对照代码。复用了 `.scratch/design-scan-2026-11-16/` 的代码定位，逐项追到后端调用，判断是否接线。
3. 主会话抽查了关键结论，与代码一致：
   - API Key 明文存在 SQLite
   - AX 名会被 Label 覆盖
   - Send / Stop / Continue / Use local 等按钮的 Label
   - 本轮改动对话框的 Label
   - Git 访问需要重启
   - Codex 默认策略是 workspaceWrite + onRequest

**列的含义**
- **接线**：
  - `yes`：处理函数确实走到真实效果，包括 product/hub 调用、持久化、引擎、文件系统、git、进程，或者导航到一个已实现的界面。
  - `yes?`：只追到导航。
  - `UI-only`：控件在，但没有实际效果，例如禁用的展示项、只读信息行。
  - `missing`：稿上画了，原生没有。
  - `deferred`：属于用户延后的模块（伙伴/群聊、自动化、Team、Gateway），不写测试步骤。
- **可点名称**：`AX:"…"` 是 `.Label()` 的原文，会替换可见文字，多为英文；`可见:「…」` 是屏幕文字；菜单项的名称就是可见文字；带 `<id>` 的做前缀匹配。
- **依赖**：none / mock-openai / real-model / codex-login / claude-cli / pi-cli / git-enabled（重启后生效） / git-repo / project-folder / network / mic-permission / file-dialog / existing-session / running-turn / pending-approval / pending-question。

**统计口径**
- 按表格行计数，不按节点。重复的组件实例在表里合并成一行；「见 S1/S2」这类指向行不计。
- 「代码多出（稿未画）」不进表行计数，单独列在各页表格后面。

## 汇总

| 分组 | 页 | 表行数 | yes | UI-only | missing | deferred |
|---|---|---|---|---|---|---|
| 一、新任务 | S1 侧栏 | 25 | 23 | 0 | 0 | 2 |
| 一、新任务 | 21 新任务 | 5 | 5 | 0 | 0 | 0 |
| 一、新任务 | S2 输入区 Composer | 14 | 14 | 0 | 0 | 0 |
| 一、新任务 | 41 输入区添加菜单 | 10 | 8 | 0 | 2 | 0 |
| 二、连接 / 模型 | 23 模型与连接 | 14 | 12 | 0 | 2 | 0 |
| 二、连接 / 模型 | 24 选择供应商 | 9 | 9 | 0 | 0 | 0 |
| 二、连接 / 模型 | 25 配置连接 | 10 | 10 | 0 | 0 | 0 |
| 二、连接 / 模型 | 26 自定义连接 | 12 | 12 | 0 | 0 | 0 |
| 二、连接 / 模型 | 45 编辑连接 | 14 | 13 | 0 | 1 | 0 |
| 二、连接 / 模型 | 42 模型设置 | 10 | 7 | 0 | 3 | 0 |
| 二、连接 / 模型 | 43 手动添加模型 | 11 | 8 | 0 | 3 | 0 |
| 二、连接 / 模型 | 39 模型选择器 | 17 | 15 | 2 | 0 | 0 |
| 三、对话 | 22 对话与面板 | 49 | 46 | 0 | 2 | 1 |
| 三、对话 | 22 对话与面板（窄窗） | 4 | 4 | 0 | 0 | 0 |
| 三、对话 | 47 回复动作 | 12 | 12 | 0 | 0 | 0 |
| 三、对话 | 47b 消息更多菜单 | 3 | 1 | 2 | 0 | 0 |
| 三、对话 | 48 编辑与版本 | 11 | 11 | 0 | 0 | 0 |
| 三、对话 | 49 分叉会话 | 4 | 4 | 0 | 0 | 0 |
| 三、对话 | 50 排队与插话 | 7 | 7 | 0 | 0 | 0 |
| 三、对话 | 51 停止与继续 | 8 | 8 | 0 | 0 | 0 |
| 三、对话 | 53 图表与表格 | 9 | 9 | 0 | 0 | 0 |
| 三、对话 | 54 HTML 结果块 | 10 | 8 | 2 | 0 | 0 |
| 三、对话 | 56 上下文用量 | 5 | 5 | 0 | 0 | 0 |
| 四、过程 / 工具 | 44 聊天过程 | 6 | 6 | 0 | 0 | 0 |
| 四、过程 / 工具 | 55 子智能体 | 8 | 8 | 0 | 0 | 0 |
| 四、过程 / 工具 | 55b 子智能体会话 | 8 | 8 | 0 | 0 | 0 |
| 五、审批 / 提问 | 40 等待用户回答 | 10 | 10 | 0 | 0 | 0 |
| 五、审批 / 提问 | 57 等待与批准提示 | 5 | 5 | 0 | 0 | 0 |
| 六、右栏文件 / Git / 本轮改动 | 46 资源添加菜单 | 4 | 4 | 0 | 0 | 0 |
| 六、右栏文件 / Git / 本轮改动 | 52 本轮改动 | 6 | 6 | 0 | 0 | 0 |
| 六、右栏文件 / Git / 本轮改动 | 52b 本轮改动对话框 | 6 | 6 | 0 | 0 | 0 |
| 六、右栏文件 / Git / 本轮改动 | 52c 确认撤销本轮改动 | 3 | 3 | 0 | 0 | 0 |
| 七、设置各页 | S3 设置导航 SettingsNav | 10 | 9 | 0 | 1 | 0 |
| 七、设置各页 | 31 通用 | 7 | 7 | 0 | 0 | 0 |
| 七、设置各页 | 32 插件与工具 | 15 | 7 | 0 | 8 | 0 |
| 七、设置各页 | 33 规则与 Skills | 10 | 6 | 0 | 4 | 0 |
| 七、设置各页 | 34 数据与存储 | 6 | 1 | 0 | 5 | 0 |
| 七、设置各页 | 35 权限与安全 | 5 | 4 | 0 | 1 | 0 |
| 七、设置各页 | 37 开发者测试 | 7 | 6 | 0 | 1 | 0 |
| 七、设置各页 | 38 开发者评估 | 7 | 6 | 0 | 1 | 0 |
| 七b、运行状态 | 58 运行状态 | 15 | 14 | 1 | 0 | 0 |
| 七b、运行状态 | 58b 确认停止任务 | 3 | 3 | 0 | 0 | 0 |
| 七b、运行状态 | 58c 运行状态空闲 | 4 | 3 | 1 | 0 | 0 |
| 八、其余（延后） | 27 智能体会话 | 11 | 0 | 0 | 0 | 11 |
| 八、其余（延后） | 28 智能体配置 | 16 | 0 | 0 | 0 | 16 |
| 八、其余（延后） | 29 伙伴群聊 | 14 | 0 | 0 | 0 | 14 |
| 八、其余（延后） | 30 新建群聊 | 16 | 0 | 0 | 0 | 16 |
| 八、其余（延后） | 36 Gateway | 8 | 0 | 0 | 0 | 8 |
| **合计** | | **483** | **354** | **9** | **52** | **68** |

## 核心流程中最关键的缺口（按影响排序）

1. **C4 右栏是只读的**：资源面板没有编辑或保存控件，见 `workspace_resources_desktop.go:buildWorkspaceResourceBody`。改文件工具块已可「在右栏查看差异」（单次调用的 diff 标签，见 C4 第 6 步）；整轮改动仍只能走「本轮改动」模态对话框。
2. **（2026-11-16 已修：42/43 弹窗）** 模型行滑块（`AX:"Model settings <id>"`）打开 42「模型设置」弹窗，「添加模型」（`AX:"Add model manually"`）打开 43「手动添加模型」弹窗，显示名、Context、视觉、对话选择器均可在弹窗内保存。仍缺：用途、工具调用、思考程度默认值（后端无对应字段）。
3. **（2026-11-16 已修：24 本机 Agent 账户、26/45 认证方式）** 24 增加「本机 Agent 账户」入口（列出检测到的 Codex/Claude Code/Pi，「使用本机账号」走同一确认框）；26/45 增加「认证方式」下拉（无需认证 / API Key）。
4. **22 的 ShareAnswer 没有实现**：More 菜单里只有「复制消息」和两行禁用的信息。（2026-11-16 已修：44 的输出预览有「复制」，「完整输出」打开该调用的轨迹步骤预览，待真实窗口复测。）
5. **41 缺「协同模式」「添加目录…」**：39 里的 Context 上限和视觉输入只是禁用的展示项（UI-only）。
6. **32/33/34/35 稿与代码是两套东西**：
   - 插件安装、搜索、筛选，Skill 的共享库和伙伴来源，存储后端、保留策略、派生缓存，记住的审批规则：都没有实现。
   - 代码里真正能用的入口都没有稿：MCP 服务器、工具里的 Shell、Git 访问、改动保存点、导出。
7. **前置条件多、隐含门禁**：
   - WorkspaceTabs 和 worktree 行要求 Git 访问已启用（需重启）并导入仓库。
   - 菜单项「Git 改动」本身没有门禁，只在标签内容里提示。
   - Alva 要跑命令，必须先在「插件与工具 › 工具」里启用 Shell。
   - Codex 用的是 workspaceWrite + onRequest + 网络关闭，权限 chip 对它只是说明。
8. **自动化风险**：
   - 多数按钮的 AX 名是英文 Label，不是中文可见文字。
   - 侧栏齿轮的 AX 名为 `"Open settings"`，设置导航「通用」为 `"General settings"`。
   - API Key 以明文 JSON 存在应用私有的 SQLite（`hub_connection_credentials`，文件 0600），不进钥匙串。

# 核心流程脚本（真实窗口）

以下名称都从当前工作树代码读出，不是从稿上抄的。写法约定：
- `AX:"…"` 是可访问名，即代码里 `.Label("…")` 的原文。设了 Label 时它会**替换**可见文字（mygo `ui/access.go`：`n.Label = e.label`，为空才取 innerText），所以多数按钮要按英文名点。
- `「…」` 是屏幕上看得到的文字，用来截图断言、OCR，或给没设 Label 的控件当名字。菜单项（`m.Item`）的名字就是可见文字。
- 名字里带 `<id>` 的要做前缀匹配，例如 `AX:"Review Turn changes <turnID>"` 就按前缀 `Review Turn changes ` 找。

## 0. 公共准备

| 项 | 做法 |
|---|---|
| 构建 | `go build -mod=readonly -tags desktop -o $E2E/alva-hub-desktop ./cmd/alva-hub-desktop` |
| 启动 | `$E2E/alva-hub-desktop --data-dir $E2E/data`（目录 0700，只给测试用；HOME 用真实目录，Codex 登录才可用）。重开 = ⌘Q 后用同一 `--data-dir` 再启动 |
| mock-openai | 本仓库没有现成的。用标准库写一个小服务：<br>· `GET /v1/models` 返回 `{"data":[{"id":"mock-chat"}]}`<br>· `POST /v1/chat/completions` 按 SSE 流式返回（`stream:true`，逐条 `data: {...}`，最后 `data: [DONE]`）<br>· 能按脚本回 `tool_calls`：工具名用 `read_file` / `edit_file` / `write_file` / `execute_shell` / `search_files` / `ask_human` / `agent` / `todo_write`，见 `integration/engine/alva/tool_display.go`<br>· 把每个请求体追加写进日志，供断言 |
| 临时项目 | `$E2E/proj`，放 `README.md` 和三行的 `notes.txt`。C5/C6 另外执行 `git init`、`git config user.name/user.email`、`git config commit.gpgsign false`（避开签名代理弹窗），再做一次首次提交 |
| 打开项目 | 新任务页点 `AX:"Workspace title 新任务"`；或侧栏 `AX:"Add project"`，在菜单里选「选择文件夹…」。都会弹出系统面板「选择项目文件夹」：按 ⌘⇧G 输入路径 → 回车 →「打开」 |
| Alva 跑命令 | `execute_shell` 要先开 Shell：设置 → `AX:"Plugins and tools"` →「工具」那行的「管理」（`AX:"Open 工具"`）→ 在「Shell 可执行文件」填 `/bin/zsh` → `AX:"Save tools"` → 打开 `AX:"Toggle shell"` →「确认启用」。从下一轮开始生效 |

## 工作树状态验收

本节补充 S1 侧栏的状态场景。业务定义见[导航规格](../design/alva/requirements/navigation.md#左栏的未读与待处理)。下表给出通过条件，过去一轮在哪种环境跑过见[实施回执](../../MIGRATION.md#2026-11-22-hub-工作树未读与待处理状态)。

| 用例 | 准备与动作 | 通过条件 | 对应的自动用例 |
|---|---|---| --- |
| WT-01 首次启用 | 数据库里已有旧回复。第一次打开新版，然后让后台任务提交新回复。另试一条进度说明或半截流式文本 | 旧回复保持已读。新提交且属于当前版本的回复出现蓝点；单独的说明或增量不会触发蓝点 | `TestNavigationAttentionUsesCommittedReplyAndVisibleVersion` |
| WT-02 看见回复 | 让任务带蓝点。先在后台窗口或轨迹视图停留，再把会话切到前台，让新回复进入可见区域 | 前两步保留蓝点。看到回复后，同一实例的其他窗口也显示已读。另一任务的蓝点独立 | `TestSidebarReplyReadRequiresFocusedConversationAndPersistsAcrossWindows` |
| WT-03 重启 | 一次保留最新回复未读后重开；一次读到最新回复、正常退出后重开；再产生一条更新的回复 | 第一次仍未读，第二次保持已读，更新的回复再次标蓝 | `TestNavigationAttentionReceiptsSurviveReopen` |
| WT-04 两个待办 | 在同一任务同时挂起一次审批和一次提问。打开会话，只发送回答，再拒绝审批 | 打开会话保留两项；回答后仍待审批；拒绝后两项都消失。执行方分别收到回答和拒绝决定 | `TestNativeApprovalAndQuestionRejectEachOthersIdentity` |
| WT-05 工作树归属 | 同一工作树有两个已发任务、一个未发草稿，其中一个任务待审批。收起树，再只点行尾箭头展开；归档其中一个已发标签后再收起 | 最初是「3 个子任务 · 1 项待审批」。展开后在对应子项显示原因，当前标签不切换。草稿只计子项数，归档项移出汇总 | `TestWorkspaceSidebarTaskAttention`、`TestNavigationAttentionSummarizesOnlyOpenWorktreeTabs` |
| WT-06 读取失败 | 已知某次执行正在等回答，让下一次状态读取失败；再分别试成功读到零项、或替换为另一轮执行 | 临时错误保留同一次执行的待办；成功读到零项后清除。新执行不继承旧提示，其他任务照常更新 | `TestSidebarPendingReadErrorKeepsOnlyTheSameAttempt` |

在仓库根目录运行下面的回归，`-v` 会列出 SQLite、产品审批与问答、原生控件的具体用例。检查两个包均通过且输出中有对应的测试名。桌面布局用例按 220 像素检查浅色与深色、长标题、整行悬停与选中，以及箭头的独立点击。

```sh
go test -mod=readonly -tags desktop -race -count=1 -v ./apps/hub/sqlite ./apps/hub/desktop \
  -run '^Test(NavigationAttention|SidebarPendingReadError|SidebarReplyReadRequires|WorkspaceSidebarTaskAttention|WorkspaceNavigationRowsShareHoverAndSelection|NativeApprovalAndQuestionRejectEachOthersIdentity)'
```

做窗口复验时，用独立数据目录和测试工作树，按上表操作，记录触发动作前后的窗口、选中的任务和状态文字。真实窗口里只看过蓝点和折叠汇总时，WT-04 的窗口验收仍记「未跑」。用本地 broker 验证的审批决定可单独记入自动回归结果。

## C1 — 新建 OpenAI 兼容连接，用 Alva 引擎对话（依赖：mock-openai）
1. 启动 mock 和 app。期望看到欢迎语「今天，想完成什么？」。没有连接时，输入区会显示引导卡「还没有可用的模型」和 `AX:"Add model connection"`（「添加模型连接」）；点它和下面第 2 步效果相同。
2. 点侧栏齿轮 `AX:"Open settings"`，再点导航 `AX:"Models and connections"`。空态显示「还没有模型连接」。点 `AX:"添加连接"`。已有连接时，同一操作位于连接列表标题旁。
3. 弹出「添加供应商」。点 `AX:"Add Local connection"`（「本地服务」，已预置 OpenAI Chat Completions、无认证）。
   - 也可以点 `AX:"Add Custom connection"`。这时要在 `AX:"Connection protocol"` 里把协议改成「OpenAI Chat Completions」，因为 Custom 默认是 Responses。
4. 在 `AX:"Edit 连接名称"` 填 `E2E Mock`，在 `AX:"Edit 完整请求地址"` 填 `http://127.0.0.1:<port>/v1/chat/completions`。目录地址会自动推成 `/v1/models`。`AX:"Edit API Key"` 留空。
5. 点 `AX:"Test connection catalog access"`（「测试连接」）。
   - 期望：「测试通过：1 个密钥均可访问模型目录」，mock 日志里有一次 `GET /v1/models`。
   - 这一步只验证目录能访问，不会调用 chat。
6. 点 `AX:"Fetch connection models"`（「获取模型」）→ 点 `AX:"Add catalog model mock-chat"`（「加入」）→ 勾上 `AX:"Enable model mock-chat"`。**从目录加入的模型默认不启用。**
   - 也可以在 `AX:"Edit 模型 ID"` 填 `mock-chat`，再点 `AX:"Add model to connection draft"`；手填的模型默认启用。
7. 点 `AX:"Save connection"`（「保存连接」）。期望回到管理页，左栏出现 `AX:"Connection E2E Mock"`，详情区显示「已启用 1 / 1」。可选：在 `AX:"Default model"` 里选 mock-chat。
8. 点 `AX:"Back to workspace"` → `AX:"New session"` → `AX:"Agent and model"` → 选 `AX:"Use alva · mock-chat"`。
9. 在 `AX:"Message"` 输入「回复 PONG」，点 `AX:"Send"`。
   - 期望：出现用户气泡，状态行显示「正在工作…」，然后出现 mock 的回复。
   - mock 日志的 POST 请求体里 `"model":"mock-chat"`。
   - 侧栏「最近」多一行，AX 名是 `<标题> · <状态>`。
10. 重开 app，点刚才那一行。期望整段对话还在。

## C2 — 启用本机 Codex，跑一个小编码任务（依赖：codex-login、network、project-folder）
1. 设置 → `AX:"Models and connections"`。左栏「检测到本机 CLI」区域里 Codex 行显示版本和路径（自动检测；刷新用 `AX:"Detect local CLIs"`）。
   - 如果显示「未找到 Codex 的本机登录目录…」，说明前置条件没满足，停止。
2. 点 `AX:"Use local Codex account"`。弹出确认卡「使用本机 Codex 账号？」，内容里有「默认策略：只有工作区可写、网络关闭；需要更多权限时 Codex 会先请你批准。」。点 `AX:"Confirm local engine"`。
   - 期望出现胶囊「已启用」。如果显示「重启后生效」，重开 app。
3. 回工作台 → `AX:"New session"` → 打开 `$E2E/proj` → `AX:"Agent and model"` → `AX:"Filter models: Codex · 本机 CLI"` → 点 Codex 那一行（前缀 `Use codex · `）。
   - 权限 chip 对非 Alva 引擎只是说明，三项都显示「…· 不可用」。这是预期行为。
4. **读文件、改一行、跑一条命令**：发送「读取 README.md 告诉我第一行；把 notes.txt 第 2 行改成 edited-by-codex；然后运行 ls -1」。期望：
   - 工具块 `AX:"Tool activity <rowID>"`：命令块的摘要带「· 退出码 0」，改文件块显示「修改 notes.txt · +1 -1」，并有「在右栏打开」（`AX:"Open tool file <rowID>"`）。
   - 磁盘上 notes.txt 第 2 行已改。
   - 注意：Codex 读文件走 shell，所以读文件没有「在右栏打开」。
5. **审批**：发送「运行 touch /tmp/alva-e2e-<ts>.txt（工作区外，需要请先申请权限）」。
   - 期望出现卡片 `AX:"Interaction card <rowID>"`，标题「需要你的允许」；状态行 `AX:"Composer status"` 显示「等待你的确认」；Send 按钮变成 `AX:"Send unavailable"`。
   - 点「允许」（这个按钮的 AX 名就是可见文字）→ /tmp 下出现该文件。
   - 反向用例：换一个文件名，点「拒绝」→ 文件不出现，这一轮继续往下走。
6. **停止**：发送「运行 sleep 60 然后回复 done」。看到「正在工作…」时点 `AX:"Stop"`。
   - 期望状态依次为「正在停止…」→「已停止，已保留部分输出」，`AX:"Send"` 恢复可用。
   - 出现「继续」条 `AX:"Continue stopped reply"`。点它会调 `Service.Turns.Continue`；引擎不支持时没有这个条。
7. **重开**：⌘Q 后重新启动 → 点侧栏这一会话 → 期望工具块和审批记录都还在。再追问「刚才 notes.txt 第 2 行改成了什么？」，回答里应包含 edited-by-codex，证明 Codex 原生会话已续上。

## C3 — 添加项目 Skill 并使用（依赖：mock-openai、project-folder、existing-session）
1. 先在 `$E2E/proj` 里用 mock-chat 发一条消息，建好会话。
2. 设置 → `AX:"Rules and Skills"`。在 `AX:"Rules project"` 选中该项目，页面显示「管理的目录：<proj>/.alva/skills」。
3. 点 `AX:"Add skill"`，然后填写：
   - `AX:"Skill name"`：`e2e-echo`（只能用小写字母、数字和连字符）
   - `AX:"Skill description"`：「当用户说 E2E-SKILL 时使用」
   - `AX:"Skill body"`：「回答时以 SKILL-OK 开头。」
   - `AX:"Skill explicit invocation"` 保持关闭
4. 点 `AX:"Save skill"`。
   - 期望出现绿字「已保存「e2e-echo」，…从下一轮起使用新内容。」。
   - 磁盘上存在 `<proj>/.alva/skills/e2e-echo/SKILL.md`，带 frontmatter（name、description、invocation）。
5. **明确使用**：回到该任务，在 `AX:"Message"` 里输入 `/`。弹出选择器（搜索框 `AX:"Search composer items"`，占位「/ 搜索命令与 Skills」）→ 点 `AX:"Select /e2e-echo"` → 草稿里出现 `/e2e-echo` 卡片 → 输入「测试」并点 `AX:"Send"`。
   - 期望 mock 日志的请求体里包含「回答时以 SKILL-OK 开头」。
   - 选中的 Skill 以 `InputSkills` 交给 Alva 适配器（`integration/engine/alva/adapter.go`）。正文是直接注入请求，还是以工具或目录形式出现，代码里没有追到底。如果请求体里只有名称或路径，记为「待查」，不要判失败。
   - 也可以从 `AX:"Add attachments"` →「命令与 Skills…」进入同一个选择器。
6. **自动使用**（可选）：设置 → 规则与 Skills →「当前任务」区域 → 打开 `AX:"Toggle project skills"`（没选任务时先点 `AX:"Choose settings session"`）。
   - 下一轮请求体里应出现 Skill 目录（说明文字）。要不要选用由模型决定，用 mock 时只断言目录在。
7. **停用**：关闭 `AX:"Enable skill e2e-echo"`。期望该行移到「旧版本…」，目录被移走，`/` 选择器里不再列出它。

## C4 — 右栏项目文件，工具块打开文件和 diff（依赖：existing-session、project-folder；第 5 步需要 mock-openai 的 `read_file`/`edit_file` 脚本或 Codex）
1. 在项目会话里点 `AX:"Open resource workspace"`，右栏出现。
2. 从右栏「＋」打开「项目文件」。在 `AX:"Search project files"` 按文件名或相对路径筛选，清空后查看目录树。在浅色和深色下，核对目录树顶边与工具栏下沿对齐，两侧及底部留 8 dp，圆角与左侧栏一致。收起目录树后，正文占回这部分空间；再次展开时仍显示先前的位置。
3. 单击 `AX:"Open resource README.md"`，在树左侧预览 Markdown。点顶栏折角纸张带放大镜的 `AX:"查看源码"`，核对代码行号，再点 `AX:"查看预览"` 返回文档。双击同一文件后应出现独立文件标签。
4. 请 Agent 修改文件，核对当前预览的内容。可从顶栏省略号 `AX:"文件操作"` 选择「刷新当前资料」。启用 Git 且当前文件有改动时，点带加减号的文档图标 `AX:"查看改动"`，核对差异后再点 `AX:"返回文件"`。点项目列表图标应只切换此文件树。
5. **工具块打开文件**：在调用过 `read_file`/`edit_file` 的回复里，点 `AX:"Tool activity <rowID>"` 展开 → 点「在右栏打开」`AX:"Open tool file <rowID>"`。
   - 期望右栏激活该文件的标签（`AX:"Select resource notes.txt"`）。
   - 文件在工作区外或不存在时，会退回「项目文件」标签，并按文件名搜索。
6. **diff**：编辑类工具块在块内显示 diff（`AX:"Tool diff <rowID>"`），并有「在右栏查看差异」`AX:"Open tool diff <rowID>"`（仅主对话；子智能体对话里的工具块没有）。
   - 期望右栏打开标签「<文件名> 改动」（`AX:"Select resource notes.txt 改动"`，铅笔图标），内容区 `AX:"Tool diff view"` 是与 Git 改动页同一个 diff 视图；头部是文件路径、「打开当前文件」和「重新读取差异」两个图标按钮。
   - 再点同一工具块的按钮只聚焦这个标签，不新开；另一次调用开它自己的标签。
   - 工具只记录了改动片段时（大多数编辑工具），标签顶部有提示「只显示改动片段」，旁边「打开当前文件」（`AX:"打开当前文件"、AX:"差异范围的说明"`）在右栏打开该文件；片段不显示行号。
   - ⌘Q 重开后，这些标签仍在，选中时从对话记录重新读出同一份 diff（标签只存调用位置，不存 diff 本身）。记录已不在时显示「这次改动不在对话记录中」。
   - 要看整轮 diff，走 C6 的「本轮改动」对话框。

## C5 — 启用 Git，在 Git 改动页只读审阅（依赖：git-enabled（需要重启）、git-repo、mock-openai）
1. 设置 → `AX:"Data and storage"`。「Git 访问」行如果显示「尚未检测本机 Git」，先点 `AX:"Detect Git"`，期望变成「已找到 Git，尚未启用…」。
2. 点 `AX:"Enable Git access"`（「启用 Git 访问…」）。弹出对话框「启用 Git 访问？」，点 `AX:"Confirm Git access"`。期望胶囊「重启后生效」。
3. 重开 app，回到「数据与存储」，期望胶囊「已启用」。
4. 把临时仓库作为项目打开，有两种方式：
   - 「选择文件夹…」
   - `AX:"Add project"` →「Git 仓库…」→ 在 `AX:"Repository path"` 填路径 → `AX:"Import repository"`。这种方式还会带出 worktree 行和会话 tab。

   打开后发一条消息，建好会话。在临时仓库的终端准备同一个文件的两份改动：编辑 notes.txt 后运行 `git add -- notes.txt`，再追加一行。记录 `git rev-parse HEAD` 和 `git ls-files --stage` 的输出。
5. 点 `AX:"Open resource workspace"` → `AX:"Open resource tab"` →「Git 改动」。期望标签 `AX:"Select resource Git 改动"`，顶栏显示改动文件数，树中 notes.txt 只出现一次。
6. 单击 notes.txt。左侧默认显示追加的未暂存行；切到「已暂存」后只显示第一次编辑的差异。双击树中该文件，打开所选比较侧的独立标签。
7. 返回「Git 改动」，隐藏并恢复文件树，点「刷新 Git 状态」。差异阅读区可用到面板底部，工具栏、文件行和底部均无 Git 写操作。
8. 比对 `git rev-parse HEAD` 和 `git ls-files --stage`，两者都与打开前一致。
9. 反向用例：Git 未启用时，该标签显示「Git 访问未启用」。点「打开数据与存储」应跳到设置页。注意：菜单项「Git 改动」本身没有门禁，始终可以点。

## C6 — 本轮保存点：审阅并撤销（依赖：project-folder、mock-openai 的 `edit_file` 脚本或 Codex；Git 仓库里还需要 git-enabled）
1. 设置 → `AX:"Data and storage"` → 打开 `AX:"Turn savepoints"`（「改动保存点」）。**不需要重启**，对之后发送的轮次立即生效。
   - 普通文件夹按「工作区文件」范围记录。Git 仓库在本次运行未启用 Git 时会提示「Git 仓库里的保存点需要 Git 访问…」，这一轮不记录保存点。
2. 在项目会话里发一轮会改 notes.txt 的消息。权限选「自动审批」，或者在审批卡上点「允许」。
3. 回复下方出现「查看改动」，AX 名是 `Review Turn changes <turnID>`；用户气泡上的同一入口是 `Review user Turn changes <turnID>`。点它，期望弹出 `AX:"Turn changes dialog"`，标题「本轮改动」，说明行「1 个文件」，并带范围说明。
4. 点 `AX:"Review changed file notes.txt"`，在 `AX:"Turn file before"`（「修改前」）和 `AX:"Turn file after"`（「修改后」）之间切换，期望内容不同。
5. 点 `AX:"Review undo Turn changes"`（「撤销本轮改动」），出现「撤销这 1 个文件的本轮改动？文件若已有后续修改会拒绝覆盖。」。点 `AX:"Confirm undo Turn changes"`。
   - 期望说明行变成「已撤销 · 会话记录保留」，磁盘上 notes.txt 恢复原样。
6. 反向用例：
   - 撤销前先手工再改一次 notes.txt，撤销应被拒绝。
   - 关闭保存点后再发一轮，该轮没有「查看改动」。

# 逐页矩阵

## 一、新任务

### S1 侧栏（共享）  （design: components/Sidebar.html，出现于 工作台/21、22）

任务未读、待处理和折叠汇总见[工作树状态验收](#工作树状态验收)。

统计：控件 25｜yes 23｜UI-only 0｜missing 0｜deferred 2
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Search | icon:Search | workspace_shell:buildWorkspaceSidebar → workspaceIconAction + openWorkspaceSearch（workspace_search:openWorkspaceSearch，⌘K 同入口 app:Build） | AX:"Search saved sessions"（tooltip 搜索任务） | yes (p.Service.Conversations.Page 标题/目录搜索 + Service.Search 消息搜索) | 点击/按 ⌘K → 出现 Dialog，输入框占位「搜索任务标题、目录或消息」；输入已有会话标题片段 → 结果区「会话」小标题下出现该会话行；点结果行 → 该会话打开 | existing-session |
| 2 | NewTask | icon:Plus | buildWorkspaceSidebar → startWorkspaceTask（workspace_actions:startWorkspaceTask → selectSession("")） | AX:"New session"（tooltip 新任务） | yes (nav，清空选中回欢迎页) | 先选一个会话，点它 → 主区回到「今天，想完成什么？」，header 标题「新任务」，侧栏无选中行 | existing-session |
| 3 | SidebarToggle | icon:PanelLeft | workspace_shell:buildWorkspacePaneControls → toggleWorkspaceSidebar → changeWorkspaceSidebar（layout 偏好持久化） | AX:"Collapse session navigation"（收起后变 AX:"Expand session navigation"） | yes (layout 偏好持久化) | 点击 → 侧栏消失、按钮移到左上；再点 AX:"Expand session navigation" 恢复；重开窗口后保持上次状态 | none |
| 4 | Partners | 伙伴与群聊 | buildWorkspaceSidebar → openWorkspaceCompanions（workspace_companions） | AX:"Companions and groups"；可见:「伙伴与群聊」 | deferred | — | — |
| 5 | Automations | 自动化 | buildWorkspaceSidebar → openWorkspaceAutomations（workspace_automation_index） | AX:"Automations"；可见:「自动化」 | deferred | — | — |
| 6 | AddProject | icon:Plus（项目标题右侧） | workspace_navigation_tabs:buildSidebarProjectsHeading → workspaceIconAction.Menu（稿只画 +，代码为点开菜单） | AX:"Add project"（tooltip 添加项目） | yes (打开菜单，见 6a/6b) | 点击 → 弹出菜单项「选择文件夹…」「Git 仓库…」 | none |
| 6a | AddProject 菜单项「选择文件夹…」（稿无） | — | 同上 → startWorkspaceTask + chooseWorkspace（workspace_project:chooseWorkspace，mygo.Dialog.Open 目录） | 可见:「选择文件夹…」 | yes (系统目录面板→p.workspace，首次发送时 Service.Create 落到该目录) | 点「选择文件夹…」→ 系统打开面板选目录 → 回到新任务页，发送一条消息后侧栏「项目」下出现该目录名行 | file-dialog+project-folder（发送需 mock-openai） |
| 6b | AddProject 菜单项「Git 仓库…」（稿无） | — | importWorkspaceDeveloperRepository → 对话框 buildWorkspaceDeveloperImport → confirmWorkspaceDeveloperImport（Service.DeveloperWorkspaces.Import + Worktrees） | 可见:「Git 仓库…」；对话框 AX:"Repository path"（占位「Git 仓库的绝对路径」）、「取消」、AX:"Import repository"（可见「导入」） | yes (Service.DeveloperWorkspaces.Import) | 点「Git 仓库…」→ 对话框「导入 Git 仓库」→ 填绝对路径 → 点「导入」→ 侧栏项目下出现仓库行（Code 图标）并展开列出 worktree；非绝对路径显示「请输入 Git 仓库的绝对路径。」 | git-repo+git-enabled（DeveloperWorkspaces 依赖 Git 访问开关，关闭时菜单项禁用） |
| 7 | Repository 行（稿为 Folder 图标，代码 Code 图标） | alva-agent | buildSidebarProject(repository=true) → toggleWorkspaceDeveloperRepository | 可见:「<仓库目录名>」（kit.ListRow，AX 取其文字） | yes (Service.DeveloperWorkspaces.Worktrees 读取) | 点击 → 展开/收起 worktree 列表；右键见 7a | git-repo+git-enabled |
| 7a | Repository 右键菜单 / +N 按钮（稿无） | — | buildSidebarProject：ContextMenu「刷新 Worktree」「显示新增的 N 个 Worktree」；Trailing 按钮「+N」 | 可见:「刷新 Worktree」；「+N」按钮 AX:"显示新增的 N 个 Worktree" | yes (refreshWorkspaceDeveloperWorktrees / acceptWorkspaceDeveloperPending) | 终端 `git worktree add` 新建一个 → 右键仓库行「刷新 Worktree」→ 出现「+1」→ 点它 → 新 worktree 行出现 | git-repo+git-enabled |
| 8 | MainWorktree | main | buildSidebarWorktree → workspaceNavigationAction(git-branch) → openWorkspaceDeveloper（Service.ConversationTabs.Read/Save） | AX:"main"（label=分支名；tooltip=worktree 路径） | yes (ConversationTabs.Read+Save，切换 worktree scope 与会话 tab) | 点「main」→ header 出现会话 tab 条（见 22 WorkspaceTabs），该行呈选中态 | git-repo+git-enabled |
| 9 | MainWorktreeToggle / LoginWorktreeToggle | icon:ChevronRight | buildSidebarWorktree → kit.IconButton → toggleSidebarTabs（只读展开） | AX:"Toggle worktree sessions <repoID> <path>"（tooltip 展开或收起会话） | yes (ConversationTabs.Read 读取冷 scope) | 点击 → 该行下方列出 message-square 图标的 tab 标题行；再点收起；读取中可见「正在读取会话…」 | git-repo+git-enabled |
| 10 | LoginWorktree | 登录改造 | 同 8（任意非 main worktree） | AX:"<分支名>" | yes (同 8) | 同 8，选另一 worktree → 主区 tab 条换成该 scope 的 tab | git-repo+git-enabled（≥2 个 worktree） |
| 10a | worktree 展开的 tab 行（稿示例） | — | workspace_navigation:buildWorkspaceNavigation case worktree-tab → openWorkspaceDeveloper(scope, tabID) | AX:"<tab 标题>"（tooltip 标题） | yes (ConversationTabs.Save 切活动 tab) | 展开后点某 tab 行 → 主区切到该会话，tab 条该项选中 | git-repo+git-enabled+existing-session |
| 11 | ProjectDiscussion/Review › Session | 整理需求文档 / 审阅交互流程 | buildWorkspaceNavigationSession（kind=session，项目展开后的会话行）→ selectSession | AX:"<标题> · <状态>"；可见:「<标题>」 | yes (nav，Service.Conversations.Detail 载入) | 点击项目行展开 → 点会话行 → 主区打开该会话，标题显示在 header | existing-session+project-folder |
| 12 | Session › More（项目会话行） | icon:More | 同函数 workspaceIconAction("session-more:…").Menu(buildSessionMenu) | AX:"Session actions <sessionID>"（tooltip 任务操作） | yes (打开菜单，见 14-16) | 点击 → 菜单「重命名」「置顶」「删除…」 | existing-session |
| 13 | CurrentThread/SecondThread › Session（最近对话行） | 整理桌面工作台 / 本周的工作安排 | 同 buildWorkspaceNavigationSession（kind=recent，分组标题代码为「最近」，稿为「最近对话」） | AX:"<标题> · <状态>" | yes (nav) | 点击 → 打开该会话；选中行高亮；运行中行尾转圈、等待中橙点 | existing-session |
| 13a | CurrentThread/SecondThread › More | icon:More | 同 12，recent 区域 | AX:"Session actions <sessionID>" | yes | 同 12 | existing-session |
| 14 | 菜单「重命名」（代码多出） | — | workspace_session_ops:buildSessionMenu → openSessionRename / submitSessionRename（Service.Conversations.Rename） | 可见:「重命名」；对话框「重命名任务」，输入 AX:"Session title"（占位「任务名称」），按钮「取消」「保存」 | yes (Conversations.Rename) | 点「重命名」→ 输入新名 →「保存」→ 侧栏该行标题即时变化；重开窗口仍为新名；空名显示错误 | existing-session |
| 15 | 菜单「置顶 / 取消置顶」（代码多出） | — | buildSessionMenu → toggleSessionPinned（Service.Conversations.SetPinned，上限 32） | 可见:「置顶」/「取消置顶」 | yes (Conversations.SetPinned + loadPinnedSessions) | 点「置顶」→ 侧栏「项目」之前出现「置顶」小标题（星标行）；再点「取消置顶」→ 该分组消失 | existing-session |
| 16 | 菜单「删除…」（代码多出） | — | buildSessionMenu → openSessionDelete → buildSessionDeleteDialog → confirmSessionDelete（Service.Conversations.Delete） | 可见:「删除…」；对话框「删除任务？」，按钮「取消」「删除」；运行中菜单项禁用 | yes (Conversations.Delete 软删，数据留本机) | 点「删除…」→「删除」→ 该行从侧栏与 ⌘K 搜索消失；若是当前会话回到新任务页；运行中会话该项禁用 | existing-session |
| 17 | 行右键菜单（代码多出） | — | button.ContextMenu(buildSessionMenu)，与「⋯」同内容 | 右键会话行 → 同 14-16 三项 | yes | 右键会话行 → 出现与「⋯」相同菜单 | existing-session |
| 18 | OpenSettings | icon:Settings | buildWorkspaceSidebar → openPreferences（preferences:openPreferences → setPane("preferences")，Service.Preferences.Read） | AX:"Open settings"（tooltip 应用设置）；旁边「本地工作台」仅为标签 | yes (nav 到设置，Preferences.Read；Service.Preferences==nil 时禁用) | 点击 → 进入设置页「通用」；侧栏被设置布局替换 | none |
| 19 | 置顶分组 / 项目文件行 / 分页 / 状态行（代码多出） | — | workspaceNavigationRows：「置顶」「项目文件」（→openWorkspaceSessionChooserForSession("resources")）、分页按钮、「载入项目」「项目加载失败 · 重试」 | 可见:「项目文件」；分页 AX:"Previous projects"/"More projects"/"Previous project tasks"/"More project tasks"/"Previous sessions"/"More sessions" | yes (项目文件→选任务页；分页→Service.BrowseWorkspaces/Conversations.NavigationPage) | 会话超过一页时点 AX:"More sessions" → 下一页；点「项目文件」→ 进入「选择任务」页 | existing-session（分页需 >64 会话/>8 项目） |
| 20 | 侧栏拖拽调宽（稿未画） | — | workspace_layout:buildWorkspaceSidebarResize（Role splitter） | AX:"Resize session navigation"（方向键调整/Home 恢复） | yes (layout 偏好持久化) | 聚焦后按 → 键 → 侧栏变宽，重开窗口保持 | none |

代码多出（稿未画）但属核心流程的控件：
- 会话行右键菜单与「⋯」菜单：重命名/置顶/删除…（workspace_session_ops:buildSessionMenu，wired yes）
- AddProject 菜单「选择文件夹…」「Git 仓库…」（核心：如何打开项目；wired yes）
- 「项目文件」行、分页按钮（wired yes，需大量数据才可见）

### 21 新任务  （design: pages/工作台/21 新任务.html）
统计：控件 7｜yes 5｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar（Search/NewTask/SidebarToggle/Partners/Automations/AddProject/Worktree/Session/OpenSettings 共 19 节点） | — | 见 S1 | 见 S1 | 见 S1 | 见 S1 | 见 S1 |
| 2 | RightWorkspaceToggle | icon:Panel | workspace_shell:buildWorkspaceResourceToggle（shell 级 Absolute 按钮，21/22 共用）→ openWorkspacePanel（无会话时仅置 resources.emptyOpen） | AX:"Open resource workspace"（展开后变 AX:"Collapse resource workspace"；tooltip 展开资料栏/收起资料栏） | yes (nav；无会话时右栏只出空态「选择任务后查看资料」+「选择任务」按钮) | 在新任务页点 → 右栏出现，文字「选择任务后查看资料」；点「选择任务」→ 进入「选择任务」页；再点 AX:"Collapse resource workspace" 收起 | none |
| 3 | PageTitle（稿「新任务」；代码是可点按钮） | 新任务 | workspace_shell:buildWorkspaceHeader（selected=="" 时 workspace-title-button）→ chooseWorkspace | AX:"Workspace title 新任务"（tooltip「选择项目文件夹 · <位置>」） | yes (mygo.Dialog.Open 目录 → p.workspace，首发消息时 Service.Create 使用) | 点标题 → 系统目录面板；选目录后 tooltip 位置变为目录名 | file-dialog |
| 4 | Composer（Attach/Permission/Model/Voice/Send） | — | Composer → 见 S2 | Composer → 见 S2 | Composer → 见 S2 | Composer → 见 S2 | — |
| 5 | Suggestions › ReadProject | 理解这个项目 | workspace_shell:buildWorkspaceWelcome → workspaceControlIconButton(ghost).OnClick → p.model.Draft = "请帮我理解这个项目的结构与主要功能。" | 可见/AX:「理解这个项目」（未设 Label，取文字） | yes (仅填入 composer 草稿，不发送；p.busy 时禁用) | 点击 → 输入框出现「请帮我理解这个项目的结构与主要功能。」，不自动发送，会话列表不变 | none（发送另需 mock-openai） |
| 6 | Suggestions › Research | 整理资料 | 同上，draft「请帮我整理资料，提炼重点并形成清晰的结构。」 | 「整理资料」 | yes (同 5) | 点击 → 输入框出现该草稿文本 | none |
| 7 | Suggestions › Review | 检查代码 | 同上，draft「请检查代码，找出潜在问题并说明改进建议。」 | 「检查代码」 | yes (同 5) | 点击 → 输入框出现该草稿文本 | none |

代码多出（稿未画）但属核心流程的控件：
- 标题栏「演示模式」文字（`Service.Demo`）；无会话时 `对话/轨迹` 分段不出现
- 欢迎页内红字 `p.problem`（断言错误用）；欢迎标题「今天，想完成什么？」可作 21 页到达判据

### S2 输入区 Composer（共享）  （design: pages/工作台/21 新任务.html、22 对话与面板.html、40 等待用户回答.html、交互/41 输入区添加菜单.html 中的 Composer）
统计：控件 14｜yes 14｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Editor（文字输入） | 占位「描述你要完成的任务…」 | workspace_composer_desktop.go:buildWorkspaceComposer（ui.TextAreaBase，Draft 经 markWorkspaceDraftEdited 持久化为共享草稿） | AX:"Message"（TextField）；区域 AX:"Task composer"；占位 可见:「告诉我你要完成什么…」，运行中「补充说明，Enter 排队…」 | yes（草稿落 Service.ComposerDrafts） | 聚焦输入「你好」；重开窗口后同一作用域草稿仍在；Enter 发送，Shift+Enter 换行 | none |
| 2 | @ 引用 | 稿无独立页（ComposerMenu References） | workspace_picker_desktop.go:buildWorkspacePicker/queryWorkspacePicker → p.Service.SearchComposerFileCandidates | 输入框里键入「@」；弹层 AX:"Workspace picker"，搜索框 AX:"Search composer items"（占位「@ 搜索当前项目或输入绝对路径」），行 AX:"Select @<相对路径>" | yes | 打开项目后输入「@README」，点 AX:"Select @README.md"；草稿出现引用卡片；发送后 mock 请求体含该文件 | project-folder（+mock-openai 验发送内容） |
| 3 | / 命令与 Skills | 稿无独立页（ComposerMenu Commands） | workspace_picker_desktop.go:buildWorkspacePicker（kind=commands/skills，行 Label "Select /<name>"） | 输入框键入「/」；搜索框 AX:"Search composer items"（占位「/ 搜索命令与 Skills」）；行 AX:"Select /<name>" | yes | 输入「/」应列出内置命令（含 /plan）；选一项出现命令卡片；详情按钮 AX:"Composer item details" | project-folder |
| 4 | Attach (+) | icon:Plus | workspace_composer_desktop.go:buildWorkspaceComposer（add 按钮）→ buildWorkspaceAttachmentMenu | AX:"Add attachments"；运行中/等待/加载中置灰 | yes (开菜单；菜单项见 41) | 点 AX:"Add attachments"，应出现 AX:"Composer menu"（弹层）含 AX:"Attach file" 等；再点收起 | none |
| 5 | Permission chip | 「每次询问 ▾」 | workspace_composer_desktop.go:workspaceComposerChip + workspace_permissions_desktop.go:buildNativePermissionMenu；计划模式开启时改写成「只读计划」 | AX:"Permission policy"；可见:「每次询问」/「自动审批」/「完全访问」/「只读计划」 | yes | 点 AX:"Permission policy"，弹层出现三项；chip 文案随选择变化 | none（仅 alva 引擎；非 alva 引擎是只读说明，三项置灰「…· 不可用」） |
| 6 | 权限项 每次询问 | PermissionMenu 项 | workspace_permissions_desktop.go:setWorkspacePermission → 无会话时仅存页内草稿；有会话时 p.Service.SetPermissionPolicy(ctx,id,Ask,false) | AX:"每次询问"（RoleMenuItemRadio，勾选态） | yes | 在已有会话中点 AX:"每次询问"；chip 显示「每次询问」；下一轮写文件触发审批卡 | existing-session（alva 引擎）+mock-openai |
| 7 | 权限项 自动审批 | sparkles | 同上 SetPermissionPolicy(Auto) | AX:"自动审批" | yes | 选后 chip 变「自动审批」；重开窗口并回到该会话仍为「自动审批」；工作区内写文件不再弹审批 | existing-session+mock-openai |
| 8 | 权限项 完全访问 + 二次确认 | triangle-alert | 同上：先 confirmFull=true 切到确认面板（nativeFullConfirmation 文案），再 setWorkspacePermission(Full,true) → SetPermissionPolicy(Full,true) | AX:"完全访问" → 面板 AX:"Full permission scope"；按钮 AX:"Cancel Full permission" 可见:「取消」，AX:"Confirm Full permission" 可见:「确认完全访问」 | yes | 点「完全访问」应出现确认文案「允许已启用能力在当前工作区内自动执行？…」，点 AX:"Confirm Full permission"，chip 变「完全访问」；点取消则不变 | existing-session |
| 9 | Model chip | 「GPT · ALVA ▾」→ 39 | workspace_composer_desktop.go:buildWorkspaceComposer（target chip）→ workspace_models_desktop.go:buildWorkspaceTargetMenu | AX:"Agent and model"；可见:当前模型 ID（无配置时「选择模型」，引擎默认时引擎名；默认不可用时加「（不可用）」） | yes | 点 AX:"Agent and model" 打开 39（AX:"Composer menu"） | 至少一条连接：mock-openai |
| 10 | Voice | VoiceInput Idle | workspace_voice_desktop.go:buildWorkspaceVoice/startWorkspaceVoice（speech.Start，结果写入草稿/待采纳） | 待机 AX:"Start dictation"；录音中 AX:"Stop dictation"（Description 为「m:ss」/「转写中」…）；通知区 AX:"Cancel dictation" 可见:「取消录音」、AX:"Apply dictation text" 可见:「采纳到草稿」、AX:"Discard dictation text" 可见:「丢弃文字」 | yes（系统本地识别；不支持平台按钮置灰） | 点 AX:"Start dictation" → 系统麦克风授权 → 说话 → 点 AX:"Stop dictation"；出现「语音文字保留待采纳，不会覆盖当前草稿。」点采纳后 Message 含转写文字 | mic-permission（人工，自动化难覆盖） |
| 11 | Send（禁用） | icon:ArrowUp Disabled | workspace_composer_desktop.go:workspaceComposerAction（disabled 时包一层 slot） | AX:"Send unavailable"（Tooltip 为不可发送原因，如「请输入消息后发送；Shift+Enter 换行。」） | yes | 空草稿时存在 AX:"Send unavailable" 且无 AX:"Send" | none |
| 12 | Send（可用） | icon:ArrowUp | workspace_actions_desktop.go:sendWorkspaceDraft → 新任务：Service.Create/CreateComposerSession(+SwitchTarget/SetPermissionPolicy/SetPlanMode) 再 p.send；已有会话 p.send→发送快照 | AX:"Send" | yes | 输入「hi」点 AX:"Send"；用户气泡出现「hi」，状态行「正在工作…」，最终 mock 回复出现 | mock-openai |
| 13 | Send→Stop | icon:Stop（22，运行中） | workspace_composer_desktop.go:buildWorkspaceComposer（running 分支）→ app_desktop.go:stopExecution → p.Service.Turns.Stop(ctx,id,executionID) | AX:"Stop"；Tooltip「停止任务；等待执行进程和回调清理完成。」，稿上「停止任务」文字代码里是纯图标 | yes | mock 慢流式响应时点 AX:"Stop"；状态行「正在停止…」→「已停止，已保留部分输出」；AX:"Send" 恢复 | running-turn+mock-openai（需可慢速/挂起的 mock） |
| 14 | Send（等待回答态，40） | icon:Pause Disabled | 同 11：等待时 workspaceComposerSendProblem=「任务正在等待回应…」→ disabled；编辑器 Disabled(waiting) | AX:"Send unavailable"；编辑器 AX:"Message" 不可编辑；状态行 可见:「等待你的回应」 | yes（图标是 arrow-up 而非 Pause，稿代码差异） | 触发提问后确认 AX:"Message" 不可输入、AX:"Send unavailable" 存在 | pending-question |

代码多出（稿未画）但属核心流程的控件：
- 运行中排队/插话：运行中 Enter=排队（Service.Turns.Queue），⌘Enter=插话（Service.Turns.Interject，引擎需支持）；队列区 AX:"Queued messages"，行按钮 AX:"修改排队消息" / AX:"取消排队" / AX:"现在发送"（均为 kit.IconButton，AX 名即中文），暂停态 可见:「发送队首」（即“继续”，Turns.SendQueued），保存/取消 可见:「保存」「取消」。workspace_thread_desktop.go:buildWorkspaceQueue/buildWorkspaceQueueRow — yes。依赖 running-turn。
- 上下文占用 chip + 弹层：workspace_context_meter_desktop.go（弹层 AX:"Context usage details"；AX:"Compact context before the next request" → Service.RequestContextCompaction；AX:"Cancel context compaction"）— yes，需已有一轮用量。
- 计划模式 chip 变体「只读计划」（见 41）；无模型时引导卡「还没有可用的模型」+按钮 AX:"Add model connection" 可见:「添加模型连接」（p.openConnections）— yes。
- 子 Agent 栏 AX:"Sub-agents"：「去批准」「停止」（Service.Turns.StopSubagent）；MCP/Hook 批准条 AX:"Pending workspace approvals"（见 40）。

### 41 输入区添加菜单  （design: pages/交互/41 输入区添加菜单.html）
统计：控件 10｜yes 8｜UI-only 0｜missing 2｜deferred 0
菜单容器 AX:"Composer menu"（弹层），内容 AX:"Composer menu contents"。
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | First | 「文件、图片或视频…」 | workspace_composer_desktop.go:buildWorkspaceAttachmentMenu → workspace_attachments_desktop.go:chooseWorkspaceFiles → mygo.Dialog.Open → captureWorkspaceFilePaths（发送时 Upload 保存原件） | AX:"Attach file"；可见:「文件、图片或视频…」 | yes | 点后弹系统打开面板「选择文件 — 立即保存私有原件，最多 256 MiB/文件」；选文件后 Composer 出现附件卡；发送后 mock 请求含附件 | file-dialog+mock-openai |
| 2 | Second | 「新建目标」 | 同上 new-goal 项 → workspace_goals_desktop.go:openWorkspaceGoal（弹层含 AX:"Goal name"、AX:"Goal completion criteria"、AX:"Goal scope"、AX:"Create goal"、AX:"Saved goals"、AX:"New goal form"、AX:"Cancel new goal"）→ Service.Goals.Create / Service.PrepareComposerGoal | AX:"New Goal"；可见:「新建或选择目标」（文案与稿不同）；非 alva 引擎/无 Goals 服务置灰 | yes（仅 alva 引擎） | 选 alva 模型→点此项→填名称与完成标准→点 AX:"Create goal"；草稿出现目标引用卡片 | existing-session? 否，新任务即可；alva 引擎+Goals 服务 |
| 3 | Third | 「计划模式」 | workspace_plan_desktop.go:buildWorkspacePlanMenuItem → setWorkspacePlanMode（无会话=页内草稿；有会话=Service.SetPlanMode） | AX:"Plan mode"（RoleMenuItemRadio，勾选显示 check）；可见:「计划模式」；alva 引擎限定，运行/加载中置灰 | yes | 点后 Permission chip 变「只读计划」；再点关闭恢复；有会话时重开窗口仍为计划模式 | existing-session（验持久化），alva 引擎 |
| 4 | Fourth | 「协同模式」 | 无（全仓无入口；属 deferred 伙伴线） | — | missing（应在 buildWorkspaceAttachmentMenu 的计划模式项后） | — | — |
| 5 | Fifth | 「添加目录…」 | 无（目录只能经 @ 引用已保存工作区路径；workspace_composer_transfer_desktop.go 明确不自动导入目录） | — | missing（应在菜单末尾，分隔线后） | — | — |
| 6 | Attach | icon:Plus | 同 S2#4 | AX:"Add attachments" | yes | 同 S2#4 | none |
| 7 | Permission | 「每次询问」 | 同 S2#5 | AX:"Permission policy" | yes | 同 S2#5 | none |
| 8 | Model | 「GPT · ALVA」 | 同 S2#9 | AX:"Agent and model" | yes | 同 S2#9 | mock-openai |
| 9 | Voice | VoiceInput Idle | 同 S2#10 | AX:"Start dictation" | yes | 同 S2#10 | mic-permission |
| 10 | Send（禁用） | icon:ArrowUp | 同 S2#11 | AX:"Send unavailable" | yes | 同 S2#11 | none |
代码多出（稿未画）但属核心流程的控件：
- 「文件或路径…」（AX:"文件或路径…"，folder 图标）→ openWorkspacePicker("references")，打开 @ 引用选择器 — yes。
- 「命令与 Skills…」（AX:"命令与 Skills…"，code-xml 图标）→ openWorkspacePicker("commands") — yes。
- 无分隔线；菜单顺序实际为：Attach file / 文件或路径… / 命令与 Skills… / Plan mode / New Goal。

## 二、连接 / 模型

### 23 模型与连接  （design: pages/设置/23 模型与连接.html）
当前验收（2026-11-23）：分别以仅本机智能体和含 API 连接的配置打开本页。前者在右侧显示各 CLI 的接入状态；后者选中一条连接时显示模型。切到本机智能体后重读连接仍保持当前来源；展开 API 的「连接详情」再核对认证、端点、目录测试与连接管理操作。以下保留原设计盘点。

统计：控件 48｜yes 40｜UI-only 0｜missing 8（More、KindAll/On/Off 为 yes 已计入；missing=More、ConnectionRow Error 态、GPTPro Unavailable 态、稿中示例行 Custom 的「能力待确认」副标，余见表）
| # | 控件 | 稿上文案/图标 | 原生实现 | 可点名称 | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | SettingsNav ×8 | 通用…开发者 | — | 见 S3 | 见 S3 | 见 S3 | — |
| 2 | HeaderReturn | 返回工作台 | workspace_settings_desktop.go:buildWorkspaceSettings (settings-back-workspace) | AX:"Back to workspace" 可见:「返回工作台」 | yes (nav) p.setPane("") | 点击→回工作台输入区 | none |
| 3 | DefaultModel 选择器 | GPT · ALVA ▾ | workspace_default_model_desktop.go:buildWorkspaceDefaultModel/chooseDefaultModel | AX:"Default model"（弹层 AX:"Default model menu"）可见:「自动 · <模型>」或「<模型> · ALVA」 | yes HubService.SetDefaultModel→Preferences.Update（app 偏好持久化） | 点开选一行→按钮文案变；重启后仍在；新任务默认用它。「自动」行=清除。无 Preferences 时置灰 | mock-openai(已有启用模型) |
| 4 | ConnectionRow ×N | 头像/名称/Key 提示 · N 个模型 | workspace_connections_manager_desktop.go:connectionListRow | AX:"Connection <名称>" | yes (选中→右侧详情) | 点行→右侧标题变；副标「…xxxx · N 个模型」，停用前缀「已停用 ·」 | 先有连接 |
| 5 | ConnectionRow Error 态「密钥失效 · 可重试」 | G / 密钥失效 | 无 | — | missing（无失效状态；Key 缺失走详情提示条） | — | — |
| 6 | UseLocal 使用本机账号 | 使用本机账号 | workspace_local_engines_desktop.go:buildLocalEngineRow（每个 Available 的 CLI 一个）→ buildLocalEngineConfirm → LocalEnginesService.Enable | AX:"Use local Codex account"/"Use local Claude Code account"/"Use local Pi account" 可见:「使用本机账号」 | yes Enable→SaveLocalEngines+bootstrap.registerLocalEngine | 见 C2 | codex-login / claude-cli / pi-cli |
| 7 | AddConnection | 添加连接 | manager:buildConnectionManager (connection-list-add)→startConnectionCreate（mode="sources"） | AX:"添加连接" | yes (nav 到 24) | 点击→出现「添加供应商」 | none |
| 8 | EditConnection | 编辑连接 | manager:buildConnectionDetailHeader→editConnection（mode="form"，draft.ID 非空） | AX:"Edit connection" 可见:「编辑连接」 | yes (nav 到 45) | 点击→标题「编辑连接」 | 先有连接 |
| 9 | More ⋯ | icon:More | 无；代码展开为两个控件：「启用连接/禁用连接」(AX:"Toggle connection enabled")→Connections.SetEnabled；垃圾桶(AX:"Delete connection" 无中文)→内联确认「取消删除」(AX:"Cancel delete connection")/「确认删除」(AX:"Confirm delete connection")→Connections.Delete | 见左 | More=missing；展开项 yes | 点「禁用连接」→徽标「已停用」+提示条，模型选择器不再含其模型；点垃圾桶→确认→连接消失 | 先有连接 |
| 10 | 连接管理页读取恢复 | 重新读取 | openConnections → reloadConnections → Connections.Read；本机配置读取失败或管理操作返回版本冲突时，错误旁提供重试 | AX:"重新读取" | yes | 进入管理页自动读取；重试成功后恢复可操作状态；编辑草稿通过表单「重新载入」处理 | 读取异常或版本冲突 |
| 11 | AddModel 添加模型 | 添加模型 | manager:buildConnectionModelList (connection-add-model)→p.openConnectionModelAdd（43 弹窗） | AX:"Add model manually" 可见:「添加模型」 | yes（打开 43 手动添加模型弹窗） | 点击→出现 AX:"Add model dialog"「手动添加模型」 | 先有连接 |
| 12 | KindAll/KindOn/KindOff | 全部/已启用/未启用 | manager:connectionModelGroups + model-filter-* | AX:"Model filter 全部"/"Model filter 已启用"/"Model filter 未启用" | yes（纯本地过滤，真实过滤 Models） | 点「未启用」→仅显示未启用组 | 有模型 |
| 13 | SearchModels | 搜索模型 | connection-model-search | AX:"Search connection models" placeholder「搜索模型」 | yes（本地过滤 ID/名称） | 输入子串→列表过滤；无匹配「没有匹配的模型」 | 有模型 |
| 14 | ModelRow ×8（GPT…Custom；含「视觉」徽标） | 头像/名称/ID | manager:buildConnectionModelRow | 行无名称；子控件见 15/16 | yes（展示 entry.Models；「视觉」=ImageCapable） | 行按「已启用 N」「未启用 N」分组（AX:"Model group 已启用"可折叠） | 有模型 |
| 15 | Settings 滑块图标 ×8 | icon:Sliders | buildConnectionModelRow (settings)→p.openConnectionModelSettings（42 弹窗） | AX:"Model settings <modelID>" | yes（打开 42 模型设置弹窗） | 点击→出现 AX:"Model settings dialog"「模型设置」 | 有模型 |
| 16 | Enabled 开关 ×8 | Switch | buildConnectionModelRow (enabled)→saveConnectionModelEnabled→Connections.Save | AX:"Enable model <modelID>" | yes（改后立刻影响 AvailableTargets） | 切换→「已启用 N / M」变；输入框模型选择器出现/消失该模型 | 有模型 |
| 17 | GPTPro Unavailable 态 /开关 Disabled | 需要更高的账户等级 | 无该状态（开关仅在保存中置灰） | — | missing | — | — |

代码多出（稿未画）但属核心流程：
- 详情区「密钥/端点」两行与连接提示条（connectionNotices：停用/无模型/无启用模型/未设置 API Key）——只读，yes。
- 左栏「检测到本机 CLI」块：未检测到时「未检测到 X」+「手动选择可执行文件」(AX:"Choose Codex executable")→输入框 AX:"Codex executable path"→「检查」(AX:"Check Codex executable")→LocalEnginesService.ProbeExecutable，yes。已启用行「停用」(AX:"Disable local Codex")→LocalEnginesService.Disable，yes；状态徽标：「已启用」「重启后生效」「无法启用」「由启动参数配置」「即将支持」。
- 0 连接空态「还没有模型连接」+「添加连接」(AX:"添加连接")。
- 本机引擎显示名：Codex / Claude Code / Pi（hub.LocalEngineName），仅 Codex/Claude/Pi 可启用（bootstrap.LocalEngineSupported）。

### 24 选择供应商  （design: pages/连接/24 选择供应商.html）
当前验收：从设置进入时，弹窗居中，背景可辨认当前设置与所选来源。在小窗口滚到列表底部后，仍可点标题栏关闭。
| # | 控件 | 稿上文案 | 原生实现 | 可点名称 | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | 弹窗外侧 / Esc | — | buildConnectionSources → cancelConnectionDraft | Esc | yes | 关闭后仍选中原来源；背景按钮未被触发 | none |
| 2 | Close ✕ | icon:Close | workspace_connections_desktop.go:buildConnectionSources (connection-sources-close) | AX:"Cancel connection sources" | yes (nav) | 点击回管理页 | none |
| 3 | ProviderSearch | 搜索来源 | connections-source-search | AX:"Search connection sources" | yes（本地过滤，匹配名称或 id） | 输入「goo」→只剩 Google Gemini | none |
| 4 | ChooseOpenAI | OpenAI | connectionSourceRow→chooseConnectionSource("OpenAI") | AX:"Add OpenAI connection" | yes (nav 到 25；预置 Responses/api.openai.com) | 点击→标题「添加连接」副标「OpenAI · api.openai.com」 | none |
| 5 | ChooseAnthropic | Anthropic | 同上 | AX:"Add Anthropic connection" | yes | 同上 api.anthropic.com | none |
| 6 | ChooseGemini | Google Gemini | 同上 | AX:"Add Gemini connection" | yes | 同上 | none |
| 7 | ChooseCustom | 自定义连接/兼容 API 或自有服务 | 同上 | AX:"Add Custom connection" | yes (nav 到 26) | 点击→表单含名称/协议/地址 | none |
| 8 | ChooseLocal | 本地服务/连接已经启动的 HTTP 服务 | 同上 | AX:"Add Local connection" | yes (nav，同自定义表单，预置名「本地模型服务」、OpenAI Chat Completions、无认证) | 用于 mock-openai | mock-openai |
| 9 | ChooseAccount 本机 Agent 账户 | 由你选择并确认… | workspace_connections_desktop.go:buildConnectionSources（其他来源末行，仅装配本机 CLI 服务时出现）→展开 workspace_local_engines_desktop.go:buildLocalAccountSources→「使用本机账号」→同一 buildLocalEngineConfirm→LocalEnginesService.Enable；成功回管理页，取消回来源 | AX:"Add Account connection"；展开后 AX:"Use local Codex account"/"Use local Claude Code account"/"Use local Pi account"，确认 AX:"Confirm local engine" | yes | 点「选择工具」→列出 Codex/Claude Code/Pi（版本·路径/未检测到）→使用本机账号→确认→回管理页且对应工具显示「已启用」 | codex-login / claude-cli / pi-cli |
弹窗标题为「添加连接」，分组为「API 模型连接」与「本机 AI 工具」。

### 25 配置连接  （design: pages/连接/25 配置连接.html，Preset=OpenAI/Anthropic/Gemini）

**连接表单通用验收（25／26／45）**　从设置点「添加连接」，分别选择 OpenAI、Anthropic、Gemini、自定义和本地 HTTP，核对切换后外框位置、背景及原选中来源。窄窗滚动正文，确认仍可返回、关闭和保存。输入内容后返回再选同一来源，草稿应保留；保存后重开核对实际内容；编辑后取消应保留原记录。

统计：控件 10｜yes 9｜UI-only 0｜missing 1（ProviderModels 区在代码里是「模型（可选）」，含获取模型）
| # | 控件 | 稿上文案 | 原生实现 | 可点名称 | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | WizardBack | 返回选择供应商 | workspace_settings_desktop.go (connection-form-back)→backConnectionForm | AX:"Back from connection form" 可见:「返回选择供应商」（编辑态「返回模型与连接」） | yes (nav，保留同来源草稿) | 点击回 24 | none |
| 2 | Close ✕ | icon:Close | buildConnectionForm (connection-form-close)→cancelConnectionDraft | AX:"Close connection draft" | yes (nav) | 点击回管理页，不保存 | none |
| 3 | ConnectionSettings 折叠 | 连接设置 | connection-details 切换 v.details；展开后出现「连接名称」(AX:"Edit 连接名称")、「API 协议」下拉(AX:"Connection protocol")、「完整请求地址」(AX:"Edit 完整请求地址") | AX:"Connection details" 可见:「连接设置」 | yes（草稿字段，保存进 Connection） | 展开→三项出现，预置值 OpenAI/OpenAI Responses/https://api.openai.com/v1/responses | none |
| 4 | ApiKey 密码框 | •••• | workspaceControlPassword (connection-key)；Key 在内存草稿，保存时进 hub_connection_credentials | AX:"Edit API Key"（眼睛 AX:"Toggle API Key visibility"）placeholder「粘贴你的 API Key」 | yes（存储见全局事实） | 输入 Key→保存→详情「密钥」行显示「…末位 使用中」，Key 不回显 | real-model 或 mock-openai |
| 5 | Test 测试连接 | 测试连接 | buildConnectionProbe→runConnectionProbe(true)→ConnectionsService.TestConnection（GET 目录，非 chat） | AX:"Test connection catalog access" 可见:「测试连接」（有记录后「重新测试」；进行中「取消请求」AX:"Cancel connection request"） | yes | 点击→结果行变成「测试通过：1 个密钥均可访问模型目录」或「测试失败：…」；改任一字段即重置为「尚未测试连接」 | mock-openai/real-model + network |
| 7 | Fetch 获取模型 | 获取模型 | connection-catalog-fetch→runConnectionProbe(false)→FetchModels | AX:"Fetch connection models" 可见:「获取模型」(失败后「重试」，空目录「重新获取」) | yes | 成功→「目录 N 个 · 筛选 M 个 · 已加入 K 个」+候选行 | 同上 |
| 8 | Manual ID | 输入模型 ID | connection-model-id（Enter 也添加） | AX:"Edit 模型 ID" | yes | 填 id | none |
| 9 | Manual Add | 添加 | connection-model-add→addConnectionModel（默认 Enabled=true） | AX:"Add model to connection draft" 可见:「添加」 | yes（写草稿，保存后生效） | 填 id→「添加」可点→下方出现该模型行与 AX:"Enable model <id>" 勾选 | none |
| 10 | Cancel | 取消 | connection-cancel→cancelConnectionDraft | AX:"Cancel connection draft" 可见:「取消」 | yes (nav) | 点击回管理页，不新增 | none |
| 11 | Save | 保存连接 | connection-save→saveConnectionDraft→Connections.Create | AX:"Save connection" 可见:「保存连接」 | yes | 点击→回管理页，新连接被选中；重开窗口仍在 | none |
代码多出：「高级设置」(AX:"Advanced connection headers")展开→「模型目录地址（可选，同源）」、「替换请求头」(AX:"Replace saved headers")+「添加请求头」(AX:"Add header")；「添加备用密钥」(AX:"Add backup key")；左下「启用此连接」复选框(AX:"Enable connection draft")默认勾；候选分页「上一页」「下一页」；候选行「加入」(AX:"Add catalog model <id>")、每个草稿模型的「声明图像输入」(AX:"Image input declaration <id>")、上下文窗口输入(AX:"Context window tokens <id>")、删除(AX:"Remove model <id>")。均 yes。

### 26 自定义连接  （design: pages/连接/26 自定义连接.html，Source=Custom）
统计：控件 17｜yes 16｜UI-only 0｜missing 1（稿内模型 Checkbox 区实现为目录候选+草稿模型行；认证方式下拉 2026-11-16 已接线）
与 25 的差异：Custom/Local 来源下「连接名称/API 协议/完整请求地址」始终展开，无「连接设置」折叠按钮；Key 标题「API Key（可选）」placeholder「服务不需要认证时留空」。
| # | 控件 | 稿上文案 | 原生实现 | 可点名称 | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | WizardBack / 2 Close / 15 Cancel / 16 Save | 同 25 | 同 25（Save=Connections.Create） | 同 25 | yes | 同 25 | none |
| 3 | Name | 我的模型服务 | connectionTextField connection-name | AX:"Edit 连接名称" | yes | 输入名称，保存后出现在左栏 | none |
| 4 | Auth 认证方式 下拉 | API Key | buildConnectionIdentity（连接名称右侧）：API Key / 无需认证；无需认证=Auth none 并隐藏密钥区；API Key 时密钥留空仍保存为无认证（原规则）。自定义默认 API Key，本地服务默认无需认证 | AX:"Connection auth"（选项「API Key」「无需认证」） | yes | 选「无需认证」→密钥框消失、出现「无需认证：请求不附带 API Key。」→保存后连接无密钥 | none |
| 5 | Protocol | OpenAI Responses | workspaceControlSelect connection-protocol，选项：OpenAI Responses / OpenAI Chat Completions / Anthropic Messages / Gemini | AX:"Connection protocol"（点开后点选项文案） | yes | 选「OpenAI Chat Completions」；Custom 默认「OpenAI Responses」，Local 默认 Chat Completions | none |
| 6 | Endpoint | https://api.example.com/v1/responses | connection-endpoint；输入时 followConnectionCatalog 自动推导目录 URL | AX:"Edit 完整请求地址" | yes | 填 http://127.0.0.1:PORT/v1/chat/completions | mock-openai |
| 7 | ApiKey | •••• | 同 25 | AX:"Edit API Key" | yes | 可留空 | none |
| 8 | Advanced 高级设置 | 高级设置 | connection-advanced | AX:"Advanced connection headers" 可见:「高级设置」 | yes | 展开出目录地址与请求头 | none |
| 9 | Test | 测试连接 | 同 25 | AX:"Test connection catalog access" | yes | 同 25；mock 须提供 GET /v1/models | mock-openai |
| 10 | Fetch | 获取模型 | 同 25 | AX:"Fetch connection models" | yes | 同 25 | mock-openai |
| 11 | Search 搜索模型… | 搜索模型… | connection-catalog-search（仅目录 ready 后出现） | AX:"Search fetched models" | yes（本地过滤） | 获取后输入过滤 | mock-openai |
| 12-13 | ModelA/B Checkbox | GPT / GPT Mini | 目录候选行「加入」→草稿行 AX:"Enable model <id>" 复选框 | AX:"Add catalog model <id>" / "Enable model <id>" | yes（需手动勾选启用） | 加入后勾选 | mock-openai |
| 14-15 | Manual ID/Add | 同 25 | 同 25 | 同 25 | yes | 同 25 | none |

### 45 编辑连接  （design: pages/连接/45 编辑连接.html）
统计：控件 15｜yes 12｜UI-only 0｜missing 3（Backup/Primary Replace/Remove 以不同控件实现按 yes 计，见表；ModelsHint 稿句不存在；认证方式下拉 2026-11-16 已接线）
编辑表单入口：23 的「编辑连接」（「添加模型」与模型滑块自 2026-11-16 改开 43/42 弹窗）。标题「编辑连接」，副标「<名> · <协议> · 修改只影响之后的新一轮」。
| # | 控件 | 稿上文案 | 原生实现 | 可点名称 | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | SheetBack | 返回模型与连接 | connection-form-back→backConnectionForm（编辑态=cancelConnectionDraft） | AX:"Back from connection form" 可见:「返回模型与连接」 | yes (nav) | 回管理页不保存 | none |
| 2 | Close | icon:Close | connection-form-close | AX:"Close connection draft" | yes (nav) | 同上 | none |
| 3 | Name | OpenAI · 主连接 | connection-name（编辑态默认展开） | AX:"Edit 连接名称" | yes | 改名→保存→左栏名称变 | 先有连接 |
| 4 | Auth 下拉 | API Key | 同 26 #4，按已存 Auth 回显；有已存密钥时选「无需认证」提示「保存后会移除此连接已保存的 N 个密钥。」（后端 Auth=none 清除规则），切回 API Key 不改密钥 | AX:"Connection auth" | yes | 编辑有密钥的连接→选无需认证→出现移除提示→取消则密钥不变 | 先有连接 |
| 5 | AddKey 添加备用密钥 | 添加备用密钥 | connection-key-add→addBackupKey（上限 hub.MaxConnectionKeys） | AX:"Add backup key" 可见:「添加备用密钥」 | yes（保存时 ReplaceKeys，Keep 索引保留未改密钥） | 点击出现密码框 AX:"Backup key 1"，填后保存→详情「备用 1 个…」 | 先有连接 |
| 6 | Primary/Backup Replace icon:Edit | 编辑 | 实现为文字按钮「替换」，每个已存密钥一个 | AX:"Replace key <n>" 可见:「替换」；点后出现 AX:"Replacement for key <n>" | yes | 点「替换」→输入新 Key→保存 | 先有 Key |
| 7 | Primary/Backup Remove icon:Trash | 删除 | 每个已存密钥垃圾桶 | AX:"Delete key <n>"（新增备用 AX:"Delete backup key <n>"） | yes（删后保存，若全删→Auth none） | 点击该行消失→保存 | 先有 Key |
| 8 | Protocol | OpenAI Responses | connection-protocol | AX:"Connection protocol" | yes | 改后探测结果重置；改源后须重填 Key 才能测试（catalogDraft 保护） | none |
| 9 | Url | https://api.openai.com/v1/responses | connection-endpoint | AX:"Edit 完整请求地址" | yes | 同上 | none |
| 10 | TestRow 重新测试 | 重新测试 | buildConnectionTestBlock→buildConnectionProbe→TestConnection | AX:"Test connection catalog access" 可见:「测试连接」；已有记录时可见「重新测试」 | yes（未改动草稿时结果落库，重开页显示「上次测试：…」） | 点击→结果行更新，附逐密钥耗时 | mock-openai/real-model |
| 11 | Footer Delete 删除连接 | 删除连接 | connection-form-delete→deleteReview→内联「取消删除」(AX:"Cancel delete connection")/「确认删除」(AX:"Confirm delete connection")→Connections.Delete | AX:"Delete connection" 可见:「删除连接」 | yes（连同模型与凭据；会话记录保留） | 点→确认→回管理页，连接消失，模型选择器不再含其模型 | 先有连接 |
| 12 | Cancel | 取消 | connection-cancel | AX:"Cancel connection draft" | yes (nav) | 不保存 | none |
| 13 | Save 保存修改 | 保存修改 | connection-save→saveConnectionDraft→Connections.Save（revision 校验） | AX:"Save connection" 可见:「保存修改」 | yes | 保存→管理页数据更新；冲突提示「连接已在其他窗口更改…」 | none |
| 14 | ModelsHint 稿句 | 模型的启用…在「模型与连接」页管理 | 无（代码表单内含完整「模型（可选）」区） | — | missing | — | — |
代码多出（核心流程）：表单头「重新载入」(AX:"Reload connection draft")→Connections.Read；「恢复保存结果」(AX:"Recover connection creation")→ResolveCreation；「启用此连接」复选框(AX:"Enable connection draft")；「获取模型」/「模型（可选）」区全部控件同 25；Esc 在 sources 页可取消。均 yes。

### 42 模型设置  （design: pages/连接/42 模型设置.html）
统计：控件 11｜yes 8｜UI-only 0｜missing 3（2026-11-16 起为 Kit 弹窗；用途、工具调用、思考程度默认值后端无字段，不展示）
实现：workspace_connections_model_dialog_desktop.go:buildConnectionModelDialog。23 的模型行滑块 AX:"Model settings <id>"→openConnectionModelSettings 打开 AX:"Model settings dialog"；保存只改这一个模型，用打开时读到的 revision 走 Connections.Save，不带任何密钥/请求头编辑（已存密钥原样保留）；冲突保留弹窗草稿并出现「重新载入」(AX:"Reload model dialog")；保存中关窗守卫生效，取消/Esc 不写入。
| # | 控件 | 稿上文案 | 实现 | 可点名称 | 接线 | 测试 |
|---|---|---|---|---|---|---|
| 1 | Close | icon:Close | kit.DialogHeader 关闭（Esc/点遮罩同效，保存中不关闭） | AX:"关闭" | yes | 点后弹窗消失、零写入 |
| 2 | ModelID(只读) | model-id-1 | 只读输入+锁图标，提示「已有模型的身份保持不变。」 | AX:"Model ID" | yes | 显示准确模型 ID，不可编辑 |
| 3 | DisplayName | GPT | 输入框，占位为模型 ID；空=显示模型 ID | AX:"Model display name" | yes | 改名→保存设置→列表显示新名 |
| 4 | Purpose 用途 | 对话 | 无（后端无用途字段） | — | missing | — |
| 5 | Context | 128000 | 输入框（空=未声明，1024–104857600 之外就地报错不写入）；目录已声明时只读并注明优先 | AX:"Model context window" | yes | 填 12→就地报错；填 128000→保存后 ContextWindow=128000 |
| 6 | Vision 开关 | On | 能力声明·视觉输入 Switch（只来自显式声明） | AX:"Model image input" | yes | 打开→保存→列表出现「视觉」徽标 |
| 7 | Tools 开关 | On | 无（后端无工具调用声明） | — | missing | — |
| 8 | Reasoning 默认 | 跟随模型默认 | 无（推理强度在输入框模型参数弹窗，见 workspace_model_preferences_desktop.go） | — | missing | — |
| 9 | Visibility 对话选择器 | 启用 | Select 启用/停用 = 模型 Enabled | AX:"Model visibility"（选项「启用」「停用」） | yes | 选停用→保存→该模型进「未启用」组且不再出现在模型选择里 |
| 10 | Cancel / 11 Save 保存设置 | 取消 / 保存设置 | kit.DialogFooter；左侧「此连接的模型默认值 · 下一轮生效」 | AX:"Cancel model dialog" / AX:"Save model settings" | yes | 取消零写入；保存→revision+1、其他模型与密钥不变、弹窗关闭 |
自动化：TestConnectionModelSettingsDialogSavesOneModelAndKeepsKeys、TestConnectionModelDialogConflictKeepsDraftReloadsAndGuardsClose。

### 43 手动添加模型  （design: pages/连接/43 手动添加模型.html）
统计：控件 11｜yes 8｜UI-only 0｜missing 3（2026-11-16 起为 Kit 弹窗；用途、工具调用、思考程度默认值后端无字段，不展示）
实现：同 42 的 buildConnectionModelDialog（add 模式）。23「添加模型」AX:"Add model manually"→openConnectionModelAdd 打开 AX:"Add model dialog"「手动添加模型」，副标「添加到 <连接名>」；新模型追加到该连接，用打开时读到的 revision 走 Connections.Save，不改已有模型与密钥。
| # | 控件 | 稿上文案 | 实现 | 可点名称 | 接线 | 测试 |
|---|---|---|---|---|---|---|
| 1 | Close | icon:Close | 同 42 | AX:"关闭" | yes | 点后零写入 |
| 2 | ModelID | 填写准确的模型 ID | 输入框，提示「按模型服务要求填写。」；空、前后空格、超长/含换行、与本连接已有 ID 重复均就地报错（保留大小写与符号） | AX:"Model ID" | yes | 填 alpha-model（已存在）→「此连接已有模型「alpha-model」。」且零写入 |
| 3 | DisplayName | 我的模型 | 输入框（可选） | AX:"Model display name" | yes | — |
| 4 | Purpose 用途 | 对话 | 无（后端无用途字段） | — | missing | — |
| 5 | Context | 未声明 | 输入框，空=未声明，越界就地报错 | AX:"Model context window" | yes | 填 200,000→保存后 ContextWindow=200000 |
| 6 | Vision 开关 | Off | 视觉输入 Switch，默认关 | AX:"Model image input" | yes | — |
| 7 | Tools 开关 | Off | 无 | — | missing | — |
| 8 | Reasoning 默认 | 跟随模型默认 | 无 | — | missing | — |
| 9 | Visibility 对话选择器 | 启用 | Select 启用/停用，默认启用 | AX:"Model visibility" | yes | — |
| 10 | Cancel | 取消 | 同 42 | AX:"Cancel model dialog" | yes | 零写入 |
| 11 | Add 添加到连接 | 添加到连接 | 追加一个模型后 Connections.Save；左侧「此连接 · 不改变已有模型」 | AX:"Add model to connection" | yes | 保存→列表出现 AX:"Enable model <id>"，已有模型/密钥不变 |
自动化：TestConnectionModelAddDialogValidatesAndAppends。

### 39 模型选择器  （design: pages/交互/39 模型选择器.html）
统计：控件 17｜yes 15｜UI-only 2｜missing 0｜deferred 0
结构提示：稿上 ModelOptions(300)+ModelPicker(640) 并排常显；代码是 Picker 弹层（AX:"Composer menu"），ModelOptions 只在点某行滑块按钮后以独立 popover（AX:"Model options"）附着在 Picker 旁。供应商过滤图标是动态的（全部模型/收藏/每条已配置连接一个/每个本机 CLI 一个），不是固定的 OpenAI/Anthropic/Local。
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | ModelSearch | 「搜索模型…」 | workspace_models_desktop.go:buildWorkspaceModelPicker（TextInputBase，OnChange→filter；↓ 移到列表，Enter 选中高亮行） | AX:"Search models"；可见占位:「搜索模型…」 | yes（本地过滤） | 输入模型名片段，列表只剩匹配行；无匹配显示「没有匹配的模型」 | 至少一条连接 |
| 2 | ClosePicker | icon:Close | 同上 workspaceIconAction(close-models) → *h.open=false + composer.closePopovers | AX:"Close model picker" | yes | 点后 AX:"Composer menu" 消失，chip 模型不变 | none |
| 3 | Favorites 过滤 | icon:Star | 同上 providers 列表（source key "favorites"，仅连接存储装配时存在） | AX:"Filter models: 收藏" | yes（本地过滤） | 先收藏一行，再点此过滤，只剩收藏行 | 连接存储 |
| 4 | AllProviders 过滤 | icon:Chip | 同上 source「全部模型」(cpu) | AX:"Filter models: 全部模型" | yes | 点后列出所有模型 | none |
| 5 | OpenAIProvider 过滤 | icon:Globe | 同上，每条已配置连接一个按连接名的图标（OpenAI 协议=globe） | AX:"Filter models: <连接名>"（连接名由用户配置，非固定「OpenAI」） | yes | 点后只列该连接的模型行 | mock-openai（连接名取测试里建立的名字） |
| 6 | AnthropicProvider 过滤 | icon:Brain | 同上（Anthropic 协议=cpu，Gemini=sparkles；图标与稿不同） | AX:"Filter models: <连接名>" | yes | 需第二条 Anthropic 协议连接 | real-model 或第二个 mock 连接 |
| 7 | LocalProvider 过滤 | icon:Terminal | 同上：每个启用的本机 CLI 一个（名称「Claude Code · 本机 CLI」等） | AX:"Filter models: <引擎名> · 本机 CLI" | yes | 启用本机引擎后出现；点后只列引擎默认模型行 | claude-cli / codex-login / pi-cli |
| 8 | Model 行（选择） | 「GPT / OpenAI · 主连接 · 视觉输入」 | workspace_models_desktop.go:buildWorkspaceModelRow → chooseWorkspaceModel：无会话=写 composer.target + 草稿；有会话=switchBranch→app_desktop.go:changeWorkspaceBranch→p.Service.SwitchTarget(ctx,id,target,…)；校验 Service.ValidateTarget | AX:"Use <engine> · <modelID>"（engine 小写如 alva；示例 "Use alva · gpt-4o"；无可用 Agent 时 "Choose Agent · <model>"）；可见:行内模型名 + 「连接名 · 视觉 · 已声明/能力未声明」 | yes | 点另一行；弹层关闭，AX:"Agent and model" 文字变为该模型；发新消息，mock-openai 请求体 model 字段为所选模型 ID | mock-openai（≥2 个模型） |
| 9 | 行内 Favorite 星标 | icon:Star | buildWorkspaceModelRow → toggleWorkspaceModelFavorite → p.Service.Connections.SaveModelPreference | AX:"Favorite model: <modelID>"（Checked 态）；Tooltip「收藏模型」 | yes（持久化到连接偏好存储） | 点星标，再切「收藏」过滤应含该行；重开窗口再开选择器仍收藏 | 连接存储 |
| 10 | 行内 Settings 滑块 | icon:Sliders | 同上 AX 名 "Model options: <modelID>"（Tooltip「选择兼容 Agent」）→ buildWorkspaceModelOptions 弹出 ModelOptions | AX:"Model options: <modelID>" | yes（开 popover） | 点滑块，应出现 AX:"Model options"（含「思考程度」「Context 上限 · token」「视觉输入」） | none |
| 11 | FavoriteModel（Options 头星标） | icon:Star | workspace_model_options_desktop.go:buildWorkspaceModelOptions → toggleWorkspaceModelFavorite | AX:"Favorite model in options: <modelID>" | yes | 同 9，两处星标状态一致 | 连接存储 |
| 12 | OptionsAgent 下拉 | 「ALVA」 | 同上 buildWorkspaceModelAgentField（SelectBase，改 row.chosen） | AX:"Model Agent"（触发器，可见:大写引擎名如「ALVA」）；选项 AX:"Agent option: <engine> · <model>" | yes（改后点行选择才生效） | 多引擎兼容同一模型时可切；单引擎只有一项 | 多引擎（codex-login 等） |
| 13 | Effort 默认/低/中/高 | Segment×4 | 同上，RoleRadio；仅暂存 v.effort，点「模型设置」后由 defaults 对话框保存（Connections.SaveModelPreference / 会话级 Service 设置） | AX:"Model effort: 默认" / "Model effort: 低" / "Model effort: 中" / "Model effort: 高"；引擎不支持 generation 时整组置灰 | yes?（未追到最终保存点：需在 defaults 对话框确认保存） | 选「高」→点「模型设置」→对话框保存；下一轮 mock 请求体含 reasoning effort | mock-openai（引擎需 SupportsGeneration） |
| 14 | Context 上限 | 输入 128000 | 同上 workspaceControlInput(limit) 固定「未声明」且 Disabled | AX:"Model context limit"（只读） | UI-only（disabled 展示） | 断言为只读，值「未声明」 | none |
| 15 | Vision 开关 | Switch On | 同上 workspaceControlSwitch(...,disabled=true) | AX:"Model vision input"（disabled；Tooltip「只展示模型连接已声明的视觉能力。此处不可修改。」） | UI-only（disabled，只反映连接声明） | 断言不可切换 | none |
| 16 | OpenModelSettings | 「模型设置」→ 42 | 同上 workspaceControlIconButton → workspace_model_preferences_desktop.go:openWorkspaceModelOptionScope（打开 defaults 对话框，非整页导航） | AX:"Edit model defaults: <modelID>"；可见:「模型设置」 | yes?（对话框内保存按钮未逐一追踪） | 点后出现模型默认值对话框（范围「模型默认」/「当前会话」） | 连接存储 |
| 17 | ManageModels | 「配置模型」→ 设置/23 | workspace_models_desktop.go:buildWorkspaceModelPicker（configure）→ p.openConnections | AX:"Configure models"；可见:「配置模型」 | yes (nav) | 点后进入 模型与连接 页（Settings 内嵌宿主不显示此项） | none |

选择是否按会话持久化：已有会话=点行即调用 Service.SwitchTarget，在会话里新建/切换活动 Branch（旧分支保留），重开窗口后 chip 仍为该模型；新任务首页=只写 composer.target 并作为草稿（workspace_drafts_desktop.go）持久化，首次发送时 sendWorkspaceDraftReady 再 SwitchTarget（目标不等于 DefaultTarget 时）。验证下一轮使用：发送后查 mock-openai 收到的请求体 model 字段（或 recording mock）等于所选模型；或会话中 AX:"Agent and model" 文字保持。稿上「当前会话 · 下一轮生效」代码里对应 Options 底部文案「当前会话 · 模型默认可在设置中切换」/「模型默认 · 保存后下一轮生效」。
代码多出（稿未画）：
- picker 顶部 provider 过滤含「收藏」；问题行 + AX:"Reload model preferences" 可见:「重新加载」；AX:"Reload observed session model options" 可见:「重新加载会话参数」（yes）。
- Settings 默认模型宿主复用同一 picker，多一行「自动（第一个可用模型）」（AX:"Use the first available model"），仅设置页出现。

## 三、对话

### 22 对话与面板  （design: pages/工作台/22 对话与面板.html）
统计：控件 51｜yes 46｜UI-only 0｜missing 2｜deferred 1
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar（19 个节点） | — | 见 S1 | 见 S1 | 见 S1 | 见 S1 | 见 S1 |
| 2 | LoginSessionTab / BoundarySessionTab | 实现登录表单 / 验证登录边界 | workspace_conversation_tabs:buildWorkspaceConversationTabs（kit.Button Role=Tab）→ selectWorkspaceConversationTab | AX:"Select conversation <tabID>"（tooltip=标题；可见标题文字） | yes (Service.ConversationTabs.Save 切活动 tab → 打开对应会话) | 先点侧栏 worktree 行 → header 出现 tab 条；点另一个 tab → 主区会话切换、该 tab 选中 | git-repo+git-enabled+existing-session（≥2 tab） |
| 2a | tab 关闭 ×（代码多出，语义为归档） | Close | kit.InlineAction → closeWorkspaceConversationTab | AX:"Archive conversation <tabID>"（tooltip 关闭并归档 · 标题） | yes (ConversationTabs.Save 置 Archived) | 点 × → tab 消失，侧栏展开列表也不再列出；在 ⌄ 里以「已归档 · 标题」找回 | git-repo+git-enabled |
| 3 | NewSessionTab | icon:Plus（稿链到 21） | buildWorkspaceConversationTabs → newWorkspaceConversationTab（独立草稿 tab） | AX:"New worktree conversation"（tooltip 新会话） | yes (ConversationTabs 新建草稿 tab；首条消息经 CreateFirstSession) | 点 + → 新增一个空 tab，主区为欢迎页（「今天，想完成什么？」） | git-repo+git-enabled |
| 4 | SessionMenu | icon:ChevronDown | buildWorkspaceConversationTabs → anchor "conversation-history" → buildWorkspaceConversationHistory（popover） | AX:"Find worktree conversation"（tooltip 全部会话与归档）；搜索 AX:"Search worktree conversations"（占位「搜索会话」）；行 AX:"Restore conversation <tabID>" | yes (selectWorkspaceConversationTab 找回归档 tab) | 点 ⌄ → popover；输入标题片段过滤；点「已归档 · xxx」→ 恢复并选中；无匹配显示「没有匹配的会话」 | git-repo+git-enabled |
| 5 | TraceSummary | 正在工作…（运行中；完成后「已完成」等） | workspace_process:buildWorkspaceProcess → kit.Button summary（`workspaceProcessLabel`），点击切换 expanded | AX:"Toggle execution process <groupID>"；可见:「正在工作…」/「已完成」/「执行失败」/「已停止」/「等待处理」 | yes (展开真实 transcript 过程块；纯本地展开态，不写后端) | 发一条会触发工具/思考的消息 → 回复上方出现摘要按钮；点击展开见「工具 N 次」按钮 AX:"Toggle process tools …"，再点展开工具块 | mock-openai（带 tool call 脚本）+existing-session |
| 6 | CopyAnswer | icon:Copy | workspace_transcript:buildWorkspaceTranscriptMessage（每条有正文的回复都有）→ copyTranscriptMessage → c.WriteClipboard | AX:"Copy message <rowID>"（tooltip 复制消息） | yes (剪贴板+announce「已复制消息」) | 点击 → 剪贴板等于该回复文本（粘贴到输入框验证） | existing-session |
| 7 | ShareAnswer | icon:External | 无原生控件（全仓无分享入口） | — | missing（应在 buildWorkspaceTranscriptMessage 的 message-copy 与 message-more 之间） | — | — |
| 8 | MoreAnswer | icon:More | buildWorkspaceTranscriptMessage → workspaceIconAction("message-more").Menu | AX:"Message actions <rowID>" | yes (打开菜单，见 8a) | 点击 → 菜单出现 | existing-session |
| 8a | MoreAnswer 菜单项（代码多出） | — | 同上 m.Item | 可见:「复制消息」；「来源：Alva/Codex/Claude/Pi」（disabled）；「模型：<model>」（disabled） | yes (复制) / UI-only (两条只读信息，disabled) | 点「复制消息」→ 同 6；其余两项应为禁用 | existing-session |
| 8b | 「重新生成」「查看改动」（代码多出，回复尾） | — | workspace_thread:buildWorkspaceReplyActions → regenerateReply（Service.Turns.Regenerate）/ openTurnChanges（workspace_turn_changes） | 可见:「重新生成」；「查看改动」AX:"Review Turn changes <turnID>" | yes (Turns.Regenerate；本轮改动审阅 Dialog) | 空闲会话最新回复下点「重新生成」→ 产生新版本回复（旧版本保留，出现版本切换器）；有文件改动时「查看改动」→ 本轮改动 Dialog | mock-openai+existing-session（改动需 git-enabled+git-repo） |
| 9 | Composer（Attach/Permission/Model/Voice/Send） | — | Composer → 见 S2 | Composer → 见 S2 | Composer → 见 S2 | Composer → 见 S2 | — |
| 10 | PlanResourceTab | 登录改造.md（选中） | workspace_resources:buildWorkspaceResourceTabs（tab.Kind=="file"，label=File.Path）→ activateWorkspaceResource；「Plan」无专属 kind，是普通 file 标签，由工具块跳转或「项目文件」列表打开 | AX:"Select resource <路径>"（tooltip 路径）；可见标题文字 | yes (Service.WorkspaceViews.Save 持久化活动 tab；Service.WorkspaceResource 读文件) | 点标签 → 内容区渲染该文件（.md 按 Markdown 渲染）；重开窗口活动标签仍在 | existing-session+project-folder |
| 10a | 标签关闭 ×（代码多出） | — | buildWorkspaceResourceTabs → closeWorkspaceResource | AX:"Close resource <路径>"（tooltip 关闭 <路径>） | yes (WorkspaceViews.Save) | 点 × → 标签消失；最后一个关闭则右栏收起 | existing-session |
| 10b | 标签拖拽/快捷键重排（代码多出） | — | ui.Drop + Alt+Shift+←/→ → reorderWorkspaceResource | AX:"Select resource …" 聚焦后 Alt+Shift+→ | yes (WorkspaceViews.Save) | 聚焦标签按 Alt+Shift+→ → 标签顺序改变，重开保持 | existing-session（≥2 标签） |
| 10c | 工具改动标签（代码多出） | — | 工具块「在右栏查看差异」→ workspace_tool_diff:openToolDiff（tab.Kind=="tool-diff"，icon pencil，每次调用一个）；内容 buildWorkspaceToolDiff（路径行 + 「打开当前文件」/「重新读取差异」图标 + 片段范围的小叹号 + editor.DiffView） | AX:"Select resource <文件名> 改动"；AX:"Open tool diff <rowID>"；AX:"Tool diff view"；AX:"打开当前文件"、AX:"差异范围的说明" | yes (WorkspaceViews.Save 只存块 ID+历史序号；Service.WorkspaceResource 经 Transcripts.Around 重读 diff) | 展开改文件工具块点「在右栏查看差异」→ 右栏出现「notes.txt 改动」并显示 diff；再点只聚焦；片段 diff 点「打开当前文件」→ 打开该文件标签；重开窗口标签仍在、diff 相同 | existing-session+project-folder+mock-openai（edit_file 脚本） |
| 11 | GitResourceTab | Git 改动 | 同 10（tab.Kind=="git"，icon git-branch）；内容 buildWorkspaceGit | AX:"Select resource Git 改动"（tooltip 同） | yes (WorkspaceViews.Save；内容见 11a、11d、11f) | 经 + 菜单「Git 改动」打开 → 标签出现并选中，顶栏显示改动文件数；右边显示改动路径树 | git-enabled+git-repo（见 46） |
| 11a | Git 头部「刷新 Git 状态」（代码多出） | — | workspace_git:buildWorkspaceGit → kit.IconButton → loadWorkspaceGit(true)（Service.GitReview.StatusWithStats） | AX:"刷新 Git 状态" | yes (GitReview.StatusWithStats) | 终端改文件后点它 → 变更列表更新（摘要「N 个文件有改动」） | git-enabled+git-repo |
| 11d | 改动树、差异侧与固定标签 | 稿 60 | buildWorkspaceGitTree → selectWorkspaceGitDiff / openWorkspaceGitPinned | AX:"Open Git change <path>"、"改动文件树" | yes (GitReview.Diff、WorkspaceViews.Save) | 单击文件在左侧预览，双击固定。同文件先暂存再编辑，核对默认未暂存；切到已暂存再双击，两侧分别固定、重复打开复用。隐藏／恢复树时预览保留。冲突项显示说明 | git-enabled+git-repo |
| 11f | Git 状态页按钮/空态 | — | buildWorkspaceGit 各 EmptyState | 可见:「读取 Git 状态」「重试」「打开数据与存储」；文案「Git 访问未启用」「不是 Git 仓库」 | yes (打开数据与存储→openWorkspaceSettingsCategory("data")) | Git 未启用时显示「Git 访问未启用」+「打开数据与存储」→ 点击进入设置「数据与存储」 | 未 git-enabled（负向用例）/ 非 git-repo |
| 12 | NewResourceTab | icon:Plus | buildWorkspaceResources → buildWorkspaceResourceMenu | AX:"Open resource tab" | yes | 打开一个文件标签，检查「+」紧随标签。点「+」→ 选择浏览器 → 原文件标签和聊天草稿仍在 | existing-session |
| 13 | 资料标签右键 | 目标标签 | buildWorkspaceResourceTabMenu | 对目标标签打开上下文菜单 | yes | 正在阅读 A，右键关闭 B，仅 B 消失，A 仍是当前资料 | existing-session |
| 13a | 标签操作 | — | buildWorkspaceResourceTabMenu / buildWorkspaceResources | 「在新窗口打开资料」「左移标签」「右移标签」「关闭标签」，独立窗口另有「收回资料窗口」 | yes | 移动和关闭只作用于目标标签。关闭最后一项回到工具空态，再选择一个工具。弹出和收回分别走窗口动作 | existing-session+有资料标签 |
| 13b | 项目「+ → Git 仓库…」 | — | buildSidebarProjectsHeading → importWorkspaceDeveloperRepository | AX:"Add project"；可见:「Git 仓库…」 | yes (同 S1-6b) | 点 →「导入 Git 仓库」对话框 | git-enabled |
| 13c | 侧栏「新任务」 | — | buildWorkspaceSidebar → startWorkspaceTask | AX:"New session" | yes (同 S1-2) | 点 → 回到欢迎页。侧栏收起时也可用 ⌘N | none |
| 13d | 本地工作台「新窗口」 | — | buildWorkbenchActions → p.openWindow(p.selected)（windows_desktop） | AX:"Workbench actions"；可见:「新窗口」 | yes (新原生窗口) | 点 → 新窗口出现并载入同一会话 | none |
| 13e | 侧栏设置齿轮 | — | buildWorkspaceSidebar → openPreferences | AX:"Open settings"（应用设置） | yes (nav) | 点 → 进设置页。侧栏收起时也可用 ⌘, | none |
| 13f | 本地工作台「开发者」 | — | buildWorkbenchActions → openDeveloper | AX:"Workbench actions"；可见:「开发者」 | yes? (nav，未追到页内后端) | 点 → 开发者页面 | none |
| 13g | 会话操作「对话」 | — | buildWorkspaceConversationActions → setPane("") | AX:"Current conversation actions"；可见:「对话」 | yes (nav) | 在其它会话 pane 时从中间页头菜单回到对话 | existing-session |
| 13h | 会话操作「会话设置」 | — | → openSettings（Service.SessionSettings） | 可见:「会话设置」 | yes (nav，读 session settings) | 点 → 会话设置 pane | existing-session |
| 13i | 会话操作「等待中的任务」 | — | → openWaits（Service.Waits） | 可见:「等待中的任务」 | yes (nav) | 点 → waits pane | existing-session |
| 13j | 会话操作「Inspector」 | — | → openInspector | 可见:「Inspector」 | yes? (nav) | 点 → inspector pane | existing-session |
| 13k | 会话操作「路由与故障切换」 | — | → setPane("routing")（buildWorkspaceRouting，Service.SetFallback） | 可见:「路由与故障切换」 | yes? (nav) | 点 → routing pane | existing-session |
| 13l | 会话操作「交接记录」 | — | → setPane("handoffs") | 可见:「交接记录」 | yes? (nav) | 点 → handoffs pane | existing-session |
| 13m | 会话操作「媒体资料」 | — | → openMedia | 可见:「媒体资料」 | yes? (nav) | 点 → media pane | existing-session |
| 13n | 会话操作「项目技能」 | — | → openSkills | 可见:「项目技能」 | yes? (nav) | 点 → 项目技能 pane | existing-session |
| 13o | 窗口右上资料栏开关 | icon:Panel | buildWorkspaceResourceToggle → openWorkspacePanel | AX:"Open resource workspace"（展开资料栏） | yes (打开右栏) | 右栏收起时点击开关 → 展开右栏 | existing-session |
| 13p | 会话操作「协作」/「自动化」 | — | → openTeam / openAutomations（仅 Service.Teams / Automations 非 nil 时出现） | 可见:「协作」「自动化」 | deferred | — | — |
| 13q | 会话操作「最新消息」 | — | → loadTail（Service.Transcripts.Tail） | 可见:「最新消息」 | yes (重新拉取 transcript 尾部) | 点 → 对话滚到最新 | existing-session |
| 13r | 新任务页顶部项目位置 | — | buildWorkspaceFolderMenu → chooseWorkspace / 清空 p.workspace | AX:"Workspace title 新任务"；可见:「选择项目文件夹」「使用私有工作区」 | yes | 从新任务页顶部选择文件夹，选定后可由同一入口恢复私有工作区 | file-dialog |
| 14 | ResourceCollapse | icon:Panel | workspace_shell:buildWorkspaceResourceToggle（右栏打开时为收起）→ collapseWorkspaceResources（WorkspaceViews.Save Collapsed=true） | AX:"Collapse resource workspace"（tooltip 收起资料栏） | yes (WorkspaceViews.Save) | 点击 → 右栏消失，按钮变为 AX:"Open resource workspace"；重开窗口保持收起 | existing-session |
| 15 | 通用资料正文查找 | 放大镜 | 通用资料的 resource-find | AX「Find in loaded resource content」 | yes | 打开有正文的通用资料，点放大镜，核对已载入范围的匹配数 | existing-session |
| 15a | 项目文件筛选与正文查找 | 放大镜输入框、文件更多菜单 | 文件树按名称或相对路径匹配，正文查找只读当前已载入内容 | 「筛选文件」（窄栏「筛选」）、「在文件中查找…」 | yes | 按名称筛选后按回车预览第一项。在文件更多菜单打开正文查找，输入正文特有的词，再按 Esc，核对文件树筛选词保留 | project-folder+existing-session |
| 16 | 资源路径行 | 路径文字 | buildWorkspaceResourceContents → ui.Text Label("Resource path") | AX:"Resource path"（内容=文件路径） | yes (只读显示) | 断言文字等于文件相对路径 | existing-session |
| 16a | 通用资料路径行 ⋯「阅读选项」 | — | workspaceIconAction("resource-reading-options").Menu：「刷新当前资料」「查看原始内容/返回阅读视图」「查看校验信息/收起校验信息」 | AX:"Resource reading options"；菜单项见左 | yes (重新 Service.WorkspaceResource；raw/metadata 为视图切换) | 点「查看原始内容」→ Markdown 变源码；「查看校验信息」→ 显示「n–m / N bytes」「SHA-256 …」 | existing-session |
| 17 | 项目文件行 | 文件树或筛选结果 | 单击复用预览，双击固定文件标签 | 文件名、路径、文件树开关 | yes | 单击两个文件，确认复用同一预览。双击固定后单击另一文件，核对原文件标签仍可返回 | project-folder+existing-session |
| 17a | 项目文件分段读取 | 文件正文页脚 | loadWorkspaceFile 追加下一段 | 「继续读取」 | yes | 打开超过 64 KiB 的文本，点击后首段仍在，行号连续。累计到 1 MiB 且还有内容时显示「已达预览上限」 | project-folder（大文件） |
| 17b | 项目文件：编辑 / 保存 | — | 无：资源面板正文全为只读（ui.Text/markdown.View/RichText），资源 pane 没有写文件控件 | — | missing（应在 buildWorkspaceResourceBody；当前只能 agent 改文件后用「刷新当前资料」查看） | — | — |
| 17c | 加载/失败状态按钮 | — | 「重新读取资料」「重新读取资料位置」「重新载入已保存位置」「选择任务」 | 可见同左 | yes (重读 WorkspaceViews/WorkspaceResource) | 故障时出现；点击重读 | existing-session |
| 17d | 项目文件的改动与显示模式 | 文件顶栏、文件树 | 文件树限定改动范围，正文按文件状态提供 Diff、Markdown 预览或源码 | 漏斗、加减号文档、带放大镜的文档，悬停或读屏分别提示「只看改动」「查看改动／返回文件」「查看源码／查看预览」 | yes | 准备有两处改动的 Markdown 和一个干净文件。在改动范围内选中 Markdown，切源码并返回预览，再进 Diff 跳到下一处并返回。切回全部并选中干净文件，确认没有 Diff 入口 | project-folder+enabled-git |

代码多出（稿未画）但属核心流程的控件：
- Git 审阅：从「+」菜单打开「Git 改动」，单击预览、切换已暂存／未暂存差异、双击固定、刷新；核对仓库暂存区与 HEAD。依赖 Git 访问开关，见 46。
- 回复尾「重新生成」「查看改动」（workspace_thread:buildWorkspaceReplyActions，wired yes）
- 用户气泡悬停动作：编辑并重新发送 / 从这里分叉 / 版本切换（workspace_thread，wired yes，细节归 transcript 审计）
- header「对话 / 轨迹」分段 AX:"Show conversation" / AX:"Show execution trace"（workspace_trace:buildWorkspaceViewSwitch，yes）
- 停止后「继续」条 AX:"Continue stopped reply"（workspace_session_ops:buildWorkspaceContinue → Service.Turns.Continue，yes）

### 22 对话与面板（窄窗 tablet）  （design: pages/工作台/22 对话与面板.tablet.html，仅列与桌面 22 不同的控件）
统计：控件 5｜yes 4｜UI-only 0｜missing 0｜deferred 0
> 原生没有独立 tablet 布局，只有响应式规则：窗口最小 960×680。右栏可见且视口宽 < 24+侧栏宽(≥220)+36+24+432+320（默认约 1056）时，`workspaceResourcesFullWidth` 让右栏占满主区并替换主列（对话被隐藏）；侧栏收起（内边距 16）时在 ≥ 约 828 仍并排。侧栏不会自动收起，只能手动。
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | LeftSidebarToggle（稿在 ChatHeader 内） | icon:Panel | 与桌面同一个 shell 级按钮 workspace_shell:buildWorkspacePaneControls（Absolute，不在 header 内） | AX:"Collapse session navigation" / "Expand session navigation" | yes (同 S1-3) | 窗口缩到 960 宽 → 点它收起侧栏 → 主区变宽，右栏可并排 | none |
| 2 | RightWorkspaceToggle | icon:Panel | 同桌面 22-14（shell 级 buildWorkspaceResourceToggle） | AX:"Open resource workspace" / "Collapse resource workspace" | yes (同) | 960 宽 + 侧栏展开时点开 → 右栏占满主区（对话隐藏）；再点收起 → 对话回来 | existing-session |
| 3 | ChatHeader / ChatTitle（稿纯标题；代码有 Worktree scope 时仍是 tab 条） | 标题文字 | workspace_shell:buildWorkspaceHeader（tab 条或标题 Text） | AX:"Workspace title <标题>"（无 worktree scope 时） | yes (只读) | 窄窗下断言标题仍显示，tab 条在 ConversationTabs 下横向滚动 | existing-session |
| 4 | TraceSummary / AnswerActions（Copy/Share/More）/ Composer 控件 | — | 与桌面 22 同一实现，无窄窗差异（Share 同样 missing） | 同桌面 | 同桌面（Share=missing） | 窄窗下重复 22-5/6/8 冒烟；Composer → 见 S2 | 同桌面 |
| 5 | 右栏 resize 分隔条（窄窗差异） | （稿无右栏） | workspaceResourcesFullWidth 时 buildWorkspaceResourceResize 不渲染 | AX:"Resize resource workspace"（窄窗下不出现） | yes (布局规则) | 窄窗打开右栏 → 无可拖拽分隔条，整栏占满；拉宽窗口 >1056 后恢复并排并出现分隔条 | existing-session |

### 47 回复动作  （design: sp-chat pages/对话/47 回复动作.html，待合入正式包）
统计：控件 12（行；合并行含多个控件）｜yes 12｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | CurrentSessionTab / BoundarySessionTab | Tab「实现登录表单」「验证登录边界」 | workspace_conversation_tabs_desktop.go:buildWorkspaceConversationTabs（kit.Button role Tab → selectWorkspaceConversationTab） | AX:"Select conversation <tabID>"（前缀匹配，role Tab）可见:「<会话标题>」；每个 tab 另有未画的 AX:"Archive conversation <tabID>" | yes (p.selectWorkspaceConversationTab → 切换 session) | 点第二个 tab：对话区换成该会话的记录，选中态 tab 切换；重开窗口仍为所选 tab | git-repo + existing-session（≥2 个会话） |
| 3 | NewSessionTab | icon:Plus → 工作台/21 新任务 | workspace_conversation_tabs_desktop.go:buildWorkspaceConversationTabs → workspace_developer_desktop.go:newWorkspaceConversationTab（mutateWorkspaceConversationTabs 追加 tab 并持久化） | AX:"New worktree conversation"（tooltip 新会话） | yes (原地新增草稿 tab，不跳转 21 新任务页，稿/码跳转目标不一致) | 点「+」：tab 条多一项「新会话 N」且为选中，对话区空白 | git-repo |
| 4 | SessionMenu | icon:ChevronDown | workspace_conversation_tabs_desktop.go:buildWorkspaceConversationHistory（popover） | AX:"Find worktree conversation"（tooltip 全部会话与归档）；popover 内搜索框 AX:"Search worktree conversations"（占位「搜索会话」），行 AX:"Restore conversation <tabID>" | yes (p.selectWorkspaceConversationTab / 归档列表) | 点开→输入标题片段→列表过滤；点一行→切到该会话 | git-repo + existing-session |
| 5 | ResourcePanelToggle | icon:Panel → 工作台/22 | workspace_shell_desktop.go:buildWorkspaceResourceToggle | AX:"Open resource workspace" ⇄ "Collapse resource workspace"（名字随状态变；tooltip 展开资料栏/收起资料栏） | yes (nav: p.openWorkspacePanel / collapseWorkspaceResources) | 点一次右侧出现资料栏，AX 名变 "Collapse…"；再点收起 | project-folder |
| 6 | EarlierReply › TraceSummary | Ghost「已完成」 | workspace_process_desktop.go:buildWorkspaceProcess（kit.Button summary，展开/折叠） | AX:"Toggle execution process <id>"（前缀）可见:「已完成」 | yes (本地展开态，渲染该轮的工具/过程块) | 点击：展开出工具调用/过程行，再点折叠 | existing-session（该轮含过程块；mock-openai 回复含 tool_call 时才有，纯文本回复可能无此行） |
| 7 | EarlierReply › CopyMessage | icon:Copy | workspace_transcript_desktop.go:buildWorkspaceTranscriptMessage → copyTranscriptMessage（c.WriteClipboard(block.Text)） | AX:"Copy message <rowID>"（前缀；tooltip 复制消息） | yes (系统剪贴板 + c.Announce「已复制消息」) | 点击后在输入框粘贴 ⌘V，内容与该回复正文一致 | existing-session |
| 8 | EarlierReply › MoreMessage | icon:More | workspace_transcript_desktop.go:buildWorkspaceTranscriptMessage（workspaceIconAction.Menu） | AX:"Message actions <rowID>"（前缀；Label 替换 icon） | yes (打开菜单，见 47b) | 点击：弹出菜单含「复制消息」 | existing-session |
| 9 | LatestReply › TraceSummary | Ghost「已完成」 | 同第 6 行 | 同第 6 行 | yes | 同第 6 行 | existing-session |
| 10 | LatestReply › CopyMessage | icon:Copy | 同第 7 行 | 同第 7 行 | yes | 同第 7 行 | existing-session |
| 11 | LatestReply › ViewChanges | Ghost「查看改动」→ 52b 对话框 | workspace_thread_desktop.go:buildWorkspaceReplyActions → workspace_turn_changes_desktop.go:openTurnChanges（gate: workspace_git_savepoints_desktop.go:workspaceTurnChangesOffered） | AX:"Review Turn changes <turnID>"（前缀）可见:「查看改动」 | yes (打开 Turn changes dialog，读 Service.Changes.Review) | 设置打开「改动保存点」后新发一轮并让其改文件；点击后出现对话框「本轮改动」 | existing-session + 保存点已开启（设置 › 数据与存储 › 改动保存点）；保存点开启前的轮次无此按钮 |
| 12 | LatestReply › Regenerate | Ghost「重新生成」 | workspace_thread_desktop.go:buildWorkspaceReplyActions → regenerateReply（Service.Turns.Regenerate） | 可见:「重新生成」（无 Label，tooltip 再问一次…） | yes (p.Service.Turns.Regenerate，生成新版本，旧回复保留) | 点击：最新回复被重新生成，出现版本切换「‹ 2/2 ›」（见 48） | existing-session + idle；mock-openai 即可（需第二次不同回复才易分辨） |
| 13 | LatestReply › MoreMessage | icon:More → 47b 菜单 | 同第 8 行 | 同第 8 行 | yes | 点击：菜单从按钮下方左对齐弹出，点外部关闭 | existing-session |

代码多出（稿未画）但属核心流程的控件：
- 每个 tab 的归档按钮 AX:"Archive conversation <tabID>"（workspace_conversation_tabs_desktop.go，kit.InlineAction → closeWorkspaceConversationTab，yes）
- 会话末尾空闲时的「加载更早记录」AX:"Load earlier process history"（仅长会话）

### 47b 消息更多菜单  （design: sp-chat pages/对话/47b 消息更多菜单.html，待合入正式包）
统计：控件 3（行；合并行含多个控件）｜yes 1｜UI-only 2｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | CopyMessage | MenuItem「复制消息」 | workspace_transcript_desktop.go:buildWorkspaceTranscriptMessage（m.Item("复制消息").Chosen() → copyTranscriptMessage） | 可见:「复制消息」（m.Item 名即可见文案） | yes (c.WriteClipboard) | 点任一回复的「…」→ 点「复制消息」→ 输入框粘贴得到该回复正文 | existing-session |
| 2 | Source | MenuItem Disabled「来源：Alva」 | 同上（m.Item("来源："+author).Disabled(true)，transcriptAuthor；仅主会话 own，子智能体会话无此项） | 可见:「来源：<作者>」，不可点 | UI-only (disabled 信息行，设计本意) | 读取 AX：存在且 disabled；作者字符串与回复来源一致（稿示例「Alva」，实际为引擎/伙伴名） | existing-session；author 为空时该行不出现 |
| 3 | Model | MenuItem Disabled「模型：GPT」 | 同上（m.Item("模型："+model).Disabled(true)） | 可见:「模型：<模型名>」，不可点 | UI-only (disabled 信息行) | 读取 AX：「模型：」后为该轮实际模型 ID（mock-openai 为配置的模型名）；model 为空时该行不出现 | existing-session + 该轮记录了模型 |

### 48 编辑与版本  （design: sp-chat pages/对话/48 编辑与版本.html，待合入正式包）
统计：控件 11（行；合并行含多个控件）｜yes 11｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs（Current/Boundary/NewSessionTab/SessionMenu/ResourcePanelToggle） | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | PreviousVersion | icon:ChevronLeft | workspace_thread_desktop.go:buildWorkspaceVersionSwitch（Service.Turns.SelectVersion） | AX:"上一个版本"（kit.IconButton label） | yes (p.Service.Turns.SelectVersion → workspaceReloadTranscript) | 编辑重发一次后，点「‹」回到旧版本：该处用户消息与其后回复换成旧内容，计数「1/2」 | existing-session + 已有 ≥2 版本（先编辑重发或重新生成）；任务运行中禁用 |
| 4 | NextVersion | icon:ChevronRight | 同上 | AX:"下一个版本" | yes | 点「›」回到新版本，计数「2/2」；末位禁用 | 同第 3 行 |
| 5 | EditResend | icon:Edit（Hover） | workspace_thread_desktop.go:buildWorkspaceUserActions → startVersionEdit | AX:"编辑并重新发送"（需鼠标悬停该用户消息后才可点；未悬停 opacity 0 + IgnoreInput） | yes (进入编辑态) | 悬停用户气泡 → 点击：气泡变为文本框（AX:"Edited message"）+「取消」「重新发送」 | existing-session + idle；带附件/技能轮次禁用 |
| 6 | ForkHere | icon:Branch → 49 分叉会话 | workspace_thread_desktop.go:forkFromTurn（Service.Conversations.Fork） | AX:"从这里分叉"（同样需悬停） | yes (p.Service.Conversations.Fork，随后 selectSession 新会话) | 悬停 → 点击：切到新会话，顶部出现分叉横幅（见 49）；侧栏/tab 多一个会话 | existing-session + idle；原生分叉仅 alva 引擎 / codex app-server，其余引擎降级并提示 |
| 7 | UserActions › ViewChanges | Ghost「查看改动」→ 52b | workspace_thread_desktop.go:buildWorkspaceUserActions → openTurnChanges | AX:"Review user Turn changes <turnID>"（前缀；悬停后可点）可见:「查看改动」 | yes | 悬停后点击出现「本轮改动」对话框 | existing-session + 保存点已开启 |
| 8 | FirstReply › TraceSummary / Copy / More | 同 47 第 6–8 行 | 同 47 | 同 47（FirstReply 非最新回复，无「重新生成」「查看改动」） | yes | 同 47 | existing-session |
| 9 | EditedMessage | TextArea Focus「补充错误态…」 | workspace_thread_desktop.go:buildWorkspaceVersionEditor（kit.TextArea，绑定 t.editInput） | AX:"Edited message"（TextField）；下方说明「重新发送后，这条消息及其后的内容会成为一个新版本…」 | yes (编辑缓冲，提交时才生效) | 全选并输入新文字；空文本提交会出现 Problem 提示 | 编辑态 |
| 10 | CancelEdit | Secondary「取消」 | 同上（清 editTurn/editText） | 可见:「取消」（编辑器内；与其它「取消」同名，需限定在 "Edit and resend" 容器内） | yes (本地丢弃) | 点击：气泡恢复为原文，无新版本 | 编辑态 |
| 11 | Resend | Primary「重新发送」 | 同上 → submitVersionEdit（Service.Turns.Edit） | 可见:「重新发送」 | yes (p.Service.Turns.Edit 创建新版本并启动一轮) | 点击：出现新用户消息 + 新回复流式；版本切换变为「2/2」；旧版本可切回 | existing-session + 引擎可用（mock-openai 或 real-model） |
| 12 | LatestReply › TraceSummary / Copy / Regenerate / More | 同 47 第 9–13 行（稿此页最新回复无 ViewChanges） | 同 47 | 同 47 | yes | 同 47 | existing-session |

代码多出（稿未画）但属核心流程的控件：
- 版本数字「N/M」文本（Message versions 行内，kit.Text，非可点）
- 编辑态错误提示 Problem（TextArea Problem）

### 49 分叉会话  （design: sp-chat pages/对话/49 分叉会话.html，待合入正式包）
统计：控件 4（行；合并行含多个控件）｜yes 4｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | OpenForkOrigin | Ghost「查看分叉前的对话」→ 47 | workspace_thread_desktop.go:buildWorkspaceForkBanner → openForkOrigin（navigateWorkspaceConversation，pendingAround=origin.EventSequence） | 可见:「查看分叉前的对话」；横幅 AX:"Forked conversation"，文字「从「<原标题>」分叉」 | yes (nav 到原会话并定位到分叉点) | 先在 48 步骤分叉；点击后切回原会话并滚动到分叉处 | existing-session（分叉产生的会话） |
| 4 | ForkReply › TraceSummary / Copy / Regenerate / More | 同 47 | 同 47 | 同 47 | yes | 分叉会话发一条后核对（Regenerate 仅在该会话最新回复上） | existing-session |
| 5 | ForkNotice › DismissNotice | icon:Close | workspace_thread_desktop.go:buildWorkspaceQueue（kit.Notice OnClose 清 t.notice；分叉降级提示「此引擎不能原生分叉，模型只看到摘要」由 forkFromTurn 设置） | AX:"关闭提示"（kit.Notice 内 InlineAction） | yes (本地清除提示，无后端) | 用非原生分叉的引擎（claude-cli / pi-cli / codex exec）分叉 → 提示出现 → 点 ✕ → 提示消失；alva 引擎不会出现该提示 | claude-cli 或 pi-cli（降级分叉才触发）；注意提示显示在队列区（buildWorkspaceQueue），仅当 t.items 或 notice 非空 |

代码多出（稿未画）但属核心流程的控件：
- 队列区其它提示（「队列已满（最多 8 条）…」「任务刚刚结束，请直接发送…」）共用同一 kit.Notice，同样 AX:"关闭提示"

### 50 排队与插话  （design: sp-chat pages/对话/50 排队与插话.html，待合入正式包）
统计：控件 7（行；合并行含多个控件）｜yes 7｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区（排队/插话的触发在 Composer：运行中 Enter=排队，⌘Enter=插话） | S1 / S2；workspace_thread_desktop.go:submitRunningDraft | — | n/a | 见 S1/S2；此页测试需 Composer 输入 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | RunningReply › TraceSummary | Ghost「正在工作…」 | workspace_process_desktop.go:workspaceProcessLabel（状态 running 的 summary） | AX:"Toggle execution process <id>"（前缀）可见:「正在工作…」 | yes (展开/折叠) | 运行中点击展开显示实时工具行 | running-turn（mock-openai 慢速流式或带 sleep 工具的 tool_call） |
| 4 | QueueBar（容器） | QueuedRow/InterjectingRow | workspace_thread_desktop.go:buildWorkspaceQueue / buildWorkspaceQueueRow | AX:"Queued messages"（容器）；行内状态徽标「排队中」/「插话中」/「可能已送达」；提示「任务完成后会依次发送。Enter 排队，⌘Enter 插话。」 | yes (Service.Turns.Queue / Interject / Queued) | 运行中在输入框输入文字 Enter → 队列条出现该行与「排队中」徽标；⌘Enter（引擎支持插话时）→ 「插话中」 | running-turn；插话需 caps.Interject（alva 引擎 / codex app-server / pi） |
| 5 | QueuedRow › AmendQueued | icon:Edit | workspace_thread_desktop.go:buildWorkspaceQueueRow → openQueueEdit → saveQueueEdit（Service.Turns.EditQueued） | AX:"修改排队消息" | yes (p.Service.Turns.EditQueued) | 点击：行变为文本框（AX:"Edit queued message"）+「取消」「保存」；改字后保存，行文字更新 | running-turn；仅「排队中」状态可点 |
| 6 | QueuedRow › CancelQueued | icon:Close | 同上 → cancelQueued（Service.Turns.CancelQueued） | AX:"取消排队" | yes (p.Service.Turns.CancelQueued) | 点击：该行消失；队列空则队列条消失 | running-turn |
| 7 | InterjectingRow › AmendQueued | Disabled | 同上（Disabled: !editable，插话中不可改） | AX:"修改排队消息"（disabled，tooltip「已交给模型，不能修改」） | yes (状态禁用，与稿一致) | 读 AX：disabled | running-turn + 插话支持引擎 + 插话刚发出尚未确认送达 |
| 8 | InterjectingRow › CancelQueued | Disabled | 同上（Disabled: !removable） | AX:"取消排队"（disabled，tooltip「已交给模型，不能取消」） | yes | 读 AX：disabled | 同第 7 行 |

代码多出（稿未画）但属核心流程的控件：
- 队列行「现在发送」AX:"现在发送"（icon:ArrowUp，仅非运行态，Turns.SendQueued，yes；稿 51 才画）
- 编辑态「保存」/「取消」（workspace_thread_desktop.go:saveQueueEdit，yes）

### 51 停止与继续  （design: sp-chat pages/对话/51 停止与继续.html，待合入正式包）
统计：控件 8（行；合并行含多个控件）｜yes 8｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区（停止按钮在 Composer 运行态） | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | StoppedReply › TraceSummary | Ghost「已停止」 | workspace_process_desktop.go:workspaceProcessLabel（status cancelled →「已停止」） | AX:"Toggle execution process <id>"（前缀）可见:「已停止」 | yes | 点击展开已停止前的过程行 | running-turn → 点 Composer 停止 → existing-session |
| 4 | StoppedReply › CopyMessage / MoreMessage | icon:Copy / icon:More | 同 47 | 同 47 | yes | 复制已保留的部分输出 | 同上 |
| 5 | ContinueBar › ContinueStopped | Secondary「继续」 | workspace_session_ops_desktop.go:buildWorkspaceContinue → continueStopped（Service.Turns.Continue） | AX:"Continue stopped reply" 可见:「继续」（tooltip 接着上次停止的位置继续生成）；同行文字 AX:"Stopped reply notice"「上次回复已停止，已生成的内容已保留。」；容器 AX:"Stopped reply actions" | yes (p.Service.Turns.Continue，随后 poll 新一轮) | 停止后条出现；点击：状态转运行，回复接着生成并完成，「继续」条消失 | existing-session 且最新 Turn 为 Cancelled（workspaceStoppedReply）；mock-openai 慢流式可复现；ErrNothingToContinue 时显示「上一条回复不是被停止的回复，无法继续。」 |
| 6 | QueuedHead › AmendQueued / CancelQueued | icon:Edit / icon:Close | 同 50 | AX:"修改排队消息" / "取消排队" | yes | 同 50 | 停止后队列暂停，队首仍在 |
| 7 | QueuedHead › SendQueuedNow | icon:ArrowUp | workspace_thread_desktop.go:buildWorkspaceQueueRow → sendQueuedNow(item.ID)（Service.Turns.SendQueued） | AX:"现在发送"（仅 !running 且非插话中显示） | yes (p.Service.Turns.SendQueued) | 点击：该条被发送，新一轮开始，行从队列移除 | existing-session + 已停止 + 队列非空 |
| 8 | QueuedNext › AmendQueued / CancelQueued / SendQueuedNow | 同上（第二条） | 同上 | 同上（多条同名，按列表顺序定位） | yes | 同上；点第二条「现在发送」应绕过队首直接发送该条 | 同上 + 队列 ≥2 条 |
| 9 | QueuePaused › SendQueueHead | Primary「发送队首」 | workspace_thread_desktop.go:buildWorkspaceQueue（sendQueuedNow("")） | 可见:「发送队首」；说明文字「队列已暂停（上一轮失败、被停止，或应用刚重新打开）。」 | yes (p.Service.Turns.SendQueued 队首) | 点击：队首发出，新一轮开始，暂停提示消失 | existing-session + 停止/失败后队列非空；上一轮 Succeeded 时改为自动「正在发送队首…」无按钮 |

代码多出（稿未画）但属核心流程的控件：
- Composer 运行态的停止按钮与 ⌘Enter 插话（在 S2 覆盖）；停止是触发本页状态的必要操作

### 53 图表与表格  （design: sp-chat pages/对话/53 图表与表格.html，待合入正式包）
统计：控件 9（行；合并行含多个控件）｜yes 9｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | ChartBlock › ViewChartData | Ghost「查看数据」 | workspace_chart_blocks_desktop.go:transcriptCharts.render（button 切换 v.raw，显示原始 JSON 代码块，文案变「查看图表」） | AX:"Chart data toggle <rowID>#<n>"（前缀）可见:「查看数据」/「查看图表」；图表本体 AX:"Chart block <rowID>#<n>"、"Chart plot …" | yes (本地视图切换，渲染 product.ParseChart 结果) | 点击：图表换成 chart 围栏源码；再点回图表 | 回复含有效 ```chart JSON 围栏（任意引擎文本均渲染；alva 引擎有 DataBlocksPlugin 提示词会主动产出；mock-openai 返回固定围栏最稳）；无需 real-model |
| 4 | TableBlock › ViewTableData | Ghost「查看数据」 | workspace_table_blocks_desktop.go:transcriptTables.build（renderCode: rawLabel「查看数据」；Markdown 管道表为「查看原文」，切回「查看表格」） | AX:"Table data toggle <label>"（前缀）可见:「查看数据」(围栏 ```table)/「查看原文」(管道表) | yes (本地切换) | 点击：表格换成源码；再点回表格 | 回复含 ```table 围栏或 Markdown 管道表 |
| 5 | CopyMarkdown | Ghost「复制 Markdown」 | tableCopyButton（c.WriteClipboard，按钮短暂变「已复制」） | AX:"Copy table as Markdown <label>"（前缀）可见:「复制 Markdown」 | yes (系统剪贴板 + c.Announce「已复制表格」) | 点击后粘贴到输入框，得到 Markdown 管道表文本 | 同第 4 行 |
| 6 | CopyCsv | Ghost「复制 CSV」 | tableCopyButton | AX:"Copy table as CSV <label>"（前缀）可见:「复制 CSV」 | yes (剪贴板) | 点击后粘贴，得到逗号分隔文本 | 同第 4 行 |
| 7 | PreviousRows | icon:ChevronLeft | workspace_table_blocks_desktop.go:transcriptTables.build（每页 20 行，pages>1 才显示） | AX:"Previous table rows <label>"（Label 替换「上一页」） | yes (本地翻页) | 表格 >20 行：点「›」翻到下页后点「‹」回首页，摘要「第 1–20 行，共 N 行」 | 回复表格 >20 行 |
| 8 | NextRows | icon:ChevronRight（稿画为禁用态） | 同上（Disabled: v.page >= pages-1） | AX:"Next table rows <label>" | yes | 首页可点，末页禁用 | 同第 7 行 |
| 9 | InvalidChart › ChartSource › Copy | Ghost「复制」 | workspace_chart_blocks_desktop.go:chartInvalid（「图表数据无效：<原因>」+ markdown.DefaultCodeBlock，复制按钮来自 MyGo markdown 库的代码块） | 可见:「复制」（库内控件，AX 名未在本仓库代码中定义；yes? 未跟进到 mygo/ui/markdown） | yes? (库代码块复制，剪贴板；未读 mygo 源码) | 回复含非法 chart JSON：出现「图表数据无效：…」+ 源码块；点「复制」后粘贴核对 | 回复含无效 ```chart 围栏（流式期间显示「正在生成图表…」占位，回复结束后才报无效） |
| 10 | RichReply › CopyMessage / Regenerate / MoreMessage | 同 47 | 同 47 | 同 47 | yes | 同 47 | existing-session（最新回复才有「重新生成」） |

代码多出（稿未画）但属核心流程的控件：
- 表头点击排序（column header，AX:"Table <label> column <name>"，本地排序，yes）
- 图表悬停读数（AX:"Chart reading"）/ 图例（"Chart legend"）— 仅读

### 54 HTML 结果块  （design: sp-chat pages/对话/54 HTML 结果块.html，待合入正式包）
统计：控件 10（行；合并行含多个控件）｜yes 8｜UI-only 2｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | RunningPage › LivePreview（PreviewUser 用户名 / PreviewPassword 密码 / PreviewSubmit 登录） | 模型生成页面内的输入框与按钮 | workspace_html_blocks_desktop.go:transcriptHTML.card（ui.WebView，AX:"HTML live <label>"）；页面内控件是模型 HTML，非原生 | WebView 容器 AX:"HTML live <label>"；页内控件的 AX 取决于 WebView 是否暴露 DOM（未验证） | UI-only (内容区，非 Alva 控件；页面离线隔离，提交无后端) | 运行预览后，用坐标点击页内输入框键入并点「登录」，观察页面自身反应（离线沙盒，不能联网/读文件/调 Alva） | 回复含 ```html 围栏；html_preview_host_desktop.go 需窗口支持 WebView（t.open 非空） |
| 4 | RunningPage › RunPreview | Ghost「停止预览」 | workspace_html_blocks_desktop.go:transcriptHTML.card（运行态显示，t.stop） | AX:"Stop HTML preview <label>"（前缀）可见:「停止预览」 | yes (关闭预览页，抓取快照 retired) | 点击：WebView 消失，换成停止时的截图，说明「已停止，这是停止时的截图。」，按钮变「运行预览」 | 预览运行中 |
| 5 | RunningPage › ToggleSource | Ghost「查看源码」 | 同上（v.source 切换，文案变「隐藏源码」） | AX:"HTML source toggle <label>"（前缀）可见:「查看源码」/「隐藏源码」 | yes (本地切换，显示 HTML 源码) | 点击：下方出现 html 源码块；再点隐藏 | existing-session |
| 6 | RunningPage › CopySource | Ghost「复制源码」 | 同上（c.WriteClipboard(源码)，变「已复制」，Announce「已复制 HTML 源码」） | AX:"Copy HTML source <label>"（前缀）可见:「复制源码」 | yes (剪贴板) | 点击后粘贴到输入框，得到 HTML 源码 | existing-session |
| 7 | SnapshotPage › Snapshot › SnapshotPassword | 截图内的密码框（Error 态） | workspace_html_blocks_desktop.go:card（"HTML snapshot <label>" 为位图 ui.DecodeBitmap，无控件） | 无可访问名（位图内容，非控件） | UI-only (位图，无交互) | 仅视觉核对：停止后显示截图 + 说明文字 AX:"HTML snapshot note <label>" | 预览曾运行后停止 |
| 8 | SnapshotPage › RunPreview | Ghost「运行预览」 | workspace_html_blocks_desktop.go:card → t.activate(key, source)（同一时间仅运行一个） | AX:"Run HTML preview <label>"（前缀）可见:「运行预览」；tooltip「在下方运行这个页面；同一时间只运行一个」 | yes (起隔离 WebView：html_preview_host_desktop.go:newMyGoHTMLPreviewOpener) | 点击：显示「正在启动预览…」后出现 WebView 实时页面；另一块 HTML 的预览自动停 | existing-session + 回复含 ```html；窗口支持 WebView（否则按钮 Disabled「此窗口不能运行预览」） |
| 9 | SnapshotPage › ToggleSource / CopySource | 同第 5/6 行 | 同上 | 同上 | yes | 同上 | 同上 |
| 10 | IdlePage › RunPreview / ToggleSource / CopySource | 未运行过的页面 | 同上 | 同上 | yes | 初始态只有「运行预览」「查看源码」「复制源码」，无 WebView | 回复含 ```html 围栏（回复结束后才出卡片；流式中显示「正在生成 HTML 页面…」） |
| 11 | HtmlReply › CopyMessage / Regenerate / MoreMessage | 同 47 | 同 47 | 同 47 | yes | 同 47 | existing-session |

代码多出（稿未画）但属核心流程的控件：
- 页面标题与大小（title「HTML 页面」/htmlSize）、安全说明 htmlPreviewNotice「页面在隔离的离线环境中运行：不能联网，不能读取你的文件，也不能调用 Alva。」（文本）
- 无效 HTML「HTML 页面无效：…」+ 源码块（htmlInvalid）；启动失败 AX:"HTML problem <label>"「HTML 预览暂不可用：…」

### 56 上下文用量  （design: sp-chat pages/对话/56 上下文用量.html，待合入正式包）
统计：控件 5（行；合并行含多个控件）｜yes 5｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar | 共享区 | S1 | — | n/a | 见 S1 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | CompactedLine › OpenRecord | Ghost「查看记录」 | workspace_context_meter_desktop.go:workspaceContextStatus → openContextRecord | AX:"Open summary record <row>"（前缀）可见:「查看记录」；同行 AX:"Context status <row>" 文案「已压缩早期对话 · 覆盖 N 条消息（记录 #a–#b）」 | yes (nav: 在执行轨迹中打开该摘要记录，tooltip「在执行轨迹中打开这条记录」) | 点击：右侧轨迹面板打开并定位到摘要记录 | existing-session + 已发生过压缩（先点「压缩」再发一条）；alva 引擎 |
| 4 | FirstReply / SecondReply › TraceSummary / Copy / Regenerate / More | 同 47（Regenerate 仅 SecondReply 最新） | 同 47 | 同 47 | yes | 同 47 | existing-session |
| 5 | Composer › Attach / Permission / Model / Voice / Send | 「每次询问」「GPT · ALVA」等 | 见 S2 | — | n/a | 见 S2 | — |
| 6 | Composer › ContextMeter | Ghost Hover「上下文 88%」 | workspace_context_meter_desktop.go:buildWorkspaceContextMeter（workspaceComposerChip；无 usage 时不渲染） | AX:"Context usage"（Label 替换可见「上下文 88%」；有窗口声明时显示百分比，否则「上下文 12.3k」；待压缩时「下次发送前压缩」） | yes (展开 popover，只读用量) | 至少完成一轮后出现；点击展开面板 AX:"Context usage details"，含「上下文」「已用 88% · x / y tokens」「系统/工具定义/摘要/最近消息」构成、「最近一次请求：输入 … · 输出 …」 | existing-session + 引擎上报 ContextReport（alva 引擎；mock-openai 需返回 usage；codex/claude/pi 通常无） |
| 7 | ContextPopover › Compact | Secondary「压缩」 | 同上 → Service.RequestContextCompaction（product/context.go） | AX:"Compact context before the next request" 可见:「压缩」（仅 ContextCompactionSupported，即 alva 引擎） | yes (p.Service.RequestContextCompaction，登记待压缩，下次发送才执行) | 点击：popover 文案变「下次发送时会先把早期对话浓缩成摘要，原始记录保留。」，chip 变「下次发送前压缩」，出现「取消压缩」；再发一条后出现「已压缩早期对话 · 覆盖 N 条消息…」+「查看记录」 | existing-session + 早期对话足够长（否则「无需压缩：早期对话还不足以摘要」） |

代码多出（稿未画）但属核心流程的控件：
- 「取消压缩」AX:"Cancel context compaction"（yes，Service.CancelContextCompaction，仅待压缩态）
- 接近上限警示「接近上限，下次请求前会自动压缩早期对话。」（chip 变警示色，文本）

## 四、过程 / 工具

### 44 聊天过程  （design: pages/交互/44 聊天过程.html）
统计：控件 6｜yes 6｜UI-only 0｜missing 0｜deferred 0（2026-11-16 轨迹细化后；#1/#2/#5/#6 待真实窗口复测）
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | TraceSummary（×4 场景） | 「工作了 1m 26s」 | workspace_process_desktop.go:buildWorkspaceProcess（kit.Button Ghost＋TrailingIcon chevron，运行中前置 Loader；折叠/展开 state.expanded）；workspaceProcessLabel：完成且 attempt 起止提交时间都在窗口内时「工作了 1m 26s」（product Block.AttemptSpan，只在该 attempt 最后一段过程），否则「已完成」；「正在工作…」（不计时）/「执行失败 · 12s」/「已停止 · 12s」/「执行已中断 · 12s」/「等待处理」/「执行过程」 | AX:"Toggle execution process <id>"（Expanded 态）；可见:「工作了 …」 | yes（本地折叠；内容来自 product transcript blocks） | 发送一个会调用工具的任务；运行中标题「正在工作…」；完成后变「工作了 Ns」，点该按钮展开，出现 AX:"Execution process contents <id>"；再点收起 | existing-session（≥1 轮含工具调用）+mock-openai |
| 2 | ToolGroupSummary | 「3 次调用 · 1 次失败」 | 同上，连续工具块分组（Code 图标＋尾部 chevron）：「N 次调用」/分页或 Turn 开头不在窗口时「本页 N 次调用」，失败追加「 · M 次失败」；连续段只有 1 个调用时不出组标题，直接显示调用行 | AX:"Toggle process tools <id> <groupKey>"；可见:「3 次调用 · 1 次失败」；调用行 AX:"Tool activity <rowID>"，行尾回执可见「0.4s」「退出 1 · 1.0s」（退出码只在引擎报告时出现） | yes | 展开后出现各调用行（左缩进 8，失败行红色）；再点收起；超过一页时 AX:"Previous process records <id>"/"Next process records <id>" 翻页；只调 1 次工具的轮次展开过程后直接看到调用行 | mock-openai（脚本多个工具调用，其中一个失败；另一轮只调 1 次） |
| 3 | ReplyFooter Copy | icon:Copy | workspace_transcript_desktop.go:buildWorkspaceTranscriptMessage（workspaceIconAction "message-copy"）→ copyTranscriptMessage（系统剪贴板） | AX:"Copy message <rowID>"；Tooltip「复制消息」 | yes | 点后读剪贴板应等于该回复文字 | existing-session |
| 4 | ReplyFooter More | icon:More | 同上 message-more 菜单（m.Item）：「复制消息」、「来源：…」、「模型：…」（后两项禁用信息行） | AX:"Message actions <rowID>"；菜单项可见名「复制消息」「来源：<author>」「模型：<model>」 | yes | 点开菜单，应含「模型：<所选模型>」；点「复制消息」同 #3 | existing-session |
| 5 | OutputPreview Copy | icon:Copy（输出预览头） | workspace_tool_blocks_desktop.go:buildToolOutput（Kit CodeBlock「输出」＋「复制」，复制所显示的预览文字，1.5 秒「已复制」） | AX:"Tool output <rowID>"（容器）；按钮可见「复制」 | yes | 展开命令/读取工具块点「复制」，剪贴板等于预览文字，按钮短暂变「已复制」 | existing-session+mock-openai |
| 6 | FullOutput | 「完整输出」 | workspace_tool_blocks_desktop.go:openToolFullOutput（Ghost＋外链图标）→ trace.tab="preview" → inspectTranscriptTool→jumpTranscriptTool→trace.active=true + p.openTrace（Service.Traces.Tail/Around；预览页签经 Traces.Detail 读结果；原始内容经 Traces.Raw 2KiB 页、每段≤32KiB「下一段/上一段」） | AX:"Inspect tool result <rowID>"；可见:「完整输出」 | yes | 展开命令工具块点「完整输出」；中栏切到「轨迹」视图（AX:"Execution trace"），选中对应步骤并显示「预览」页签的「结果」；「原始内容」里满 32KiB 后出现「下一段」（AX:"Next raw segment"）、「上一段」（AX:"Previous raw segment"）；点「对话」（AX:"Show conversation"）返回 | existing-session+mock-openai |
工具块与右栏（核心流程 C4 依赖）：
- 工具块折叠行按钮 AX:"Tool activity <rowID>"，可见文案由 toolBlockSummary 生成：「读取 <path>」/「修改 <path> · +N -M」/「搜索 <query> · N 处」/命令首行/「工具 · <name>」，行尾回执由 toolBlockReceipt 生成（「退出 N」只给命令且仅在引擎报告时、「进行中/失败/已停止/等待中」、提交耗时「0.4s」）；点击展开 toggleToolBlock（输出经 Service.Traces.Raw 取回）。
- 点文件路径是否在右栏打开：读/改文件工具展开后出现按钮 可见:「在右栏打开」AX:"Open tool file <rowID>"（仅 ToolView.Jump==file，即 Kind 为 read/edit 且有 Path；product/tool_view.go:settle）→ workspace_tool_blocks_desktop.go:openToolFile → p.Service.WorkspaceFileTab(ctx,session,path) → openToolResource → openWorkspaceResources + openWorkspaceResource(tab)：在右栏新建/激活该文件标签（上限 12 个标签）。路径在工作区外/不存在时，退为右栏「项目文件」标签并用文件名搜索。搜索类工具的结果行 AX:"Open search result <rowID> <i>"（可见 `path:line · 首行`）同样走 openToolFile。折叠行本身只展开不跳转。
- 点 diff 是否在右栏打开：会。编辑工具的 diff 在工具块内联渲染（buildToolDiff，AX:"Tool diff <rowID>"），展开后另有「在右栏查看差异」AX:"Open tool diff <rowID>"（仅 Kind 为 edit 且有 Diff、且在主对话里）→ workspace_tool_diff_desktop.go:openToolDiff → openToolResource(WorkspaceTab{Kind:"tool-diff", Title:"<文件名> 改动", URI:块 ID, Cursor:块的历史序号})：每次调用一个标签（workspaceResourceSame 按 URI），再点只聚焦；内容经 Service.WorkspaceResource → product.workspaceToolDiff（Transcripts.Around 重读历史）取回 ToolDiff，用 MyGo editor.DiffView 显示；Partial 时提示「只显示改动片段」+「打开当前文件」（AX:"打开当前文件"、AX:"差异范围的说明"）；标签随 WorkspaceViews 保存，重开后重新读取。整轮改动走回复底部「查看改动」（AX:"Review Turn changes <turnID>"，仅 workspaceTurnChangesOffered 时出现）→ openTurnChanges 打开「本轮改动」对话框（Service.Changes.Review；文件按钮 AX:"Review changed file <path>"、「修改前/修改后」、「撤销本轮改动」→「确认撤销」→ Service.Turns.UndoChanges），这是模态对话框，不是右栏 Git 页。
- 子 Agent：agent 工具块为卡片（AX:"Agent card <rowID>"），按钮「进入子会话」AX:"Enter agent session <rowID>"、「在轨迹中查看」；Composer 上方子 Agent 栏 AX:"Sub-agents"（行 AX:"Sub-agent <task>"，「去批准」「停止」→ Turns.StopSubagent）；子会话视图「返回主会话」。
- 待办工具：AX:"Todo list <rowID>"（只读）；步骤/轨迹页（workspace_trace_desktop.go）：对话/轨迹切换 AX:"Show conversation"/"Show execution trace"，步骤行 AX:"Trace step <id>"，详情页签 AX:"Trace detail <tab>"，搜索 AX:"Trace literal search"+「搜索」，加载更早 AX:"Load earlier trace"（稿 44 无这些）。
- 其他代码多出：「重新生成」（kit 按钮，名即文字；Turns.Regenerate）、「加载更早记录」(AX:"Load earlier process history")、回复气泡版本切换/编辑/分叉（workspace_thread_desktop.go）。

### 55 子智能体  （design: sp-chat pages/对话/55 子智能体.html，待合入正式包）
统计：控件 8（行；合并行含多个控件）｜yes 8｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | ParentReply › TraceSummary | Ghost「正在工作…」 | workspace_process_desktop.go:workspaceProcessLabel | AX:"Toggle execution process <id>"（前缀）可见:「正在工作…」 | yes | 点击展开父回复过程（含「子 Agent · <任务>」工具行） | running-turn |
| 4 | SubagentBar（汇总行，稿未画） | 「N 个智能体 · 工作中」 | workspace_subagents_desktop.go:buildSubagentBar（kit.ListRow，点击折叠/展开 p.subagents.expanded） | AX:"Sub-agents"（容器）；汇总行可见:「2 个智能体 · 工作中」 | yes (本地展开态，数据来自 Service.Turns.Subagents 轮询) | 点击折叠后子行消失，再点展开 | running-turn + 子智能体已启动 |
| 5 | SubagentTests › SubagentTask | TaskRow Running「调查登录测试失败 / 工作中 · 读取… · 1m05s · 12k token」→ 55b | workspace_subagents_desktop.go:buildSubagentRow（kit.ListRow，OnClick enterSubagent） | AX:"Sub-agent <任务名>"（前缀；包装容器）内行文字为任务名，描述「工作中 · … · 1m05s · 12k token」 | yes (nav: p.enterSubagent 进入子会话视图) | 点击行：主区变为子智能体视图（见 55b） | running-turn；alva 引擎（ChildControl）；模型调用 agent 工具（ToolSubagent）。mock-openai 需脚本化返回 name=agent 的 tool_call；也可 real-model |
| 6 | SubagentTests › StopSubagent | Ghost「停止」 | buildSubagentActions（row.CanStop 才显示）→ stopSubagent（Service.Turns.StopSubagent） | AX:"Stop sub-agent <任务名>"（前缀；容器）内按钮可见:「停止」 | yes (p.Service.Turns.StopSubagent) | 点击：该行状态变「已停止」，父回复继续/收尾；其它子智能体不受影响 | 同第 5 行 + 子智能体仍运行 |
| 7 | SubagentDocs › SubagentTask | TaskRow「补充验证边界文档 / 等待批准 · 18s · 6.4k token」 | 同第 5 行（SubagentWaiting 状态图标 AX「等待批准」） | AX:"Sub-agent <任务名>"（前缀） | yes (nav) | 同第 5 行 | 同第 5 行 + 子智能体触发需批准的工具（权限「每次询问」，pending-approval） |
| 8 | SubagentDocs › GoApprove | Ghost「去批准」 | buildSubagentActions（len(row.Pending)>0 才显示）→ jumpToSubagentRequest | AX:"Answer sub-agent request <任务名>"（前缀；容器）内按钮可见:「去批准」 | yes (nav: 跳到子会话中的批准卡片 / 滚动到请求) | 点击：进入该子智能体并滚动到「需要你的允许」卡片；点「允许」后该行回「工作中」 | 同第 7 行 |
| 9 | SubagentDocs › StopSubagent | Ghost「停止」 | 同第 6 行 | 同第 6 行 | yes | 同第 6 行 | 同第 7 行 |

代码多出（稿未画）但属核心流程的控件：
- 子智能体批准卡片内「允许」「拒绝」AX 可见:「允许」「拒绝」（workspace_interactions_desktop.go，yes，Service 响应请求）
- 汇总行 chevron 折叠（见第 4 行）

### 55b 子智能体会话  （design: sp-chat pages/对话/55b 子智能体会话.html，待合入正式包）
统计：控件 8（行；合并行含多个控件）｜yes 8｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer（稿此页 Composer 为只读） | 共享区；代码：Composer 位置换成只读说明「子智能体由主会话驱动，不能直接发送消息」AX:"Sub-agent read-only note" | S1 / S2；workspace_subagents_desktop.go:buildSubagentView | — | n/a | 见 S1/S2；核对只读说明替代输入框 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | SubagentViewBar › ShowConversation | Segment「对话」 | workspace_subagents_desktop.go:buildSubagentView（buildWorkspaceViewSegments → showSubagentConversation） | AX:"Show sub-agent conversation" 可见:「对话」 | yes (本地视图切换；子会话记录读 Service) | 点击：显示子智能体自己的消息行 | alva 引擎子智能体；engine 不提供子记录时本控件隐藏并显示「该引擎未提供子会话记录」 |
| 4 | ShowTrace | Segment「轨迹」 | 同上 → showSubagentTrace / openSubagentTrace | AX:"Show sub-agent trace" 可见:「轨迹」 | yes (打开子智能体的执行轨迹) | 点击：切到子智能体轨迹视图 | 同第 3 行 |
| 5 | StopSubagent | Ghost「停止」 | workspace_subagents_desktop.go:buildSubagentActions(place="view") → stopSubagent | AX:"Stop sub-agent <任务名>" 内按钮可见:「停止」 | yes (p.Service.Turns.StopSubagent) | 点击：状态变「已停止」，按钮消失 | 子智能体运行中 |
| 6 | BackToParent | Ghost「返回主会话」→ 55 | workspace_subagents_desktop.go:buildSubagentView → leaveSubagent | 可见:「返回主会话」 | yes (nav 回主会话视图) | 点击：回到主会话与输入框，子智能体汇总条仍在 | 同上 |
| 7 | ChildReply › TraceSummary | Ghost「正在工作…」 | workspace_process_desktop.go:workspaceProcessLabel | AX:"Toggle execution process <id>"（前缀）可见:「正在工作…」 | yes | 点击展开子智能体的工具过程 | 子智能体运行中 |
| 8 | ChildReply › CopyMessage | icon:Copy | 同 47（子会话 own=false） | AX:"Copy message <rowID>"（前缀） | yes (剪贴板) | 点击后粘贴核对子回复文字 | 同上 |
| 9 | ChildReply › MoreMessage | icon:More（稿无菜单） | 同 47，但子会话菜单只有「复制消息」（无来源/模型行） | AX:"Message actions <rowID>"（前缀） | yes | 点击：菜单仅「复制消息」 | 同上 |

翻看子会话历史时，消息区底部中央出现「跳到最新消息」（`kit.JumpToLatest`，AX 同名，见「22b 阅读历史」）。点击后回到该子会话底部，按钮消失，后续消息继续跟随。

代码多出（稿未画）但属核心流程的控件：
- 「去批准」在视图条中（place="view"，revealSubagentRequest，yes）
- 子会话中工具块「在轨迹中查看 / 进入子会话」（jumpSubagentTool，yes）

## 五、审批 / 提问

### 40 等待用户回答  （design: pages/工作台/40 等待用户回答.html）
统计：控件 10｜yes 10｜UI-only 0｜missing 0｜deferred 0（侧栏行状态归 A1，未计）
原生面板定位：当前对话流内联卡片是主路径（workspace_transcript_desktop.go 渲染 → workspace_interactions_desktop.go:buildWorkspaceInteractionCard，卡片 AX:"Interaction card <rowID>"，标题「需要你的回答」/「需要你的允许」）；非对话页面（设置/资源/伙伴等）保留旧面板入口：approvals_desktop.go:buildApprovals、tools_desktop.go:buildQuestions→workspace_engine_interactions_desktop.go:buildEngineQuestions/buildEnginePermissions，对话页顶部一行 AX:"Open waiting requests in the conversation" 可见:「有 N 个请求等待处理」，卡片不在视野时 AX:"Jump to the waiting request" 可见:「有请求等待处理」。wait_desktop.go:buildWaits（pane "waits"）是 durable 等待检查点页（英文面板，另一条链路，稿无）；wait_question_desktop.go 是其中提问输入。
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Header Panel | icon:Panel | 外壳右栏开关（归 A1/资源区） | 见 A1 | yes | 见 A1 | — |
| 2 | Question First/Second/Third（QuestionOption×3） | 「先完成模型与连接（推荐） / 说明…」 | workspace_interactions_desktop.go:buildInteractionQuestion（每个选项一个按钮，单选；multi 时可多选；draft.choose）；选项文案只取 Label，不带说明副文本 | AX:/可见 选项原文（workspaceControlButton 无覆盖 Label，名即文字；选中后前缀「✓ 」） | yes（本地草稿，提交时才落库） | 点任一选项，该按钮文字前出现「✓ 」；再点另一项，前一项取消 | pending-question |
| 3 | Other 输入 | 「写下你的选择…」 | 同上 workspaceControlInput(interaction-answer)，仅当 q.Other 才出现；输入文字会清掉已选项 | AX:"自由回答 · <rowID>"（仅选项+其他）/"回答 · <rowID>"（无选项）；Secret 时为密码框 | yes | 输入「自己的方案」，已选项取消；提交 | pending-question（需 other=true） |
| 4 | Submit | 「提交回答」 | 同上 workspaceControlAction(interaction-submit) → respondInteractionCard → p.Service.RespondInteraction(ctx,id,item,resp)（product/interactions.go）→ 路径 pathQuestion→RespondQuestion(questions.go)；pathEngine→RespondEngineUserInput(engine_interactions.go)。未选/空文本置灰 | AX:/可见「提交回答」；可选「跳过」（item.CanSkip） | yes | 选一项点「提交回答」；卡片变为一行已回答摘要；会话继续，mock 下一请求含答案（tool result） | pending-question+mock-openai |
| 5 | Attach | icon:Plus | S2#4（等待时置灰） | AX:"Add attachments"（disabled） | yes | 等待中应为禁用 | pending-question |
| 6 | Permission | 「每次询问」 | S2#5 | AX:"Permission policy" | yes | 同 S2#5 | pending-question |
| 7 | Model | 「GPT · ALVA」 | S2#9 | AX:"Agent and model" | yes | 同 S2#9 | pending-question |
| 8 | Voice | VoiceInput Idle | S2#10 | AX:"Start dictation" | yes | 同 S2#10 | mic-permission |
| 9 | Send（Pause，禁用） | icon:Pause | S2#14 | AX:"Send unavailable" | yes | 同 S2#14 | pending-question |
| 10 | 会话行/Composer 等待态 | 侧栏选中行、编辑器灰 | workspace_composer_desktop.go:workspaceComposerStatus | 状态行 AX:"Composer status" 可见:「等待你的回应」（审批时「等待你的确认」） | yes | 提问出现时状态行文案出现，提交后消失 | pending-question |
稿未画但核心流程需要的审批卡（与提问同一卡片 builder）：
- 允许/拒绝：buildInteractionPermission，按钮 可见/AX:「允许」「拒绝」（workspaceControlAction，AX 名即文字），说明「只允许这一次调用；不会自动批准后续请求。」→ p.Service.RespondInteraction → pathApproval→HubService.RespondApproval(product/service.go) 或 pathEngine→RespondEnginePermission — yes。依赖 pending-approval（权限档「每次询问」+ mock 让模型调用写文件/命令工具）。
- 旧面板英文按钮：「Allow once」「Deny once」（approvals_desktop.go）、「Allow native once」「Deny native once」「Send native answers」「Skip native questions」（engine 面板，RespondEnginePermission/RespondEngineUserInput）、durable 页「仅允许这一次」「拒绝这次操作」「Save clarification without executing」「继续这一轮」（Service.ResolveWait/ResumeWait）。
- MCP/Hook 批准条（workspace_mcp_approval_desktop.go:buildMCPApprovalNotice，AX:"Pending workspace approvals"）：「批准」(AX:"Review workspace approvals") → 确认面板 AX:"Confirm workspace approvals" 可见:「批准」/ AX:"Cancel workspace approvals" 可见:「取消」→ Service.Settings.ApproveExact。yes，依赖 项目含待批准 MCP/Hook。
哪个引擎能触发：Alva 原生——工具权限请求（pathApproval）与 `ask_human` 工具（extension/interaction/tool.go，参数 question/header/options[{label}]/multi_select，bootstrap/tools.go 装配）产生的 pathQuestion；mock-openai 可脚本化让模型调用 ask_human 或写文件工具。非 alva 引擎（integration/engine/process/adapter.go：interactive 的 codex app-server/claude/pi）通过 PermissionCallback/UserInputCallback 走 pathEngine，需 codex-login 等真实 CLI；不是交互式的引擎「不会询问」。

### 57 等待与批准提示  （design: sp-chat pages/对话/57 等待与批准提示.html，待合入正式包）
统计：控件 5（行；合并行含多个控件）｜yes 5｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | SettledReply › TraceSummary / CopyMessage / Regenerate / MoreMessage | 同 47 | 同 47 | 同 47 | yes | 同 47 | existing-session |
| 4 | PendingLine › ReviewApprovals | Ghost Disabled「批准」（说明「N 个 MCP 服务器在此工作区待批准 · 」） | workspace_mcp_approval_desktop.go:buildMCPApprovalNotice（n.confirm=true；禁用于 n.busy \|\| n.confirm，稿画的是确认已展开时的禁用态） | AX:"Review workspace approvals" 可见:「批准」；容器 AX:"Pending workspace approvals" | yes (本地打开确认面板；数据来自 Service.Settings.Load 中 NeedsApproval 的 MCP/Hook 项) | 点击：下方出现确认面板，本按钮变禁用 | existing-session（打开任务）+ 应用级设置里配置了未批准的 MCP 服务器或 Hook（设置 › MCP / Hook 添加），且任务无自有设置覆盖；与引擎无关，无需 real-model |
| 5 | ApprovalConfirm › ConfirmApprove | Primary「批准」 | 同上 → approveMCPPending（Service.Settings.ApproveExact，按配置指纹确认） | AX:"Confirm workspace approvals" 可见:「批准」；说明「允许 … 在工作区 <路径> 中以你的权限运行当前配置？配置改变后需要重新批准，其他工作区仍要单独批准。」 | yes (p.Service.Settings.ApproveExact 持久化批准) | 点击：待批准提示条消失；设置里该项显示「已在当前任务的工作区批准」；重开窗口仍批准；若配置在期间被改，报错且仍待批准 | 同第 4 行 |
| 6 | CancelApprove | Secondary「取消」 | 同上（n.confirm=false） | AX:"Cancel workspace approvals" 可见:「取消」 | yes (本地收起，无写入) | 点击：确认面板收起，「批准」恢复可点，批准状态不变 | 同第 4 行 |

代码多出（稿未画）但属核心流程的控件：
- 页名含「等待」但稿未画：等待 pane「继续这一轮」AX:"Continue this waiting Turn"（wait_desktop.go，workspaceControlButton，yes，需引擎 Waiting 状态的 pending-question/等待检查点）
- 对话内工具批准卡片「需要你的允许」+「允许」「拒绝」（workspace_interactions_desktop.go，yes，需权限模式「每次询问」+ 引擎请求，pending-approval）；提问卡「提交回答」「跳过」；跳转按钮 AX:"Jump to the waiting request" 可见:「有请求等待处理」

## 六、右栏文件 / Git / 本轮改动

### 46 资源添加菜单  （design: pages/交互/46 资源添加菜单.html；触发：22 NewResourceTab「+」）
统计：控件 4｜yes 4｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | ProjectFiles | 项目文件 | workspace_resources:buildWorkspaceResourceMenu → openWorkspaceResource(WorkspaceTab{Kind:"files"})；`p.detail.Session.ID != p.selected \|\| ActiveBranchID==""` 时禁用 | 可见:「项目文件」 | yes (WorkspaceViews.Save 新增 files 标签；Service.WorkspaceResource 列文件，最多 12 标签) | 选会话 → 点 AX:"Open resource tab" → 点「项目文件」→ 右栏新增「项目文件」标签并列出项目文件；重复点击只激活已有标签 | existing-session+project-folder |
| 2 | GitChanges | Git 改动 | 同函数 Kind:"git"；一个会话仅一个 git 标签（workspaceResourceSame）。菜单项本身无 Git 门禁，始终可点；门禁在标签内容：`p.Service.GitReview==nil`（bootstrap/assembly.go：仅当 `a.git` 即设置里启用 Git 访问并重启后才创建）→ 内容区显示「Git 访问未启用」+「打开数据与存储」 | 可见:「Git 改动」 | yes (WorkspaceViews.Save；内容真实依赖 GitReview) | 未启用：点后标签出现但内容为「Git 访问未启用」；已启用且项目是 git 仓库：改动摘要 + 右侧文件树；非仓库显示「不是 Git 仓库」 | git-enabled+git-repo（负向用例无依赖） |
| 3 | 其他右栏工具 | 浏览器、协作、后台进程、后台 Agent | workspaceResourceEntries → openWorkspaceResourceEntry | 同左，协作取决于 Teams 服务 | yes | 分别从空栏和「+」进入；切回文件后启动子 Agent，检查文件仍在眼前。主动点「后台 Agent」才切换观察对象 | existing-session |
| 4 | 工具入口可用范围 | — | workspaceResourceEntryScope | AX:"Open resource tab" | yes | 已选会话且分支就绪后可用；未选会话先显示「选择任务」。收起并重开已有标签时保持原选中项 | none |

### 52 本轮改动  （design: sp-chat pages/对话/52 本轮改动.html，待合入正式包）
统计：控件 6（行；合并行含多个控件）｜yes 6｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar / Composer | 共享区 | S1 / S2 | — | n/a | 见 S1/S2 | — |
| 2 | WorkspaceTabs 五控件 | 同 47 | 同 47 | 同 47 | yes | 同 47 | 同 47 |
| 3 | ChangedUserTurn › EditResend / ForkHere | icon:Edit / icon:Branch | 同 48 | AX:"编辑并重新发送" / "从这里分叉"（悬停可点） | yes | 同 48 | existing-session + idle |
| 4 | ChangedUserTurn › ViewChanges | Ghost「查看改动」→ 52b | workspace_thread_desktop.go:buildWorkspaceUserActions → openTurnChanges | AX:"Review user Turn changes <turnID>"（前缀；悬停后可点）可见:「查看改动」 | yes | 悬停后点击打开「本轮改动」 | existing-session + 保存点开启 + 该轮有记录（未被跳过） |
| 5 | ChangedReply › TraceSummary / CopyMessage / MoreMessage | 同 47 | 同 47 | 同 47 | yes | 同 47 | existing-session |
| 6 | SkippedNotice › CopyMessage / MoreMessage | icon:Copy / icon:More | 状态块行（BlockNameSavepointSkipped）经同一 buildWorkspaceTranscriptMessage 渲染，文字「本轮未记录改动保存点：<原因>」 | AX:"Copy message <rowID>" / "Message actions <rowID>" | yes (复制该提示文字) | 点击复制后粘贴核对「本轮未记录改动保存点：…」 | 一轮在保存点无法建立时运行（如 git 范围不可用/工作区不可快照）；难以稳定复现，可先关闭再开启保存点或用不可快照目录 |
| 7 | SkippedReply › TraceSummary / Copy / Regenerate / More | 同 47（该轮无「查看改动」） | 同 47；transcriptSkipped[turn] → workspaceTurnChangesOffered=false 隐藏「查看改动」 | 同 47 | yes | 核对：该轮用户消息与回复均无「查看改动」按钮 | 同第 6 行 |

代码多出（稿未画）但属核心流程的控件：
- 最新回复下的「查看改动」AX:"Review Turn changes <turnID>"（buildWorkspaceReplyActions，yes）；稿 52 的 ChangedReply 未画而 47 画了

### 52b 本轮改动对话框  （design: sp-chat pages/对话/52b 本轮改动对话框.html，待合入正式包）
统计：控件 6（行；合并行含多个控件）｜yes 6｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Dialog 容器 | 标题「本轮改动」 | workspace_turn_changes_desktop.go:buildTurnChangesDialog（kit.Dialog Label "Turn changes dialog"，宽 640） | AX:"Turn changes dialog"，标题可见:「本轮改动」；摘要行「N 个文件」 | yes | 点「查看改动」后出现；摘要显示「N 个文件」 | existing-session + 保存点开启 + 有改文件的轮次（mock-openai tool_call 写文件）+ project-folder |
| 2 | ChangeSummary › Refresh | Ghost「刷新」 | 同上 → readTurnChanges（Service.Changes.Review） | AX:"Refresh Turn changes" 可见:「刷新」 | yes (p.Service.Changes.Review) | 点击：文件列表重读；改动后再刷新应反映最新 | 同上 |
| 3 | LoginFormFile / LoginCssFile | TreeRow File | 同上 → readTurnChangeFile（Service.Changes.File，workspaceAction 行） | AX:"Review changed file <path>"（前缀）可见:「<文件路径>」 | yes (p.Service.Changes.File) | 点某文件：下方显示该文件内容（修改后/修改前）；选中态切换 | 同上 |
| 4 | FileSide › Before / After | Segment「修改前」「修改后」 | 同上（kit.Button Selected） | AX:"Turn file before" 可见:「修改前」；AX:"Turn file after" 可见:「修改后」 | yes (Service.Changes.File side) | 点「修改前」：内容为该轮之前的版本；点「修改后」：当前写入的版本；新增文件的「修改前」为空 | 同上 |
| 5 | Footer › Cancel | Secondary「关闭」 | 同上（s.open=false） | 可见:「关闭」 | yes (本地关闭，Disabled 当 p.busy) | 点击：对话框关闭 | 同上 |
| 6 | Footer › Save | Danger「撤销本轮改动」→ 52c | 同上（s.confirm=true；禁用条件：state≠ready / 无文件 / 会话运行中） | AX:"Review undo Turn changes" 可见:「撤销本轮改动」 | yes (进入确认态，真撤销在 52c) | 点击：同一对话框内出现确认说明与「确认撤销」按钮 | 同上 + 会话非运行 |

代码多出（稿未画）但属核心流程的控件：
- 分页「上一页」/「下一页」（大文件分页，kit.Button，yes）；二进制文件提示「二进制文件 · N 字节」
- 状态摘要文案：「此轮尚无已保存的快照」/「已撤销 · 会话记录保留」/「本轮未记录保存点 · 不可查看或撤销」等
- 撤销执行中「取消操作」AX:"Cancel Turn undo"（yes，Service 取消上下文）

### 52c 确认撤销本轮改动  （design: sp-chat pages/对话/52c 确认撤销本轮改动.html，待合入正式包）
统计：控件 3（行；合并行含多个控件）｜yes 3｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | ChangeSummary › Refresh / 文件行 / 修改前·修改后 | 同 52b | 同 52b（确认态下仍是同一 "Turn changes dialog"，不是第二个浮层） | 同 52b | yes | 同 52b | 同 52b |
| 2 | Footer › Cancel | Secondary「关闭」 | workspace_turn_changes_desktop.go:buildTurnChangesDialog（s.open=false；代码没有单独的「返回上一步」） | 可见:「关闭」 | yes | 点击：整个对话框关闭，文件不变 | 同 52b |
| 3 | Footer › Save | Danger「确认撤销」 | 同上 → undoTurnChanges（Service.Turns.UndoChanges，revision 乐观锁） | AX:"Confirm undo Turn changes" 可见:「确认撤销」；确认说明「撤销这 N 个文件的本轮改动？文件若已有后续修改会拒绝覆盖。」 | yes (p.Service.Turns.UndoChanges，写回项目文件) | 点击：项目目录中被改文件恢复到该轮之前（磁盘校验）、新增文件被删除；对话框摘要变「已撤销 · 会话记录保留」；会话记录不变；若文件已被后续修改则报错并拒绝覆盖 | 同 52b + 会话非运行 |

代码多出（稿未画）但属核心流程的控件：
- 撤销中「取消操作」AX:"Cancel Turn undo"（仅 s.writing 时显示，yes）
- 稿画的是第二个对话框；代码是同对话框内联确认（说明文字 + 按钮替换），测试按内联流程走

## 七、设置各页

### S3 设置导航 SettingsNav（共享，23/31–38）  （design: components/SettingsNav + pages/设置/*.html）
统计：控件 10｜yes 9｜UI-only 0｜missing 1｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | HeaderReturn | 返回工作台 | workspace_settings_desktop.go:buildWorkspaceSettings（`settings-back-workspace`，图标按钮）→ `p.setPane("")` → `workspacePaneDestination` 还原 workspaceReturn | AX:"Back to workspace" 可见:「返回工作台」 | yes (nav，`p.setPane("")`) | 点它，设置页消失，回到进入设置前的任务/新任务页 | none |
| 2 | Nav General | 通用 | 同文件 nav 循环 `{"general","通用"}` → `openPreferences`（`p.setPane("preferences")` + `reloadPreferences`）；`Service.Preferences==nil` 时置灰 | AX:"General settings" 可见:「通用」 | yes (nav) | 点它，标题出现「通用」，有「外观」分组 | none |
| 3 | Nav Models | 模型与连接 | `openConnections`（`Service.Connections==nil` 置灰） | AX:"Models and connections" 可见:「模型与连接」 | yes (nav) | 点它，出现「默认模型」与连接列表 | none |
| 4 | Nav Plugins | 插件与工具 | `setPane("settings-plugins")` → `settings_pages_desktop.go:buildPluginsCategory` | AX:"Plugins and tools" 可见:「插件与工具」 | yes (nav) | 点它，出现「能力」「管理」两个分组 | none |
| 5 | Nav Skills | 规则与 Skills | `resetRules` + `setPane("settings-rules")` → `skills_desktop.go:buildRulesSettings` | AX:"Rules and Skills" 可见:「规则与 Skills」 | yes (nav) | 点它，出现「添加 Skill」按钮 | project-folder（要有项目才能管 Skill） |
| 6 | Nav Storage | 数据与存储 | `setPane("settings-data")` + 自动检测 Git/统计占用 → `buildDataSettings` | AX:"Data and storage" 可见:「数据与存储」 | yes (nav) | 点它，出现「数据目录」「Git 与改动保存点」「存储占用」「导出会话」 | none |
| 7 | Nav Security | 权限与安全 | `setPane("settings-security")` → `settings_security_desktop.go:buildSecuritySettings` | AX:"Permissions and security" 可见:「权限与安全」 | yes (nav) | 点它，出现「新任务的默认权限」三档 | none |
| 8 | Nav Gateway | Gateway | `setPane("gateway")` → `gateway_desktop.go:buildGateway` | AX:"Gateway settings" 可见:「Gateway」 | yes (nav) | 点它，标题「Gateway」出现（内容见 36） | none |
| 9 | Nav Developer | 开发者 | `openDeveloper` → `developer_desktop.go:buildDeveloper` | AX:"Developer options" 可见:「开发者」 | yes (nav) | 点它，标题「开发者」，有「接入测试 / 模型评估」 | none |
| 10 | scope 行（组件稿 SettingsNav 里的「应用设置」） | 应用设置 | 导航栏只有标题「设置」，无 scope 行 | 无 | missing（应在 settings-navigation-header 下） | — | — |

代码多出（稿未画）但属核心流程的控件：
- 「正在编辑：应用设置（所有会话）/ 仅本会话 · 标题」范围条：`settings_form_desktop.go:buildSettingsScope`，只出现在 插件与工具 及其 6 个子页顶部。选了任务时有按钮 AX:"Use session-only settings for this task" 可见:「仅本会话…」/ AX:"Edit this task's own settings" 可见:「编辑本会话设置」/ AX:"Edit application settings" 可见:「编辑应用设置」/ AX:"Return task to application settings" 可见:「改回应用设置」；均 yes（`Service.Settings.SetOverride`），点「仅本会话…」和「改回应用设置」会先弹确认条（`settingsConfirm`，按钮 AX:"Confirm override" 可见:「仅本会话」/「改回应用设置」，取消 AX:"Cancel confirmation"）。无任务时说明文案「下一轮对话开始时生效。…」。
- 「选择任务」页（`workspace_settings_scope_desktop.go`，pane `settings-scope`）：某些分类（如 data 导出、security 当前任务、rules 当前任务）点 AX:"Choose settings session" 可见:「选择任务」进入；有搜索框（占位「搜索任务与项目」，AX:"Find scope session"）、「搜索」(AX:"Search scope sessions")、「返回」(AX:"Cancel scope selection")、「打开」(AX:"Open selected scope")；yes。
- 导航栏项是整行可点，AX 名是英文 Label，不是中文可见文案，自动化必须按英文名点。

---

### 31 通用  （design: pages/设置/31 通用.html）
统计：控件 7｜yes 7｜UI-only 0｜missing 0｜deferred 0（稿隐藏的 Density/Language 不计）
持久化：`product.PreferencesService.Update` → `hub.PreferencesStore.UpdatePreferences`（apps/hub/sqlite/preferences.go，乐观锁 ExpectedRevision）。所有项都是草稿，必须点「保存偏好」才落盘；无需重启。
消费：`preferences_desktop.go:applyPreferences` 每帧读 `Service.Preferences.Snapshot()` 套 Theme / FontSize / ReducedMotion；阅读间距由 `readingPreferences().ReadingMetrics()` 供 `workspace_transcript_desktop.go` 与子 Agent 对话使用。保存成功后界面立即变化。
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Theme Select | 跟随系统 | preferences_desktop.go:preferenceChoice key `preference-theme`，选项 跟随系统/浅色/深色 | AX:"Select Color theme" 可见:「颜色主题」行 | yes (`Preferences.Update`, 即时生效无需重启) | 点下拉选「深色」→ 点「保存偏好」→ 整个窗口背景变深色；重开窗口仍为深色 | none |
| 2 | FontSize Select | 14 px | `preference-size`，选项 12/13/14/16/18 px | AX:"Select Body size" 可见:「聊天字号」行 | yes (同上) | 选「18 px」→「保存偏好」→ 下方「阅读预览」与聊天正文字号变大（theme.FontSize 全局） | none |
| 3 | ReadingSpacing Select | 标准 | `preference-reading`，选项 紧凑/标准/宽松 | AX:"Select Reading spacing" 可见:「阅读间距」行 | yes (行高与段距由 `ReadingMetrics`) | 选「宽松」→ 阅读预览两句间距立即变（草稿即预览）；保存后聊天消息间距变 | none |
| 4 | Motion Switch | 减弱动效（Off） | `preference-reduced-motion` switch，`c.DisableAnimations()`；系统要求减弱时恒遵循系统 | AX:"Reduce application motion" 可见:「减弱动效」 | yes (`Preferences.Update`) | 打开开关→「保存偏好」→ 重新加载后开关仍为开；动画禁用无可见断言，只验证持久化 | none |
| 5 | RestoreDefaults | 恢复默认 | `v.restoreDefaults`（只改草稿，不写库） | AX:"Restore default preferences" 可见:「恢复默认」 | yes (仅草稿；需再保存) | 先改成深色/18px，点它，三个下拉回到 跟随系统/14 px/标准，「保存偏好」变可点；点保存才落盘 | none |
| 6 | ReloadPreferences | 重新加载 | `reloadPreferences` → `Preferences.Read` | AX:"Reload preferences" 可见:「重新加载」 | yes (`Preferences.Read`) | 改草稿不保存，点它，草稿回到已保存值 | none |
| 7 | SavePreferences | 保存偏好（稿为 Disabled） | `savePreferences`（草稿未改时 disabled） | AX:"Save preferences" 可见:「保存偏好」 | yes (`Preferences.Update`) | 未改动时不可点；改任意项后可点；点后无红字，重开窗口生效 | none |

补充：阅读预览区（AX:"Reading preview"，两句「让阅读保持清晰，让思考自然发生。」「下一步，从一个问题开始。」）随草稿实时变，yes（纯 UI 投影）。稿隐藏的 Density（密度）、Language（语言）原生无控件（密度值只作隐藏保留）。错误/加载状态文案：「正在加载偏好…」、「偏好已在其他窗口或客户端更改。草稿已保留，请重新加载后再保存。」。

---

### 32 插件与工具  （design: pages/设置/32 插件与工具.html）
统计：控件 16｜yes 5｜UI-only 0｜missing 11｜deferred 0
稿画的是「已安装插件」列表 + MCP 连接；原生是「能力」开关 + 6 个二级页（稿未画）。稿的 4 个 PluginRow 与原生映射为：文件与目录→无；命令执行→工具页「启用 Shell」；MCP 连接→MCP 服务器页；脚本插件→扩展插件页。
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | InstallPlugin | 安装插件 | 无全局安装入口；最近的是 扩展插件页「添加插件」 `aep-add` | 无（近似 AX:"Add AEP plugin" 可见:「添加插件」仅在子页） | missing | — | — |
| 2 | PluginSearch | 搜索已安装插件… | 无 | 无 | missing | — | — |
| 3 | PluginFilter0–2 | 全部 / 已启用 / 需处理 | 无（原生用 管理 分组的汇总文案「N 个，M 个已启用」代替） | 无 | missing | — | — |
| 4 | FilesPlugin（文件与目录 行） | 内置工具 · 当前项目 · 已启用 | 无对应；文件工具恒开，没有开关 | 无 | missing | — | — |
| 5 | FilesPlugin Enabled / More | Switch / icon:More | 同上 | 无 | missing | — | — |
| 6 | ShellPlugin（命令执行 行）+ Enabled | 内置工具 · 每次询问 / Switch | 工具二级页 `buildTools` 的 settingsSwitchRow(CapabilityShell)「启用 Shell」（含「Shell 可执行文件」输入，必须先保存绝对路径才能启用） | AX:"Toggle shell" 可见:「启用 Shell」 | yes (`Settings.SetEnabled(kind=shell)`，下一轮生效；启用弹确认「确认启用」) | 先进「管理 > 工具」，在「Shell 可执行文件」填 /bin/zsh→「保存」→ 打开「启用 Shell」→ 点「确认启用」→ 新任务下一轮 Alva 才可调用 shell | none（Shell 需项目工作区批准才运行） |
| 7 | ShellPlugin More | icon:More | 无行内更多菜单；原生行内为编辑/删除/测试按钮（仅 MCP/Hook/AEP） | 无 | missing | — | — |
| 8 | McpPlugin 行 + Enabled | MCP 连接 · 2 个连接 / Switch | 概览页 `管理` 分组入口行 `settings-entry-mcp`（标题「MCP 服务器」，摘要「N 个，M 个已启用」）→ 按钮 `settings-open-mcp` | AX:"Open MCP 服务器" 可见:「管理」(图标按钮) | yes (nav → `openMCPSettings`)；总开关本身 missing，开关在每个服务器行 | 点它，进入「MCP 服务器」二级页 | none |
| 9 | McpPlugin More | icon:More | 无 | 无 | missing | — | — |
| 10 | ScriptPlugin 行 + Enabled | 脚本插件 · JS/WASM / Switch | 管理 分组入口「扩展插件」`settings-open-aep` → `buildAEP`；每插件行 switch | AX:"Open 扩展插件" 可见:「管理」 | yes (nav → `openAEP`) | 点它，进入「扩展插件」页，列出已保存插件及开关 | none |
| 11 | ScriptPlugin More | icon:More | 无 | 无 | missing | — | — |
| 12 | AddMcp | 添加连接 | MCP 页 `mcp-add` | AX:"Add MCP server" 可见:「添加服务器」（图标按钮） | yes (打开编辑器，保存才写 `Settings.Save(section=mcp)`) | 见下方「代码多出」MCP 流程 | none |
| 13 | LocalMcp 行（项目文档服务 · 连接就绪） | ResourceRow | MCP 页 `buildMCPServerRow`：标题=显示名，副标「本地 · 命令」/「远程 · URL」，状态行 AX:"MCP status <id>"（未检测/正在连接…/已连接 · N 个工具/连接失败：…） | AX:"MCP server <id>" | yes (`Settings.Probe/ProbeMCP`) | 见下 | mock mcp 服务器(本地命令) + project-folder |
| 14 | PendingMcp 行（尚未连接） | ResourceRow | 同上，状态「未检测」 | AX:"MCP server <id>" | yes | 添加后未点测试连接时状态为「未检测」 | none |
| 15 | SettingsNav 复用 | — | 见 S3 | — | yes | — | — |
| 16 | 原生「能力」两开关（稿未画，见下） | — | — | — | — | — | — |

代码多出（稿未画）但属核心流程的控件：
- 能力：「原生子 Agent」（AX:"Toggle subagents"，`Settings.SetEnabled(subagents)` → bootstrap/assembly.go 读 `settings.SubagentsEnabled` 在下一轮装配 spawn 工具）；「持久记忆」（AX:"Toggle memory"，→ `settings.PersistentMemory` 装配 memory 工具）。均 yes，下一轮生效，不需重启。
- 管理 分组 6 个入口，AX 均为 "Open <标题>"，可见文案统一为「管理」：「MCP 服务器」「扩展插件」「工具」「Hooks 与诊断」「浏览器工具」「媒体工具」（`settings-open-mcp/aep/tools/commands/browser/media`），均 yes (nav)。二级页顶部有 AX:"Back to settings category" 可见:「返回插件与工具」。
- MCP 页（`settings_mcp_desktop.go`）：
  - 「添加服务器」→ 编辑区「标识」(必填，字母数字 . _ : -) /「显示名称（可选）」/ 类型下拉 AX:"MCP transport" /（本地）「命令」（绝对路径或 npx）「参数」「环境变量」/（远程）「地址」「请求头」认证下拉 AX:"MCP authorization" →「保存」(AX:"Save MCP server")/「取消」(AX:"Cancel MCP edit")；保存不启动服务器，只写 `Settings.Save`（sqlite app_settings）。yes。
  - 每行开关 AX:"Toggle mcp <id>" 可见标题=显示名/标识；启用 Host 项弹确认条（按钮「确认启用」），确认后写 `SetEnabled`，并在当前任务所在工作区自动记录批准；若没有选择任务则出现「选择任务后才能测试连接。」。yes。
  - 「在此工作区批准」(AX:"Approve in workspace mcp <id>") / 「撤销批准」(AX:"Withdraw workspace approval mcp <id>")：只在选了任务且开关已开时出现；yes（`Settings.Approve`）。
  - 「测试连接」图标按钮 AX:"Test MCP connection <id>"：即「启动一次 MCP 服务器并列工具」，需要：开关已开 + 已批准 + 已选择任务；yes（`Settings.ProbeMCP` → 真正起进程/连远程）。成功后状态为「已连接 · N 个工具 · 服务器名 版本」，出现 AX:"Toggle MCP tools <id>" 可见:「显示工具」/「收起工具」。
  - 编辑 AX:"Edit MCP server <id>"、删除 AX:"Delete MCP server <id>"（弹确认「删除”…”？」按钮「删除」）、OAuth 的 AX:"Authorize MCP server <id>"/"Revoke MCP authorization <id>"；yes。
  - 配置变化后需重新批准（指纹绑定）。聊天侧若有待批准项，会话里出现 AX:"Review workspace approvals" 可见:「批准」→ 对话框 AX:"Confirm workspace approvals" 可见:「批准」（`workspace_mcp_approval_desktop.go`，`approveMCPPending`）。yes。
  - 自动化 MCP 流程（跨页）：进入有项目的任务 → 设置 > 插件与工具 > 管理 MCP 服务器 → 添加服务器（本地，命令为 mock MCP 可执行文件绝对路径）→ 保存 → 打开开关→确认启用 → 点「测试连接」→ 状态「已连接 · N 个工具」；新一轮对话可按需调用（调用仍逐次审批）。依赖 mock MCP 服务器 + project-folder + existing-session。
- 工具页 `buildTools`（AX 开关 "Toggle planning/notebook/interaction/utility/shell/web"）：「任务与笔记」「Notebook 单元格」「向你提问」「实用工具」「启用 Shell」「启用网页工具」、输入「搜索端点」「超时（毫秒）」、勾选「读取网页」，底部 AX:"Save tools" 可见:「保存」、AX:"Reload tools" 可见:「重新载入」、AX:"Reset tools to defaults" 可见:「恢复默认」。均 yes（`Settings.Save/SetEnabled/Reset`）。选了任务时另有后台 Shell 任务列表（buildShellJobs）。
- Hooks 与诊断页：「添加 Hook」(AX:"Add hook")、「添加诊断」(AX:"Add diagnostic")、编辑区字段（标识/触发事件 AX:"Hook event"/匹配工具/命令/参数/环境变量/超时）、「保存」AX:"Save command"；yes，保存不启动命令。
- 浏览器工具页：「启用浏览器工具」(AX:"Toggle browser")、「浏览器可执行文件」「无头模式」「代理（可选）」「启动超时」「操作超时」「保存」(AX:"Save browser")；每轮私有配置文件，yes。
- 媒体工具页：「图片工具」(AX:"Toggle media")、「启用外部解码器」(AX:"Toggle decoder")、「ffmpeg 路径」「ffprobe 路径」、「保存」(AX:"Save media")；yes。
- 路径类字段有「选择文件/文件夹」原生对话框（`chooseSettingsPath`，标题「选择…（只记录路径，不会运行）」），依赖 file-dialog。

---

### 33 规则与 Skills  （design: pages/设置/33 规则与 Skills.html）
统计：控件 17｜yes 8｜UI-only 0｜missing 9｜deferred 0
原生模型：Skill 只存在于「项目」维度（无全局/共享库/伙伴自有）。写入：`<项目根>/.alva/skills/<名称>/SKILL.md`（`product.ManagedSkillDirectory=".alva/skills"`，`HubService.SaveProjectSkillForm` → `skill.FS.Install(name, {"SKILL.md": frontmatter+正文})`，frontmatter 含 name/description/invocation）。Git 仓库项目写主目录的 `.alva/skills`；Worktree 写它自己的检出。保存后「从下一轮起」任务可用，不需重启。
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | AddSkill | 添加 Skill | skills_desktop.go:buildRulesSettings `rules-add-skill` → `newRulesSkill` 打开内联编辑器 | AX:"Add skill" 可见:「添加 Skill」 | yes (打开编辑器；无项目/读取中时 disabled) | 点它，出现分组「添加 Skill」，提示「保存到<项目>的 .alva/skills。」 | project-folder |
| 2 | RuleSearch | 搜索规则或 Skill… | `rules-search`，占位「按名称搜索 Skill…」，只过滤 Skill 列表 | AX:"Search skills" | yes (本地过滤 `rulesRows`) | 输入名称片段，列表只剩匹配项；无匹配显示「没有名称或说明包含「xxx」的 Skill。」 | none |
| 3 | RuleFilter0–2 | Skills / 项目规则 / 兼容来源 | 无分段；原生三个分组纵向排列：Skills / 项目规则（说明文案）/ 当前任务 | 无 | missing | — | — |
| 4 | Research / Review 行（共享库 · 固定 v1） | SkillRow Shared | 无共享库概念；原生 `buildRulesSkillRow`（kit.ListRow：名称 + 说明） | AX 为 kit.ListRow 的标题文本 | missing（共享库/固定版本徽标无） | — | — |
| 5 | Docs 行（研究伙伴自有 · v2） | SkillRow Owned | 无伙伴自有；Source badge 无 | 无 | missing | — | — |
| 6 | Skill 行 Enabled 开关（On） | Switch | 开关 `kit.Switch` | AX:"Enable skill <名称>" | yes (关→`ArchiveProjectSkill` 即停用并归档；开→`RestoreProjectSkill`；提示「已停用「x」并归档，打开它的开关即可恢复。…」) | 关闭某 Skill，行移到「旧版本（编辑时自动保留）」且开关为关，磁盘上 `.alva/skills/<名>` 被移走；再打开恢复 | project-folder |
| 7 | Skill 行 More（icon:More） | 菜单 | `kit.IconButton` + Menu：活动行 「编辑」「停用并归档」；归档行 「恢复」 | AX:"Skill actions <名称>"（菜单项名称=可见「编辑」「停用并归档」「恢复」） | yes (`ProjectSkillForm` 载入编辑器 / Archive / Restore) | 点更多→「编辑」，编辑器标题变「编辑 Skill」，名称/说明/正文已回填 | project-folder |
| 8 | Unavailable 行（来源缺失，开关 Off） | SkillRow Unavailable | 近似：归档行（开关关）；冲突（已有同名活动 Skill）时开关与「恢复」disabled | AX:"Enable skill <receipt>" | yes (语义不同：非「来源缺失」而是「已归档」) | 见 6 | project-folder |
| 9 | NativeRules（ALVA.md · 项目规则 · 显式加载） | ResourceRow File | 「项目规则」分组仅有说明文案；规则文件列表在「当前任务」里 `buildRulesTaskSources`（设了兼容配置才有，ResourceRow 标题=文件名，副标「项目规则 · 显式加载」） | 无（说明文本） | missing（ALVA.md 默认不列出，原生项目规则默认不加载） | — | — |
| 10 | Compatibility Control（兼容来源开关 Off） | Switch | 无开关；改为任务级输入「项目规则兼容配置」(AX:"Compatibility configuration file"，占位「例如 .alva/compat.json」) +「应用」(AX:"Apply compatibility next turn") +「关闭」(AX:"Disable compatibility") | 如左 | yes (`rulesTaskAction` → 任务设置 `SetRulesCompatibility`，下一轮生效；需选中任务) | 选任务→填 .alva/compat.json→「应用」→ 出现「项目规则 · 显式加载」行；依赖任务 | existing-session + project-folder |

代码多出（稿未画）但属核心流程 C3「添加项目 Skill 并在任务里使用」的控件，确切步骤：
1. 设置 > AX:"Rules and Skills"（可见「规则与 Skills」）。页面「项目」分组有下拉 AX:"Rules project"（占位「选择项目」），默认选中当前任务的工作区，否则最近项目；其下文字「管理的目录：<项目路径>/.alva/skills」可作为断言依据。若无任何项目，显示空态「先添加一个项目」+ 按钮 AX:"Add project"（可见「添加项目」，菜单项「选择文件夹…」「Git 仓库…」）。
2. 点 AX:"Add skill"（可见「添加 Skill」）→ 编辑器出现：
   - 「名称」输入 AX:"Skill name"，占位「例如 release-notes」。规则：小写字母、数字、连字符，最长 64，不能以连字符开头/结尾（`skill.ValidName`），否则字段红字「名称只能用小写字母、数字和连字符…」。
   - 「说明」输入 AX:"Skill description"，占位「什么时候用这个技能」（必填，≤1024 字节，不含 < >）；Alva 靠它判断何时自动选用。
   - 开关「只在明确提到时使用」AX:"Skill explicit invocation"（默认关=auto：任务开启项目技能后按说明自动选用；开=只有在输入框明确选择才读取）。
   - 「正文」多行 AX:"Skill body"（必填）。
   - 「保存」AX:"Save skill"（取消 AX:"Cancel skill edit"）。
3. 保存成功：绿字「已保存「<名>」，<范围>从下一轮起使用新内容。」，列表出现该行；磁盘 `<项目>/.alva/skills/<名>/SKILL.md` 存在（yes：`HubService.SaveProjectSkillForm`）。同名已存在则「无法安装（可能已有同名技能）：…」。
4. 在任务里使用（两条路，二选一）：
   a. 自动：设置页同页下方「当前任务」（需选中该项目里的任务，否则先点 AX:"Choose settings session" 可见「选择任务」）→ 开关「在这个任务里使用项目技能」AX:"Toggle project skills" → 下一轮按说明自动选用。
   b. 明确选择：回到任务，输入框「+」菜单 →「命令与 Skills…」（或在输入框输入 `/`，选择器占位「/ 搜索命令与 Skills」），选中该 Skill（草稿里出现 `/<名>` 标签，每份草稿最多 8 项）再发送；对 explicit=true 的 Skill 只能走这条路。
5. 自动化建议：用 4b，因为不依赖模型自行判断；断言发给 mock-openai 的请求体包含该 Skill 的说明/正文（recording mock）。
- 项目选择下拉、「管理的目录」文案、`rulesScopeCopy` 长说明：yes（`rulesProjectOptions` / `loadRulesProject`）。

---

### 34 数据与存储  （design: pages/设置/34 数据与存储.html）
统计：控件 6｜yes 1｜UI-only 0｜missing 5｜deferred 0
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | StorageProvider Select | 本地持久存储 | 无存储后端选择；原生只显示「数据目录」路径文字（AX:"Application data directory <路径>"） | 无 | missing | — | — |
| 2 | StorageScope Select | 当前用户 | 无 | 无 | missing | — | — |
| 3 | StorageDetails Action | 查看详情 | 无；近似是「存储占用」分组（「合计 N」+ 分区行）与刷新 | 无 | missing | — | — |
| 4 | Export Action | 导出 | workspace_data_settings_desktop.go:buildConversationExportGroup `export-run` → `exportConversations` → 原生保存对话框 → `Service.ExportConversations(ctx, request, path)` | AX:"Export conversations" 可见:「导出…」 | yes (写 .md/.json 文件) | 范围「当前任务」需先选任务（AX:"Choose export session"）或切到「全部会话」；格式选 Markdown/JSON/两者；点「导出…」→ 保存对话框（file-dialog）→ 出现「已导出 N 个会话：N 条消息、N 次工具调用，共 X。」；磁盘文件内容含消息文本 | existing-session + file-dialog |
| 5 | Retention Action | 配置（保留策略） | 无 | 无 | missing | — | — |
| 6 | Cache Action | 查看（派生缓存） | 无 | 无 | missing | — | — |

审计要点：稿画的「当前存储 / 保留策略 / 派生缓存 / 切换存储提醒」原生均无；原生只有 4 个分组（数据目录 / Git 与改动保存点 / 存储占用 / 导出会话）。

代码多出（稿未画）但属核心流程 C5/C6 的控件：
- 「数据目录」：按钮 AX:"Show data directory in Finder" 可见:「在 Finder 中显示」（`revealDataDirectory`，yes，调系统 open）。
- 「Git 与改动保存点」（`workspace_git_savepoints_desktop.go:buildWorkspaceFeatures`，写 `Service.WorkspaceFeatures`，持久化到应用设置）：
  - 「Git 访问」行：右上刷新图标 AX:"Detect Git"（`DetectGit`，只定位可执行文件并跑 `git --version`）。状态机与可点按钮（可见/AX）：
    - 已找到未启用：「启用 Git 访问…」AX:"Enable Git access" → 弹窗标题「启用 Git 访问？」，含披露文案与「保存后需重启 Alva 生效」→ 按钮「启用」AX:"Confirm Git access"（取消 AX:"Cancel Git access"）→ `WorkspaceFeatures.EnableGit(revision)`。启用后状态胶囊「重启后生效」，按钮「撤销启用」AX:"Withdraw Git access"。
    - **Git 访问需要重启 Alva 才生效**（说明文案：「Git 访问在 Alva 启动时建立…运行中不能替换；重启 Alva 后启用」）；重启后胶囊「已启用」，按钮「停用」AX:"Disable Git access"（停用同样重启后生效，胶囊「重启后停用」）。
    - macOS 无 Xcode CLT：「需要安装 Xcode 命令行工具」；启动参数配置时：「由启动参数配置」（`--git-executable` + `--git-host-approved` 优先）。
    - 依赖：git-enabled（重启后）+ git-repo。
  - 「改动保存点」开关：AX:"Turn savepoints" 可见:「改动保存点」（`setWorkspaceSavepoints` → `WorkspaceFeatures.SetTurnChanges`）。**不需要重启**，「开启后立即对新发送的轮次生效」；但在 Git 仓库里实际记录保存点还需要本次运行已启用 Git，否则出现提示「Git 仓库里的保存点需要 Git 访问；本次运行未启用 Git…不记录保存点…」。关闭后已有保存点保留。启动参数配置时开关锁定并显示「由启动参数配置」。yes。
  - 观测效果：开启后在 Git 仓库任务里发一轮改文件的消息，该轮出现「查看改动」入口（由 `workspaceTurnChangesOffered` 决定，属 C6）。
- 「存储占用」：AX:"Storage total <文案>"（「尚未统计」/「正在统计…」/「合计 X」/「至少 X」）与刷新 AX 名即可见「重新统计」（kit.IconButton，AX 名「重新统计」），分区行 AX:"Storage area <标题>"；yes（`measureStorage` → `Service.StorageUsage`，只读统计）。
- 底部提示「会话的原始执行记录（Inspector JSONL）在“开发者”页查看或导出。」

---

### 35 权限与安全  （design: pages/设置/35 权限与安全.html）
统计：控件 5｜yes 4｜UI-only 0｜missing 1｜deferred 0
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Ask（Selected） | 每次询问 / 需要权限时暂停… | settings_security_desktop.go:buildSecuritySettings 的 `blocks.QuestionOption`（key `security-default-ask`），文案取 `nativePermissionTiers`：「每次询问」「读取不询问；写文件、运行命令、联网和其他操作逐次询问。」 | 可见:「每次询问」（QuestionOption 标题文本；组 AX:"Default permission tiers"） | yes (草稿，必须点「保存」才 `Settings.SaveDefaultPermission`) | 选中后点「保存」，出现「已保存。新任务从「每次询问」开始；已有任务保留各自的权限。」；新建任务composer 权限显示该档 | none |
| 2 | Edits | 允许常规编辑 / 高风险仍需确认 | 对应原生「自动审批」：「工作区内的文件写入自动批准；命令、网络、MCP 和未知效果仍逐次询问。」 | 可见:「自动审批」 | yes (同上，文案与稿不同) | 选「自动审批」→「保存」→ 提示「新任务从「自动审批」开始」 | none |
| 3 | Plan | 计划模式 / 先调查与规划 | 原生三档是 每次询问/自动审批/完全访问；计划模式不是权限档，在 composer 里开关；设置页「当前任务」只显示「只读计划 · 权限档仍为…」 | 可见:「完全访问」（稿无此档） | yes（但语义不同：稿「计划模式」→原生「完全访问」）；选「完全访问」点保存会弹确认「确认完全访问」（AX:"Confirm default-full"） | 选「完全访问」→「保存」→ 出现确认条 → 点「确认完全访问」→ 保存成功提示 | none |
| 4 | WorkspaceGrant（alva-agent · 当前项目 · 文件访问） | ResourceRow Directory | `buildWorkspaceApprovals`「已批准的工作区」：按工作区目录行（kit.ResourceRow，标题=目录名，副标=完整路径）下列已批准项（标题如「MCP 服务器 · xxx」，副标「已批准 · 日期」或「配置已变化或已移除，这条批准不再生效」），按钮 AX:"Revoke approval <kind> <item> in <workspace>" 可见:「撤销」 | AX:"Revoke approval …" | yes (`Settings.RevokeWorkspaceApproval`；撤销后下一轮起不再运行)。注意：原生列的是「宿主访问项（MCP/插件/Hook/Shell…）的工作区批准」，不是稿的「文件访问授权」 | 先在 插件与工具 启用一个 MCP/Shell 并批准 → 回此页看到该工作区行与批准项 → 点「撤销」→ 列表消失/显示「还没有在任何工作区批准过需要宿主访问的项目。」 | pending-approval 或已批准项（project-folder + existing-session） |
| 5 | RememberedRules › 管理规则 | 管理规则 | 无「已记住的审批规则」管理 | 无 | missing | — | — |

代码多出（稿未画）：
- 「保存」AX:"Save default permission" 与「重新载入」AX:"Reload default permission"；分组名「新任务的默认权限」；yes。
- 「当前任务」分组（`buildSecurityCurrentTask`）：无任务时「尚未选择任务…」+ AX:"Choose settings session" 可见:「选择任务」；有任务时「<任务名> · <权限档>」+ 图标按钮 AX:"Settings permission policy" 可见:「修改」→ 同 composer 权限菜单（`buildNativePermissionMenu`，`setWorkspacePermission` 写任务级权限，下一轮生效）；只对 Alva 引擎出现；yes。
- 权限实际执行在 bootstrap（assembly.go 按任务权限档装配审批中间件）；设置页保存的只是新任务默认。

---

### 37 开发者测试  （design: pages/设置/37 开发者测试.html）
统计：控件 6｜yes 4｜UI-only 0｜missing 2｜deferred 0
原生所有运行经 `p.Service.Developer`（`Targets/Plan/Start/Cancel/Snapshot`），不读取聊天记录、不执行本机工具；需先有可用的模型连接，否则页面只显示「需要先配置可用的模型连接才能使用接入测试或模型评估。打开本页不会调用模型。」。运行必须先「预览计划」，且改动任何选项都会使预览失效。
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | DeveloperMode0 | 集成测试（Selected） | developer_desktop.go:buildDeveloper `developer-mode-test`，次数重置为 1 | AX:"Integration tests" 可见:「接入测试」 | yes (本地模式切换) | 点后下方说明「接入测试检查模型在一次回复里是否选对工具、填对参数…」 | none |
| 2 | DeveloperMode1 | 模型评估 | `developer-mode-evaluate`，次数重置为 3 | AX:"Model evaluation" 可见:「模型评估」 | yes (本地模式切换) | 点后出现「评估任务集（带版本的 JSON）」文本域，次数 3 | none |
| 3 | Route Control（选择测试专用路由） | 下拉 | 原生为「模型路线」复选框列表，每项标题「<id> · <协议> · <模型>」；默认勾选第一个（`Developer.Targets()`） | AX 为 workspaceControlCheckbox 文本「<id> · <protocol> · <model>」 | yes (`Developer.Targets()`)；无「测试专用」路由概念 | 勾选一项；改动使预览失效 | mock-openai + 已配置连接 |
| 4 | Suite Control（协议与工具契约 / 工具使用与提问） | 下拉 | 无套件下拉；模式本身=套件：测试模式配「提问工具名称（逗号分隔）」AX:"Question tool names (comma-separated)"；评估模式配任务集 JSON AX:"Versioned evaluation task set JSON" | 如左 | missing（套件选择；原生以模式+输入替代） | — | — |
| 5 | Budget Control（未设置） | 文本 | 「总请求上限」AX:"Total call budget"，默认 32（非「未设置」）；另有「超时（毫秒）」AX:"Timeout (ms)"、「输出 token 上限」AX:"Output tokens" | AX:"Total call budget" | yes (进入 `developer.Request.MaxCalls`) | 改为 1，预览计划应反映上限 | none |
| 6 | Trials Control（1） | 文本 | 「每个用例的次数」AX:"Trials per case"，测试默认 1 | AX:"Trials per case" | yes (`Request.Repeats`) | 改值后预览计划中的总请求数随之变化 | none |
| 7 | Run（开始测试，稿 Disabled） | 开始测试 | `developer-run`，未预览前 disabled；`runDeveloper` → `Developer.Start(request)` | AX:"Run integration tests" 可见:「运行接入测试」 | yes (`Service.Developer.Start`；真实发模型请求) | 先点「预览计划」(AX:"Preview developer plan"，`Developer.Plan`，不发请求，文本域「计划预览（尚未发出请求）」AX:"Cold plan — no requests sent")→「运行接入测试」可点 → 点击后状态行「第 N 次运行：running · 已发出请求 a/b」→ 完成后 AX:"Latest developer report JSON" 有报告；mock 端可断言收到请求 | mock-openai（或 real-model，产生费用） |

代码多出：「停止」AX:"Stop developer run"（`Developer.Cancel`，yes）；页面内「调试」分组（`buildDeveloperDebug`，需选中任务）：AX:"View and export session records"（可见「会话记录与导出」，→ Inspector JSONL 与导出）、AX:"Open waiting tasks"（「等待中的任务」）、AX:"Open routing and fallback"（「路由与故障切换」）、AX:"Open handoff records"（「交接记录」）；均 yes (nav)。

---

### 38 开发者评估  （design: pages/设置/38 开发者评估.html）
统计：控件 6｜yes 4｜UI-only 0｜missing 2｜deferred 0
与 37 共用 `buildDeveloper`，仅 mode=Evaluate。
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | DeveloperMode0 | 集成测试 | 同 37-1 | AX:"Integration tests" 可见:「接入测试」 | yes (模式切换) | 点后回到接入测试表单 | none |
| 2 | DeveloperMode1 | 模型评估（Selected） | 同 37-2 | AX:"Model evaluation" 可见:「模型评估」 | yes (模式切换) | 选中后按钮为 primary 样式 | none |
| 3 | Route Control | 选择测试专用路由 | 同 37-3 | 同 37-3 | yes | 同 37 | mock-openai |
| 4 | Suite Control（工具使用与提问） | 下拉 | 无；评估任务集 JSON 默认为 `developer.DefaultDataset()` | AX:"Versioned evaluation task set JSON" | missing（套件下拉；以可编辑 JSON 替代） | — | — |
| 5 | Budget Control（未设置） | 文本 | 同 37-5 | AX:"Total call budget" | yes | 同 37 | none |
| 6 | Trials Control（3） | 文本 | 同 37-6，评估默认 3 | AX:"Trials per case" | yes | 同 37 | none |
| 7 | Run（开始评估，稿 Disabled） | 开始评估 | `developer-run`，评估模式 AX 改为 "Run model evaluation"，同 `Developer.Start` | AX:"Run model evaluation" 可见:「运行模型评估」 | yes (`Service.Developer.Start`) | 先「预览计划」再「运行模型评估」；任务集 JSON 无效显示「invalid versioned task-set JSON; at most 64 KiB」；运行后统计行「<目标> · 任务得分 x% · 稳定通过 a/b · 已评分 · 执行错误」 | mock-openai（得分需要 mock 按任务集返回，real-model 更适合） |

## 七b、运行状态

实现：2026-11-16（F10），`apps/hub/desktop/runtime_status_desktop.go` + `apps/hub/product/runtime_status.go`；无界面测试 `runtime_status_desktop_test.go` 与产品测试 `runtime_status_test.go` 已过，待真实窗口验收。查看、刷新、打开、设置都不停止任何东西；停止一律等原 owner 清理完成。

### 58 运行状态  （design: pages/运行/58 运行状态.html）
统计：控件 15（行）｜yes 14｜UI-only 1｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Sidebar › RuntimeIndicator | accent 胶囊「∿ 3」 | runtime_status_desktop.go:buildRuntimeIndicator（kit.Button 胶囊；数字=RuntimeCount：运行中任务+运行中后台命令） | AX:"运行状态：N 项运行中" 可见:「N」 | yes (nav: openRuntimeStatus → pane runtime) | 有任务运行时侧栏底行出现胶囊，点开进入本页；数字随任务开始/结束变化，子智能体不计 | running-turn |
| 2 | HeaderRow › HeaderReturn | Ghost「‹ 返回工作台」 | buildRuntimeHeader → closeRuntimeStatus | AX/可见:「返回工作台」 | yes (nav) | 点击回到原会话/首页，无任何停止 | none |
| 3 | Turns › Open | Ghost「打开」 | buildRuntimeTurn → RuntimeAction(turn, open) → navigateWorkspaceConversationAfter（等待批准时落到批准卡片） | AX:"Open runtime turn <标题>" 可见:「打开」 | yes (nav) | 点击进入该会话；等待批准的任务滚到「需要你的允许」卡片 | running-turn |
| 4 | Turns › Stop | Ghost「□ 停止」 | 打开 58b（buildRuntimeStopDialog） | AX:"Stop runtime turn <标题>" 可见:「停止」 | yes (→58b) | 点击弹出确认框，不直接停止 | running-turn |
| 5 | Subagents › Open | Ghost「打开」 | RuntimeAction(subagent, open) → 会话加载后 enterSubagent（55b） | AX:"Open runtime sub-agent <任务>" 可见:「打开」 | yes (nav) | 点击进入父会话并直接显示该子智能体只读对话 | running-turn + 子智能体（alva 引擎，mock-openai 脚本 agent 调用） |
| 6 | Subagents › Stop | Ghost「□ 停止」（不确认） | RuntimeAction(subagent, stop, 执行身份) → Turns.StopSubagent | AX:"Stop runtime sub-agent <任务>" 可见:「停止」 | yes | 点击后行显示「正在停止…」，子智能体结束后从列表消失；父任务继续 | 同第 5 行 |
| 7 | ShellJobs › ViewOutput | Ghost「查看输出」 | RuntimeAction(shell_job, open) → 会话加载后滚到启动该 job 的工具块（不在窗口内则停在末尾） | AX:"View runtime shell job output <job>" 可见:「查看输出」 | yes (nav) | 点击进入启动它的会话并定位工具块 | 后台命令（execute_shell run_in_background） |
| 8 | ShellJobs › Stop | Ghost「□ 停止」（不确认） | RuntimeAction(shell_job, stop) → StopShellJob（进程组 SIGKILL，等 reap） | AX:"Stop runtime shell job <job>" 可见:「停止」 | yes | 点击后「正在停止…」，reap 后徽标变「已停止」，不再给停止 | 同第 7 行 |
| 9 | Engines › Disable | Ghost「停用」 | RuntimeAction(engine, disable, revision) → LocalEngines.Disable | AX:"Disable runtime engine <名称>" 可见:「停用」 | yes | 点击后该行消失，正在运行的任务不受影响；启动参数配置的引擎无此按钮 | codex-login / claude-cli / pi-cli |
| 10 | Engines › Settings | Ghost「设置」 | RuntimeAction(engine, settings) → openConnections（23） | AX:"Open settings of runtime engine <名称>" 可见:「设置」 | yes (nav) | 点击进入模型与连接；返回回到本页 | 同第 9 行 |
| 11 | McpServers › Settings | Ghost「设置」 | RuntimeAction(mcp, settings) → 插件与工具（32） | AX:"Open settings of runtime MCP server <名称>" 可见:「设置」 | yes (nav) | 点击进入插件与工具 | 已配置 MCP |
| 12 | BackgroundJobs › MessageIndex | 进度条 + 「已扫描 / 总数 · %」 | buildRuntimeMessageIndex（Search.Progress） | AX:"Runtime message index"，进度 AX:"消息索引进度" | UI-only（无操作，没有重启 API） | 首次打开大库时显示进度，完成后「N 条 · 已完成」 | existing-session |
| 13 | Savepoints › Settings | Ghost「设置」 | RuntimeAction(savepoints, settings) → 数据与存储（34） | AX:"Open savepoint settings" 可见:「设置」 | yes (nav) | 点击进入数据与存储 | none |
| 14 | Catalog › Open | Ghost「打开」 | RuntimeAction(catalog, open) → 模型与连接（23） | AX:"Open connection tests" 可见:「打开」 | yes (nav) | 测试过连接后显示「最近一次 <连接> 测试成功，N ms」 | mock-openai |
| 15 | DeveloperRun › Open | Ghost「打开」（只在开发者任务运行时出现） | RuntimeAction(developer, open) → 开发者（37） | AX:"Open developer job" 可见:「打开」 | yes (nav) | 运行接入测试时出现「已发起 N 次调用」 | mock-openai |

拿不到、刻意不画：pid、CPU、内存、命令行参数（后台命令标题退回「后台命令 <job id>」）、MCP 是否正在运行、「重启」。

### 58b 确认停止任务  （design: pages/运行/58b 确认停止任务.html）
统计：控件 3（行）｜yes 3｜UI-only 0｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | DialogHeader › Close | × | kit.DialogHeader onClose（Esc、点外部同） | AX:"关闭" | yes | 关闭后任务照常运行 | running-turn |
| 2 | DialogFooter › Cancel | 「取消」 | kit.Button → confirm=false | 可见:「取消」 | yes | 同第 1 行 | running-turn |
| 3 | DialogFooter › Save | Danger「停止任务」 | confirmRuntimeStop → RuntimeAction(turn, stop, 执行身份) → Turns.StopAndWait（Runtime.CancelExecutionAndWait） | 可见:「停止任务」 | yes | 行显示「正在停止…」直到 owner 退出并清理，随后从列表消失；会话里显示已停止，可「继续」 | running-turn |

### 58c 运行状态空闲  （design: pages/运行/58c 运行状态空闲.html）
统计：控件 4（行）｜yes 3｜UI-only 1｜missing 0｜deferred 0
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | RuntimeIndicator（IconButton，Selected） | Activity 图标 | buildRuntimeIndicator（数字为 0 时 kit.IconButton） | AX:"运行状态" | yes (nav) | 无运行时只剩图标，在本页处于选中态 | none |
| 2 | Turns / Subagents / ShellJobs › Empty | 「没有正在运行的任务 / 智能体 / 没有后台命令」 | runtimeEmptyRow | 可见文案 | UI-only | 空闲时三组各一行空态，计数 0 | none |
| 3 | Engines › Empty › Settings | 「还没有启用本机引擎。」+「去设置」 | runtimeSettingsAction(engine) | AX:"Open engine settings" 可见:「去设置」 | yes (nav) | 点击进入模型与连接 | none |
| 4 | McpServers › Empty › Settings | 「还没有配置 MCP 服务。」+「去设置」 | runtimeSettingsAction(mcp) | AX:"Open MCP settings" 可见:「去设置」 | yes (nav) | 点击进入插件与工具 | none |

## 八、其余（延后）

### 27 智能体会话  （design: pages/伙伴/27 智能体会话.html）— deferred（伙伴/群聊）
统计：控件 12｜yes 0｜UI-only 0｜missing 0｜deferred 12
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 0 | Sidebar | 共享侧栏 | 见 S1 | — | 见 S1 | 见 S1 | — |
| 1 | PageTitleRow › RightWorkspaceToggle (IconButton) | icon:Panel | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 2 | RosterTitle › Refresh (IconButton) | icon:Refresh | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 3 | RosterBody › SearchPartners (Input) | 搜索伙伴和群聊… | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 4 | RosterList › Research (div) | 研 / 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 5 | RosterList › Group (div) | 产品讨论组 | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 6 | RosterActions › NewCompanion (Button) | 新建智能体 | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 7 | RosterActions › NewGroup (Button) | 新建群聊 | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 8 | Header › Settings (Button) | 配置 | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 9 | Header › More (IconButton) | icon:More | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 10 | ComposeArea › AccountApproval (Checkbox) | 本次使用 Codex · 本机登录 · 按账户计费 | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 11 | Controls › Send (Button) | icon:ArrowUp | workspace_companions_desktop.go:buildWorkspaceCompanions / buildWorkspaceCompanionChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |

### 28 智能体配置  （design: pages/伙伴/28 智能体配置.html）— deferred（伙伴/群聊）
统计：控件 17｜yes 0｜UI-only 0｜missing 0｜deferred 17
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 0 | Sidebar | 共享侧栏 | 见 S1 | — | 见 S1 | 见 S1 | — |
| 1 | PageTitleRow › RightWorkspaceToggle (IconButton) | icon:Panel | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 2 | RosterTitle › Refresh (IconButton) | icon:Refresh | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 3 | RosterBody › SearchPartners (Input) | 搜索伙伴和群聊… | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 4 | RosterList › Research (div) | 研 / 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 5 | RosterList › Group (div) | 产品讨论组 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 6 | RosterActions › NewCompanion (Button) | 新建智能体 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 7 | RosterActions › NewGroup (Button) | 新建群聊 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 8 | Header › Back (IconButton) | icon:ChevronLeft | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 9 | NameField › Name (Input) | 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 10 | RoleField › Role (TextArea) | 核对来源，整理依据；不确定时说明，不把推测写成事实。 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 11 | TargetField › Model (Input) | Codex · 本机登录 · 账号计费 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 12 | PolicyField › Permission (Input) | 每次询问 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 13 | WorkspaceField › Workspace (Input) | 留空创建此智能体的独立文件夹 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 14 | SkillsField › SkillSource (Input) | 选择工作区中的会话 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 15 | Actions › Cancel (Button) | 取消 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 16 | Actions › Save (Button) | 保存配置 | workspace_companions_desktop.go:buildWorkspaceCompanionProfile（旧伙伴区，未按新稿实施） | — | deferred | — | — |

### 29 伙伴群聊  （design: pages/伙伴/29 伙伴群聊.html）— deferred（伙伴/群聊）
统计：控件 15｜yes 0｜UI-only 0｜missing 0｜deferred 15
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 0 | Sidebar | 共享侧栏 | 见 S1 | — | 见 S1 | 见 S1 | — |
| 1 | PageTitleRow › RightWorkspaceToggle (IconButton) | icon:Panel | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 2 | RosterTitle › Refresh (IconButton) | icon:Refresh | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 3 | RosterBody › SearchPartners (Input) | 搜索伙伴和群聊… | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 4 | RosterList › Research (div) | 研 / 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 5 | RosterList › Group (div) | 产品讨论组 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 6 | RosterActions › NewCompanion (Button) | 新建智能体 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 7 | RosterActions › NewGroup (Button) | 新建群聊 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 8 | Header › RefreshMessages (IconButton) | icon:Refresh | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 9 | Header › Settings (Button) | 设置 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 10 | Header › More (IconButton) | icon:More | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 11 | Research › Selected (Checkbox) | 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 12 | Reviewer › Selected (Checkbox) | 审查伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 13 | ComposeArea › AccountApproval (Checkbox) | 确认本轮伙伴的账号与计费路由 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 14 | Controls › Send (Button) | icon:ArrowUp | workspace_companions_desktop.go:buildWorkspaceCompanionGroupChat（旧伙伴区，未按新稿实施） | — | deferred | — | — |

### 30 新建群聊  （design: pages/伙伴/30 新建群聊.html）— deferred（伙伴/群聊）
统计：控件 17｜yes 0｜UI-only 0｜missing 0｜deferred 17
| # | 控件（data-name 尾段） | 稿上文案/图标 | 原生实现（file:function） | 可点名称（AX/可见文案） | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 0 | Sidebar | 共享侧栏 | 见 S1 | — | 见 S1 | 见 S1 | — |
| 1 | PageTitleRow › RightWorkspaceToggle (IconButton) | icon:Panel | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 2 | RosterTitle › Refresh (IconButton) | icon:Refresh | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 3 | RosterBody › SearchPartners (Input) | 搜索伙伴和群聊… | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 4 | RosterList › Research (div) | 研 / 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 5 | RosterList › Group (div) | 产品讨论组 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 6 | RosterActions › NewCompanion (Button) | 新建智能体 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 7 | RosterActions › NewGroup (Button) | 新建群聊 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 8 | Header › Back (IconButton) | icon:ChevronLeft | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 9 | Identity › Name (Input) | 产品讨论组 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 10 | Choices › Research (Checkbox) | 研究伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 11 | Choices › Reviewer (Checkbox) | 审查伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 12 | Policy › ReplyMode (Input) | 仅 @ 的伙伴 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 13 | Limit › ReplyLimit (Input) | 2 条／轮 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 14 | WorkspaceField › Workspace (Input) | /Projects/product-discussion | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 15 | Actions › Cancel (Button) | 取消 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |
| 16 | Actions › Save (Button) | 保存群聊 | workspace_companions_desktop.go:buildWorkspaceCompanionGroupEditor（旧伙伴区，未按新稿实施） | — | deferred | — | — |

### 36 Gateway  （design: pages/设置/36 Gateway.html）
统计：控件 8｜yes 0｜UI-only 0｜missing 0｜deferred 8
说明：按分工，Gateway 属延后区，不写步骤。（仅备注：原生 `gateway_desktop.go:buildGateway` 已有页面——「同意使用模型账户并启动」AX:"Approve model account usage and start local API" / 「停止并取消进行中的请求」；控件集合与稿不同——稿的 Host/Port/Key/Route 输入均无原生对应。）
| # | 控件 | 稿上文案/图标 | 原生实现（file:function） | 可点名称 | 接线 | 真实窗口测试 | 依赖 |
|---|---|---|---|---|---|---|---|
| 1 | Host Control | 127.0.0.1 | — | — | deferred | — | — |
| 2 | Port Control | 8080 | — | — | deferred | — | — |
| 3 | GatewayKey Control | 尚未设置（密码） | — | — | deferred | — | — |
| 4 | GatewayRoute Control | 未选择（下拉） | — | — | deferred | — | — |
| 5 | StartGateway | 启动服务（稿 Disabled） | — | — | deferred | — | — |
| 6 | GatewayLogs | 查看日志 | — | — | deferred | — | — |
| 7 | ChatRoute | Chat Completions / Responses | — | — | deferred | — | — |
| 8 | NativeRoute | Anthropic / Gemini | — | — | deferred | — | — |

---

## 附录：各区通用约定、前提与事实

### A1-shell-workbench.md 通用约定与前提
> 约定：可点名称 `AX:"…"` = `.Label()` 原文（会替换可见文字），`可见:「…」` = 屏幕文字；菜单项（m.Item）可见文字即名称。代码文件均在 `apps/hub/desktop/`。session 行 AX 名为 `「标题 · 状态」`（`sessionLabel`，状态如 idle/running/succeeded，按实际 `hub.Session.Status`）。
> 全局前提：工作台 header 的 tab 条（WorkspaceTabs）只在已打开一个 Git worktree（`p.workspaces.scope.RepositoryID != ""` 且 `p.pane==""`）时出现；否则 header 是标题行。右栏需要已选会话 + `Service.WorkspaceViews`。

### A2-composer-chat.md 通用约定与前提

约定：可点名称写 `AX:"<Label 原文>"`，与可见文案不同时加 `可见:「…」`。目录前缀 `apps/hub/desktop/` 省略。多数 AX 名为英文（`.Label()` 覆盖可见文字），带 `<id>` 的名称含运行时 row/turn ID，只能前缀匹配。

### 对话页 47–57 通用说明

- 全部页面均已在新稿中画出；原生实现均存在，下面逐项核对。所有页面的 Sidebar / Composer 控件 → 见 S1 / S2（每页一行 n/a）。
- 消息级控件的 AX 名带 rowID/turnID，需前缀匹配：复制 `AX:"Copy message <rowID>"`；更多 `AX:"Message actions <rowID>"`；过程摘要 `AX:"Toggle execution process <id>"`（可见文字为「已完成」/「已停止」/「正在工作…」，Label 替换可见文字）。
- 「重新生成」仅出现在会话最新一条已完成回复（workspaceLastReply：会话 Succeeded、无更多后续记录），且在任务运行中 / 带附件或技能的轮次禁用；更早回复只有 复制 + 更多。
- 自动化可用的确定性回复：mock-openai 返回固定文本（含 ```chart / ```table / ```html 围栏、tool_call）即可，不必 real-model。
- 「查看改动」出现条件（workspaceTurnChangesOffered）：设置 › 数据与存储 › 改动保存点 已开启（Service.Changes.Recording()，对下一轮即时生效，无需重启）且该轮未被标记为「本轮未记录改动保存点」；Git 开关只影响改动范围（Git 已跟踪与未忽略文件 vs 工作区文件），不是显示前提。
- WorkspaceTabs 条仅在工作区范围为已导入仓库时渲染（workspace_shell_desktop.go: workspaces.scope.RepositoryID != "" && pane == ""）：依赖 git-repo + 侧栏已选中该仓库/工作树；普通项目文件夹会话无此条。

### B 部分：模型与连接（23 / 24 / 25 / 26 / 42 / 43 / 45）

### 全局事实（供核心流程 C1 / C2 使用）
- 代码里连接向导不是浮层 Dialog，而是整页 sheet（workspace_settings_desktop.go:buildWorkspaceSettings，pane=="connections" && mode!="" 时），三态 mode：""=管理页，"sources"=选择供应商，"form"=配置/自定义/编辑表单。42/43 是管理页上的 Kit 弹窗（2026-11-16，workspace_connections_model_dialog_desktop.go）。
- AX 名规则：Label 会替换可见文案。下表「可点名称」写作 AX:"…" + 可见:「…」。多数按钮 AX 名是英文。
- **API Key 存储**：不进系统钥匙串。明文 JSON（api_keys + headers）存在应用私有 SQLite 的 `hub_connection_credentials` 表（sqlite/connections.go，文件 0600，不加密；注释明说）。元数据在 `hub_connections`。UI 只显示 hint（末 4 位等，「…xxxx」）。keychain 仅用于 MCP OAuth（bootstrap MCPVault），与连接无关。
- **「测试连接」**：product.ConnectionsService.TestConnection（connection_catalog.go）。对每个密钥各发一次真实网络 `GET <CatalogURL>`（默认由 endpoint 推导：`.../chat/completions|completions|responses|messages` 换成 `.../models`；Gemini 保留 `.../models` 前缀），超时 15s/key，10s 拨号；不发 /chat/completions，不验证生成。Auth 头：openai 系 `Authorization: Bearer`，anthropic `X-Api-Key`+`Anthropic-Version`，gemini `X-Goog-Api-Key`。无密钥则无凭据探测一次。404/405/501 → 「此连接未提供可用的模型目录。可填写同源目录地址，或继续手填准确模型 ID。」；结果行：「测试通过：N 个密钥均可访问模型目录」/「部分密钥可用…」/「测试失败：所有密钥都无法访问模型目录」，附 `<key名> <N> ms`、「目录访问测试通过；生成与 Agent 兼容性尚未验证。」。仅当草稿等于已保存连接（编辑态且未改密钥/头）时结果才落库（LastTest，页面显示「上次测试：…」）。
- **「获取模型」** = FetchModels（同一 GET，最多 8 页、1MiB、2048 项）。结果出现在 sheet 内目录列表，每项「加入」按钮；**目录候选不会自动启用**（Enabled=false），加入后须勾「Enable model <id>」复选框。手填「添加」则 Enabled=true。
- **模型何时出现在输入框模型选择器**：HubService.AvailableTargets = 启动参数 Targets + ConnectionsService.Targets()（连接 Enabled **且** 模型 Enabled）+ LocalEnginesService.Targets()（已启用且已注册的本机 CLI）。UI 在 observeConnections 里刷新 p.targets。保存连接成功 / 管理页开关 / 启用连接后立即生效，无需重启（本机 CLI 若已注册过另一份配置则「重启后生效」）。
- 保存：新建 = Connections.Create（带 request id 的幂等创建）；编辑 = Connections.Save（revision 乐观并发）；模型开关 = saveConnectionModelEnabled → Connections.Save；启用/禁用 = SetEnabled；删除 = Delete。新建连接默认 Enabled=true（「启用此连接」复选框默认勾）。
- 自定义/本地/编辑表单有「认证方式」（AX "Connection auth"）：「无需认证」=Auth="none"（隐藏密钥区；本地服务默认此项）；「API Key」时无密钥仍自动 Auth="none"（connectionDraftSnapshot），因此自定义服务也可不填 Key。官方预设不提供该选择。http 明文端点允许任意主机（产品决定 2026-11-07）。端点路径不能以 `/` 结尾。
- **C1 精确步骤（OpenAI 兼容 mock，依赖 mock-openai 需提供 GET /v1/models 与 POST /v1/chat/completions）**：设置 → 「模型与连接」→ 「添加连接」(AX "添加连接") → 选「本地服务」(AX "Add Local connection"，预置名「本地模型服务」、协议 OpenAI Chat Completions、Auth 无) 或「自定义连接」(AX "Add Custom connection"，默认协议 OpenAI Responses，需改为「OpenAI Chat Completions」) → 填「连接名称」/「完整请求地址」如 http://127.0.0.1:PORT/v1/chat/completions（目录地址自动变 /v1/models）→ Key 可留空 → 点「测试连接」(AX "Test connection catalog access") 期望「测试通过：1 个密钥均可访问模型目录」→ 点「获取模型」(AX "Fetch connection models") → 对目标模型点「加入」(AX "Add catalog model <id>") 并勾 AX "Enable model <id>"（或在「输入模型 ID」框填 id 后点「添加」，默认启用）→ 「保存连接」(AX "Save connection") → 回管理页，详情区「已启用 1 / 1」 → 回工作台，输入框模型选择器出现 `<模型名> · <连接名>`（引擎 alva）→ 选择并发消息。
- **C2 精确步骤（依赖 codex-login，~/.codex 存在）**：设置 → 「模型与连接」→ 左栏「检测到本机 CLI」（进入页面自动检测一次；刷新图标 AX "Detect local CLIs"）→ Codex 行点「使用本机账号」(AX "Use local Codex account") → 管理区被确认卡替换，标题「使用本机 Codex 账号？」+ 可执行文件路径 + 披露 → 点「使用本机账号」(AX "Confirm local engine"；Candidate 不可用则置灰) → 行出现徽标「已启用」（或「重启后生效」/「无法启用」）→ 输入框模型选择器出现名为 Codex 的路由（ModelID engine-default）。本机登录目录不存在时行内显示「未找到 Codex 的本机登录目录，请先在终端登录 Codex。」且无按钮。

### C-settings.md 通用约定与前提

约定：可点名称写 `AX:"<Label 原文>"`，与可见文案不同时附 `可见:「中文」`；m.Item 菜单项的可见文案即名称。设置页各子页（31–38）顶部的 SettingsNav 8 项 + 「返回工作台」与 S3 完全相同，下文各页表格不再重复，只在 S3 一处列出。

通用事实（影响所有设置测试）：
- 设置是整页 pane（`workspace_settings_desktop.go:buildWorkspaceSettings`），分类走 `openWorkspaceSettingsCategory`；进入设置前的 pane 记入 `workspaceReturn`，「返回工作台」回到进入前的位置。
- 「插件与工具」及其子页写的是应用设置（`product.SettingsService`），默认「下一轮对话生效」，不需重启。
- 切到「数据与存储」会自动 `detectWorkspaceGit(false)` + `measureStorage(false)`。

---

## 2026-11-16 · f12 项目文件（59–59d）

实现已接入（未提交），产品/无窗口测试与真实窗口验收分别记录。

| 页 | 控件/状态 | 实现与行为 | 自动验证 | 真实窗口 |
|---|---|---|---|---|
| 59 | 项目行/刷新/目录树 | ListWorkspaceDirectory只列一层；Outline虚拟化；每层5000名、每次显示200；跳过目录/保护/链接说明；方向键/同层首字母/回车；刷新保留选择或回退父目录 | TestWorkspaceFilesTreeLazyKeyboardRefreshAndReadOnlyMenu、MoreUsesCachedSortedLevel、CanceledListingCannotReplaceReopenedTree | 待验收 |
| 59b | 名称搜索/清空/结果/回车 | 150ms防抖，首次建立4096节点元数据索引，缓存内名称优先；名称/路径命中高亮；输入回车第一项，结果回车当前项；Esc恢复原树 | TestWorkspaceFilesSearchOpensFirstNameMatchAndEscRestoresTree、TestWorkspaceResourcesSameNamedFilesKeepDistinctRowsAndExactReads | 待验收 |
| 59c | 文件头/只读/查找/更多/代码/继续读取 | 路径/大小/只读；等宽高亮+行号+不折行；64KiB追加至1MiB；切标签保留已读前缀与滚动；文件变动拒拼接并明确重新读取 | TestWorkspaceResourceCodeFilesUseCodeFaceAndSayWhenPartial、TestWorkspaceResourcesActualFilesTabsSwitchCloseAndRestore、TestWorkspaceFilesPreviewChangeRequiresExplicitReread | 待验收 |
| 59d | 首次列出/展开中/空层/层失败/搜索空/二进制/预览上限/读取失败（8态） | Loader/EmptyState/TreeRow状态与中文原因；二进制明确查看前不读已知类型正文；到达上限不提供继续读取 | TestWorkspaceFilesStatesAndBoundedMoreRows（8态×明暗）、TestWorkspaceResourceChineseRangesStayTextAndBinaryShowsCard | 待验收 |
| 59/59b | 右键只读菜单 | 复制路径、复制相对路径、在Finder中显示；不编辑、不打开文件、不运行Agent | TreeLazyKeyboardRefreshAndReadOnlyMenu（注入reveal回执）；产品路径/guard/符号链接回归 | 待验收 |
| 全部 | 多标签/关闭/收起 | 图标与尾部省略/完整tooltip；观察取消不Stop，迟到读取不覆盖重开树 | TestWorkspaceFilesTabTitleRemainsWholeAfterManyTabs、CanceledListingCannotReplaceReopenedTree及既有资源ABA测试 | 待验收 |

f12 验证回执：完整Hub desktop race在本地10m上限内通过（416.117s）；干净源码副本278项架构检查通过。原工作区6m全仓命令因桌面超时和旧工作树污染非绿，未修改CI或清理工作树。上述「真实窗口」列保持待验收；26张无窗口明暗截图不能替代实机操作。
