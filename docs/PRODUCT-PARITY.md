# 桌面 Agent 日常任务对照

2026-12-04。选了三个日常任务作为起点：带着一组材料提问，在项目里完成一次改动，第二天回到同一个任务。下表把桌面端的行为落实到可以复演的动作。Alva 真实窗口的历史记录和本次自动化结果分开标明。[Alva 九条验收旅程](acceptance/JOURNEYS.md) · [此前的同题编码回执](acceptance/2026-11-22-交接.md)

## 一次发送多份材料

| 动作 | Cindy 与 ORCA 的依据 | Alva 当前行为与证据 |
|---|---|---|
| 连续贴两段长文本 | Cindy 的会话编辑器保存独立的粘贴片段，点开能修改并保存。ORCA 用原生聊天的草稿范围暂存每份粘贴文件。 | 草稿显示「文本片段 1」「文本片段 2」及对应首行。点开可前后翻段，单独移除一段会保留另一段和正文。点「编辑本段」可以改当前页，保存后原位替换所选附件，旧原件仍可读。用独立文档事务测试 Cindy 安装包中的片段编辑函数，改第二段、拒绝过期修改、移除第一段均可分别复现。 |
| 贴两张截图后切换会话 | Cindy 保存会话草稿和图片。ORCA 为图片创建独立预览，移除或退出时回收预览。 | 原图单独保留。切换 A → B → A 可以找回，长图可按原始大小滚到末尾，关闭后回到原输入位置。两张图中只删除一张再发送，回执只包含保留项。上轮已跑 MyGo Tester。 |
| 一次贴含两个 PNG 项的剪贴板 | 多个图片文件、分别粘贴的截图、单次粘贴的多个原始位图，是三种输入形式。竞品最后一种尚待前台复演。 | 本轮用独立的 macOS NSPasteboard 写入两个不同的 PNG，MyGo v0.9.1 的 Darwin 后端按顺序读回两份原始字节。在隔离的 Tester 中只接入这块原生剪贴板，向输入框发出一次粘贴命令，两份草稿原件均与对应 PNG 逐字节相同。普通 Tester 的有格式过滤路径只保留首个 PNG。系统前台快捷键仍待实窗核对。 |
| 先核对视频，再发送 | Cindy 的 FileLightbox 处理视频和音频。ORCA 已定位聊天附件上传、图片预览、通用文件预览入口，聊天草稿内视频能否直接播放仍待实窗确认。 | MP4 和 QuickTime MOV 按内容识别。点开所选视频停在第一帧，可播放、暂停、拖进度。删除用户选择的源文件后仍能从留存原件播放。macOS 解码器已实测，草稿卡当前显示名称、大小及播放图标。 |
| 核对两段音频 | Cindy 的附件查看器区分音频与视频。ORCA 的聊天内音频试听入口仍待定位。 | WAV 和 MP3 可分别从草稿点开试听，默认暂停，能拖进度，退出后释放解码器。两段录音及其草稿顺序保留。 |
| 混发两图、两个视频、两段文本 | Cindy 的会话编辑器维护附件集合，ORCA 按会话准备多条附件路径。本轮在 ORCA 安装包的上传适配器传入六条路径，用替身接收调用，核对顺序、会话与运行时归属。两款竞品的整窗发送与引擎回执仍待复演。 | 已跑两条入口。第一条分次贴图、成组拖视频、分次贴长文本。第二条一次拖入六个文件。删除外部源文件再点击「发送」，编辑其中一份粘贴文本后，SQLite 会话记录中的六个 ID 唯一，顺序、媒体类型、SHA-256 与最终选择逐件相符，消息正文仍是用户输入。 |
| 只读取被问到的材料 | 客户端加附件、引擎接收附件、模型实际读取属于三个可观测动作。竞品安装包能定位前两者的部分路径，未采集模型实际用量。 | Alva 保存原件，先给 Agent 名单、类型、大小和引用。Codex App Server 收到经过校验的原件路径及可用的文本派生路径，代理可按需打开。此次复核进程协议 fixture。六件混发使用本地 demo，真实账号对指定片段或帧的读取仍待独立实测。 |

