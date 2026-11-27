# 对话区已实现功能补稿（47–57）

中间聊天区负责会话输入、消息和执行操作；查看旁边的资料时保留当前草稿与阅读位置。窗口入口及联动以[中间聊天区与右侧资料区](./resources.md#中间聊天区与右侧资料区)为准。

状态：**2026-11-16 按现有实现补稿，待用户整理**。

- 副本：`sp-chat/alva.smallpen`，基于正式包 revision `a0aa42d802dfb91a95f9345353701d138e60afad25bc47035fdd703b6aa57e7b`（补稿期间正式包 `changes --since` 为 0 变化）；副本最终 revision `1710fe35b2fa3293a2fad65bd72da2582701f7a46ca967c3162c51499e4bc2b6`。
- 新模块 `pages/对话/`，canvas `01 产品界面`，未新增 Token／组件，未改 `components/`、`tokens.css`。页面由 `sp-chat/gen_pages.py` 生成（只为避免手抄 22 外壳；之后可直接在 App 里改页面文件）。
- 外壳沿用 22 桌面版：Sidebar + WorkspaceTabs + ConversationSurface › Body › Conversation（Transcript + 输入区）。右侧资源栏按实际 App 截图收起，标签栏末尾加 `ResourcePanelToggle`（→ 22）。
- 文案取自代码（`apps/hub/desktop/`）；样例内容是登录改造主题的设计示例，不是测试夹具。
- 所有页面行为正本仍是代码；本文件在评审后应并入 `docs/design/alva/requirements/`（本次不改仓库文档）。

## req_alva_conversation_reply_actions — 47 回复动作

- 页面：`pages/对话/47 回复动作.html`；浮层 `pages/对话/47b 消息更多菜单.html`。
- 行为：每条有正文的回复下方一行动作：复制（图标，提示「复制消息」）→ 仅**最新一条已完成回复**（会话空闲且最后一轮成功）追加「查看改动」（本轮有可审阅的保存点时）与「重新生成」（Refresh 图标，提示「再问一次，生成一个新版本；旧回复会保留」）→ ⋯ 菜单。重新生成禁用原因：运行中「任务进行中，结束后可重新生成」、带附件／技能「带附件或技能的轮次不支持重新生成」、引擎不支持等（`thread.disabled`）。
- ⋯ 菜单（纯文字项）：「复制消息」；自己会话的回复再列只读的「来源：Alva/Codex/Claude/Pi」「模型：…」（disabled）。子智能体对话里只有「复制消息」。
- 绑定：`Main › ConversationSurface › Body › Conversation › Transcript › LatestReply › LatestReplyActions › {CopyMessage, ViewChanges, Regenerate, MoreMessage}`；旧回复 `EarlierReply › EarlierReplyActions`（只有复制＋⋯）。菜单 `MessageMoreMenu › {CopyMessage, Source, Model}`。
- 原型：`MoreMessage` → overlay 47b（bottom-left, relative-to self, close-outside）；`ViewChanges` → overlay 52b；47b `CopyMessage` → close-overlay。
- 代码：`workspace_transcript_desktop.go:306-332`（复制／⋯菜单，`message-more` 在 :314）、`workspace_thread_desktop.go:612-629`（`buildWorkspaceReplyActions`）。

## req_alva_conversation_edit_versions — 48 编辑与版本

- 页面：`pages/对话/48 编辑与版本.html`。
- 行为：用户气泡下一行，右对齐：有多个版本时常显版本切换「‹ 2/3 ›」（上一个版本／下一个版本；运行中禁用并提示「任务进行中，结束后可切换版本」）；**悬停**才出现「编辑并重新发送」（铅笔，提示「编辑并重新发送：旧版本会保留」）、「从这里分叉」（分支，提示「从这条消息分出一个新任务，不复制历史」）、有改动时「查看改动」。插话消息与带附件／技能等不可编辑时给出原因。编辑态以最宽 560 的编辑器替换气泡：TextArea、「取消」「重新发送」。在重新发送按钮上悬停或聚焦可查看对版本的影响。
- 绑定：`Transcript › HoveredUserTurn › UserColumn › UserActions › {VersionSwitch › {PreviousVersion, VersionCount, NextVersion}, EditResend, ForkHere, ViewChanges}`；`Transcript › EditingUserTurn › VersionEditor › {EditedMessage, EditActions › {CancelEdit, Resend}}`。
- 原型：`ForkHere` → 49；`ViewChanges` → overlay 52b。
- 代码：`workspace_thread_desktop.go:543-568`（`buildWorkspaceUserActions`）、`:578-591`（版本切换）、`:593-609`（编辑器）、`:371`（`workspaceVersionReason`）；`workspace_transcript_desktop.go:427-465`。

## req_alva_conversation_fork — 49 分叉会话

- 页面：`pages/对话/49 分叉会话.html`（标签标题「分叉 · 实现登录表单」）。
- 行为：分叉出的会话在对话顶部显示一行：说明「从「{原标题}」分叉」（无标题时「原对话」）＋ Ghost「查看分叉前的对话」（分支图标，跳回原会话的分叉位置）。分叉不复制历史；引擎不能原生分叉时，输入区上方出现可关闭的 info 提示「此引擎不能原生分叉，模型只看到摘要」。
- 绑定：`Transcript › ForkBanner › {ForkOrigin, OpenForkOrigin}`；`Conversation › ForkNotice › {NoticeIcon, NoticeTitle, DismissNotice}`。
- 原型：`OpenForkOrigin` → 47。
- 代码：`workspace_thread_desktop.go:515-540`（`openForkOrigin`、`buildWorkspaceForkBanner`）；降级提示为 `thread.notice`（`kit.Notice` 带 OnClose），见 `:292-294`。

## req_alva_conversation_queue — 50 排队与插话

- 页面：`pages/对话/50 排队与插话.html`。
- 行为：运行中输入框占位「补充消息…」。Enter 把消息放进输入框上方的队列；⌘Enter 插话。队列行：状态徽标（排队中 Neutral／插话中 Accent／可能已送达 Warning）＋正文＋「修改排队消息」「取消排队」；已交给模型的不可改／不可取消（提示「已交给模型，不能修改／取消」）。对应操作的提示显示可用快捷键。插话送达后在对话里显示为带小字「插话」的用户气泡，**没有**动作行。
- 绑定：`Transcript › InterjectTurn › UserColumn › {Caption, UserBubble}`；`Conversation › QueueBar › {InterjectingRow, QueuedRow} › {QueueState, QueueText, AmendQueued, CancelQueued}`。
- 未画：编辑排队消息态（TextArea＋取消／保存）、队列满等 Notice（「队列已满（最多 8 条）…」「任务刚刚结束，请直接发送。」）、降级提示「当前引擎不支持运行中插话，已加入队列」。
- 代码：`workspace_thread_desktop.go:270-345`（`queueStateBadge`、`buildWorkspaceQueue`、`buildWorkspaceQueueRow`）；`workspace_transcript_desktop.go:427-447`（插话 caption）；挂载顺序 `workspace_composer_desktop.go:224-250`。

## req_alva_conversation_stop_continue — 51 停止与继续

- 页面：`pages/对话/51 停止与继续.html`。
- 行为：回复被停止后，过程标题为「已停止」，已生成内容保留（只有复制＋⋯，没有重新生成）。对话列底部出现「上次回复已停止，已生成的内容已保留。」＋次要按钮「继续」（提示「接着上次停止的位置继续生成」；不可继续时报「上一条回复不是被停止的回复，无法继续。」）。输入区状态行「已停止，已保留部分输出」。若有排队消息，队列暂停：每行多「现在发送」（↑），下方「队列已暂停（上一轮失败、被停止，或应用刚重新打开）。」＋主按钮「发送队首」。
- 绑定：`Transcript › StoppedReply`、`Transcript › ContinueBar › {StoppedNotice, ContinueStopped}`；`Conversation › QueueBar › {QueuedHead, QueuedNext} › SendQueuedNow`、`QueueBar › QueuePaused › {QueuePausedText, SendQueueHead}`；`Composer › Status`（文案覆盖）。
- 代码：`workspace_session_ops_desktop.go:250-278`（`buildWorkspaceContinue`）；`workspace_thread_desktop.go:310-316`（暂停态）；状态行 `workspace_composer_desktop.go:229-247`。
- 实现：被停止的过程标题在两端提交时间都已知时为「已停止 · 12s」（否则仍为「已停止」），chevron 在右，见 `workspace_process_desktop.go:workspaceProcessLabel`；待真实窗口验收。

## req_alva_conversation_turn_changes — 52 本轮改动

- 页面：`pages/对话/52 本轮改动.html`；对话框 `52b 本轮改动对话框.html`（第一步）、`52c 确认撤销本轮改动.html`（第二步）。
- 行为：有保存点的轮次在用户消息悬停动作和最新回复动作里提供「查看改动」，打开 640 宽「本轮改动」对话框：状态说明（「N 个文件」／「此轮尚无已保存的快照」／「已撤销 · 会话记录保留」／「保存点尚未结算」／「等待继续 · 暂不可撤销」／「本轮未记录保存点 · 不可查看或撤销」）＋「刷新」；范围说明（「工作区文件；不撤销网络操作、会话记录或工作区外修改。」或 Git 版「Git 已跟踪与未忽略文件；不改变忽略项、分支或索引。」）；文件列表；选中文件后「修改前／修改后」切换与文本预览（二进制显示「二进制文件 · N 字节」，长文件「上一页／下一页」）。撤销两步：「撤销本轮改动」（Danger，运行中或非 ready 禁用）→ 显示「撤销这 N 个文件的本轮改动？文件若已有后续修改会拒绝覆盖。」并换成「确认撤销」；写入中出现「取消操作」。保存点被跳过的轮次在对话里多一行「本轮未记录改动保存点：{原因}」（现实现按普通消息渲染，带复制／⋯），且该轮不再提供「查看改动」。
- 绑定：52 `Transcript › ChangedUserTurn › UserColumn › UserActions › ViewChanges`、`Transcript › SkippedNotice › SkippedText`、`Transcript › SkippedReply › SkippedReplyActions`（无 ViewChanges）；52b/52c `TurnChangesDialog › {DialogHeader, ChangeSummary › {FileCount, Refresh}, UndoScope, ChangedFiles › {LoginFormFile, LoginCssFile}, FileSide › {Before, After}, FilePage › {FileLabel, FileText}, DialogFooter › {Cancel=关闭, Save=撤销本轮改动／确认撤销}}`，52c 另有 `UndoConfirm`。
- 原型：`ViewChanges` → overlay 52b（center, backdrop）；52b `Save` → overlay 52c；`Cancel` 与 52c `Save` → close-overlay。
- 未画：skipped 状态的对话框变体、分页按钮、二进制、取消操作、错误文字。
- 代码：`workspace_turn_changes_desktop.go:148-237`；跳过行 `workspace_transcript_desktop.go:79,103-107`、`workspace_git_savepoints_desktop.go`。

## req_alva_conversation_data_blocks — 53 图表与表格

- 页面：`pages/对话/53 图表与表格.html`。
- 行为：模型输出的 chart 代码块原生绘制为卡片：标题（缺省按类型「柱状图／折线图／面积图／饼图／散点图」）＋「单位：…」、多系列图例、绘图区（悬停读数）、底部「查看数据／查看图表」切换原始 JSON。数据无效时保留原代码块并加一行「图表数据无效：{原因}」。table 块与 Markdown 表格共用原生表格：可选标题／说明、点按列头排序（升序→降序→原顺序）、每页 20 行、超限截断说明「已截断：…；完整内容见「查看数据／查看原文」」；动作行「查看数据（或查看原文）／查看表格」「复制 Markdown」「复制 CSV」（复制后短暂变「已复制」）、摘要「N 行 × M 列」或分页时「第 a–b 行，共 n 行」＋上一页／下一页。
- 稿件取舍：为保持 1440×960，表格画的是最后一页（第 41–45 行，共 45 行，下一页禁用）；第一页会是 20 行。系列色暂用 secondary／accent（项目无图表色 Token）。
- 绑定：`Transcript › RichReply › ChartBlock › {ChartHeader, ChartLegend, ChartPlot › {YAxis, PlotArea › {GridLines, Bars}}, XAxis, ViewChartData}`；`RichReply › TableBlock › {TableHeading, TableGrid › HeadDuration › SortDescending, TableActions › {ViewTableData, CopyMarkdown, CopyCsv, TableRangeSlot, PreviousRows, NextRows}}`；`RichReply › InvalidChart › {ChartSource, InvalidReason}`。
- 代码：`workspace_chart_blocks_desktop.go:236-300`；`workspace_table_blocks_desktop.go:30`（`tablePageRows = 20`）、`:478-552`、`:654-658`（排序提示）、`:710-714`。

## req_alva_conversation_html_block — 54 HTML 结果块

- 页面：`pages/对话/54 HTML 结果块.html`。
- 行为：html 代码块显示为卡片：地球图标＋标题（缺省「HTML 页面」）＋大小；运行中嵌入隔离预览（超高时「页面高于 N 像素，只显示上部。」，启动中「正在启动预览…」）；停止后保留截图并注明「已停止，这是停止时的截图。」；预览操作的提示说明离线限制；动作「运行预览／停止预览」（同一时间只运行一个；不能运行时提示「此窗口不能运行预览」）、「查看源码／隐藏源码」、「复制源码」（→「已复制」）。
- 绑定：`Transcript › HtmlReply › {RunningPage, SnapshotPage, IdlePage} › {HtmlTitleRow, LivePreview|Snapshot, HtmlActions › {RunPreview, ToggleSource, CopySource}}`。预览内的登录表单是示例页面内容。
- 未画：源码展开态、启动中、预览失败「HTML 预览暂不可用：…」、无效「HTML 页面无效：…」、生成中「正在生成 HTML 页面…」。
- 代码：`workspace_html_blocks_desktop.go:40,224-297`。

## req_alva_conversation_subagents — 55 子智能体 / 55b 子智能体会话

- 页面：`pages/对话/55 子智能体.html`、`pages/对话/55b 子智能体会话.html`。
- 行为：本轮有子智能体时，输入区状态行与编辑器之间出现一条可折叠栏「N 个智能体 · 工作中／有失败／已完成」。展开后每行：状态图标（转圈／暂停=等待批准／勾／叉／方块=已停止）＋任务名＋说明「状态 · 当前活动(思考中) · 用时 · token」；有待处理请求时「去批准」（跳到对应卡片），可停止时「停止」；点行进入子智能体视图。子智能体视图：顶栏（状态、任务名、状态·用时·token、「对话／轨迹」切换、去批准、停止、「返回主会话」），主区为只读子会话（第一条用户消息标「任务」，回复只有复制＋⋯），输入框位置换成「子智能体由主会话驱动，不能直接发送消息」，底部仍保留智能体栏用于切换。
- 稿件取舍：行用 TaskRow（隐藏 Status 徽标与 Action），省略实现里第二个机器人图标；55b 底栏画成折叠态以同时展示两种状态。
- 绑定：55 `Conversation › ComposerStatus`、`Conversation › SubagentBar › {SubagentSummary, SubagentTests, SubagentDocs} › {SubagentTask, GoApprove, StopSubagent}`、`Transcript › ParentReply › {SpawnTests, SpawnDocs}`；55b `Conversation › SubagentViewBar › {ViewState, ViewAgent, ViewCopy, ViewMode › {ShowConversation, ShowTrace}, StopSubagent, BackToParent}`、`Transcript › TaskTurn › UserColumn › Caption`、`Conversation › ReadOnlyNote`、`Conversation › SubagentBar`。
- 原型：`SubagentTests` → 55b；`BackToParent` → 55。
- 未画：「该引擎未提供子会话记录」、轨迹模式、子会话读取中／空／失败（「正在读取子会话记录…」「子智能体还没有记录。」「重新读取」）、「回到最新」。
- 代码：`workspace_subagents_desktop.go:244-270,305-463`；`workspace_subagent_conversation_desktop.go:345-405`；挂载 `workspace_composer_desktop.go:229-250`。

## req_alva_conversation_context — 56 上下文用量

- 页面：`pages/对话/56 上下文用量.html`。
- 行为：输入区控件行在模型按钮前有上下文用量按钮：「上下文 NN%」（窗口未知时「上下文 12.3万」，已请求压缩时「下次发送前压缩」）；≥80% 变警告色与警告图标（提示「上下文接近上限，下次请求前会自动压缩早期对话。」）。点开 320 宽弹层（对齐按钮右上）：「上下文」、「已用 N% · used / window tokens」与进度条、构成（系统／工具定义／摘要／最近消息）＋「构成按最近一次请求的实际总数等比估算。」、「最近一次请求：输入 …（缓存 …） · 输出 …」、接近上限警告、说明＋「压缩」（已请求时为「取消压缩」与说明「下次发送时会先把早期对话浓缩成摘要，原始记录保留。」）。对话里的压缩状态行：「已压缩早期对话 · 覆盖 N 条消息（记录 #a–#b）[ · 手动 | · 超出上限后重试]」＋「查看记录」（跳执行轨迹），以及「无需压缩…」「摘要记录损坏，本次按近期对话截断」「压缩失败，本次按近期对话截断」（警告色）。
- 稿件取舍：Composer 组件没有可插入的上下文槽，本页用页面级容器复刻编辑器外壳（内部仍复用 IconButton／Button／VoiceInput／RunStatus）；弹层以绝对定位画为打开态。
- 绑定：`Conversation › ComposerWithContext › Editor › Controls › ContextMeter`；`Conversation › ContextPopover › {PopoverTitle, Usage, Parts › {System, ToolDefinitions, Summary, Recent}, PartsNote, LastRequest, NearLimit, CompactNote, Compact}`；`Transcript › {CompactedLine, CompactFailedLine} › {StatusIconSlot, StatusText, OpenRecord}`。
- 未画：常规 62% 态、已请求压缩态、窗口未声明态。
- 代码：`workspace_context_meter_desktop.go:18`（阈值 0.8）、`:40-64`（文案）、`:66-182`、`:184-226`；挂载 `workspace_composer_desktop.go:310`。

## req_alva_conversation_waits — 57 等待与批准提示

- 页面：`pages/对话/57 等待与批准提示.html`。
- 行为：已处理或不可操作的审批／提问在对话里折成一行：图标（勾＝已允许／已回答／已处理；叉＝已拒绝／已过期／已取消；时钟＝等待中但不可操作）＋「状态 · 对象」（如「已允许 · 运行命令 `…`」「已拒绝 · 修改 …」「已回答 · 选择了 …」）。工作区有待批准的 MCP 服务器／Hook 时，输入区上方一行「N 个 MCP 服务器[、N 个 Hook]在此工作区待批准 · 」＋「批准」；点后展开确认框「允许 … 在工作区 {路径} 中以你的权限运行当前配置？配置改变后需要重新批准，其他工作区仍要单独批准。」＋「批准」「取消」（展开时上方「批准」禁用）。
- 绑定：`Transcript › SettledReply › {AllowedCommand, DeniedEdit, AnsweredQuestion, ExpiredRead}`；`Conversation › WorkspaceApprovals › {PendingLine › {PendingText, ReviewApprovals}, ApprovalConfirm › {ConfirmText, ConfirmActions › {ConfirmApprove, CancelApprove}}}`。
- 未画：待处理的审批／提问卡（现有 40 页与组件）、「有请求等待处理」跳转、「重新读取请求」、MCP 失败文字。
- 代码：`workspace_interactions_desktop.go:244-337,341-419`；`workspace_mcp_approval_desktop.go:83-106,145-170`；挂载 `workspace_composer_desktop.go:226`。

## 全局未画与已知差异

- 主页面 22 已画出「对话／轨迹」入口。独立轨迹视图（area-B §5）、每轮用量灰字行「输入 · 输出 · 缓存命中」、「加载更早记录」、英文「Jump to latest」、工具块（子 Agent 卡、待办卡、diff）、原生引擎英文审批面板，本轮均未画。
- 过程标题沿用 44 的样式（chevron 在右）。实现：已改为 chevron 在右、运行中前置 Loader，待真实窗口验收。
- 44 聊天过程（行为正本在 home-composer.md「执行过程的逐层查看」）实现：完成的过程标题「工作了 1m 26s」（耗时取产品历史提交时间：attempt 起点＝Turn 输入／自动 fallback／等待继续，终点＝Completed；只在该 attempt 最后一段过程显示，缺任一端只显示「已完成」），失败／停止／中断为「执行失败／已停止／执行已中断 · 耗时」，运行中「正在工作…」不计时；过程说明次要色；工具组「N 次调用 · M 次失败」（Code 图标，分页时「本页 …」），只有一个调用的连续段直接显示调用行、不再套一层「1 次调用」；调用行尾回执＝引擎报告的命令退出码「退出 N」（只有命令类，引擎未报告则不显示：Codex 与 Alva shell 回执有退出码，Claude Code、Pi 的命令没有）＋非成功状态＋调用耗时（ToolStart→ToolEnd 提交时间），失败行 danger；展开为 CodeBlock「输出」预览（复制所显示内容）＋「完整输出」（切到该调用的轨迹步骤「预览」页签；更长的原始记录在「原始内容」按 32KiB 一段「下一段／上一段」查看）。待真实窗口验收。
- 输入框占位只在功能相关页（50/55）改成实现文案，其余沿用组件稿「继续聊聊…」。

## 建议新增组件（未做，组件由 source/design_system.py 生成）

- Composer 增加 Context 部件（Model 前）及弹层配方；当前 56 为页面级复刻。
- Notice 增加可关闭部件（Close IconButton）；49 的降级提示为页面级组合。
- SubagentRow（或 TaskRow 增加多动作槽）：状态图标＋任务＋说明＋去批准／停止。
- 消息动作行（MessageActions）、队列行（QueueRow）、上下文状态行、HTML 结果卡、图表卡／表格块：当前都是页面级组合，复用度高时可沉淀。
- 图表系列色 Token（当前借用 secondary／accent）。
- 工具限制：组件副本的文字覆盖会折叠换行，CodeBlock 无法在页面上显示多行样例；52b/52c 的文件预览改为页面级等宽文本。
