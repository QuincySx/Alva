# Alva 使用与验证

所有命令从仓库根目录执行。项目分层与入口见 [README](../README.md)，实际验收状态见 [MIGRATION](../MIGRATION.md)。

## 工具调用格式与脚本

原生 Alva 运行器按启动参数启用。直接 CLI 使用 `--live`，Hub CLI、Hub Server 和 Hub Desktop 也接受相同的 `--tool-format` 与 `--ptc` 参数。它们只配置 Alva 的模型与工作区工具。herdr-core 托管的第三方 CLI、Codex 自身订阅、子 Agent 和整机 WASM 模式保留各自的工具边界。

| 参数 | 模型看到什么 | 调用条件 |
|---|---|---|
| `--tool-format native`（默认） | 原生工具定义 | 由当前 Provider 解码 |
| `--tool-format dsml` | 保留原生定义 | 兼容 DeepSeek V4 DSML 和 V3/R1 的完整特殊标记块。已有原生调用时不追加文本调用 |
| `--tool-format hermes` | 系统消息提供工具说明，历史按工具调用和结果配对投影，不发原生工具数组 | 识别完整的 Hermes JSON 调用块，也接受 DSML |
| `--ptc` | 工作区新增 `run_script`，可与上面任一格式组合 | 脚本按当前权限策略审批，内部读取逐次检查工具范围、参数和路径 |

模型端只有整条答案符合标记语法、正常结束且工具已声明时，才会转成标准调用。正文示例、代码围栏、推理内容、重复的相同调用块、截断标记和未知工具不会触发文本恢复。候选最多 128 KiB、4096 个文本片段、16 个调用。标记启用后，单独展示一条可执行的完整调用示例时应使用 Markdown 代码围栏。

```sh
# 已配置可用的 Chat Completions 地址、模型和私有密钥文件
alva --live --provider openai_chat --endpoint "$ENDPOINT" --model "$MODEL" \
  --api-key-file "$KEY_FILE" --workspace "$PWD" --repl --ptc --tool-format dsml
```

可以要求 Alva 用一次脚本搜索当前项目并汇总匹配。脚本在全新 QuickJS WASM 实例里执行，使用同步 JavaScript。以下是 `run_script` 的 `script` 字段示例。

```js
const report = callTool("search_files", {path: ".", query: "TODO"})
const entries = callTool("list_directory", {path: "."}).entries
print({entries: entries.length, matches: report.matches.length, truncated: report.truncated})
```

当前工作区委托 `read`、`list_directory` 和 `search_files`。读取返回文本，分页说明不计入正文。大文件需要显式指定 `limit` 或 `max_lines`。脚本可以打印结果或使用末尾表达式，内部工具原文不会自动回填到下一次模型请求。脚本输出本身会交给模型，应在批准前检查。拒绝脚本或没有可用审批通道时，不会自动授权。

每次最多 32 次工具请求，64 MiB 线性内存，执行时限 10 秒，输出上限 256 行、64 KiB，最终表达式最多 32 KiB。没有直接文件、网络、Shell、写入、递归运行脚本或任意插件调用能力。取消会传播到同步调用。脚本不支持异步任务。

## Worktree 会话

开发项目使用显式配置并批准的 Git，不扫描电脑上的仓库或自动查找 Git。启动时在原有参数上加 `--git-executable /absolute/approved/git --git-host-approved`；未配置时，开发仓库服务不装配，普通聊天和文件夹会话照常使用。该批准不授权隔离、采纳、删除工作树或模型执行。

在侧栏「开发项目」选择「导入 Git 仓库」，在共享 Dialog 填入仓库绝对路径并明确点击「导入」；失败保留路径以便修正或重试。展开仓库只列其真实 Worktree。选择 Worktree 恢复它上次选中的会话，侧栏不展开 Session 第三级。普通目录项目仍在「项目」下列出会话，非项目聊天仍走普通新任务。

标题栏加号创建独立草稿，不建立产品会话或启动模型。正文、文件引用、所选模型、计划和权限按 Tab 分别保存；明确 Send 才原子绑定 Tab/草稿/会话并进入原准入流程。之后设置、读取或提交失败保留该身份和未发内容，重试不新建另一个会话。

Tab 的关闭按钮只归档视图；同一行下拉可搜索并恢复。运行中和待审批会话不会因切换或归档而停止；全局搜索仍能找到归档会话，并回到其原 Worktree/Tab。普通目录、最近和置顶导航不重复展示开发 Tab 的会话。真正删除会话时保留内部绑定但不再提供恢复入口；其他 Tab 仍可使用。全部 Tab 共用当前页面，只为选中项观察内容，不为每个 Tab 常驻独立窗口、正文或轮询器。

## 可选项目规范兼容插件

`extension/compatibility` 默认不安装。它把外部文档归一为现有 Plugin 的提示贡献、渐进 Skill 工具和子代理模板；SDK 内核、授权、默认工具与执行模型不变。配置限定在明确 workspace 内，不读取 HOME、workspace 之外的祖先或其他产品配置。

先在项目内准备 `.alva/compatibility.json`，只选择需要的来源。仅开启 AGENTS.md 的最小配置：

```json
{"version":1,"rules":["agents"]}
```

完整选择示例（所选 Skill/Agent 目录须已存在；删去不需要的项）：

```json
{
  "version": 1,
  "scope": "src",
  "rules": ["agents", "claude", "gemini"],
  "skills": [
    {"path": ".agents/skills", "format": "agent-skills"},
    {"path": ".alva/skills", "format": "alva"}
  ],
  "agents": [".claude/agents"]
}
```

`scope` 默认为 `.`，必须是项目内已有目录。本轮仅加载 workspace → scope 祖先链上的 AGENTS.md / CLAUDE.md / GEMINI.md；越近的目录优先，同目录按 rules 数组后项优先。缺失规则文件跳过，其他读取失败明确报错。不会把其他子目录规则混进上下文，也不会随着模型访问其他路径自动加载规则。