**一次粘贴的边界**　Alva 优先读取剪贴板提供的文件列表，其次是 PNG，再处理普通文字。一次选多个文件可以混合类型。分别粘贴超过 32 KiB 的文字会形成多个附件，每段上限 8 MiB。普通短文本进入输入框。同一份草稿最多选八个文件及文件引用，一次粘贴原始 PNG 的总量上限为 20 MiB。音视频本地预览上限为 128 MiB。[输入处理](../apps/hub/desktop/workspace_composer_transfer_desktop.go) · [草稿捕获](../apps/hub/desktop/workspace_composer_files_desktop.go) · [引擎输入清单](../apps/hub/product/composer_file_submission.go)

**复核入口**　六份混发对应 `TestMixedAttachmentsRetainOriginalsInSendOrder`。文本翻页及定向移除对应 `TestDraftPastedSnippetsHaveIndependentLabelsPagesAndRemoval`。视频使用 `TestDraftVideosOpenSelectedOriginalPausedAndClose`，音频使用 `TestDraftAudioClipsOpenIndependentlyAndReleaseOnDismiss`。Codex 传输对应 `TestCodexAppServerTypedFilesUseOnlyOriginalAndTextPaths`。[输入与发送](../apps/hub/desktop/workspace_composer_transfer_desktop_test.go) · [文本](../apps/hub/desktop/workspace_composer_files_desktop_test.go) · [视频](../apps/hub/desktop/workspace_file_media_native_darwin_desktop_test.go) · [音频](../apps/hub/desktop/workspace_file_media_desktop_test.go) · [App Server](../integration/engine/process/codex_app_server_test.go)

## 从首次使用到找回工作

| 用户动作 | 参照产品中已定位的行为 | Alva 已有证据 | 要补的同题复演或差异 |
|---|---|---|---|
| J0 安装后双击 | 本机已安装这三款应用并可查版本。全新 Mac 下载与放行步骤本轮未重走。 | 本机 Debug 安装和校验有独立流程。J0 记录了对外分发公证的缺口。 | 在全新 macOS 用户或机器上走下载、首次启动和空首页。 |
| J1 让第一个模型可用 | Cindy 的 ProvidersSection 支持获取模型、手填模型及保存。ORCA 的引导可以把所选目录和默认 Agent 带入启动。Alma 是自带 API 的补充参照。 | Alva 11 月 22 日实窗中，从首次引导保存连接后返回原草稿并收到真实回复。 | 带 Key 首次输入错误，再修正，记录三端各需几步回到原稿发出首条消息。 |
| J2 运行中补充指令、停止和重发 | Cindy 区分排队、插话和停止。ORCA 将草稿粘贴、送入会话及超时处理分开。 | Alva 已有排队、插话与停止的实现。普通会话冷重开后继续问已有实窗回执。 | 在同一长回复里依次排队、插话、停止、编辑重发，再检查实际执行次数和顺序。 |
| J2 看聊天内的结果 | ORCA 的本地 HTML 对照稿能在聊天内切换两种布局，用户已给出实窗样例。Alma 安装包包含 generative-ui-block 和文档预览组件。 | Alva 已有 HTML 内容块、展开时保持阅读位置、同窗单个活动预览的控件回归。 | 用同一份高度会变化的 HTML，把三端都滚到最底再切换两次；记录上边缘、滚动位置和按钮可达性。 |
| J3 从工作区读文件、修改、审阅 | Cindy 的 ReviewTabBody 区分暂存、未暂存、文件及提交 diff。ORCA 的运行时 Git diff 和逐行评论有各自入口。 | Alva 实窗完成修复小项目、一次授权写入、独立运行失败和通过的测试、重开查看改动。已实现只读 Git 和保存点。 | 审批前看拟议差异，批准后查看实际改动，再撤销该轮并逐字节比对，记录三端能在哪一步看到变更。 |
| J3 整理右栏、查看完整输出 | Cindy 的资料标签有单项、其他、全部、中键关闭。ORCA 的通用文件预览按路径及执行主机定位。 | Alva 的四项标签操作见 12 月 2 日记录；工具「完整输出」已定位到对应工具结果，交接历史有可关闭的弹窗。 | 固定两个同名文件、切后台标签并关闭其他标签，返回后核对草稿焦点与阅读位置。 |
| J4 拒绝写入、回答问题 | Cindy 的会话页将权限响应与计划审阅分别提交。ORCA 的结构化问题卡包含多选、提交与跳过。 | Alva 已实窗拒绝一次写入并核对三个文件原样；持久化问答、多个请求消失后的焦点归属有回归。 | 在两个待处理请求间切换，拒绝写入、只回答其一，重启后检查余下的请求和权限。 |
| J5 找回旧任务 | Cindy 有归档与取消归档。ORCA 的历史弹窗保留 worktree、聊天标签及初始搜索词。 | Alva 已实窗冷重开同一项目并追问；消息搜索支持从命中位置进入，源代码有长会话分页。 | 在有同名任务的两个工作树中归档一个，重开后搜原消息，返回原工作树和消息位置。 |
| J6 本机 Agent 中断后续做 | Cindy 会话有重连、重试及 Codex 路径。ORCA 的 Codex 重启携带账号选择，恢复失败区分目录丢失和提供方启动失败。 | 本轮跑过 Alva 的 Codex App Server 原会话身份、停止和文件输入协议测试。较早的实机子流程见 Hub 对齐记录。 | 用真实账号给两个会话分别发材料，停止其中一个，冷启动后核对会话归属和原件。 |
| J7 找到设置并修改 | Cindy 可以索引到具体设置控件。ORCA 按标题和关键词区分精确、前缀与子串匹配。 | Alva 索引八个分类中的 25 个固定控件。鼠标选「改动保存点」可滚动到该开关并聚焦，原值保留。键盘搜「字号」按回车可聚焦字号选择器。Esc 恢复导航。 | 动态添加的服务器及模型行尚未逐项索引。仍待三端在真实窗口里从搜索、修改、保存走到另一窗口核对生效。 |
| J8 看到失败后恢复 | Cindy 区分重试未发消息与队列发送。ORCA 的恢复路径保留未确认状态，会给不同失败原因提供引导。 | Alva 已有键失效、外部引擎停止、失败后保留草稿的局部测试。 | 注入断网、密钥失效、项目目录移走，恢复后让用户显式重试，核对不会重复执行写入。 |

工程入口包括[历史验收及工单](acceptance/JOURNEYS.md)、[右栏对照](ROADMAP.md)、[模块级差异](HUB-FLOWS.md)、[设置分类搜索测试](../apps/hub/desktop/workspace_settings_desktop_test.go)和[HTML 阅读位置测试](../apps/hub/desktop/workspace_html_blocks_desktop_test.go)。

## 其他工作流

| 动作 | 可追溯的对照 | Alva 复核及后续动作 |
|---|---|---|
| 只停止一个 Agent，队列恢复后按顺序继续 | Cindy 的 `SubagentsBody` 有按运行 ID 停止或查看结果的操作。ORCA 有 `open-orchestration-worker` 和按 worktree 的 orchestration 索引。 | 本轮用桌面控件复核 Worker 停止等待真实执行结束，队列保留；重开显式执行时仍能取到同一附件与 Skill。三端应分别测试子 Agent 与独立 Worker 的停止归属。 |
| 群聊中断后继续同一轮 | Cindy 的 `BotGroupChatView` 有成员、轮次、继续入口。ORCA 有独立的 `BotGroupMembersDialog` 和群聊记录组件。 | 本轮复核 Alva 待处理群聊重开、显式继续和结果发回。三端群聊中退出再恢复后的参与成员与消息顺序待实窗复演。 |
| 修改自动化，找到某次运行 | Cindy 安装包有 Cron 时间描述和计划任务执行模块。ORCA 的 `AutomationsPage` 有自动化筛选、运行历史和按目标运行时编辑。 | 本轮复核 Alva 的设置保存冲突保留草稿并可重开已提交版本。三端下次以同一重复任务检查暂停、重开、找回最近一次运行。 |
| 停止和重连服务 | ORCA 暴露 SSH 目标管理及远端运行时描述。Alva 的 Gateway 有独立的监听器及启停生命周期。 | 本轮复核旧界面的停止操作无法停止随后启动的监听器。SSH 工作区与 Gateway 各按自身连接方式验收；仍需分别走断开、失败、重连。 |