| 格式 | 当前支持 | 边界 |
|---|---|---|
| [Agent Skills](https://agentskills.io/specification) | name/description/license/compatibility、字符串 metadata、空格分隔 allowed-tools；SKILL.md 正文与资源逐级读取 | 声明不授权；不执行 scripts，不接受厂商执行扩展字段 |
| Alva Skill | 原有数组 allowed-tools、invocation auto/explicit | 显式选择 `format: alva`；不改变原生解析规则 |
| [AGENTS.md](https://agents.md/) | 指定 scope 的祖先 Markdown 与近层优先 | 不自动扫描全仓库、HOME 或选定 workspace 之外的父目录 |
| [CLAUDE.md](https://code.claude.com/docs/en/memory) / [GEMINI.md](https://geminicli.com/docs/cli/gemini-md/) | 相同指定范围内的 Markdown 正文 | @import/include 原样保留，不展开；条件 frontmatter 报错；不宣称完整厂商规则/设置兼容 |
| [Claude Agent Markdown](https://code.claude.com/docs/en/sub-agents) | name/description、逗号分隔精确 tools、`model: inherit` 或省略、正文模板 | Read/Write/Edit/Grep 对应现有文件工具；省略 tools 表示无宿主工具。其他名称须有实际父能力/binder；不模拟 Glob/Bash；Hook、permissionMode、其他 model 等字段报错 |

文件限定 UTF-8 regular，拒绝 symlink/逃逸；配置32KiB、单规则64KiB、规则提示总256KiB；最多1024 Skills/规范化文档32MiB、64 Agent 模板/单 prompt16KiB，来源回执1MiB。Skill 声明不增加权限；子代理仍需独立 spawn/写入审批，不能读取父/兄弟会话。

去重按 **类型 + name**，路径是来源信息，正文哈希不是身份。同路径/同格式的重复配置只加载一次；原生数组格式与标准字符串格式先归一化。相同 Skill 的完整元数据、调用方式、工具名集合及正文一致，并且资源路径/媒体类型/字节 SHA 都相同，才只注册一个目录项和一个 Tool；Agent 模板同名且归一化定义一致时合并。元数据、正文或资源有差异时明确报告冲突的双方来源，由配置选择保留哪个，不自动覆盖或合并工具权限。不同 name 即使正文一样仍分别保留。

等价 Skill 副本选择已装配的 native 仓库作为主来源，其余按显式来源顺序取首项。发生同名时宿主才读取资源做有界校验（每个合并阶段总64MiB），不执行脚本、不把这些字节自动送模型。本轮资源按主来源当前数据读取，下一轮重查副本一致性。规则文件按目录作用域/来源加载，跨目录相同文字保留原有覆盖顺序，不做正文哈希全局去重。

CLI 冷检查仅输出来源路径、指令指纹和目录，不创建 Agent、连接 Provider 或执行脚本：

```sh
go run -mod=readonly ./cmd/alva --workspace /absolute/project --inspect-compat .alva/compatibility.json
go run -mod=readonly ./cmd/alva --demo --workspace /absolute/project --compat-config .alva/compatibility.json --prompt '你好'
```

live 在原有参数上加 `--compat-config`。不传该参数即关闭；新 REPL turn 重新读取。包含 Agent 定义时 CLI 另需 `--data-dir`，以便创建实际独立持久子会话。整个 CLI 在 WASIp1 guest 执行的 `--sandbox wasm` 暂不支持此宿主文件插件，组合会报错；可移植 SDK 本身不受影响。

Hub Desktop 的 Skills 面板可填写同一项目相对 JSON 路径，点击 **Apply compatibility next turn**；清空后点击即可关闭。Agent 定义另需 Session settings 的 native SubAgent opt-in。受管 `.alva/skills` 与兼容 Skill 合为一个工具；同名副本按上述规则去重。目录所选格式必须匹配文档，兼容插件不会自动改写文件或改变原生解析器的格式。

认证 HTTP：`PUT /v1/sessions/SESSION/settings/compatibility`，正文 `{"file":".alva/compatibility.json"}`；`{"file":""}` 关闭。只能是已保存 workspace 内的相对文件，不接受绝对宿主路径。保存/启用均不运行 Agent，running/waiting 时拒绝修改，其他插件批准不受影响。

规则、Skill 文档和 Agent 模板本轮冻结，指纹绑定所选配置、规则/模板字节及规范化 Skill Document；按需资源仍作为当前数据读取，不纳入指令指纹，也不执行。CLI/Hub durable 等待恢复须匹配同一指纹，变更指令会在模型/外部插件执行前拒绝继续。此时恢复原指令，或审阅并放弃旧等待后开始新任务；不会自动重放。

程序接入使用 `compatibility.Open/OpenFile`，将 `snapshot.Plugin(sessionID, references, optionalNativeSkillRepository)` 交给现有 Builder；需要模板时把 `snapshot.Templates()` 传给现有 `subagent.Config.Templates`。宿主在 Agent 和真实子任务 join 后负责 `snapshot.Close`，无需新的内核接口。

## 运行

使用仓库固定的 Go 工具链；本目录的 `.tool-versions` 固定本地工具版本。go.mod 位于仓库根目录，module path 为 `github.com/QuincySx/Alva`；以下命令直接在仓库根目录执行。

```sh
go run -mod=readonly ./cmd/alva --demo --prompt '你好，Alva'
tools/qa/check.sh
```

CLI demo 使用本地确定性模型与 echo 工具。桌面开发默认使用 MyGo 无窗口检查。需要隔离窗口 demo 时按[测试流程](../tools/qa/AGENTS.md)选择 Hub 或 direct。
桌面启动不发送请求；明确发送才执行，Enter 发送、Shift+Enter 换行（输入法组字中的 Enter 只选候选），Stop 等待运行方确认。Hub 工作台还支持下文说明的 ⌘/Ctrl+Enter 发送。
向上翻看旧消息时，聊天区保留阅读位置。点击聊天区底部中央的「↓ 跳到最新消息」即可回到末尾，继续跟随新消息。

live 必须显式指定完整 endpoint 和 model，不发现环境变量或旧配置。
可选 `--api-key-stdin` 从标准输入读取密钥，不能把密钥放进命令参数。

```sh
go run -mod=readonly ./cmd/alva --live --endpoint https://example.invalid/v1/chat/completions --model MODEL --api-key-stdin --prompt '你好'
go run -mod=readonly -tags desktop ./cmd/alva-desktop --live --endpoint https://example.invalid/v1/chat/completions --model MODEL --api-key-stdin
go run -mod=readonly -tags desktop ./cmd/alva-hub-desktop --data-dir /absolute/private/alva-go --live --provider-kind openai_responses --endpoint https://example.invalid/v1/responses --model MODEL --api-key-stdin
```

原生 CLI 默认每次任务最多执行 64 轮。长任务可传 `--run-timeout 30m` 以实际经过时间限制本次执行，子任务继续使用各自的轮数配额。

示例地址是占位符，需替换为自己的服务；提供密钥后以 EOF 结束输入。live 会产生实际服务费用。
HTTPS 或 loopback HTTP 可用，不跟随重定向。Hub 的 `--provider-kind` 支持
`openai_chat`、`openai_responses`、`anthropic`、`gemini`，endpoint 为对应完整操作地址。
原生 `alva --live` 的单次请求和 `--repl` 默认使用[编程配方](../harness/coding/coding.go)。只有显式传入 `--workspace PATH` 才启用 `read`、`write`、`list_directory` 和 `search_files`。文件路径相对工作区，`write` 用 `edits` 做局部修改，用 `content` 新建或整写文件。默认非交互写入没有审批时会被拒绝。指定工作区不会授予 Shell 或网络工具。
[`examples/prompts/coding.md`](../examples/prompts/coding.md) 是供 `developer bench --system-prompt-file` 显式选用的评测样例。普通 CLI 不读取该文件。
Hub 有真实审批 broker，项目文件写入与未知外部工具走 HITL。
MCP 仅接受本会话保存并独立确认启用的配置，调用时才启动选中服务；不继承现有全局配置或凭据。
MCP/AEP gateway绑定实际Tool、call与native会话；外部执行owner关闭时取消并等待审批/工具回调、事实写入和真实进程清理。Hub将MCP同样纳入attempt资源重试，清理未完成不释放会话存储。

直接 `alva-desktop` 不链接 EngineRuntime。无数据目录时保留独立内存演示；显式 `--data-dir /absolute/new-direct` 启用耐久 direct 会话列表、文件引用、逐调用审批和 typed Inspector。`--session ID` 只选现有会话，`--workspace PATH` 只绑定新会话项目；恢复保留原 workspace/route 指纹，四 provider 共用 canonical factory。选择、冷历史与 Inspector 都不自动执行。
`alva-hub-desktop` 是独立的耐久多引擎产品入口，有首页、会话/branch、附件、设置、
Skills 与只读 Inspector；未完成项仍见迁移矩阵，不以基础控件可用宣称 Hub V1 完成。

同源 headless 入口是 `alva-hub-server`，不嵌入旧 React 页面：

```sh
go run -mod=readonly ./cmd/alva-hub-server --new-token
go run -mod=readonly ./cmd/alva-hub-server --demo --data-dir /absolute/private/alva-go-server --secrets-stdin
```

第二条从 stdin pipe/显式重定向文件读取 `{"token":"第一条生成的token"}` 后 EOF；不支持不可取消的交互终端。
live 可在同一对象给可选 `api_key`，
并显式指定 `--live --provider-kind ... --endpoint ... --model ...`。token 不放参数、URL或启动输出。
默认只监听 `127.0.0.1` 的随机端口，输出实际地址；请求必须有 `Authorization: Bearer TOKEN`，
Host 与 Origin 必须是该精确本地地址。不接受公网/wildcard/DNS bind、跨站或query token。
API 路由与限制见 [server/AGENTS.md](../apps/hub/server/AGENTS.md)；SSE 使用 authenticated fetch，
按 committed Sequence/Last-Event-ID 续读。观察断线不会取消已认领Turn。

只读 Devtools MCP 可以连接上述已运行的 Hub HTTP，复用实际产品归属校验：

```sh
go run -mod=readonly ./cmd/alva-devtools-mcp --hub http://127.0.0.1:PORT --token-fd 3 3</absolute/private/hub-token
```

`hub-token` 为单独、显式提供的原始 bearer 文件（不是 server 的 secrets JSON）；token 不进 argv、URL、环境或 MCP stdout。
stdin/stdout 专用于 MCP stdio。`hub_inspect` 只读会话小索引、历史小页、typed child Inspector 和显式正文范围，
不暴露设置/凭据、不恢复 Agent、不提供执行/写入动作。启动和断线都不重放会话。
详见 [Devtools 约束](../apps/hub/devtools/AGENTS.md)。

两个自绘桌面也可显式启用独立 UI 调试服务，默认关闭、默认只读：

```sh
go run -mod=readonly -tags desktop,smoke ./cmd/alva-hub-desktop --demo --debug-listen 127.0.0.1:0 --startup-secrets-stdin </absolute/private/startup-secrets.json
go run -mod=readonly ./cmd/alva-devtools-mcp --ui http://127.0.0.1:PORT --token-file /absolute/private/ui-token
```

startup JSON 为 `{"debug_token":"独立256-bit随机token"}`，live 可另带 `api_key`；与 raw `--api-key-stdin` 互斥。
可用已有 `alva-hub-server --new-token` 显式生成随机token，再分别保存上述JSON和仅含原始token的文件。
文件由使用者显式提供；`--token-file` 要求已有、当前owner私有、非symlink/hardlink的regular文件并只读打开，适用于Windows。
MCP提供日志/动态level读取、实际视图状态/revision、产品语义树和注册窗口PNG；不导出框架内部layout，也不截取全屏。
如需UI action，桌面增加 `--debug-controls`，MCP增加 `--ui-controls`；Send还需桌面独立 `--debug-execution`，仍走实际产品审批/计费。
action必须带当前revision和唯一operation ID；原ID重试只返回原结果。凭据编辑页拒绝截图，诊断shutdown不停止Agent。
Hub快照提供`current_route_key`与有界`available_routes`；`select_route`的参数为`{"route_key":"快照给出的64位SHA256键"}`，仅选择当前可用路由，沿模型菜单同一个handler执行，受controls门控。该键独立于持久route JSON，不暴露账号来源或连接端点。`set_draft`和`send`沿可见工作台路径处理首页首次创建、附件和业务约束；Send仍需execution门控。快照只提供草稿字节数/SHA，不返回草稿正文。
详见 [UI diagnostics](../apps/debug/AGENTS.md) 和 [命令约束](../cmd/alva-devtools-mcp/AGENTS.md)。

direct/Hub Inspector均有当前页LLM/Tools/Middleware分类和显式JSONL导出；导出包含选中native snapshot的所有record种类，UI搜索/分类不代表导出选择。Hub可额外包含验证过的typed children，文件和媒体保留引用。原生写自己的私有exports目录且不覆盖旧文件；认证HTTP `/v1/sessions/ID/inspector-bundle?branch=BRANCH` 只下载bytes，不写宿主路径。8MiB/2048 records/32 sessions/8hop任一超限或hash错误均明确失败，不返回半份成功。

Hub 原生面板或认证 HTTP `/v1/gateway` 还可显式启动/停止内嵌模型 API；启用需单独确认模型费用，
只使用本进程已配置的 live route。状态读取不泄露 bearer；每次启动返回新 token，停止会等待实际请求取消/收尾。
原生多窗口共享同一个执行owner及同一逻辑会话的已提交草稿；各自保留光标、视图和未保存编辑，CAS冲突保留本窗内容。关闭旁观窗口不等于Stop。
可选工具设置已接 Shell/Web/Planning/Notebook/Interaction/Utility 的真实装配，编辑与独立权限确认只影响下一 Turn。
媒体可显式生成≤60秒 mono16kHz PCM WAV，原生 Play/Pause/seek 控制本地音频；上传/索引不自动播放或投递模型。

独立模型 Gateway 与 Hub/Agent runtime 分离，共享同一个provider传输与codec：

```sh
go run -mod=readonly ./cmd/alva-gateway --new-token
go run -mod=readonly ./cmd/alva-gateway --secrets-stdin
```

第二条通过pipe或显式重定向文件读以下JSON并以EOF结束；示例地址是占位符，key只在内存：

```json
{"token":"生成的token","routes":{"local-alias":{"kind":"anthropic","endpoint":"https://example.invalid/v1/messages","model":"actual-model","api_key":"YOUR_KEY","max_output_tokens":4096}}}
```

默认只监听随机numeric loopback端口；请求带Bearer。`GET /v1/models`只列配置alias，不调用模型。
`POST /v1/chat/completions`、`/v1/responses`、`/v1/messages`及Gemini
`/v1beta/models/local-alias:generateContent`/`:streamGenerateContent?alt=sse`可显式调用该route。
Gateway不是会话上传入口，不自动执行工具、解析host文件、抓取媒体URL或恢复历史。
支持≤16个route/8并发，body及总流各≤8MiB，不重试付费请求；细节见[Gateway约束](../apps/gateway/AGENTS.md)。
签名/加密续传不能保真时跨协议明确失败，原生同协议保留；媒体转换需要本地resolver时明确失败而不偷偷下载。

媒体工具需在会话设置显式启用；上传仍只进入小引用。PNG/JPEG/GIF可生成有损JPEG，
视频/WebP需独立批准的显式ffmpeg/ffprobe配置。选图另外要求operator对当前live route指定
`--image-capable`；未知支持不猜。只选中派生图进入一个请求副本，原件与后续历史不自动重放。
处理/真实帧时间/哈希/损失与准备、调用意图、响应观察分别记录，不把它们当作理解或网络接受证明。

## 构建和验证

```sh
tools/qa/check.sh full
CGO_ENABLED=0 go build -mod=readonly -o build/alva ./cmd/alva
CGO_ENABLED=0 go build -mod=readonly -o build/alva-gateway ./cmd/alva-gateway
CGO_ENABLED=0 go build -mod=readonly -o build/alva-hub-server ./cmd/alva-hub-server
CGO_ENABLED=0 go build -mod=readonly -o build/alva-devtools-mcp ./cmd/alva-devtools-mcp
CGO_ENABLED=0 go build -mod=readonly -o build/alva-hub ./cmd/alva-hub
CGO_ENABLED=0 go build -mod=readonly -tags desktop -o build/alva-desktop ./cmd/alva-desktop
CGO_ENABLED=0 go build -mod=readonly -tags desktop -o build/alva-hub-desktop ./cmd/alva-hub-desktop
```

普通测试不启动窗口；带 `desktop` 的测试使用 MyGo Tester，不调用真实模型。
SDK 同时执行跨目标编译；WASIp1 worker已有真实fresh-host执行回归，完整平台分发仍在迁移。

MyGo v0.9.1 的 [`ui.NewTester`](https://mygo.egoist.dev/docs/ui/testing) 在内存中渲染真实控件，可操作 Click/Press/Move/Release/Key/Type/Scroll、切换尺寸和明暗主题，并读取 Image/Frame；不需要启动 Alva 窗口。优先用这一入口测试布局、浮层位置、焦点、审批、发送/停止和 SQLite 重开；测试中的本地 HTTP/helper 不代表真实账户通过。`Advance` 推进 UI 动画时钟，不代替等待实际数据库/子进程收尾。按名称 `Click` 会拒绝被裁出滚动视口（尺寸为0）、被遮挡或命中的不是该元素自身控件的目标；测试先把目标滚入可见区，或对确认可见的包装元素用 `ClickAt` 点其中心。

```sh
tools/qa/check.sh ui
tools/qa/check.sh test ./apps/hub/desktop/...
```

桌面端按功能包做局部回归。图表、表格和 Mermaid 渲染分别在 `internal/blocks/{charts,tables,diagrams}`，知识库、协作工件和声明式面板分别在 `internal/panels/{knowledge,artifacts,declarative}`，模型分组与悬停切换在 `internal/modelmenu`。这些包的测试可以独立编译。修改工作台装配、插件注册、跨面板交互或共享样式后，再运行上面的整套桌面回归，覆盖宿主和所有子包。

```sh
# 只检查图表
tools/qa/check.sh test ./apps/hub/desktop/internal/blocks/charts
# 检查所有面板的内部逻辑
tools/qa/check.sh test ./apps/hub/desktop/internal/panels/...
# 只检查模型目录分组，无需桌面构建标签
go test -mod=readonly ./apps/hub/desktop/internal/modelmenu
```

需要检查安装后的真实窗口时，`desktop e2e` 构建才导入 MyGo 官方 `plugins/automation`；额外显式设置 `MYGO_AUTOMATION` 为私有目录内的 Unix socket 路径，未设置则不监听。插件使用官方 JSONL 的 windows/tree/act/input/menu/capture/idle，可检查实际元素树与画面；它仍连接真实运行窗口，不能算无窗口验收。普通 `desktop` 发布构建不包含插件。此类专项探针使用本轮自建的临时程序和独立测试数据，结束后回收。日常实机交付使用固定的 Alva Debug。框架 Inspector 的窗口树/盒模型/性能面板见[官方说明](https://mygo.egoist.dev/docs/ui/inspector)，与无窗口测试及产品 Inspector 各有不同职责。

```sh
CGO_ENABLED=0 GOOS=js GOARCH=wasm go build -mod=readonly ./sdk/... ./integration/llm/codec
CGO_ENABLED=0 GOOS=wasip1 GOARCH=wasm go build -mod=readonly ./sdk/... ./integration/llm/codec
CGO_ENABLED=0 GOOS=wasip1 GOARCH=wasm go build -mod=readonly -o build/alva-worker.wasm ./cmd/alva-worker-wasm
```

脚本能力使用固定QuickJS-NG v0.17.0 core WASM，936,180字节（约0.89MiB），每次调用独立实例，由Go宿主执行。
普通CLI构建直接嵌入固定资产，无需C/Node工具链；只有维护者重建引擎时需要WASI SDK。

WASM CLI 可显式开启指令预算和独立脚本能力：

```sh
./build/alva --live --endpoint https://example.invalid/v1/chat/completions --model MODEL --api-key-stdin --workspace /absolute/project --sandbox wasm --wasm-module build/alva-worker.wasm --grant /absolute/project=/work --wasm-fuel 1000000000 --wasm-scripts --prompt '检查所选工作区'
```

`--wasm-fuel`使用版本1 Core V2基本块预扣，0表示仅使用deadline/memory/IO限制；host callback等待和动态bulk-memory字节不计为指令。
`--wasm-scripts`默认关闭，每次调用新的QuickJS-NG core WASM实例，不含std/os模块、loader、Node或shell。
Script有编译完成后开始的10秒独立初始化/执行deadline、32MiB跟踪heap和512KiB软C栈；冷编译仍受job总deadline约束，64MiB实例reservation包含在job整体linear-memory预算内，
正数fuel也覆盖脚本引擎指令。Ask/Plan下原有host grant仍只读；脚本不会增加目录或fetch domain授权。
普通脚本错误保留可能的部分写入与输出引用，Agent可以继续；整体fuel耗尽/用户取消停止job。脚本正文与结果不会在启动或重启时重放。
引擎出自固定C源码，可用[显式maintainer构建脚本](../platform/sandbox/host/scriptwasm/build.py)重建；普通Go编译无需C工具链；引擎重建使用显式WASI SDK clang。

依赖首次下载后，可给这些命令设置 `GOPROXY=off GOTOOLCHAIN=local` 验证离线构建。
MyGo 固定 v0.9.1（2026-11-16 由 v0.7.4 升级，见 MIGRATION），Go 工具链固定 1.27.3，checksum 校验保持开启；普通原生程序无需 Node/Bun/npm，显式选择的外部 Agent CLI 自行拥有其运行环境。
当前只在 macOS arm64 环境编译和测试，真实 OS 窗口、其他平台另行验收。

## 数据与生命周期

- SDK 内存 session 保存原始 typed facts；模型请求的大工具文本先投影为引用，按需有界读取。
- 工具返回的图片/音频/视频也先保留完整DTO引用，不因一个插件返回媒体就自动送模型；
  单次显式选图与普通历史投影分开，带真实处理来源。
- CLI 显式 `--data-dir` 使用新的私有 native SQLite；`--session ID` 仅恢复已存在会话，
  `--sessions` / `--history` / `--search` 为冷读取，不启动模型或恢复 Agent。
- Hub 的 product SQLite 与 native typed records/artifacts 分权。相同记录正文只保存一份，
  冷 Inspector 读取小索引/固定高水位分页，需要正文时显式按会话读取。
- `--attach PATH`（可重复）仅存原始字节，20 MiB/文件、40 MiB/最多 8 文件/轮，
  模型只收到来源/处理说明和小引用；不会因上传就自动投递图片/视频/文本。
- SDK 默认 memory backend 和无 data-dir 的 direct desktop 仍易失；direct native 会话显式持久化，持久 memory 仍是独立 opt-in Plugin。
- 无任何旧数据/配置导入、双写、FFI 或兼容格式；旧源码已归档至 `archive/rust-final-2026-10-18` 并退出工作树，用户数据不清理。
- runtime 拥有执行，UI 仅订阅；退订不是 Stop，慢观察者用快照对账，不重放任务。
- 当前聊天视口最多保留 64 条展示行，不等于删除 SDK 事实；耐久记录按需分页/搜索，
  完整产品历史与 Inspector 大规模性能仍持续验收。
- UI、journal 和传输有显式预算，超限报错，不宣称无限上下文。

工具产品设置/问答、worktree HTTP/独立确认丢弃、只读Devtools MCP、内嵌Gateway、LLM缓存审计、
音频、多窗口与WASM fuel/QuickJS已接入实际回归。Hub后台Shell由应用内Sessions跨正常Turn监管，
SDK与product workspace租约持到reap；原生工具pane与认证`/v1/sessions/{id}/shell-jobs`提供冷查、Stop和idle reset。
Worker附件只将本会话metadata/refs入队并固定原branch；停驻分支任务不改道或自动投递原件。
Rust本身未实现的完整LSP/网络embedding/自动LLM memory提取和worktree rebase/证据归档归新增能力，
不将deprecated stub当作迁移实现。Windows DACL/LockFileEx/创建时Job树、只读seekable媒体stdin/handle、WASI读写/atomic NOFOLLOW和CLI file/pipe已补；Windows pinned host shell/交互console/worktree权限证据仍有迁移缺口，Windows原生运行、真实OS窗口/AX/声学与完整原fixture对照仍未验收；
逐项状态见[MIGRATION.md](../MIGRATION.md)。公开面、分形文档和依赖边界包含在architecture测试中。

Hub CLI与direct `alva`分开，复用Hub desktop/server的同一个bootstrap/product权威（不能并发打开同一私有DB）：

```sh
go run -mod=readonly ./cmd/alva-hub --data-dir /absolute/new-go-hub --prompt '你好'
go run -mod=readonly ./cmd/alva-hub --data-dir /absolute/new-go-hub --sessions
go run -mod=readonly ./cmd/alva-hub --data-dir /absolute/new-go-hub --session PRODUCT_ID --repl
```

REPL支持`/session`、`/sessions`、`/engine alva|claude|codex|pi`、`/history [after]`、`/tui`、`/quit`。
外部引擎须显式exe及`--external-host-approved`，默认使用私有CLI配置目录。三个 Hub 入口可另传`--codex-config-dir /absolute/selected-codex-profile`、`--pi-config-dir /absolute/selected-pi-profile`或`--claude-config-dir /absolute/selected-claude-profile`，必须配对应 vendor 的`--*-command`；目录由使用者明确选择，Alva只验证目录并交给CLI，不读取、复制或链接认证文件。此方式复用完整CLI配置，CLI可以自行使用或刷新其账号；不能理解为只共享登录。所选配置目录的canonical路径SHA进入route账号来源，切换目录后旧route不能借新配置执行，旧CLI会话不自动导入。

Codex app-server按用户指定的[Cindy原生环境方式](https://github.com/makecindy/cindy/blob/5f9a219d8d789ac96de779e17c61b8126845f1bd/packages/maker-core/src/agents/codex/env-builder.ts)继承宿主环境，保留HOME、工具链与原生hook所需上下文，再设置独立CODEX_HOME；未明确选择配置时该目录仍由产品管理。补缺的Python/纯文本终端默认值，并合并NO_PROXY的本机地址；不写入mise信任或CLI配置。原生hook和信任检查继续生效。Claude、Pi与显式Codex exec继续使用私有HOME/显式环境。日志与binding均保存在产品私有目录；已知敏感环境值和人类秘密答案分别经过有界脱敏，不将宿主环境清单写入日志。
路径SHA只标识所选目录，不证明目录内当前登录者；Alva不检查目录内部的账号变化。手动切换保留branch/native身份，冷读不执行。
指定 `--codex-command` 后默认 `--codex-transport app-server`，支持实际双向审批、人类问题及同thread恢复。厂商策略显式使用 `--codex-sandbox read-only|workspace-write`（默认workspace-write，网络关闭）和 `--codex-approval-policy on-request|untrusted|never`（默认on-request），与Alva的Ask/Auto/Full不是同义映射。`--codex-transport exec`仅显式使用旧只读transport，不支持typed文件/Skill或回调，也不在协议失败时自动退回。Claude保持既有safe-mode/dontAsk，仅使用fixture验实现，不调用真实账户。

指定 `--pi-command` 后默认 `--pi-transport rpc`；应用只注入固定内容哈希的私有扩展，核对native session及ready后才发送。read/grep/find/ls保持读取，bash/edit/write每次由实际产品审批后执行，`ask_user`支持单个自由文本问答；不把Alva权限profile当Pi沙箱，也不启用全局extension/MCP/Skill发现。`--pi-transport exec`保留明确只读模式，失败不回退。两种模式的CLI完整配置仅由Pi读取。大型图片留在原件/native session，UI事件队列仅保留媒体投影并限制8MiB/64条；完成正文整体脱敏，长安全回复经诚实Delta与Completed保留全文。
桌面问题与审批分开；秘密答案之后的raw日志/流式片段不会保存，完整结果投影先脱敏。CLI默认deny，`--permission ask --repl`按不透明请求handle明确批准；CLI遇native问题会清楚报unsupported并取消/join，回答需桌面。重启/旁观/关闭面板不重放副作用。所选完整CLI配置可能包含MCP、hooks或Shell环境；用户的工具/信任错误如实返回，不自动trust全局配置或继承另一套授权。
stdout只在实际owner成功收尾后输出最终答复；Alva从exact committed native record恢复完整正文，不拿60KiB产品预览冒充完整答案。
process外部adapter当前没有Inspector，journal引用本身不保证UI/CLI可读；其长安全正文优先经持久Delta聚合，不能声称已有与Alva Repository相同的原始记录读取能力。
默认`--permission deny`；`--permission ask --repl`须输入actual request ID逐次批准，没有auto-allow/bypass。
live的API key用独立`--api-key-fd 3`（显式regular/pipe FD3..10），不占REPL stdin、不进argv/environment。

### 顶栏快捷打开与分栏

顶栏「＋」中的「新建 Alva 对话」沿用当前模型路由。选「Codex 对话」等入口可用已启用的引擎打开对话。配置入口在「管理模型与连接…」。打开标签不会向模型发送消息。工作树支持会话归档和恢复。会话中的待审批操作固定在输入区上方，批准只作用于当前请求。

选择「新建本机终端」启动 Shell。「Codex 终端」等入口打开相应的交互式 CLI。终端沿用当前工作目录，未选择目录时使用主目录。正式桌面版需要本机安装 herdr-core（`hc`）托管 Hub。启动厂商终端还需安装相应 CLI。Alva 不替用户安装这些程序。

将终端标签拖到中间内容区左半边或右半边，或右键选择「终端在左」「终端在右」。拖动分隔线调整宽度。右键点击终端标签，选择「合并标签页」回到单栏。窄于 790 像素时只显示一栏。分栏同时显示一个 GUI 和一个终端，两个「＋」共用当前目录。后台终端继续执行并解析输出，切回来时恢复画面。

### 关闭与恢复工作台

在「设置 → 通用」里，「启动时恢复工作台」默认开启。首次打开的主窗口会恢复工作目录、Worktree、GUI 会话、终端标签顺序、选中的标签、分栏方向和宽度。后续新开窗口独立使用临时服务。关闭 GUI 标签会保留对话。点击运行中终端标签的关闭按钮，确认后结束对应程序。

- **后台运行**。打开「启动时恢复工作台」后，可开启「关窗后保持工作台运行」。此时关闭最后一个窗口，Hub、GUI 任务、终端和有效的分享继续运行。点击 Dock 图标可重新打开窗口。任务执行中按 ⌘Q 会提示先停止或等待完成。启用后台运行时，退出桌面进程后，独立 Hub 和终端仍可运行，已有的 GUI 分享会持续到过期或撤销。请用同一版本和启动配置重新打开工作台管理分享。升级或切换配置前，请先关闭后台运行并退出应用。强制结束 Hub 进程无法迁移执行中的 GUI 任务。
- **冷启动**。默认关闭主窗口会停止私有服务。重新打开时，Shell 在上次记录的目录启动。如果退出时有其他前台程序，无法确认 Shell 的当前目录，就沿用启动目录。不会重放命令或按键。
- **CLI 历史**。冷启动恢复的 Codex、Claude Code 和 Pi 标签在原 Shell 已结束时可点「选择历史会话」，由 CLI 自己列出历史。Codex、Claude Code 和 Antigravity 可右键终端标签选择「绑定剪贴板中的会话 ID」，接受 UUID 格式的 ID，随后点「恢复会话」交给原 CLI 打开。手动在普通 Shell 里启动的程序由用户自行恢复。

GUI 和终端共用工作台记录。安装了 `hc` 时，Alva 通过私有 `hc connect` 文档交换会话引用和布局，同时保留本地副本。Hub 和各引擎适配器处理消息、执行和审批。工作台记录不含聊天正文、终端输入、启动命令或登录凭据。独立 Relay 默认不列出此私有实例。

远程终端的侧栏显示「SSH · 主机」，标题栏标明「远程 SSH」和输入权限。再次打开「连接远程终端（SSH）…」可预填上次的主机。明确连接后，只有主机、终端 ID 和实例身份都匹配时才接回原终端，默认只读。旧协议的目标不参与恢复。退出查看不会停止外部服务。

### 分享一个 GUI 会话

在「本地工作台」菜单选择只读或可操作分享，再打开菜单复制链接或停止分享。每次分享限定当前会话和分支，有效期 30 分钟。持有可操作链接的人可以发送消息、停止当前任务、回应审批和提问。需要输入机密或无法完整展示的确认项请回到主机处理。链接含授权信息，请勿写入日志。

客户端首次连接读取最近 32 条记录。同一页面短暂断线后，按最后确认的位置补读。刷新页面后重新读取尾页。长输入和最终回复先展示约 4096 字节，可点「继续读取」分段获取主机已保存的正文。切换分支或会话版本后，请重新分享。

主机重启后需要重新分享。在同一浏览器标签页、同一站点（包括端口）打开同一会话、分支和版本线的新可操作链接，可恢复最近一次命令回执。若显示「结果未确认」，请先核对会话。客户端不会自动重发操作。换端口或设备、清除存储后可能获得新的客户端身份。手动重新发送相同文字属于新命令。

客户端根据业务记录自行绘制界面。交错的回复按消息标识归并，工具调用结束时更新原记录。工具状态可以包含失败标志、退出码或行数变化。分享不包含原始工具参数、命令输出或文件内容。

无需桌面窗口时，可单独启动 `alva-hub-server --workspace-host --data-dir /absolute/private/data --secrets-stdin`，从标准输入提供含 `token` 的 JSON。使用独立数据目录，显式配置所需引擎。通过带认证的本机 API 操作：

1. `GET /v1/targets` 查看可用目标，`POST /v1/sessions` 创建会话，可传入所选的 `target`。
2. `POST /v1/sessions/{id}/share` 传 `{}` 获取只读链接，或传 `{"write":true}` 开放操作。每个服务同时只签发一个邀请。
3. `DELETE /v1/sessions/{id}/share` 撤销邀请。

默认链接仅本机可用。桌面端和独立服务均可在启动时指定 `--workspace-relay https://relay.example.org --workspace-registration /absolute/private/token`，通过已部署的中继提供跨设备访问。私有 CA 可另传 `--workspace-ca /absolute/private/ca.pem`。

### 从模型选择器打开终端

Hub 桌面的 GUI 可以使用模型连接和已启用的本机引擎。选择本机 Codex、Claude Code、Pi 或 Antigravity CLI 后，点击模型旁的终端图标，或按 Ctrl + Shift + 反引号，直接进入该工具自带的交互界面。「本地工作台」菜单也提供同一入口。纯 API 连接和仅提供 ACP 协议的适配器保留在 GUI 中，不显示模型终端入口。

快捷入口先打开交互式 Shell，再输入一次对应的 CLI 命令并回车。CLI 报错或退出后，输出留在终端里。回到提示符时，按 ↑ 再回车即可重新运行，也可以输入其他命令。重新连接仍存活的终端不会重发启动命令。

CLI 从当前项目或会话目录启动，未选目录时分配私有工作区。GUI 选中的模型只用于图形对话。终端沿用各家 CLI 自己的登录、订阅和模型配置。若 CLI 支持切换模型，可在终端内切换，GUI 的选择保持不变。Alva 不复制认证文件，不把 GUI 的历史、草稿或 API Key 传给 CLI。关闭终端会结束该进程，GUI 中的对话和草稿保留。

首次使用还没有配置模型时，可点「打开本机 Codex」直接启动。若 Codex 已用 ChatGPT 登录，可直接使用订阅。已选账号失效时不会换用其他账号。

### 调整工作台配色

在「设置 → 通用 → 外观」分别选择颜色主题、终端主题和代码主题。输入框和审批区跟随应用明暗。审批在输入框上方展开，选择「允许一次」只批准当前请求。

代码主题默认跟随应用，也可选择海蓝、松绿、暮紫或琥珀。每套高亮都适配浅色与深色，应用于聊天代码块、文件预览和差异视图。新增和删除仍用绿、红标记。将鼠标移到普通代码块上或用键盘聚焦其中的按钮，可切换该块的自动换行或复制代码。

「终端主题」旁可预览配色。点击「保存偏好」后，已打开的本机终端、CLI 标签和分屏一起换色，聊天主题保持不变。默认使用石墨。终端应用明确指定的文字和背景色保留。

### 在桌面打开本机终端

在 Hub 桌面选择「本地工作台 → 本机终端」，或按 Ctrl 加反引号。终端从当前项目或会话目录启动，未选目录时使用主目录。直接键入 `pwd`、`codex --version` 或已安装的交互式 CLI 命令即可。窗口失焦时程序继续运行，切回后可继续输入。关闭终端或按 Cmd+W 时，确认后结束本机 shell 及其前台程序。

「本机终端」、模型选择器、两个终端快捷键和顶栏「＋」共用当前窗口的 herdr-core 服务。每次启动都会创建独立的顶栏标签，使用 hc attach 接入本机 PTY，交给 libghostty-vt 渲染。未安装 hc 时会提示安装，无法启动时不会绕过 hc 直接运行程序。本机使用无需中继。macOS 启动 zsh，Linux 优先使用 bash，不加载个人启动脚本，也不写 shell 历史文件。沿用应用的 PATH 并补充常见 CLI 安装目录。使用 `novt` 构建或系统不支持 PTY 时隐藏此入口。

#### 桌面终端快捷操作

| 操作 | macOS |
|---|---|
| 从对话打开右侧终端 | ⌘D |
| 在终端右侧或下方打开独立 shell | ⌘D 或 ⇧⌘D |
| 新建终端标签、切换前后标签 | ⌘T、⇧⌘[、⇧⌘] |
| 查看历史、返回实时画面 | 滚轮或 ⇧Page Up / ⇧Page Down、Esc |
| 查找历史、移动到后一个或前一个匹配 | ⌘F、Enter 或 ⇧Enter |
| 复制选区、复制当前画面 | 拖选后 ⌘C、⇧⌘C |
| 调整字号、重置字号 | ⌘=、⌘−、⌘0 |

同一工作目录的终端可并排或上下排列，最多同时显示四个。单击窗格后输入只发给该窗格。合并分屏保留各标签和运行中的程序。双击选择单词，三击选择整行。查看历史时按需从 herdr-core 读取最多 10,000 行文本，上限 8 MiB。查找只覆盖本次读取的内容，退出后重新打开可获取最新记录。终端历史、搜索词和选区不会写入工作台恢复记录。

在会话工具栏选择「交接给智能体」可以切换执行器。终端中的交接菜单可将画面文字附到草稿，发送前请检查其中的敏感信息。支持原生续接且有匹配会话身份时，「在终端中继续」会复用对应终端或启动 CLI 恢复该会话。启动失败时将指针停在状态上可查看原因。

### 连接本机或远程已有终端

在顶栏「＋」或左下「本地工作台」中选择「查看本机已有终端…」或「连接远程终端（SSH）…」。这里列出目标主机默认 herdr-core 服务中的终端。本窗口私有服务创建的本机终端可直接在顶栏切回。在 Hub REPL 输入 `/tui`，也可以独立运行以下命令，无需模型配置或 Hub 数据目录。

```sh
go run -mod=readonly ./cmd/alva-hub --tui
```

1. 选择「本机」或「远程 SSH」。远程填已信任的主机别名或 `user@host`。Alva 调用系统 OpenSSH，采用非交互认证和严格主机校验。端口、代理和身份文件可通过 SSH 别名配置。首次连接前请在系统终端确认主机身份。
2. 确认后读取终端列表。若目标主机上的服务尚未运行，`hc connect` 可能会启动它。远程主机需要能在非交互式 SSH 的 PATH 中找到 `hc`。Alva 不会安装程序。
3. 打开已有终端后默认只读。桌面点击「开启输入」，TUI 按 `i` 后回车确认。随后直接在终端里键入，当前程序负责回显、编辑和执行。回车、退格、Tab、Esc、方向键、`Ctrl+C` 和 `Ctrl+D` 都会发给它。每次授权共用一条持续的控制连接。
4. 桌面点击「恢复只读」，TUI 按 `Ctrl+]` 恢复只读。只读时可用上下键和翻页键滚动，End 恢复跟随，Esc 返回列表，`r` 刷新。只读时 `Ctrl+C` 退出工作台，从 REPL 进入则返回 REPL。切换、断线和退出不停止原任务，重新打开需重新授权。
5. 流式观察会自动识别应用光标模式。仅在使用纯文本快照且全屏程序未响应方向键时，在桌面点击「方向键 · 普通」或在 TUI 按 F12 切换光标模式。退出输入模式时重置。

桌面通过 SSH 观察 herdr-core 时，断线后保留最后一帧，依次等待 0.5、1、2 秒尝试重新附着到同一终端身份。恢复后默认只读。切换终端或停止查看会取消后续重试。

只有目标程序启用了括号粘贴（bracketed paste）且服务传递了该状态时，才允许粘贴多行或制表符。粘贴不会自动补回车。粘贴被拒绝、输入积压、窗口失焦或收到终端失焦事件时，Alva 收回输入权。已送出的按键可能已经改变远端状态，恢复控制前请核对画面。断线后不会重放按键。

两个入口观察同一外部终端，不创建 Hub 会话或模型请求。默认内置 [libghostty-vt 1.1.0](../platform/system/ghosttyvt/README.md)，无需安装 Ghostty。支持流式观察的 hc 按终端输出更新网格，显示真彩色、粗体、斜体、下划线、删除线、中文、组合字符和光标，支持全屏程序切换备用屏幕。列表状态在刷新时更新。

不支持流式观察的 hc 会改用可见文本快照。构建时指定 `-tags novt` 可省去 Wasm 资产，桌面构建使用 `-tags desktop,novt`。纯文本模式不保留颜色，方向键模式需手动切换。尚未支持鼠标透传、终端图像、剪贴板同步或对话记录导入。跨网访问可用下方的独立公网中继。交互式 TUI 适用于 macOS、Linux 和部分 BSD，需要真实 TTY。

只读观察不发送尺寸请求。输入时，classic 会核对终端 ID、布局和可见行数，按默认边框及滚动条估算列数。自定义布局或备用屏幕可能出现重排。行数与已知布局不匹配时拒绝写入。hc 在建立控制连接时核对服务和目标身份，使用目标报告的尺寸。其他客户端仍可能同时操作该终端。

### Alva Relay 终端分享

在运行 herdr-core 的电脑上，从工作台列表确认终端 ID。下面的命令分享一个现有终端，默认仅本机可看。可用 `--terminal t1,t2` 指定最多 16 个已存在的终端，查看器按需切换，所有入选终端共用本次权限和截止时间。命令行已移除 `--backend`，旧脚本请删去该参数和它的值，并重新核对目标 ID。

```sh
go run -mod=readonly ./cmd/alva-hub relay --terminal t1 --ttl 15m
```

更新桌面时，IPC 协议和配置兼容即可接回原 Hub。配置变化后，后台有运行中的任务或有效的分享时会提示稍后重试。若旧版本明确提示无法自动切换，先确认可以中断旧任务和分享，再给原桌面启动命令加一次 `--restart-retained-hub`。该选项只用于不兼容的旧后台，无需删除工作目录或数据库。

桌面独立 Hub 模式下，可在分享菜单中选择当前目录的对话与本地终端，按菜单显示的数量和权限签发 30 分钟邀请。新增标签不会自动分享。可操作邀请允许对话发送、停止、审批和终端输入。工作台邀请不授予文件访问权限。

远端标签列表显示已分享对话的运行状态。其他对话等待处理时，点「对话 2 · 待确认」会切到对应标签。阅读请求后，再选择允许、拒绝或回答。这个入口本身不会批准任何操作。

同一页面内切换标签会保留各自的草稿。查看器在内存里最多暂存三个后台对话，切回时按已确认进度补读。刷新页面后回到本次邀请上次选中的标签，重新获取最近内容。草稿、画面、审批按钮和输入权限不会写入浏览器存储。

向可信设备分享 `hc` 终端时，可加 `--vt-stream`。浏览器支持时由本机 libghostty-vt 解析观察流。**原生流会交付控制序列和可能被样式隐藏的文本**，即使只读也仅适合可信设备。默认分享继续使用主机处理后的网格。`--allow-input` 单独授权，断线后须重新取得控制权。

```sh
go run -mod=readonly ./cmd/alva-hub relay --terminal t1 --vt-stream --ttl 15m
```

命令在标准输出打印一条临时邀请链接。用浏览器打开，在「连接详情」查看设备、终端 ID、画面帧数和最近的连接事件。同一时间只接入一个浏览器。链接在有效期内可重复使用，持有者可看到屏幕上的内容。不要把完整链接写入共享日志。浏览器会从地址栏移除配对码，按标签页记住它。「忘记配对码」只清除当前标签页的配对。要立即撤销整个邀请，在运行分享服务的电脑上按 `Ctrl+C`。有效期默认 15 分钟，最长一小时。停止分享保留原终端和任务。

需要同时浏览项目文件时，在分享命令中加上 `--files-root /absolute/path/to/project`，使用项目的真实绝对路径。这个选项默认关闭。开启后，持有该邀请的人可以点「文件」浏览目录和只读预览文本，每页 100 项，每个目录最多列出 5,000 项，文本只返回首段（最多 64 KiB）。点开头的文件和目录、符号链接、跳过的目录和受保护路径不可浏览。请只选择可以分享内容的项目，普通源码和配置也可能含有敏感信息。`--allow-input` 是独立的终端控制授权，能在 shell 中执行命令。

文件窗口可见时，每两秒核对当前路径的版本。只读浏览时连接意外中断会尝试重新配对并恢复当前路径，最多自动重试四次。手动断开会停止重连。需要多个设备同时观察时，为各自的终端分享分别签发独立邀请，指定同一个项目。每个邀请仍只允许一位浏览者，撤销互不影响。

要从同一私网或 VPN 上的手机访问，显式指定电脑的私网 IP、端口和 TLS 证书。把示例替换为实际值，证书应包含该 IP 并受手机信任。只允许具体私网、共享地址段或回环地址。证书配置不完整时启动失败。

```sh
go run -mod=readonly ./cmd/alva-hub relay --terminal t1 \
  --listen 192.168.1.20:8443 --tls-cert /path/to/chain.pem --tls-key /path/to/key.pem
```

**只有愿意把这个终端的操作权限交给链接持有者时，才加 `--allow-input`。** 对方点「开启输入」并等到「可输入」后，按键直接交给目标程序。若目标是 shell，对方可用当前账号执行命令。失焦、断开或手动恢复只读都会结束这次控制。重连后必须再次开启输入，按键不会重放。

浏览器查看器与工作台协商按行更新。首帧发送可见网格，之后传输变化行、样式与光标状态，画面大幅变化或基线丢失时重发完整网格。支持解压的浏览器可以接收独立 gzip 压缩的大帧。浏览器合并同一刷新周期内的更新，绘制后确认帧号。协商后最多积压 3 个未确认帧，等待确认期间只保留最新画面。旧查看器继续接收整帧。

首次连接失败或连接中断时，查看器最多自动重试四次。终端重连后恢复到只读状态。分享过期、手动断开或撤销后需要重新连接。公网中继与直连使用同一套画面更新机制，公网模式先压缩再加密。

以上两种直连方式中，工作台连接器和中继运行在同一个进程里。连接器通过回环 WebSocket 注册，核对目标身份并用 libghostty-vt 解析终端。中继匹配双方的独立凭证，转发可见网格和输入事件。私网入口只提供浏览器页面和 `/viewer`，使用 HTTPS 和 WSS。`/host` 始终留在本机。没有暴露 Hub API、herdr-core 套接字、桌面整屏或其他终端列表。这两种方式都要求浏览器能直接访问工作台。

#### 通过独立的公网中继连接

工作台在家或公司内网、手机在蜂窝网络时，可以部署独立的 `alva-relay`。工作台和手机分别向同一服务发起 WSS 连接，无需给工作台开放入站端口。服务端无需安装 herdr-core，支持同时分享最多 32 个终端。完整步骤见 [Linux、systemd 和 Docker 部署说明](../tools/package/relay/README.md)。

在服务器上配置域名、受信任的 TLS 证书和专门的注册文件。将注册文件安全传到工作台，按当前账号私有文件保存。工作台使用以下命令，示例里的域名、注册文件绝对路径和终端 ID 按实际情况替换。

```sh
go run -mod=readonly ./cmd/alva-hub relay --terminal t1 \
  --server https://relay.example.com:8443 \
  --registration-file "$HOME/alva-relay-registration" --ttl 15m
```

浏览器只需要命令打印的临时邀请。公网邀请的 `#v1.` 片段包含一次分享的秘密，工作台与浏览器用它建立加密通道。中继转发加密的画面与操作，不存储终端历史。查看器由服务端提供，部署时要信任其域名和网页代码。授权输入、失焦撤权和停止分享的操作与直连相同。断网后工作台只在原有效期内重新注册，先前的按键和输入权限不会恢复。默认公网模式不监听入站端口。只有显式选择下面的自动切换模式，才能同时使用公网和私网参数。

### 自动切换私网与公网

先更新中继的查看器和主机。桌面端和 Hub Server 在原有 `--workspace-relay`、`--workspace-registration` 基础上追加 `--workspace-direct 192.168.1.20:0 --workspace-cert /path/to/chain.pem --workspace-key /path/to/key.pem`。端口 0 为每份邀请分配独立端口。需要固定防火墙规则时可指定空闲端口，同一端口不能同时用于多份邀请。私网证书必须包含该 IP 并受查看器信任。终端独立分享示例

```sh
alva-hub relay --terminal t1 --server https://relay.example.com \
  --registration-file "$HOME/alva-relay-registration" --auto-route \
  --listen 192.168.1.20:8443 --tls-cert /path/to/chain.pem --tls-key /path/to/key.pem
```

首次打开仍需从可信中继加载页面。链接路径包含私网 IP 和端口，中继可见，邀请密钥只在片段中。页面优先连接私网 WSS，连接慢时在 1.2 秒后并行尝试中继，浏览器拒绝局域网访问时可走中继。直连中断后优先重试中继，在网络恢复、网络变化或返回前台时探测私网。主动回切避开终端正在输入和 GUI 操作等待确认的时段。主机先结束旧观察和输入再接管，新连接重新认证。GUI 按确认过的进度恢复，终端控制权需重新申请。

### 开发端口代理

主机和接收端各运行一个 `alva-hub`，中继只需部署 `alva-relay`。这份独立邀请允许访问一个开发服务的全部 HTTP 路径、写请求和 WebSocket。只分享可交给对方操作的开发应用。不要选择管理端口或带有本机隐式授权的服务。

```sh
# 主机上仅分享 127.0.0.1:5173，保持运行
alva-hub relay --dev-port 5173 --server https://relay.example.com \
  --registration-file "$HOME/alva-relay-registration" --ttl 15m

# 接收端从受保护的文件读取完整 #dev1. 邀请
alva-hub relay --open-dev --server https://relay.example.com < invitation.txt
```

接收端在浏览器打开命令输出的随机 `.localhost` 网址。只监听本机回环，支持相对资源、流式响应和同源 WebSocket 热更新。开发服务需使用 HTTP，热更新地址应跟随页面来源。代理不转发浏览器 Cookie、Authorization 或服务端 Set-Cookie。没有通用 TCP 转发、任意主机选择或 HTTPS 上游支持。主机退出或到期会关闭隧道。中断后在剩余有效期内重新运行接收命令，不自动重放 HTTP 请求。普通工作台邀请和开发端口邀请不能互换。

### Direct CLI

Direct原生CLI也可显式`--repl`，仍直接消费harness（不经Hub/EngineRuntime）：

```sh
go run -mod=readonly ./cmd/alva --demo --repl --data-dir /absolute/new-direct-go-history
```

同会话多轮，`/session /help /quit`本地处理；live配置可用单独`--api-key-fd 3`，REPL不与`--api-key-stdin`混用。
Ask按actual request ID只批准当前调用，非交互Ask继续拒绝写入；不会因选择workspace授予shell/network。
两个CLI显示层共用C0/C1转义，原始facts/工具参数不改写；明文stdin key读取也支持真实pipe取消。

Hub引擎的执行能力与检查能力分别声明：认证`GET /v1/engines`只返回实际装配能力，不探测账户或程序。Inspector元数据/2KiB原文/JSONL均消费独立EngineInspector，`/v1/sessions/ID/inspector-events?branch=BRANCH`以native durable Sequence（`Last-Event-ID`）观察新metadata，断线不Stop。外部engine当前检查能力明确unsupported；Alva已绑定实际harness的MaxTurns/SystemPrompt，Claude已接原生append/max-turns参数；Codex/Pi不降级system role为user文字，未接线的选项与fast-mode不会显示为支持。

可选作者插件复用同一个 AEP v0.1 协议、Plugin/Tool/Middleware、审批和会话引用：

| 写法 | 作者入口 | 执行方式 |
|---|---|---|
| Go | [公开 SDK 示例](../examples/sdk-agent/README.md) | 编译进程序的原生 Plugin，也可将整个 SDK 消费者编译到 Node/WASIp1 |
| JavaScript | [作者 SDK、声明与完整 bundle 示例](../integration/protocol/aep/javascript/README.md) | 显式 Node20+ 原生子进程；无运行时npm依赖，代码具有宿主访问权 |
| WASIp1 | [独立模块构建示例](../examples/aep-wasm/README.md) | `runtime="wasm"`、`.wasm` entry，由Go内嵌wazero加载，无目录/环境/网络 |
| Python | [现有作者 SDK](../integration/protocol/aep/python/README.md) | 显式解释器的原生子进程 |

JS/Python填写绝对interpreter路径；WASM的interpreter/args/env全部留空。Hub Desktop的Session settings → AEP Plugins先检查保存disabled pin，再明确批准下一Turn执行；pin改变后拒绝运行，不fallback到原生解释器。
编程接入使用`extension/loader`，上层程序提供会话存储、Guard和launch-risk回调；返回的非nil Plugin拥有bundle，即使同返未完成收尾错误也须保留owner并继续Close。
普通Go构建不需要Node/Python或外部WASM命令。QuickJS-NG仍用于现有受限脚本能力，与Node作者插件独立；浏览器`js/wasm`不冒充WASIp1插件ABI。检查、批准、构建与实际运行验收分别记录。

## Hub 原生工作台

`alva-hub-desktop`使用21/22工作台结构：侧栏、任务搜索、真实会话列表、顶部项目/会话位置与限宽输入区。窗口标题为Alva，MyGo v0.9.1保留原生系统按钮，macOS使用`TitleBarHiddenInset`，其他平台使用隐藏标题栏；36px页头按实时`TitleBar`安全区避让，与侧栏顶部同线。侧栏收起后完全隐藏，页头提供展开入口，仍可用 ⌘N 新建任务草稿和 ⌘, 打开设置。原宽度偏好与草稿保留。空白处支持原生拖动/双击，关闭仍沿用原保存和收尾守卫，系统圆角、阴影与缩放边缘保留；跨平台实机验收分别记录。窗口壳实现与全部产品页面的视觉/业务验收分别见MIGRATION。

安装后的 `.app` 无参数启动时默认使用当前用户的 Alva 数据目录。可选启动配置位于 `Contents/Resources/alva-launch.json`（version 1）；安装者在其中明确给出 arguments 与可选 external_environment 的每引擎 PATH。它不搜索 HOME、旧配置或凭据；未知/重复字段、超限内容和 stdin 秘密请求均拒绝。普通终端启动显式选择 `--use-app-data` 或 `--data-dir`，并独立解析传入参数。Alva 的 Provider 使用已保存的模型连接，安装配置也可显式注册选定的外部引擎。

安装profile里的外部CLI运行环境也需要维护：npm shim即使文件存在，声明的PATH缺少Node仍会在app-server初始化前退出127。先以该profile声明的PATH执行所选CLI的 `--version` 核对，不以交互终端能运行代替GUI环境验收。mise用户可由安装者验证 `mise which node` 指向的现存稳定主版本目录，再明确更新profile；不要把已删除的补丁版本目录写死，也不要让产品遇错后扫描另一套运行时、配置或账号。修改app包内profile后须重新签名并验证。
### 选择工作模式

没有项目时从「助理」开始。载入项目会切到「编码」。左上角的四个入口可用 ⌘1 到 ⌘4 切换。

| 模式 | 左侧内容 | ⌘N |
| --- | --- | --- |
| 助理 | 记忆、最近对话 | 新对话草稿 |
| 编码 | 项目、任务看板、开发会话 | 新任务草稿 |
| 团队 | 总助、角色、群聊 | 新角色 |
| 自动化 | 定时任务、值守状态 | 选取要自动执行的会话 |

助理和编码分别保留上次的位置、首页文字与附件。切换后可以回到原对话，全局搜索也能跨模式找回会话。新对话在首次执行前记录模式。原生助理不提供项目写入、终端执行或子智能体工具。需要改代码时，切换到「编码」并打开项目。已创建的会话继续按原模式执行，外部 CLI 沿用各自的权限设置。

「新任务」先打开草稿，发送时才创建会话。建议按钮保留已写的内容。点击顶部工作区可选择项目文件夹，未选目录时使用新的私有工作区。选择文件夹不会授予工具权限或更改已有会话的目录。

首条Send先保存捕获草稿，再以同一SQLite事务创建会话并绑定home PendingSessionID；同一产品准入冻结路由、正文、typed文件/Skill，原始用户正文与模型小索引分别保存。Message 中 Enter（以及 macOS ⌘+Enter、其他平台 Ctrl+Enter）沿同一 Send 路径提交，Shift+Enter 换行；菜单打开时发送键不选择、不发送，输入法组字中的 Enter 只选候选，IME/录音/提交中/运行/等待或会话未就绪也不能绕过准入（被挡住的 Enter 仍是换行，空白草稿的 Enter 什么都不做）。导入、创建或准入失败保留草稿、已创建身份和已成功引用；重试只导入失败及剩余文件。提交期间可继续编辑，旧接收回执不清除更新后的草稿，初次/同会话重载期间禁发。运行显示Stop并等待实际owner确认，切到其他会话再回来仍保留未完成停止；下一条草稿不自动提交。
“+”允许首页及已有会话先选任意位置/类型的本机文件，立即流式捕获原件与SHA到私有附属目录，随后与正文/引用一起保存草稿；重开不依赖原路径仍存在。捕获、解析与模型实际可用分别显示；失败可重试/移除，不默默丢弃后Send。模型菜单列程序目标与已启用应用连接，方向键/Enter选择、长列表滚动；失效路由或切分支后不兼容附件提前禁发并保留稿。原生权限菜单可选择每次询问、自动审批与完全访问；外部引擎继续其真实固定政策，不借原生授权。macOS系统本地语音见下方说明，其他平台明确不支持。
中间页头的「会话操作」用于当前会话的等待、Inspector、协作、自动化和路由与故障切换。应用默认与会话覆盖从「设置 → 插件与工具」管理，项目技能从「设置 → 规则与 Skills」管理。已批准的 fallback 仍可查看和禁用。

在会话里展开右栏，空栏可以直接选择「项目文件」「Git 改动」「浏览器」「后台进程」或「后台 Agent」；有协作服务时还可以打开「协作」。已有标签时，点标签旁的「+」打开同一组工具。打开工具会保留原来的标签和中间聊天。关闭最后一个标签回到工具列表，点右上角的收起按钮可隐藏整个右栏。浏览器支持手动输入网址、阅读正文、打开链接和前进后退，登录表单和需要 JavaScript 的页面可用系统浏览器访问。右键点标签可移动、关闭或弹出。

宽窗里打开项目文件时，右栏默认给正文留出更多空间。拖动聊天与资料之间的分隔线可以保存自己习惯的宽度；分隔线获得焦点时按 Home 恢复默认布局。浏览项目文件时单击文件在树的左边预览，双击将它保留为独立标签。点文件顶栏的项目列表图标，可以收起或恢复右侧文件树。从一个固定标签单击另一个文件时，继续复用临时预览，原先固定的文件仍可从标签返回。

在右侧文件树的「筛选文件」中输入文件名或相对路径，按回车预览第一项，按 ↓ 进入结果列表。在文件树或搜索结果中用方向键移动，停在文件上会自动更新临时预览。快速连按时只预览最后停留的文件。有 Git 改动时，点筛选框旁的漏斗只列出改动文件，再点一次恢复全部。文件树可见时，macOS 和 Linux 会优先监听项目根目录和展开目录，剩余名额用于已索引目录，每棵树最多监听 192 个目录。每两秒另行核对根目录和最多 31 个目录，轮流检查以补漏。普通变动只重读受影响的目录。当前文件的原地改写由独立监听触发，仍定期核对版本。空闲时预热最多 4,096 个节点，主动筛选可扩展到 131,072 个节点（含根目录）。大索引在后台匹配，切换查询会丢弃旧结果。单目录浏览仍最多列出 5,000 项，搜索可以找到该范围之外的文件。要重新列出文件，可在文件树空白处右键选择「刷新项目文件」。要找当前文件里的文字，点文件顶栏的「⋯」，选择「在文件中查找…」，查找范围是已载入的正文。

「Git 改动」是只读审阅面板，右侧列出有改动的目录和文件。单击在左侧预览差异，双击固定当前比较。同一文件有已暂存和未暂存改动时，可切换比较侧并分别固定标签。行数随比较侧切换。用顶栏的刷新图标重新读取仓库状态，点列表图标收起文件树。

Markdown 默认显示预览，点文件顶栏的「文档＋放大镜」图标，可在预览和源码间切换。有 Git 改动时，顶栏会出现带加减号的文档图标，点一下看逐行差异，再点一下返回文件。有多处改动时，可用差异上方的箭头逐处查看。

侧栏底部「本地工作台」提供「新窗口」和「开发者」，旁边齿轮打开设置。播放资源未收尾时保留暂停/清理入口，切页或关闭观察窗口不等于停止Agent。

右栏「后台 Agent」显示当前会话的主任务，以及各轮已报告的子 Agent。新子任务启动、上报进度或等待审批时，你正在查看的右栏标签会保留。主动打开「后台 Agent」后，点某一行可查看它的来源轮次与已报告的活动。「后台进程」按本会话和启动进程的子 Agent 分组，展开可看输出帧数。引擎只提供部分状态时，面板会标明覆盖范围。切换会话会更换观察对象，关闭面板后任务继续运行。

输入 `/` 或打开“+ → 命令与 Skills…”可在首发前选择内置plan/review和明确项目中的 `.alva/skills`。方向键移动、Enter只选取、Escape关闭，仍须明确Send；选择不运行脚本或进程。项目Skill固定workspace/名称/原文SHA，创建后绑定实际会话/分支，Send重验。未全局启用Skills时只暴露本轮所选来源，不启用兄弟目录；来源改变或引擎不支持会拒绝保稿。不会隐式扫描HOME或导入compatibility目录。

首页和会话均可输入 `@` 搜索项目/最近文件，或用明确绝对路径、`~/`路径、目录导航和原生选择器选电脑上的文件；有界候选不建立全盘正文索引。选择保存不可变原件，移除chip不删除原件。单轮至多8个所选文件，捕获技术上限256MiB/文件；UTF-8短文本至多4KiB/文件和16KiB/请求，并受实际上下文准入限制，长文本经既有context_read/search按需读取。

输入区单次粘贴超过32KiB、至多8MiB的文本时，会保存为`pasted-text.txt`附件，原有说明文字保留，明确发送后才投递引用。更大的内容请添加文件。保存失败可重新粘贴；已有草稿、附件和其他待保存的文件选择保留，应用不修改系统剪贴板。图片粘贴/拖拽另属待接能力。
Office是有损文本派生；macOS PDF使用独立PDFKit处理器，超限/扫描PDF/锁定/不支持如实报告，无OCR或版面还原。PNG/JPEG/GIF只在明确视觉路由上通过既有media派生与receipt一次投递，不自动启用media Tool、推断视觉能力或重放历史像素。捕获文件由原scope及home→session实际采纳grant守护，不能靠DTO把另一会话的原件拿来使用。同一会话后续仍可读取已选文本引用；新一轮不自动附加旧图片。
旧HTTP/Worker的session/branch暂存引用继续使用下面明确DraftID/SHA协议及既有8条/40MiB限制；新的桌面捕获文件不是该HTTP字段，不将共享服务等同于HTTP已曝光。

HTTP上传回执提供`draft_id`与`info.sha256`。`POST /v1/sessions/{id}/turns`和Worker新任务的JSON按本次选择传`references:[{"kind":"attachment","id":"回执draft_id","sha256":"回执SHA256"}]`；省略或空数组均无附件，未知、重复、跨分支或版本不匹配拒绝且不创建Turn。Worker任务不再接受`include_draft_attachments`。`DELETE /v1/sessions/{id}/attachments/{draft_id}`仅移除该草稿引用，保留原件。

“+ → 计划模式”首页只保留本窗意图，首条Send创建会话后才保存；已有会话只在空闲且无未放弃checkpoint时更改下一Turn。只读计划允许读取，写入/进程/网络/未知效果直接拒绝，本轮不装配Hooks、诊断、MCP/AEP、Shell/Web、Browser、Media、SubAgents。退出恢复逐次询问且不自动发送；运行或等待中的配方不变。Plan不支持外部引擎，也不能通过fallback转到外部引擎。`/plan`选择本身不改变设置，明确Send才应用计划意图。

每次询问允许读取，其他操作逐次询问。自动审批仅自动批准原生工作区文件写入；命令、网络、MCP和未知效果继续询问，尚不提供“安全命令”自动分类。完全访问需在同一菜单确认范围，只在现有Guard工作区与独立host批准范围内自动批准，不启用插件或放宽敏感路径限制。首页选择仅属于当前workspace/route，换范围恢复Ask；首发后保存到实际会话，不沿用给新任务。选择权限显式退出Plan；切入Plan重置Ask，退出不会恢复旧Full。运行/waiting/未放弃checkpoint期间不能更改，选择本身不执行任务。

### 开发实测复用正式数据

macOS 平时工作打开 `~/Applications/Alva.app`，试新功能打开 `~/Applications/Alva Debug.app`。两版默认共用模型连接、设置和会话，在 Debug 里编辑的内容也会保存。切换前先保存草稿并按 ⌘Q 退出当前版本，再打开另一个。安装时正在运行的窗口下次启动才会加载新版。

正式版由你自行通过官网、Homebrew 等渠道更新。开发测试、Debug 安装和发布打包的命令见[开发与测试手册](../tools/qa/AGENTS.md)。

`--use-app-data` 原地打开安装版的当前用户默认数据目录，macOS 为 `~/Library/Application Support/Alva`。如果默认根目录尚无产品数据库，而其 `go-hub` 子目录已有，两个入口都会原地打开 `go-hub`。模型连接、会话与设置随同加载。如果安装 profile 已用 `--data-dir` 指定另一目录，开发版也传同一个显式路径。两个参数互斥。切换可写 Hub 实例前先退出当前实例。只读核验可读取同一目录。

需要清库、造数或注入失败的自动化测试使用独立临时目录。Hub smoke 默认会新建隔离目录，显式传入的 `--data-dir` 必须是全新或空的私有测试目录。已有数据的目录会在打开数据库前被拒绝。

### 在项目中读取、编辑和运行测试

1. 在「设置 → 模型与连接」保存并启用模型，或在「本机 AI 工具」选择已安装的 Codex，确认后沿用 Codex 自己的账号。
2. 切到「编码」，点击「载入项目」选择实际项目目录，在输入区选择对应模型或 Codex。首次发送可以先要求读取一个已知的项目文件，确认对话使用了预期目录。
3. 如果选用 Alva 模型连接并需要执行测试命令，在该会话打开「会话操作 → 会话设置 → 工具」。填入 Shell 可执行文件的绝对路径（例如 macOS 的 `/bin/sh`），点击「保存」，再打开「启用 Shell」并确认当前工作区的批准。应用级 Shell 已启用时，可在同一处点击「在此工作区批准」。下一轮才会提供命令工具。Codex 使用其原生工作区和命令审批。
4. 下一轮让智能体做一处可核对的编辑并运行实际测试命令。Alva 的「每次询问」会请你批准编辑和测试命令，「自动审批」仍会请你批准测试命令。查看工具回执中的文件变更和测试结果。退出后从侧栏打开同一项目下的原会话，可以查回执并继续任务。

原生 Alva Shell 在 macOS 的默认 `PATH` 为 `/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin`。由 mise 等工具管理的运行时可在 Shell 的「环境变量」里显式配置 `PATH`，也可在任务里指定测试程序的绝对路径。项目命令需要的其他环境变量也需显式提供，例如 Go 在无 `HOME` 的情况下需要绝对路径的 `GOCACHE`，并需要 `GOPATH` 或 `GOMODCACHE` 来定位模块缓存。

## 换 Agent 与项目记忆

同一会话可以切换 Agent，也可以回到已保留的原生会话。交接会在预算内选入任务原始要求和近期问答、命令结果，保留原始记录位置。输入框旁的「查看历史交接」打开实际保存的快照。较长内容可在会话中回查。交接预算会考虑已知目标窗口、最近用量、本轮输入和附件。

「设置 → 插件与工具 → 持久记忆」允许 Alva Agent 在审批后保存项目记忆。「管理项目记忆」使用当前任务的工作区，可查看记忆、修正已保存的文字，或明确确认删除。来自工作区文件的索引条目会标明来源，移除索引条目时保留原文件。中文可用短词查找连续正文中的记忆。

侧栏「记忆」按工作区隔离项目条目。同名和中文标题可以共存，群成员不会读取个人记忆。过去没有记录所属项目的条目列在「未关联项目」，保留原内容，不自动放入任何项目的提示词。

## 伙伴、资源标签与系统语音

切到「团队」可直接创建总助、角色或群聊。新角色沿用可用的新任务模型，也可单独选择模型、项目和技能。保存角色不会调用模型。私聊、群聊分别保留草稿，每个群里的每个角色各有独立会话。

在群聊输入框内输入半角或全角 @，继续输入名字筛选。也可以点击「选成员」或「全员回复」打开名单。用 ↑↓ 切换，Enter 或 Tab 选中，Esc 收起。选中的成员显示在输入框上方，点 × 可以移除。只有名单中的成员会收到本轮任务，粘贴的文字和邮件地址不会改变名单。默认全员回复的群也可以只在这一轮点名。移除最后一个人后需重新选人，或从名单里恢复全员。发出后下一轮恢复全员，群设置与触发器保持原样。发送前核对成员与计费账号，更改收件人或模型后需重新确认。

分工和投票等有明确汇总人的轮次，在至少三位成员全部成功回复时优先显示结论，点「展开讨论」可逐条核对。独立意见、部分完成和失败的轮次保留各成员的回复与状态。

点成员名可查看这个群里该成员的原始执行记录。并行时，「已发起」按已取得执行编号的步骤计数，「已回复」只计已经写入群聊的回复。已完成但还在等前面结果的成员显示「待发布」。同一人再次评审或接棒会单独计数。

每位等待中的成员都有自己的「查看待办」。处理完当前成员的请求，返回群聊核对账号并点「继续本群回合」。已完成的并行任务沿用原有执行记录，按顺序发布。停止正在执行的任务会保留其他成员的待办。若要终止整轮，先在原会话逐一处理或放弃待办。结果不明的操作需要核查，重开窗口不会自动重试。

### Bot 执行中的核对（Split Chat）

在「团队」里私聊总助或主控 Bot。先在同一队伍里配好成员和主管，明确谁能决定什么。如果只希望主控在有疑问时介入，在「协作」里将「主控自动唤醒」设为「仅成员提问」。默认是「不自动唤醒」。选「提问和进度」还会接收完成、待办等更新。唤醒会发起模型请求，受当前会话的次数限制。操作审批仍由人处理。

例如，已有构建员、核价员和两位主管时，可以给主控发这样一条消息。

> 让 CTO 核对构建员的配额样张，CFO 核对核价员的单价样张。每位主管只审自己的成员，按本组现行标准纠正后放行。先看一张，再做整批。你负责安排和启动，告诉我两组是否启动成功。

这里的职务只是角色名。主管和成员的关系绑定在同一个团队的具体任务上，重名、改名或另起一次任务不会接管旧问题。使用原生 Alva 成员。每个主管只处理自己的直属任务，主管之间可以收发消息。跨组决策由主管向主控发一条短请示。主控对用户负责，不会因为成员交了一份样张就收到整段执行记录。需要核查时，主控仍有权查看团队消息和任务记录。

「协作」按当前任务的主管分组显示，未绑定的成员单列。排进队列但还没开始处理时显示「待启动」。成员提交样张后显示「待主管答复」或「待主控答复」，可点开成员核对实际进展。

同一个成员在原任务中等待指导。事先约定核对点可防止带着错误假设批量执行。临时抽查在成员下一次请求模型时生效，不能撤销已经开始的操作。两者都不依赖右侧分屏是否打开。群聊的 @ 点名只选择本轮发言者。

#### 选择核对时机

已知几条共用规则时，先把它们合成一份短简报。分批收到资料时，在第一份样张、新模板、版本变化或遇到阻碍时再核对。单号是否连续、行数是否正确等可以直接校验，主管认可一条规则并不能保证每行都写对。批量写入等代价高的步骤要在执行前核对。

固定核对点约束的是本次任务。主管给出最终决定后，成员按决定继续。需要下一次强制核对时，应把下一段工作作为独立任务安排。也可以让成员在同一个任务里依约多次请示主控，或让开放式主管在执行中主动抽查。具体节奏由任务决定。参见[核对频率对照方法](acceptance/bot-split-chat.md)。

#### 给工具调用方

一次安排同一主管下的所有直属任务时，先用 `hub_team` 的 `digest` 查本队成员。下面的示例把一个主管和一个成员一起排进队列。将占位符换成实际编号。

```json
{
  "action": "enqueue_review",
  "team_id": "<team.id>",
  "worker_id": "<CTO 的成员编号>",
  "scope": "检查首件配额，遇到超预算请示主控",
  "reports": [
    {
      "worker_id": "<构建员的成员编号>",
      "scope": "按获准配额制作清单",
      "checkpoint": "先交第一条机台样张",
      "claims": [{"path": ".", "write": false}]
    }
  ]
}
```

每组接受 1 到 16 名不同成员。主管只能通信。每名成员分别填写工作范围和核对点。工具根据名单确定核对数量和对应的主管任务。一次审批确认整组入队，任何成员不符合条件时整组取消入队。成功回执中 `queued` 第一项为主管，后面是每位成员及其对应的 `supervisor_task_id`。先对主管调用 `resume`，再分别启动成员。不同主管各用一次 `enqueue_review`。审批、启动、核对和交付是四件独立的事。

也可以逐条分配，或让主控直接指导单人任务。

1. 用 `hub_team` 的 `digest` 取得 `team.id` 和 `workers[].id`。后续每次派单和启动都带 `team_id` 及对应的 `worker_id`。
2. 先 `enqueue` 主管，传 `scope`、`supervise=true`。已知需核对几项任务时加 `review_count`（1 到 16）。主管只用团队通信工具，不设置 `claims` 或 `checkpoint`。记录返回的 `task_id`。
3. 再 `enqueue` 每位成员，传 `scope`、`checkpoint` 和 `supervisor_task_id`（上一步的任务编号）。不要把主管任务放进 `depends_on`。需要并行读取同一路径时显式声明共享读取。
4. 分别 `resume` 主管和成员。以实际启动回执为准。固定数量的主管在收到简报后才请求模型，全部终局答复登记成功后即可结束。省略数量时，主管可主动调用 `review` 等待简报。
5. 成员通过单独一次 `check_in` 提交事实、计划或问题。核对前仅允许按权限读取资料和提交简报。可选的 `brief_pattern` 用不超过 256 字节的单行 RE2 表达式完整匹配简报。连续三次不匹配就停止。主控也可用 `checkpoint` 直接核对未指定主管的任务。
6. 对运行中的任务，直属主管或负责该任务的主控可用 `request_check(worker_id, task_id, body)` 发起临时抽查。只有 `pending` 返回了可答复的简报。用 `guide(check_id, decision, body)` 回答一条在等待的简报。主控因简报自动唤醒时，只能用 `guide` 回答。必须填本条简报的编号、决定和正文。答复后仍有成员等待，会继续收到简报。每份核对要求、简报和指导均不超过 512 个 UTF-8 字节。简报和消息都是待核实的数据，不能授予权限。

| 决定 | 成员的下一步 |
|---|---|
| `proceed` | 沿用原计划 |
| `revise` | 按纠正内容继续，无需再交样张 |
| `clarify` | 补充缺失的事实后再请示 |
| `resubmit` | 先交一份更正后的新样张 |
| `escalate` | 停止依赖该决定的工作，交由用户确认 |

派单时，把有先后依赖的步骤交给同一名成员。并行任务应各自说明范围、编号、列含义和验收要求。已知的现行参数、单位、版本或引用可放进 `enqueue` 的 `inputs`。使用 `enqueue_review` 时，顶层 `inputs` 只追加到主管的任务，每个 `reports[i].inputs` 只追加到对应成员的任务。每份最多 2048 个 UTF-8 字节，合并后的 `scope` 不超过 16 KiB。它们随任务正文保存，适用相同的可见范围与权限。不要填凭据。共用规则可合并核对，换版或有疑问时再提交样张。

固定数量的主管通常等 20 秒。直属成员首次模型调用仍在进行时，主管可以继续等待。首个响应完成、核对前成功读取新资料等进展可延长当前等待，总计最多 60 秒。重复请求模型本身不会续期。成员等主管答复时，真实的跨组通信也可以延续默认等待。显式设置的 `timeout_ms` 不会因此延长，最长 20 秒。主管退出、简报过期或没有收到答复都不会自动放行、越级转交或重放副作用。核对协议只约束核对时机和允许的动作，具体内容仍需按任务验收标准检查。

### 分屏对话与成员消息

在主对话打开「分屏对话」可以看另一条会话或私聊 Bot。两个输入框各自保留草稿。首次向 Bot 发送前核对模型和账号。若另一窗口更改了接收方，先重新确认。关闭分屏只停止查看。

从团队成员的「消息」、总助的「协作」或总控台的消息图标，主控可查看同一条成员消息记录。记录包括这位成员发出、收到和全队广播的消息。打开「执行记录」查看原任务，点「待处理」进入对应成员的请求。留言只写入收件箱，不会新建任务、代答审批或启动空闲成员。已经在等待消息的成员可以继续处理它。

分配任务时，正文、路径和读写方式按成员分别保存。取消编辑会回到先前的新任务草稿。若队列中的任务已改变，刷新后重新核对。主控和分屏会标明「等待资源」或「等待前置任务」。前置任务失败、取消或丢失时，后续队列暂停，保留尚未执行的任务。

默认的「独占写入」会让访问相同路径的其他任务排队。两位成员需要并行收发消息且都无需写入时，可以在分配任务时分别选择「共享读取」。通过 `hub_team` 分配时，给两个 `enqueue` 请求各加上 `"claims":[{"path":".","write":false}]`，再分别调用 `resume`。资源声明只用于排队，工具仍按实际权限审批。

使用 `hub_team` 时，发送者由当前会话确定。团队成员只能读取自己的收件箱与广播。主控可以查看团队的全部消息，也可指定收件人。每个团队最多保存 256 条消息，单条正文上限为 4096 个 UTF-8 字节。

| 操作 | 参数与返回值 |
|---|---|
| `digest` | 获取可见成员、消息位置 `message_seq` 和状态游标 `latest_seq`。成员只看到必要的团队名单，主控还可以看到队列与待办。主控视图中未列出 `queued` 表示排队数为零，仍需单独查看运行状态。 |
| `wait` | 用上次的 `latest_seq` 作为 `after_seq`，设置 `timeout_ms`，最长 20 秒。超时只返回状态和游标。有变化时附带新摘要。 |
| `messages` | 默认立即收信。传入 `timeout_ms` 可用一次调用等待并收取下一页，最长 20 秒。超时返回 `status=timeout` 和原游标，团队结束且没有新消息时返回 `status=ended`。成员可省略 `team_id`。主控使用 `team_id`，按需用 `to_worker_id` 指定成员或 `lead`。若 `has_more` 为真，传回 `after=next`、`offset=next_offset`，未返回偏移量时用 0。 |
| `send_message` | 传 `body` 和 `to_worker_id`。使用成员 ID、`lead` 或显式的 `all` 分别发给同伴、主控或全队。主控还需传 `team_id`。遵循当前会话的操作审批。 |

只等收件时可直接调用 `{"action":"messages","after":0,"timeout_ms":20000}`。按 `body` 读取正文，拿上一次的 `next` 作为下次的 `after`。`sequence` 是消息序号，`latest_seq` 用于监控状态变化，两者不能混用。收信与分屏查看互不消耗消息。

### 项目群如何交接

打开 **Alva Bot → 新建群聊**，或编辑已有群。在「群设置 → 协作方式」选择要附给每位成员的消息。「响应方式」单独决定全员参加还是只让被 @ 的成员参加。成员顺序由保存的序号决定，取消勾选再选可移到末尾。支持并行的模式会同时安排多位成员。更换成员、顺序或工作区会开启新范围，保留旧记录。

新群默认使用 **AI 自动**，已有群保留原设置。每轮第一位实际发言的成员根据任务和本轮名单，在回答时为后续成员选择下表中的一种方式，无需额外请求模型。首位成员不额外接收群消息。如果第一位就需要回看群讨论，可手动选「群聊」。手动选择后每轮都沿用该设置。

群记录显示本轮实际采用的方式。只有一位发言者时跳过选择。未收到有效选择，或不足三人却选了主控汇总或并行裁决时，本轮使用「分别作答（备用）」。中断后继续同一轮会保留已选方式，下一轮重新选择。自动选择受本轮名单与授权限制。条件分诊只保留选中的成员，按原顺序执行。动态交棒每次只追加一位，最多交接 4 次。评审闭环仅根据最终评审意见安排后续修订。重复或相互冲突的路由指令不再派发，只有指令而没有正文时报告失败。

| 协作方式 | 成员收到的群消息 | 适用场景 |
|---|---|---|
| 群聊 | 从最近 32 条中选取合计最多 24 KiB 的完整消息，可跨轮 | 需要讨论前因后果 |
| 单步接力 | 仅本轮上一位实际发言者的结果，最多 4 KiB | 需求核对 → 起草 → 校对 |
| 共享摘要 | 本轮前面每位发言者的交接摘要或有界原文，共享正文合计最多 16 KiB | 多项检查交给末位成员汇总 |
| 分别作答 | 本次请求不附带群消息 | 先分别收集意见，避免后答者跟随先答者 |
| 双盲评审 | 评审只收到本轮首位成员的候选结果，不转发其他评审的意见 | 多人独立评估一份方案，给出通过或阻塞的依据 |
| 主控汇总 | 中间成员只收到首位成员的任务书，三人及以上时末位成员汇总前面所有人的摘要 | 拆分任务、分项核查、汇总结论 |
| 评审闭环 | 评审指出阻塞问题时，候选结果可退回修订，最多两次 | 需要复核修订结果 |
| 条件分诊 | 首位成员按需指定后续成员，也可直接结束 | 只需部分专员参与 |
| 并行裁决 | 多名成员独立作答，末位成员比较候选结果 | 三人及以上择优 |
| 动态交棒 | 当前成员按需把工作交给下一位 | 处理路径取决于上一步结果 |
| 结构化黑板 | 共享事实、决策、阻塞和产物 | 需要汇总多项证据 |

单步接力和共享摘要会请成员在长回复末尾用单独一行写明交接内容。例如 `交接：构建 42，单测通过，签名缺失，证据见 build-42.log，暂缓发布。` 共享摘要优先取 1 KiB 以内的交接行。没有合适的交接行时，尽量保留完整回复，超限时只取首尾并标注省略。可在群记录核对原文。摘要中的通过声明不能替代测试回执或授权。

切换协作方式保留成员自己的会话、已挂载规范、群知识和原有权限。「双盲评审」仅隔离本轮评审意见，成员身份仍可见，评审结论不会自动批准操作。进行中的轮次固定协作方式，结束后才能修改。参见[交接开销与信息保留对比](acceptance/bot-collaboration-2026-12-27.md)。

### 请 Agent 建群

启用 Bot 后，可以在 Alva 原生的非群聊会话中说「帮我建一个发布检查群，按研发、测试、复核的顺序加入伙伴，协作方式用 AI 自动」。Agent 可先查询伙伴名单，按需创建伙伴，再用 `hub_companion` 的 `create_group` 保存群。操作遵循会话权限，默认需确认，完整权限可直接放行，计划模式禁止创建。群内成员没有这个建群工具。

建群不会启动一轮协作。Agent 创建的群默认仅响应被 @ 的伙伴，每轮最多 3 人，可在群设置调整。未指定工作区时会分配独立目录。工具参数 `context_mode` 省略时使用 `auto`，也可指定 `history`、`relay`、`board`、`independent`、`critic`、`refine`、`lead`、`triage`、`vote`、`handoff` 或 `blackboard`。

### 资源标签与系统语音

会话页头的文件入口打开资源标签，可关闭、通过菜单重排、专注或在同一app窗口弹出。文件/原件/任务/Inspector读取既有事实，保存查询、分页与滚动位置；关闭标签/观察窗口不停止Agent，重开不重放浏览或进程。拖拽和拖动改宽尚未提供。

点击输入区麦克风才请求系统许可。macOS要求系统本地识别可用，默认zh-CN/最长60秒，无远程fallback或音频文件。结束录音与任务Stop独立；录音/转写时先结束并核对文字后再Send。草稿未变化时结果追加，修改或导航后留作原会话的待采纳文字，可采纳/丢弃；离开聊天页停止采集，首页首次创建时文字归属跟随该草稿。取消或关窗会取消并等待实际设备/回调收尾。真实系统许可、设备和识别质量需实际点击验收。
开发者打包macOS app必须在Info.plist提供`NSMicrophoneUsageDescription`与`NSSpeechRecognitionUsageDescription`并重新签名；缺失时显示原因，不能绕过系统许可。普通go run或无用途声明的测试包不会冒充录音可用。

## Hub 模型连接

第一次在工作台点「添加模型连接」，选择来源，获取模型列表或手动填写模型 ID，启用模型并保存。可用连接保存成功后会回到刚才的任务，已写的文字、附件和所选项目都在；点发送才会开始对话。从设置页主动添加连接时，保存后留在连接管理页，可以接着管理其他模型。

在「设置 → 模型与连接」里，从左栏选「本机 CLI 账号」可以接入或停用 Codex 等 CLI；每个工具使用你在该工具中已登录的账号执行任务。仅使用本机智能体时，打开此页就能看到它们。点「添加连接」后，可在「模型 API」和「本机 CLI」之间切换，两个页签的搜索互不影响。已有 API 连接时，直接选中它并点「添加模型」，只填模型 ID 即可，协议和地址默认沿用连接。展开「高级设置」可以调整上下文上限、协议、请求地址，以及图片、音频和视频输入能力。点左上角返回可重新选择来源，再点同一来源会保留已填内容；取消会放弃本次修改。选一条 API 连接后，右侧列出它的模型；展开「连接详情」查看认证方式、端点与最近一次模型列表检查结果，点「编辑连接」可修改配置。右上角的「新任务默认模型」用于未指定模型的新任务或新标签页。同一模型可用多个执行器时，按连接名与执行器分别选择。点击菜单右上角的「恢复自动」可重新使用第一个可用模型，保留各模型的偏好。打开此页会自动读取本机连接；读取失败时可在错误旁点「重新读取」。

在首页输入区点模型名称，可以按连接、模型名或本机 Agent 查找。两个连接提供同一个模型时，看名称下方的连接来源。点选后回到原草稿，这次任务会用所选目标，应用默认值仍由设置管理。使用动态连接的真实请求不标为演示；HTTP健康字段`demo`表示程序默认配方，不表示所有已保存连接均为演示。

API Key和自定义请求头值只在本窗掩码草稿和私有SQLite凭据分表保存，列表/普通DTO/错误不回显；不是加密或系统钥匙串。编辑时Key留空保留原值，显式清除或改为无认证才删除。普通导航保留本窗草稿，Cancel明确放弃；保存失败/版本冲突留稿，刷新后重新编辑。启停/编辑/删除影响之后的选择与准入，已有会话须重新选择新revision路由；不会中断当前执行或静默切换账号。

在对话输入框打开模型菜单，通过模型行右侧的箭头切换执行器或调整思考强度。勾选项是当前执行器。思考强度旁会显示「模型默认」或「当前会话」，后者只修改该会话分支的参数。其他档位在「更多设置」里选择。

保存、打开页面和添加手填模型都不调用网络。「检查模型列表」向服务商请求列表，显示返回数量或失败原因。「获取模型列表」让你挑选要加入连接的模型。要验证模型能否回复，在已启用的模型行点「测试模型」，预览后运行接入测试；测试直接使用此连接已保存的地址和密钥。连接使用所填的 HTTP 或 HTTPS 端点，HTTP 会明文传输凭据。产品库通过v4→v5事务升级，保留已有会话/连接/目标/模型偏好与独立native库；失败不会重置。

macOS 首次访问局域网模型地址时可能提示「本地网络」授权。授权后可重新执行测试。若已拒绝，在「系统设置 → 隐私与安全性 → 本地网络」中检查 Alva 的权限。[Apple 本地网络隐私说明](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy)

模型服务运行在同一台 Mac 上且监听回环地址时，在「添加连接」选择「本地模型服务」，填入 `127.0.0.1` 的完整请求端点并启用模型。本机 Magpie 验收使用 **OpenAI Chat Completions** 协议、`http://127.0.0.1:3425/v1/chat/completions` 和 `opencode-go/deepseek-v4.1-flash`。该网关允许回环请求免认证，因此选择「无需认证」。其他服务按各自的地址和认证策略填写。 [真实桌面验收](../MIGRATION.md#2026-11-21-hub-真实模型日用验收)

使用 Alva 原生 Agent 连接 OpenAI Chat Completions 时，如果服务端在发送内容前报告临时限流，Alva 会在 2、4、8 秒后重发同一模型请求。服务端通过 `Retry-After` 指定更长冷却时间时，Alva 最多等待 60 秒，超过就结束本次请求并报告错误。点击 Stop 可以中断等待。限流和输出上限恢复合计最多额外请求三次，已经完成的工具保留原结果。如果失败的请求已经用过单次图片选择，请重新选择图片再试。

模型选择器支持真实目录聚合、搜索/连接筛选/收藏及参数范围。当前会话参数按所选账户/模型独立Save/Reload/Clear；模型默认用于未覆盖的新Turn。运行中修改只影响下一新Turn，Waiting继续保留原Attempt参数；Clear恢复已提交默认。失败/冲突保留草稿并要求Reload，不改当前模型或执行。Context无可信声明时只读未声明。

### 图片、音频和视频托底

在「设置 → 插件与工具 → 媒体工具」中，按需为图片识别、音频转写和视频理解分别选择模型并保存。三项默认关闭，也可以只在当前任务覆盖。没有可选项时，点「配置模型」，核对对应连接的模型是否启用，按服务实际能力勾选「支持的输入」。

- 可直接处理附件的主模型优先。图片继续按需查看，原生音频和视频只随当前请求发送。OpenAI Chat 音频支持 WAV、MP3，Gemini 支持原生音频与视频。实际格式仍须模型支持。
- 例如主模型为纯文本 DeepSeek，选择图片识别模型后，附图时输入框会显示识别账号与模型。点该入口可更换或关闭。发送后，每个需要识别的原件单独发给所选模型，按该连接计费。识别请求只包含该附件和提取指令，不包含聊天记录、问题或本地路径。主模型根据识别出的文字作答。追问不会自动重发原件。
- 托底只处理本轮在 Alva 原生会话中明确添加的媒体附件，不扫描项目或历史记录，也不会把系统听写录音转发给其他模型。每轮需主动发送的原件合计最多 4 个、20 MiB。连接变更后需重新选择。预览后若另一窗口更换接收模型，发送会停下并保留草稿。核对新账号后可再次发送。已排队的附件也不会自动转给新模型。识别失败会提示错误，未设置托底时仍可保留附件引用。

## Hub 通用外观设置

Hub原生侧栏 **General settings** 无需创建会话。应用设置使用独立分类导航，左上“返回工作台”回到进入前的会话和视图；分类切换不覆盖返回来源，未保存偏好和工作台草稿保持，返回不保存、不停止任务。媒体正文离开时仍释放/真实清理播放，返回只恢复索引位置。主题支持跟随系统/浅色/深色，正文字号支持14/16。语言/密度暂固定并隐藏入口；密度保留已存值，HTTP可保存旧字段但不代表布局已改变。
编辑只改变当前窗口草稿；明确Save后所有窗口使用已提交的外观。Reload重新读取并替换草稿；另一窗口或HTTP先保存时，旧revision保存失败，保留当前草稿并提示重新加载。
减弱动效为同一CAS保存的 `reduced_motion` 应用开关，默认false跟随系统；实际消费者使用系统要求OR已提交应用开关。开启后框架动画及共享Loader停转并停止持续请求帧，静态忙碌状态保留；系统要求不能被应用关闭覆盖。

认证Hub HTTP提供`GET /v1/preferences`与`PATCH /v1/preferences`，使用现有Bearer、Host/Origin和严格JSON校验。例如GET得到revision1后提交：

```json
{"expected_revision":1,"theme":"dark","font_size":16,"reduced_motion":true}
```

允许只提供部分设置；省略或null的字段不变，至少提供一个非null字段。成功返回完整已提交快照及新revision；输入无效400、版本冲突409、存储故障500，均不替换为默认值。
同一个Application的原生窗口与HTTP共享同一个PreferencesService；没有自动启动模型、创建聊天或恢复Turn。
外观位于`product/product.sqlite`的独立`hub_preferences`单行表，由既有Go产品库v1事务升级至v2，native记录库保持独立。
不并发运行两个进程打开同一私有数据目录。页面/服务/存储及剩余页面映射见[架构说明](./ARCHITECTURE.md#hub-页面与业务落地)。

## 第三方 SDK 与存储组件验收

[`examples/sdk-agent`](../examples/sdk-agent/README.md) 有自己的 go.mod，只导入公开 SDK。程序选择模型、会话与服务，Plugin 贡献一个 Tool 和一个 BeforeModel hook。同一源码可在 native、Node 和 WASIp1 运行：

```sh
go -C examples/sdk-agent run -mod=readonly . run
go -C examples/sdk-agent run -mod=readonly . cancel
```

run 经过真实默认循环的 model→tool→model，输出来自已提交消息；cancel 在实际工具进入后取消，再检查已结算的 cancelled outcome。模型/服务是确定性 fixture，不需账户。独立 go.mod 的相对 replace 指向本 checkout；复制到外部应用时移除 replace 并固定真实提交或已发布版本。

替换存储组件时，以下公共测试入口接收调用方的 fresh factory；factory 在每个子测试创建空组件并注册 Cleanup，测试等待并发操作完成后才交还资源：

| 组件插口 | 可复用入口 | 验收范围 |
|---|---|---|
| 纯 SDK 日志 | `sdk/kernel/abi/sessiontest.Run` | 原子记录、真实身份、匹配outcome、buffer所有权、投影、取消 |
| 应用事实 Repository | `platform/storage/storagetest.RunRepository` | 复用SDK套件；owner/authority、竞争CAS+原子交付、高水位/有界历史、引用范围、claim及父子因果 |
| 身份绑定组件 | `platform/storage/storagetest.RunBindings` | create-or-verify、重复幂等、owner/workspace冲突、竞争创建与预取消 |
| 不可变字节组件 | `platform/storage/blob/blobtest.Run` | 同值幂等、异值冲突、竞争完整发布、有界读、buffer所有权与预取消；fixture至少4对象/64KiB |

这些包仅供测试导入，生产消费者继续使用原插口。后端还须独立证明声明的持久性、容量、损坏/中途故障、跨进程锁和 Close 重试；通过内存测试不证明云服务有日志事务。当前 SQLite/opaque wrapper、bindings 和内存/目录 blob 均运行同一公共套件。

```sh
go test -mod=readonly -race ./tests/storagecontract ./platform/storage/blob/...
go test -mod=readonly ./tests/extensibility -run TestExternalModuleSDKConsumer
```

## 开发者选项：测试与评估

Hub 侧栏的 **Developer options** 和 `alva developer` 共用下表的四种评测。
共享逻辑位于[`apps/developer`](../apps/developer/AGENTS.md)，单响应测量复用SDK外的[`integration/llm/eval`](../integration/llm/eval/AGENTS.md)。

| 功能 | 目标 | 输出 |
|---|---|---|
| Integration tests / test | 接入和工具契约是否正确；目前检查单选、多选、自由文字、无需工具、选另一个工具 | passed/failed/error，不输出模型质量分 |
| Model evaluation / eval | 在独立版本化任务集上比较多次表现 | 加权任务分、全部trial通过的任务数、覆盖/错误、耗时/首输出及已报告usage |
| 工具评估 / tools | 同一合成工作区任务分别提供工具与移除工具 | 每个工具的选择、参数正确、执行成功，和有、无工具两组的任务通过数 |
| Agent 评估 / agent | T06 要求 Agent 自己查找有效配置和发布日志，写出带来源的发布报告 | 每轮模型请求、实际工具调用、交付物验收结果和输入文件完整性 |

模型评分不是普通实现测试的通过数量。协议/CLI/UI回归仍使用本地fixture，不等于GPT/Claude/Gemini真实成绩。
接入测试和模型评估测量一次完整回复。工具评估会把临时文件操作的实际回执交给模型继续作答。Agent 任务把完整目标交给 Alva 的多轮循环，每次试跑使用独立的样例工作区。

### Hub UI

无需创建聊天会话，点击侧栏Developer options。Integration tests与Model evaluation分别选择；模型来自本进程明确装配的route，
live默认提供当前配置的模型，程序也可通过bootstrap.Config.DeveloperRoutes注入额外模型。外部Agent CLI订阅不自动转换成模型API权限。

选择模型、trial/总调用/token/超时预算；测试可设置工具名称变体，评估可编辑独立任务集JSON。点击「预览计划」只校验，
确认调用数量后明确Run才请求模型；修改预览内容必须重新预览。Stop会取消并等待实际请求；多个窗口共享同一owner和最新结果，
最后窗口有开发者任务时须先Stop。打开/切页/观察不启动任务，评测也不创建聊天session或执行其插件。
预览后可选中任意用例轮次，查看即将检查的步骤。运行中默认跟随当前用例，也可点开已运行的轮次。工具评估会分别显示有工具和无工具的试跑，并标出实际调用的工具、参数校验、执行、文件结果、续答和失败原因。模型回复、调用参数和工具回执正文不进入报告。
需要汇总时展开「工具汇总」，需要复制数据时展开「完整报告（JSON）」。最新报告默认留在当前进程。启用 Agent 评估审计后可将报告保存为本地文件，在历史对照页重新打开。每次实际 Run 使用所选模型账户并可能产生推理费用。

点击页首「打开评测工作台」，用系统打开独立的离线 HTML 页面。无需连接模型即可浏览示例或选择本地 T06 审计 JSON。已结束的 Agent 审计结果还提供「导出本轮审计到 HTML 工作台…」，可将该页面和本轮的审阅证据保存为一个新的 `.html` 文件，内含补充消息和最终交付物。也可直接在浏览器打开仓库中的 [评测工作台](../apps/developer/workbench/index.html)。

要对照 T06 的两轮，点击 **对照本地记录**，在 A、B 两侧各选一份由 Agent 评估保存的 T06 审计 JSON。文件有多个试次时可以分别选择。先核对两侧的模型、样例、预算与指导条件，再查看每项验收、实际工具调用及原始交付物。

「模型与连接」中的「本机 AI 工具」列出已安装的 Codex、Claude Code 和 Pi。点击「接入」先查看登录来源与权限，确认后该智能体出现在输入框的选择器，由对应命令行工具使用自己的登录。

在「模型与连接」里点击已保存、启用的模型行上的「模型测试」，会打开预选该模型路线的接入测试页。仍可切到「工具评估」，保留所选路线。连接目录探测也可在原连接表单独运行。

### 审阅 kitty 本地试次

在工作台选择「追踪 kitty 远程命令」，再打开 **对照本地记录**。A、B 两侧各选择一个 `kind: swe-atlas-qna-pilot` 的试次 JSON。本次交付包中的 `实跑原件/第二轮A/trial.json` 和 `实跑原件/第二轮B/graded-trial.json` 可用于复核。展开「查看记录的运行环境」「候选作答」「answer.txt 原件」及「执行轨迹」查看证据。随 JSON 导入的本机判卷会显示判据和理由。未导入有效判卷的记录保留「未评分」，试次状态和已留存的作答仍可查看。 [工作台](../apps/developer/workbench/index.html)

### 复现 kitty 本地试跑

从 `task.toml` 取固定镜像和仓库提交，使用 Linux AMD64 临时容器。已试配方给容器 4 CPU、8 GiB 内存，关闭容器网络并以只读方式提供题目仓库。主机运行 Agent 并连接明确选择的模型，把上游题干原样交给模型。待评分的作答交给单独的验证器环境。 [题干](./benchmarks/swe-atlas/data/qa/qa-6905333b74f22949d97ba9e3/instruction.md) · [任务环境](./benchmarks/swe-atlas/data/qa/qa-6905333b74f22949d97ba9e3/task.toml) · [上游验证入口](./benchmarks/swe-atlas/data/qa/qa-6905333b74f22949d97ba9e3/tests/test.sh)

按仓库内的复现说明拉取固定镜像，从 Alva 仓库根目录运行以下命令。试跑必填 `-endpoint` 和 `-model`，`-out` 指向尚不存在的目录。判卷也需要显式提供 `--endpoint` 和 `--model`，裁判地址填写支持相同协议的数字回环地址。要复跑指导条件，通过 `-guidance` 传入对应记录中的原文。 [完整复现说明](../tools/eval/kittytrial/README.md)

```sh
kitty_trial_dir=/absolute/private/kitty-new-trial
kitty_trial_endpoint=http://127.0.0.1:3425/v1/chat/completions
kitty_trial_model=opencode-go/deepseek-v4.1-flash
go run -mod=readonly ./tools/eval/kittytrial \
  -out "$kitty_trial_dir" -endpoint "$kitty_trial_endpoint" -model "$kitty_trial_model"
python3 tools/eval/kittytrial/grade.py "$kitty_trial_dir" \
  --endpoint "$kitty_trial_endpoint" --model "$kitty_trial_model"
```

历史 A2/B2 使用当时的预算通知、16,000 字节单命令上限和模型自行写入答卷的配方。现版保持同一固定题目、镜像和 32 次响应上限，终端单命令上限为 72 KiB，工具输入失败可由模型修正。终端探索最多 24 次响应，剩余时间降到 150 秒时提前进入无工具收尾，由试跑器保存 SDK 的最终文本。按本节命令生成的报告应记录现版条件。 [历史试次及现版配方](../tools/eval/kittytrial/README.md)

将 `trial.json` 或带评分的 `graded-trial.json` 导入工作台。比较前核对两侧的模型、镜像、预算和指导条件。 [本轮记录与条件](./MODEL-EVALUATION.md#当前基线先复现一道公开原题)

### Pi 同模型对照验收

固定题库、历史 Pi 成绩、真实 CLI 运行与离线判卷见 [Pi 对照验收](../tools/qa/pi_bench/README.md)。

### CLI 工具评估

`workspace-tools` v1 有读取日志及引用、搜索配置、列目录、写文件、精确编辑和直接回答六题。每题有提供工具和移除工具两组。临时项目里的写入和编辑检查实际文件字节。有工具组需要执行正确步骤并给出正确答案。无工具组的写入、编辑用例只有自然语言声称完成时记为未验证。后续读取引用的选择率以模型实际走到该步的次数为分母。

使用接入测试同样的 `version`、`routes`、`repeats` 和 `max_output_tokens` 配置，省略 `tool_names` 与 `dataset`。每个模型每轮预留最多 18 次请求。三轮单模型可这样运行：

```sh
go run -mod=readonly ./cmd/alva developer tools --config /absolute/tools.json --max-calls 54
go run -mod=readonly ./cmd/alva developer tools --config /absolute/tools.json --max-calls 54 --run --secrets-stdin < /absolute/explicit-secrets.json > tools-report.json
```

报告中的 `tool_scores` 记录各阶段计数、实际出现的已声明工具名，以及答题阶段的额外调用。`selected` 只计单独选中该步要求的工具。`reports` 给出每题、每组的结论和错误。执行错误单独统计。请求保留首次输入 SHA，报告不包含工具原参数或原始答案。

### CLI 完整 Agent 任务

沿用工具评估的模型路线配置，省略 `tool_names` 和 `dataset`。下面的例子选一个模型跑一轮，最多调用 16 次。第一条命令可先看预算和验收项，第二条才提交任务。

```sh
go run -mod=readonly ./cmd/alva developer agent --config /absolute/route.json --max-calls 16
go run -mod=readonly ./cmd/alva developer agent --config /absolute/route.json --max-calls 16 --run --secrets-stdin < /absolute/explicit-secrets.json > agent-report.json
```

T06 的工作区同时有本次和上次发布的材料。Agent 决定探索顺序，读取所需证据并写入 `out/release.json`。每轮的 `steps` 按实际发生顺序记录请求和工具操作，`checks` 分项核对报告、服务版本、阻塞项、证据来源及输入文件。两条路线即使使用不同的工具顺序，也可以交付同样正确的结果。题目合同见[模型评测设计](./MODEL-EVALUATION.md#备选草案与已有诊断)。

多模型或多轮时，总调用数按「模型数 × 轮数」向下取整均分。`max_calls_per_trial` 是同一批内每轮的硬上限。`budget_exhausted` 表示 Agent 还要续跑时用尽了额度，已写出的文件仍有独立验收结果。每个模型步骤保留 Provider 实际返回的用量，只有每次请求都有回执时才计算该轮的用量合计。

### 审阅有人工指导的 Agent 任务

在「Agent 评估」启用审计后，先预览任务原文、固定工具、输入样例及本次预算。可以直接开始跑一轮，也可以在开始前填写给所有选中试次的指导。运行中追加的指导针对选定的一次试跑。审阅时看对应的模型请求序号，能区分已经交给 Provider 的文字和来不及送出的文字。

每轮留存第一次成功写出的有界报告和结束时的发布报告，单份上限 16 KiB。中间写入记录显示写入前后的大小和指纹，最多记录 64 次，超过时显示省略数。保存后可在桌面的历史对照页打开两份报告，看两边收到的指导、实际文件和验收结果。运行环境栏按已知信息显示，缺失的构建身份标为未知。

终端也可用同一份模型路线做一次对照。以下两次运行各自拥有 16 次请求额度，第二次在开工时给出排版指导。报告文件会包含你输入的指导和本题的交付物。

```sh
alva developer agent --config route.json --audit --max-calls 16 --run --secrets-stdin < credentials.json > baseline.json
alva developer agent --config route.json --audit --guidance '请按服务 ID 排序，并用两个空格缩进。' --max-calls 16 --run --secrets-stdin < credentials.json > guided.json
alva developer agent-compare baseline.json guided.json
```

比较时先确认两轮的任务、环境和预算，再查看人工指导、模型调用、实际文件和验收项。JSON 的缩进和键序可以改变原始文件指纹，同时五项内容验收都通过。原件和验收项分别回答「它具体交了什么」和「它是否满足题目」。3D 渲染题的环境、图像版本和人工评价要求见[评测设计](./MODEL-EVALUATION.md#怎么审阅一次有人工指导的交付)。

### CLI接入测试

```json
{
  "version": 1,
  "routes": [
    {"id":"route-a","protocol":"openai_chat","endpoint":"https://example.invalid/v1/chat/completions","model":"EXPLICIT_MODEL"},
    {"id":"route-b","protocol":"anthropic","endpoint":"https://example.invalid/v1/messages","model":"EXPLICIT_MODEL"}
  ],
  "tool_names": ["ask_human","AskUserQuestion","request_user_input"],
  "repeats": 2,
  "max_output_tokens": 2048
}
```

协议可选openai_chat/openai_responses/anthropic/gemini。名称对照保持相同prompt/description/真实Alva问答Schema，单轮只广告一个问答名称与weather干扰工具。
名称使用保守子集：以ASCII字母或下划线开头，后续仅字母/数字/下划线/连字符，最多64字节；不能占用get_weather。
这种对照只测当前定义下的调用可靠性，不证明训练过该工具，也不等价于厂商完整工具Schema。
此例2 routes×3名称×5检查×2 trials=60次请求，超过默认32次预算，须明确提高：

```sh
go run -mod=readonly ./cmd/alva developer test --config /absolute/tests.json --max-calls 60
# 上一条只是冷计划；--run才实际请求模型：
go run -mod=readonly ./cmd/alva developer test --config /absolute/tests.json --max-calls 60 --run --secrets-stdin < /absolute/explicit-secrets.json > tests-report.json
```

### CLI模型评估

评估不用tool_names或测试用例；配置中的dataset可省略，使用可审阅的developer-basics v1五任务集，默认每任务3次。
以下示例替换为自己的固定任务和客观评分标准：

```json
{
  "version": 1,
  "routes": [{"id":"route-a","protocol":"openai_chat","endpoint":"https://example.invalid/v1/chat/completions","model":"EXPLICIT_MODEL"}],
  "repeats": 3,
  "dataset": {
    "id": "project-tasks", "version": "v1",
    "tasks": [
      {"id":"invoice","prompt":"3 items at 49 each plus 2 at 18 each, minus a single discount of 15. Reply only with the integer total.","expected_text":"168","weight":2},
      {"id":"extract","prompt":"Lin ordered three tickets. Reply only with JSON containing exactly name and tickets; tickets is a number.","expected_json":{"name":"Lin","tickets":3},"weight":1}
    ]
  }
}
```

```sh
go run -mod=readonly ./cmd/alva developer eval --config /absolute/evals.json
go run -mod=readonly ./cmd/alva developer eval --config /absolute/evals.json --run --secrets-stdin < /absolute/explicit-secrets.json > eval-report.json
```

expected_text去除外侧空白后逐字节比较；expected_json忽略对象键顺序，严格比较字段、类型、数组顺序及数字表示，不接受Markdown fence。
每任务只能设置一个grader；权重1..100。加权分是已完成且可评分trial的通过权重/全部评分权重×100；执行错误不进分母，
所以必须同时看planned/attempted/graded/errors，不能把只完成少数任务的高分当作完整结果。consistent_task_passes仅统计所有计划trial都通过的任务。
完整数据集（含期望/权重）SHA与请求SHA用于区分版本；小任务集分数只描述该任务集，不是通用模型排行榜。
计时为本地模型接口的端到端时间/首个规范化内容事件，不是服务商纯推理时间；平均耗时含所有已尝试调用，首输出只统计实际有内容的调用。
接入测试失败返回非零；评估低分正常返回报告，API/流/取消等执行故障仍返回非零。不会自动重试或改路由。

### 共用执行边界

秘密JSON仅为route ID到API key映射，如`{"route-a":"KEY_A","route-b":"KEY_B"}`，不放进routes、argv或环境。
没有鉴权的明确本地端点可省略--secrets-stdin；不发现旧配置/账户。完整矩阵、全部route和凭据在任何请求前校验。
配置32KiB、数据集64KiB/64任务、8 routes/8名称；秘密64KiB；最多20 trial/任务、全矩阵默认32/最多256调用；
--per-call-timeout默认30s、最多2m；输出token默认2048/最多16384。模型需遵守ctx并真实join，不用后台goroutine假装硬超时。
报告不输出密钥、URL、完整prompt/响应/工具参数或思考签名；API错误与行为不合格分开，取消返回部分结果，未执行不算成功。
配置模型名不证明网关实际后端身份，usage不是费用结算。真实模型需显式运行，目前没有默认真实模型成绩。

## CLI 选项、Other 与权限

`--repl`显式开启终端交互；模型调用现有`ask_human`时，在同一轮停下来等有效回答，不先结束这一轮。仅输出一句普通文字问题不会自动变成工具等待。

```sh
go run -mod=readonly ./cmd/alva --repl --live --endpoint https://example.invalid/v1/chat/completions --model MODEL --workspace /absolute/project
```

模型提供2..4个选项，终端额外显示Other。例如：

```text
Pick storage
1) Memory
2) Cloud
3) Local
4) Other — type a custom answer
Answer (one option number, or Other):
```

单选输入`2`，多选按提示输入`1,3`。输入`4`或`Other`后再输入一行自定义文字；Other是自由文本答案，不是模型的第四个选项，不与其他选择混合提交。没有选项时直接输入自由文本。无预选/默认回答，空输入、越界、重复选择或单选时选多项均继续等输入；EOF/取消不虚构答案。沿用32KiB/行与1024行/1MiB输入预算，Ctrl-C取消并等待真实收尾。

权限审批使用另一种提示：`allow REQUEST_ID`只批准当前实际调用一次，`deny REQUEST_ID`拒绝；其他输入、数字、Other或旧ID同样拒绝。问题与审批串行共用stdin，Other的第二行不会被审批抢走。回答“可以写入”或“允许所有操作”仍只是问答文字，不授予权限。`--permission-mode ask/accept_edits/plan`仍控制原有执行政策；Plan不因问答变成可写，accept_edits不放行未知效果。

有`--data-dir`时复用现有native问答审计/同会话引用，普通问答沿用默认5分钟等待期限；未给时使用普通问答工具与进程内引用，遵循运行context及已装配工具超时。模型先得到小回执，再按需`context_read`读取答案。未开启`--repl`或`--durable`的headless模式不广告问答工具。整Agent的`--sandbox wasm`仍不支持此REPL；Windows目前支持明确file/pipe输入，交互console/TTY仍未实现。

## CLI 插件与持久等待

插件配置是显式 JSON 数组，与 Hub 使用同一 AEP loader，例如：

```json
[{"id":"echo","source_directory":"/absolute/my-plugin","interpreter":"/absolute/bin/node"}]
```

WASIp1 配置只填 `id`、`source_directory`，不填 interpreter/args/env。源目录须包含 `alva.toml` 和入口/作者 SDK；参见上面的作者示例。JS/Python 是有宿主权限的原生代码，批准 pin 包含完整 bundle 和显式解释器/参数/环境配置；不是 OS 沙箱。环境/参数只留在用户选择的配置文件，历史保留 hash 和安全 pin。

```sh
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --inspect-plugins /absolute/plugins.json
# 记下输出的 session ID 与该插件的 review_sha256，再明确批准：
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --enable-plugin echo --approve-plugin-pin REVIEW_SHA256
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --plugins
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --demo --prompt '验证已批准的插件'
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --disable-plugin echo
```

检查、列表、批准、禁用都不启动代码或模型；重新检查清除全部启用状态。每轮复核配置字节和 bundle，变动后须重新检查/批准。空 REPL 不启动插件；每个实际 turn 使用新的插件实例，收尾后删除其私有快照。AEP工具调用仍单独审批，批准加载不批准任意工具。整套 Agent 的 `--sandbox wasm` 不会忽略会话中已启用的原生宿主管理插件，而是要求先显式禁用。

添加 `--durable` 后，审批和`ask_human`问答改为可持久化的等待；模型也可调用 `await_external` 提交外部结果请求。此工具只存请求，不替你启动外部任务。挂起输出 `status:"waiting"`、请求 ID/binding 并退出，REPL不自动读取下一条输入。

```sh
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --live --endpoint https://example.invalid/v1/chat/completions --model MODEL --durable --prompt '执行需要审批或外部结果的任务'
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --waits
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --resolve-wait REQUEST_ID --wait-binding BINDING_SHA256 --wait-result-file /absolute/result.json
go run -mod=readonly ./cmd/alva --data-dir /absolute/private/cli --session ID --live --endpoint https://example.invalid/v1/chat/completions --model MODEL --resume-wait
```

审批结果是 `{"allow":true}` 或 `{"allow":false}`；问答单选`{"selected":[2]}`、多选`{"selected":[1,3]}`，Other/自由文本`{"text":"我的自定义回答"}`，text和selected互斥，选项必须是原问题中的1-based编号。external结果是调用者显式提供的JSON，均最多16KiB。Resolve只交付结果，不执行模型/工具。Resume不给新prompt/附件/REPL，须保持模型端点/型号、canonical工作区、权限、memory开关与启用插件配置；密钥继续由显式秘密输入提供，不进recipe。等待未解决时不启动插件，过期明确失败。

审批绑定实际会话、工具、原参数与效果，只消费一次。恢复将结果原子提交后让模型继续，宿主不重跑旧工具。进程在 running/interrupted 期间退出，结果未知；普通运行也不能绕过。先检查 `--waits` 和 native历史，再用 `--abandon-wait --wait-revision N` 明确解除该版本状态。解除不撤销副作用，也不证明外部工作取消。已批准的插件会在恢复的新turn重新启动，启动本身可能有宿主副作用。启动意图与物理收尾分别记录；崩溃留下未收尾启动时，`--waits`显示`plugin_startup_unknown`，普通运行/恢复均拒绝，须检查后按当前revision明确abandon（初始revision0也必须显式填写）。Hub的独立等待UI/HTTP见下节。

实际跨进程恢复和JS/WASIp1执行验收：

```sh
go test -mod=readonly ./cmd/alva -run 'TestCLIPluginCold|TestCLIDurable|TestCLIWASIp1|TestCLIRetains'
```

## Hub 等待与恢复

Hub的Alva引擎在 **Waiting tasks → Enable durable waits next Turn** 显式启用。需要所选facts与artifact组件都声明persistent；Claude/Codex/Pi等未声明`durable_waits`的引擎不显示为支持。此产品控制当前只绑定Alva原生日志；其他引擎自己的等待控制需要对应适配，不能借用Alva存储。

挂起后，Agent 及本次插件资源已退出，产品 Turn 保持 `waiting`，原生检查点仍在同一日志。新输入、路由及下一轮工具和插件设置暂时冻结。

- **审批**显示操作、受影响的资源、可用的输入摘要和有效期。仅有一个待审批请求时，点击「允许一次并继续」或「拒绝并继续」，桌面端会保存本次决定，重新核对同一轮请求及原执行配置，再发起一次继续。若有多个请求，决定逐项保存，全部处理后手动点击「继续这一轮」。审批详情默认隐藏请求标识和参数哈希。
  文件写入可预览新内容或待替换的文本。单文件摘要只有路径时，桌面端从最近的执行记录核对同一次调用，参数在 16 KiB 内且与审批匹配时才显示预览。记录缺失、内容截断或路径不符时，界面会提示无法预览。
- **问题**可以单选、多选或输入文本，点击「保存回答」后仍需手动继续。问题不预选答案，选项与文本互斥，回答不授予文件、Shell 或网络权限。
- **外部请求**仍用显式 JSON 和「保存结果（不执行）」。全部请求解决且仍有效、原配置可核验后，才可用同一原生会话和 Turn 建立新 Attempt。原提示、旧工具和草稿附件不重新提交。

等待面板会同步其他窗口保存的结果及继续、放弃后的状态。未提交的回答仅在原分支、轮次、请求及绑定均一致且未解决时保留。放弃审批中的轮次时先点「放弃这一轮…」，再复制只读轮次 ID 进行确认。检查点版本变化会清除旧确认。读取失败时相关操作禁用，读取成功后恢复。查看和重开面板均不会自动执行任务。

HTTP与原生UI调用同一服务，统一沿用Bearer/Host/Origin验证。以下路径前缀均为`/v1/sessions/ID`，客户端只给产品ID，不给native ID或host path：

| 方法与路径 | 请求/行为 |
|---|---|
| `GET /waits` | 冷读取`supported/enabled/branch_id/turn_id/snapshot/can_resume`，不启动Agent；`snapshot.Revision`是必须审阅的原生CAS版本，`snapshot.State.requests`包含请求ID、binding、payload、期限与已存结果 |
| `PUT /waits-enabled` | `{"enabled":true}`，idle-only持久开关，不执行 |
| `POST /wait-resolve` | `{"target":{"branch_id":"BRANCH","turn_id":"TURN","revision":123},"request_id":"WAIT","binding":"SHA256","result":{"value":"external result"}}`；只保存结果，不执行，成功后重新GET取得新revision |
| `POST /wait-resume` | `{"branch_id":"BRANCH","turn_id":"TURN","revision":124}`；全部有效结果及原配方通过后返回202及原`turn_id`；不接受新prompt |
| `POST /wait-abandon` | 同上目标/revision；检查Inspector/history后明确重置检查点。原生UI另须输入完整Turn ID；此操作不撤销副作用或取消外部任务 |

陈旧revision或跨branch/Turn的决定拒绝。等待最长24小时，结果最多16KiB（包括JSON转义后的实际字节），完整检查点最多16请求/256KiB。原生问答控件会禁用空选择或超额回答的保存，过期请求也不再接受回答/审批；已保存回答重开后只读展示，不自动执行。HTTP问题结果继续使用`{"selected":[2]}`或`{"text":"明确回答"}`，二者互斥。HTTP 的 Resolve 只保存结果，仍须显式请求 Resume。续跑失败不自动fallback；程序在running期间退出时，重开保留`interrupted`/未知执行，须检查事实后明确Abandon，不重跑旧输入/副作用。已挂起Worker保留原Task/FIFO，计划保留原RunningTurnID，不定时重放或消费下一项。

继续沿用当前显式provider/model/endpoint、canonical workspace、已保存工具/插件设置与过程配方；这些发生变化会拒绝恢复。密钥不会因为等待而复制到模型上下文。启用的native插件在新的Attempt会重新启动，仍有其明确批准的宿主权限；`await_external`本身只记录数据，不替用户启动外部工作。

完整实际HTTP、MyGo无窗口控件、跨重启、审批/问答、杀死续跑进程与过期回归：

```sh
go test -mod=readonly -tags desktop -race -p 1 ./apps/hub/... ./integration/engine/...
```

## 可选持久等待 API

[`harness/durable`](../harness/durable/AGENTS.md) 是显式安装的 harness 能力，direct CLI可通过`--durable`显式接入，Hub的Alva配方通过Waiting tasks/认证HTTP显式接入，默认均不启用。
它复用普通 SDK Agent；Backend 的四个方法是 Log、Claim、Load、Commit，存储可替换。
NewMemoryBackend 是进程内参考实现；journal.Open 绑定现有私有 repository 的同一会话和事实数据库。

装配流程：

```go
backend, err := journal.Open(ctx, repository, owner, nativeID)
if err != nil { return err }
// 实际 Agent 使用同一个 backend.Log()。
waits, err := durable.New(durable.Config{Backend: backend, TTL: time.Hour})
if err != nil { return err }
views, err := harness.SessionViews(ctx, repository, owner, nativeID)
if err != nil { return err }
builder := core.NewBuilder(model, backend.Log()).Plugin(waits)
for _, view := range views {
    builder.Plugin(view)
}
agent, err := builder.Build(ctx)
if err != nil { return err }
// 以下为运行生命周期，outcome/err 均交还宿主。
outcome, err := waits.Start(ctx, agent, input, emit)
```

上述core为sdk/agent/core，durable为harness/durable，journal为harness/durable/journal。
`outcome.Suspended` 表示真实执行及收尾已经退出并保存waiting检查点，没有成功/失败终态事件。
宿主应展示`outcome.Requests`；新进程重建相同装配后可用`waits.Snapshot(ctx)`读取，不必保留等待goroutine。

宿主确认结果后调用`waits.Resolve(ctx, durable.Resolution{RequestID: id, Binding: binding, Result: rawJSON})`，
再`waits.Resume(ctx, agent, emit)`。Binding必须来自当前真实会话的待办；它只用于核对所审内容，不是独立访问凭据。
审批结果为`{"allow":true|false}`，问答结果为interaction.Answer，外部结果为有界JSON。
Controller实现普通security.ApprovalHandler与interaction.Handler，宿主可以显式注入原有Guard/问答工具；
审批匹配会话、工具、原参数哈希与效果，消费一次且受期限约束。`await_external`仅提交数据，不启动外部任务。

原生大结果先保存同会话引用，模型按需用context_read/search读取；结果交付和running状态同事务CAS，不能重复投递。
未知版本、过期、陈旧revision或running/interrupted不自动重放；检查原始事实后可明确Abandon，
这不代表外部任务已停止或已回滚。Controller拥有执行claim，原生装配使用SessionViews，
不重复安装SessionPlugins的claim。实际外部job的启动、取消和收尾仍由宿主owner负责。

实际退出/重开与副作用后崩溃不重放验收：`go test -mod=readonly ./harness/durable/...`。

## 统一存储插口

共享契约在[`platform/storage`](../platform/storage/AGENTS.md)，SDK继续只认识自己的log/reference/memory接口。
产品、harness、工具与Inspector接收同一组能力端口；Create/OpenSession、引用和分页返回共享接口/DTO，
消费者不能要求具体SQL类型或在失败后重新选择后端。

选择发生在程序装配：

```go
// selected 是本程序组装出的组件；所有下层继续消费它的共享契约。
application, err := bootstrap.Open(ctx, bootstrap.Config{
    DataDirectory: privateDirectory,
    Demo: true,
    OpenStores: selected.Stores,
    OpenMemory: selected.Memory,
    OpenBindings: selected.Bindings,
})
```

`selected.Stores`类型是bootstrap.StoresFactory，返回ProductStorage和storage.Repository。
`selected.Memory`与`selected.Bindings`分别是可选MemoryFactory/BindingsFactory；启用相应能力时必需。
现有Hub命令入口明确选择bootstrap.LocalStores/LocalMemory/LocalBindings。
Direct应用必传`direct.Config.Storage`；已知依赖由构造参数交给组件，不注册为全局存储service locator。

OpenStores缺失在IO前失败；所选工厂报错不会重试或打开默认库。
Application接管工厂返回的实际资源，包括部分成功的结果；Close先join执行，再关闭存储。
构造清理尚未完成时Open会返回非nil Application及error，调用方保留该句柄重试Close。
Direct与process.Adapter只在构造成功后接管传入组件，失败时供应方继续拥有它。

`harness.SessionPlugins`组合共享会话能力；已有外部claim owner用SessionViews，避免重复claim。
`harness/durable/journal`同样只看共享事实插口，事实与字节都persistent才声明可重启等待。
普通SDK内存日志/引用、durable.MemoryBackend与任意合约实现都不需要具体原生库类型。

事实、memory、Hub产品事实及不可变字节的职责保持独立。
如果选择现有native session实现，其OpenWithBlobs可以再装配独立blob.Store；这是该实现的组合方式，
不要求上层工具或harness知道它用了哪个数据库/云盘。目录、云服务和临时组件必须如实满足各自原子性/retention契约。
现有数据不自动搬迁，不增加云账号、扫描挂载点或产品CLI存储设置。

验收：`go test -mod=readonly -race ./platform/storage/... ./apps/hub/bootstrap ./apps/direct ./tests/architecture`。
opaque测试装饰器只保留共享接口，实际流程据此检查有没有绕过所选组件。

## 仓库布局与历史

项目名为 Alva，单一 module 使用仓库地址 `github.com/QuincySx/Alva`，没有外层 go/ 容器。
这遵循 [Go 官方的单模块仓库指南](https://go.dev/doc/modules/managing-source)。
SDK、扩展、harness、产品与横向适配的职责不因 module 提升而合并；入口继续位于 cmd。

最终 Rust 完整快照为 `archive/rust-final-2026-10-18`（`1d675f730223`），含源码、锁文件、
旧前端和审查资料。旧代码仅在 Git 历史中，查阅可用：

```sh
git show archive/rust-final-2026-10-18:Cargo.toml
git log archive/rust-final-2026-10-18 -- crates/
```

历史实现保留其原有许可；当前许可与第三方归属见 LICENSE、NOTICE。

### 图片粘贴与本地文件拖入

在消息输入框粘贴图片，或将本地文件拖到Composer，即沿现有文件catalog保存原件并加入当前草稿。系统本地文件列表优先，其次PNG图片，其他情况仍按原文字粘贴处理；网页链接和HTML图片地址不自动下载。附件保存、切换和重开不执行模型，明确Send才冻结并检查引用/作用域/引擎能力。输入框里的正文照常发送。附件只随消息提供清单；Codex app-server 和 Pi 收到可按需打开的本地路径。Alva 原生视觉 Agent 可以查看图片尺寸、概览、原分辨率整图或指定像素区域，已发送的图也可在后续轮次查看。音视频的进一步处理取决于引擎和已启用的工具。

一次图片粘贴合计至多20MiB，PNG先按既有65535边/16MP预算探测再完整解码验证；捕获本身保留收到的PNG原字节，不产生文本/图像派生，Send后的处理沿既有引擎契约并另记回执。剪贴板格式由系统转换成PNG时，系统转换发生在应用接纳检查之前，20MiB不是系统读取或原生分配的硬隔离。文件列表至多64KiB、草稿总引用至多8项；目录不递归，远程URL不读取。运行/等待/加载/捕获忙碌时拒绝新附件；失败保留文字与其他引用，图片请重新复制粘贴，移除卡片只移出草稿。

先前版本在macOS实机已验证Preview复制→PNG卡片→正常退出/重开恢复→同一Codex会话识别左右颜色；原生系统拖放与其他平台仍单独验收。MyGo无窗口的真实粘贴命令和DropFiles回归不代替这些平台验收。

### 普通轮次的文件保存点

Hub 桌面可显式加 `--turn-changes`（bootstrap 对应 `Config.TurnChanges`，默认关闭）。Send 前保存实际工作区基线，完成后在消息动作「查看改动」里审阅文件，再确认「撤销本轮改动」。Git 项目仍需明确的 `--git-executable /absolute/git --git-host-approved`，只为已选仓库写 `refs/alva/turns/...` 私有 tree 引用，不创建提交或改动用户分支/索引；没有 Git 批准不会自动发现可执行程序或退回另一种覆盖范围。

Git 覆盖已跟踪及未忽略文件，普通目录覆盖有界常规文件；发送前的脏改动作为原始状态保留。不回退会话/网络/工作区外效果，也不识别同一执行期间外部编辑器的改动归属。同目录重叠执行、后台资源未收尾或暂停期间有其他修改时只保留不可撤销证据。文件后改会拒绝整次撤销；撤销中失败/崩溃保留 unknown，不自动重试。

当前预算为4096文件、20MiB/文件、128MiB/快照、每轮128个变化路径；普通目录另限8192目录项和32层深度。产品私有原件按内容去重，最多1024个manifest、16384个blob、1GiB；到上限拒绝新增，不自动删除恢复证据，显式归档管理界面仍待后续。软链接/submodule、ACL/xattr及所有平台等价恢复不在当前已验范围。

## 交互操作与资料栏插件

在 Hub 中让 Alva 比较两个分支，并要求“用 alva-ui 让我选择分支和下一步”。选中分支后点击操作，检查输入框中的草稿再发送。点击标题旁的资料栏图标可以收藏单个操作，或选择“安装为操作面板”，在其他工作区复用标题和操作文字。使用设置中的“界面插件”停用或移除面板。

桌面会在内联 HTML 生成时先显示静态预览，回复完成后才启用脚本和交互。组件重新打开时优先沿用本窗口上次测量的高度。离线 HTML 还可以提议草稿。远端浏览器使用原生表单显示短消息中的操作，保留同样的发送确认步骤。详见[格式、边界与设计比较](design/alva/proposals/genui.md)。