这些局部结果来自 [Worker](../apps/hub/desktop/team_desktop_test.go)、[群聊](../apps/hub/desktop/workspace_companions_wait_desktop_test.go)、[自动化](../apps/hub/desktop/automation_desktop_test.go) 与 [Gateway](../apps/hub/desktop/gateway_desktop_test.go)。四项完整的三端实窗对照仍待复演。

## 桌面其余功能逐项对照

页号沿用 Alva 的桌面验收清单。下表按用户要完成的动作归并同一流程的页面变体。Cindy 和 ORCA 栏给出本机发行包中能定位的实现或入口。看得到入口、能操作控件、操作后得到正确数据，分别需要不同证据。下表最后一栏记录尚待同题验证的行为。Alma 在文件预览和生成式界面两处作补充参照。[逐页控件及测试入口](acceptance/PAGE-TESTS.md) · [跨页面业务与回执](HUB-FLOWS.md)

| Alva 页面与动作 | Cindy 0.1.143 | ORCA 1.4.287 | Alva 当前行为及差异 |
|---|---|---|---|
| S1、21 · 切项目、新任务和工作树 | 会话可归档、找回，WorktreeRecycleCard 另管工作树回收 | WorktreeJumpPalette 切工作树，WorktreeCreationPanel 创建工作树 | Alva 分项目和工作树列会话，保留未读与待处理状态。两棵同名工作树间跳转、返回时焦点落点待同题复演。 |
| S2、41 · 添加附件、选择输入方式 | 会话编辑器含独立图片与文本片段，VoiceInputSection 另管语音 | 草稿暂存附件，DictationController 管听写 | 多材料结果见上表。Alva 有语音输入入口，三端用真实麦克风中断、恢复以及草稿去重待实测。 |
| 23、24、25、26、45 · 创建及修复连接 | ProvidersSection 获取模型、手填及保存，另有 ProviderShareLinkDialog | OnboardingFlow、native-chat-providers 为引导和聊天供应方入口 | Alva 支持预设及自定义连接。读取模型目录与实际发出生成请求可分别检验。分享一份连接配置、导入后哪些字段需要重填，尚未找到三端等价流程。 |
| 39、42、43 · 选模型、调参、手动加模型 | 模型分组、辅助模型、子 Agent 模型有独立设置组件 | 可定位聊天供应方及账户使用量，逐模型分组设置待核实 | Alva 有模型参数、可用模型选择和手动添加。按场景分别指定模型、切换后是否沿用上一轮参数仍待同题实测。 |
| 22（含窄窗）、46 · 聊天与右栏共存、切标签 | FileBrowserBody、TerminalTabBody、BrowserTabBody 各占一个标签 | TerminalPane、浏览器标签菜单、文件预览分别有入口 | Alva 可收折两栏、固定及关闭资源标签。右栏网页阅读器展示正文和链接。终端输入、网页表单交互与阅读器是不同操作，需分别比较。 |
| 47、47b、48、49 · 编辑重发、看旧版本、分叉 | 会话实现含 fork 与未发消息重试 | NativeChatCliForkMenuItems 及 native-chat-cli-fork-run 有 CLI 分叉入口 | Alva 有回复动作、消息版本和分叉会话。从非最新版本分叉时，上下文和附件归属需要用同一对话核对。 |
| 50、51 · 运行中排队、插话、停止、继续 | steerQueuedMessage、retryUnsent 区分不同发送意图 | 原生聊天含恢复失败处理及终端会话恢复入口，插话何时生效待测 | Alva 队列及恢复有持久化测试。应在工具写入期间停止，逐端对照终止生效时间、部分输出及队列是否重复执行。 |
| 53、54 · 读表格、图表，操作聊天内 HTML | 发行包含 xychartDiagram，交互 HTML 的相同输入待复验 | 有图表渲染资源和用户提供的聊天内 HTML 实例。Alma 有 generative-ui-block | Alva 有图表与 HTML 内容块。在最底部和中段各展开同一块，检查原阅读位置和返回焦点，仍需实窗。 |
| 56 · 查看本次会话剩余上下文 | CompactionSection 和 UsageHistorySection 分别面向压缩和用量 | NativeChatAccountUsageDialog 展示账户额度；单会话剩余上下文需另查 | Alva 有会话上下文面板。需用同一模型比较已知容量、未知容量和压缩后的显示。账户额度另计。 |
| 44、55、55b · 找到一次工具或子 Agent 的完整输出 | SubagentsBody 按运行定位子任务，可停止或看结果 | 原生工具行、AgentsOrchestrationVisual、打开 Worker 各有入口 | Alva 支持从工具块定位完整结果、打开子会话、返回聊天。待比对两个同名并发调用时是否选中正确的一次。 |
| 40、57 · 回答、跳过、批准或拒绝 | 权限响应与计划审阅有各自回调 | NativeChatStructuredQuestionCard 支持多选和跳过 | Alva 请求绑定具体执行，拒绝写入有实窗记录。多个同时等待时，仅回应一项后重开，另一个请求应仍可处理。 |
| 52、52b、52c · 看拟议改动、实际改动、撤销本轮 | ReviewTabBody 区分暂存、未暂存，含文件、提交、分支差异 | DiffViewer、ImageDiffViewer、DiffCommentCard 分别承载文本、图片与评论 | Alva 有工具 diff、只读 Git 和保存点撤销。图片前后对比、逐行提交评论在此次核对的 Alva 入口里未找到。 |
| 59、59b、59c、59d · 定位文件、查找、继续读取 | FileBrowserBody、useFileTree、PdfPreview | QuickOpen、file-preview 及 PDF 缩放偏好 | Alva 有按名/路径查找、分页读取、原文查找和二进制提示。内置右栏渲染器为文本、Markdown、图像、音视频及二进制。Alma 另有 PDF、Word、Excel、PPT、ZIP 专用查看器；Alva 尚无对应内置阅读器。 |
| S3、31 · 设置搜索、外观和键盘操作 | 设置搜索指向控件，KeyboardShortcutsSection 单列快捷键 | 搜索按匹配程度排序，另有 editor-shortcuts | Alva 搜索可直达固定控件，本窗预览外观、保存后跨窗生效。快捷键自定义、冲突提示与恢复默认需单独核对。 |
| 32 · 管理插件、工具、Hooks 与 MCP | PluginManagementLayout、BuiltinToolsSection、McpServersSection | PluginsPage、PluginPanel、McpServerSignInDialog | Alva 能配置 MCP、扩展和界面插件。关闭渲染插件后已有块的回退，以及 MCP 登录过期后恢复连接，待三端同题验证。 |
| 33 · 安装 Skill、管理规则与项目记忆 | SkillhubMarketListView、MemorySection | SkillsPage、skill-share-link | Alva 有项目 Skill、可选规则兼容和按工作区管理记忆。市场发现、分享、导入及按项目禁用是不同步骤，目前仅能确认两款参照产品的相关入口。 |
| 34、35 · 管存储、导出、设默认权限 | StorageManagementCard 和会话权限响应 | SSH 运行时和权限引导分开，导出范围待核实 | Alva 可统计数据、选择会话导出并设新任务默认权限。缺少三端导出同一含附件会话后对原件、消息版本和权限范围的逐件比对。 |
| 36 · 启停 Gateway | 已定位供应方配置，未取得提供本地监听服务的证据 | SshTargetCard 管远端目标；本地模型 API 服务待核实 | Alva 管理本机模型 API 的地址和启停，有旧页面无法停止新监听器的回归。SSH 会话不能作为这个功能的通过证据。 |
| 37、38 · 接入测试、模型及工具评估 | 已定位供应方模型获取和历史用量；同等评测入口待核实 | 已定位运行诊断；可重复的模型评测入口待核实 | Alva 可预览计划、运行并追踪每次尝试，涵盖接入、模型、工具及 Agent。两款参照产品尚无同题评测回执。 |
| 58、58b、58c · 看运行状态，只停选中任务 | SubagentsBody 可按运行 ID 操作 | AgentsOrchestrationVisual 展示编排，另有运行资源状态组件 | Alva 有运行列表、停止确认、空闲态。辨别子任务停止、整个 Worker 停止和仅关闭观察页，是这组对照的验收条件。 |
| 27、28、29、30 · 配伙伴、建群、继续群聊 | BotGroupChatView 有成员、轮次、继续群聊 | BotGroupMembersDialog、BotGroupTranscriptOwner、BotShareFlow | Alva 有伙伴会话、配置和群聊恢复；一位成员中断后其他成员是否重复发言，三端仍待同题运行。 |
| 自动化、路由、Team · 从配置找到具体执行 | 有计划任务模块、群回合、按 ID 的子任务 | AutomationsPage、AutomationBotEventsField、编排视图 | Alva 有自动化、路由、Worker 队列和群聊。定时任务和手动任务同时到达时应能分别找到运行记录，并能单独停止。 |
| 历史、交接、Inspector · 从聊天查看记录再返回 | 会话归档和 BotHistorySessionView | agent-session-history-modal、原生聊天工具行 | Alva 有历史交接弹窗和执行记录。工具完整输出、查看交接和找回旧会话分别核对来源消息、返回位置与键盘焦点。 |

最影响日用的三个差异可以独立复验。其一，把同一份 PDF 或表格拖进项目，从右栏读到指定页或单元格，Alma 有专用查看器，Alva 当前显示通用预览。其二，同一张图片改一个区域后打开 Git，ORCA 有图片差异查看器，Alva 的现有审阅以文本差异为主。其三，在两棵同名工作树各发一条消息，从历史搜索返回其中一条时，要同时核对工作树、消息与焦点；Alva 有单项测试，三端实窗结果仍待取得。[右栏预览注册](../apps/hub/desktop/workspace_preview_plugins_desktop.go) · [Git 审阅](../apps/hub/desktop/workspace_git_desktop.go) · [导航验收](acceptance/PAGE-TESTS.md)

## 参考版本如何复核

- **Cindy 0.1.143**　安装包 `cindy-source.json` 记录 `e125ce6219d3b53b3645326180a597a96937e632`。本次查看 `app.asar/.vite/renderer/main_window/assets/` 中的 `CCAgentSessionView-3gGLCvW_.js`、`FileLightbox-dOEEZrcL.js`、`ProvidersSection-MIqjemgc.js`、`ReviewTabBody-AL2W3WFH.js` 和 `ComputerUseSection.settings-search-DU1YsAz7.js`。
- **ORCA 1.4.287 arm64**　安装包 `orca-local-build.json` 记录 `010d60b4e557381473bb7667f1f8d689e183b1ba`。在 `app.asar.unpacked/out/renderer/assets/` 搜索 `stagePastedText`、`releasePreview`、`prepareNativeChatSessionAttachmentUpload`、`NativeChatStructuredQuestionCard`、`agent-session-history-modal`、`runtime-git-diff-client`、`native-chat-resume-failure-guidance` 和 `settings-search-B4yaqrn1.js` 可定位上述路径。
- **Alma 0.4.573**　版本来自安装包 Info.plist。此次辅助核对 `Resources/renderer/assets/generative-ui-block-BkqZY5iE.js`、`PdfPreview-CKl1YAZh.js` 和 `ExcelPreview-CtIsQB0p.js`。首次配置沿用此前按官方指南记录的流程。[首次配置参照](acceptance/JOURNEYS.md)
