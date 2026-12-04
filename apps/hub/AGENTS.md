# L7 · Hub product supervisor
> Durable HubSession/EngineBranch/Turn/Attempt 产品监管，不是 native Agent records 的第二权威。
## 地位
本包只依赖 engine contract 与标准库，具体 adapter/SQLite/UI 在外层装配。
## 逻辑

AEP产品快照仍由程序选择组件：显式interpreter供JS/Python，空interpreter供manifest验证后的嵌入式WASIp1；核心只做有界纯值验证，不读取manifest或启动runtime。
产品先认领耐久 Turn/Attempt，再执行引擎；自动 fallback 串行、固定同一Turn，显式账户/计费授权快照且只有 startup/rate-limit、无可能副作用才可用。Stop 不重放。EngineBranch 保留 native identity，手动切换可返回旧分支；Hub 交接快照在既有引用之外按预算携带同一可见对话的部分原文与命令结果。
ActiveExecution只读当前物理owner的不可变身份（本次准入的初始Attempt ID，fallback内不变，同Turn恢复后换新身份）；StartOnBranchOwned/ResumeWaitOwned从原子准入直接返回该身份，快速完成后不另行发现替换owner。CancelExecution在原control/mu锁序内校验该身份再取消，迟到操作不取消替换owner，原Cancel入口共用实现。CancelAndWait在Runtime内捕获实际owner并等待其exited，覆盖尚无身份的准入；CancelExecutionAndWait保留UI已观察身份，拒绝替换owner。超时不释放owner，Worker Stop先冻结下一pump认领再join独立等待续轮，旧ID拒绝后原FIFO可继续。未完成准入返回active但空身份，实际Execute收尾前不释放owner；不是新的持久状态或权限。
ActivePermission只冷读真实ready owner的execution/attempt/engine/native四项binding，不制造pending或native身份；RespondPermissionBound按原control→mu锁序逐项重验，拒绝替换owner和同run fallback的新attempt/engine/native。普通RespondPermission复用同一分派；native产品在首次Detail读取前冻结binding，旧Alva审批不能重新发现并授权外部引擎。
等待通过独立WaitStore端口装配，ExecutionStore仍六方法；挂起结束实际Attempt但不结束Turn。同Turn显式继续认领新Attempt、无新prompt/handoff且禁止fallback；结果只保存不执行。普通输入、路由与next-turn配方在waiting时冻结。
Settings.PlanMode是产品下一Turn纯值；独立SetPlanMode只改该值并保留其他批准。实际只读Guard与可选进程集成收敛由bootstrap消费，存储统一Attempt事务拒绝Plan外部引擎准入（含fallback/Worker/自动化），不扩Runtime六方法执行依赖。开关Plan不改权限档。
新任务默认权限档是AppSettings.DefaultPermission：属于会话可覆盖的应用级意图（每个会话自己保存的档就是覆盖），创建会话时在同一事务复制一次，之后改默认不影响已有会话；它是执行政策，不进外观PreferencesStore。
桌面文件面板负责 Markdown 排版、原生图表与 Mermaid、源码高亮、图片与音视频预览和字节视图，读取与二进制字段解析复用 [projectfiles](../projectfiles/AGENTS.md)。

桌面开发者页可从本地文件打开独立评测工作台，也可显式导出当前 T06 审计视图。对应控制在 [desktop](desktop/AGENTS.md)，评测和 HTML 由 [apps/developer](../developer/AGENTS.md) 提供。

## 约束
Runtime仅消费六方法ExecutionStore；设置/浏览由实际产品consumer要求，SQLite实现及事务不拆分。
隐含上限（runtime.go）：每个Turn最多8次Attempt（含fallback）；整个Hub最多64个同时准入的运行，超出报预算耗尽；每个Attempt最多64个待处理的审批/问答，重复或超出即失败。Turn的prompt上限：HTTP入口32KiB（server）、存储64KiB（sqlite）。
应用外观走独立PreferencesStore，聊天字号与阅读间距（行高/段落/轮次映射）沿同一纯值政策和CAS保存，控制几何独立；应用默认模型（Preferences.DefaultModel，可比较的ModelRoute，零值=自动）也在这里：它只决定没有自带路由的新任务起点，不是执行依赖，Runtime从不读取；选项/默认/合并校验集中preferences.go；不混入按会话的SettingsStore或执行依赖。界面拥有草稿，共享PreferencesService只发布成功提交的revision，存储端在原子事务内复用同一政策。
产品 ID 永远不等于 native ID。UI 只观察已提交产品历史，不拥有执行取消。可恢复 Error 不释放 active；唯一 Completed 收尾。SQLite产品store在子包，与native session.sqlite隔离，不读旧Rust DB。
引擎回调在产品层串行提交；首次校验/持久化错误锁存，adapter忽略错误或后补成功也必须失败且不fallback。Execute返回后关闭回调准入，迟到回调不能修改facts。
同键（Kind/ID/SessionID）纯文本增量在eventMu下合并，每条原始增量仍立即校验；不超过16KiB、约250ms提交一行，非增量事件先flush再提交，顺序不变。独立100ms时钟保证模型停顿时已收文字最晚一个窗口可见；Execute返回后先join时钟再flush剩余缓冲，最后关闭准入。
Completed后的真实Execute返回错误也不能让Turn成功或fallback；原始engine事件保留，产品记录execution_owner_failure并失败收尾，不能用早到事件覆盖owner错误。
NativeOwnerResolver是产品存储的显式只读路由契约；ErrNotFound统一缺失对象语义，不泄漏SQL实现。Runtime仍仅要求ExecutionStore六方法，不因Service的完整profile扩大执行依赖。

## 业务域清单

Git 查看图片改动时提供两个版本的原始编码数据，桌面端在后台比较后绘制实际变化。桌面项目文件的 PDF 与 Excel 预览与原始字节视图共用同一已固定版本。
| 文件/目录 | 职责 |
|---|---|
| connections.go | 独立连接/模型DTO、秘值隔离、CAS编辑与revision路由；路由身份只含（引擎、连接ID、模型ID）：改名/换Key/加请求头/移端点不改路由，revision与端点在执行时由RouteResolver取最新并审计；可选RequestID创建/恢复端口和不可变脱敏回执，不扩大执行存储；DefaultCatalogURL按请求地址推出同源模型目录，认不出的形状返回空而不猜；API Key可选：编辑时没有Key（新建未填或明确清除）即无认证，原有Key在存储中缺失仍报错；ConnectionModel 的上下文窗口分目录明确声明（CatalogContextWindow，优先）与运营者手填（ContextWindow），0=未声明、1Ki–100Mi 外拒存，DeclaredContextWindow 按此取值；多Key：有序Keys（至多8，KeyHints只露末4位且短Key为空）由ReplaceKeys+ConnectionKeyEdit{Keep,Value}整体重排/增删（与APIKey/ClearAPIKey互斥，Apply为唯一编辑政策），旧单APIKey语义不变；ConnectionTest/ConnectionKeyTest与可选ConnectionTestStore保存最近一次目录测试及其revision |
| connections_keys_test.go | Apply多Key重排/删除/新增/保留、越界与超限、互斥编辑、脱敏提示与旧单Key编辑回归 |
| connections_catalog_test.go | 各协议请求地址推出同源目录、拒绝带凭据/查询/非HTTP(S)，推出结果必过同源校验 |
| goals.go / goals_test.go | 不可变目标事实、项目/会话范围、RequestID幂等回执与独立存储/范围cursor分页插口；创建不执行 |
| model_preferences.go / model_preferences_test.go | 连接/模型稳定收藏键、Agent偏好、参数校验/能力准入及独立revision；Attempt冻结不受后续编辑影响 |
| session_model_options.go | 当前会话按账户/模型的独立CAS覆盖、显式清除与深拷贝；下一新Turn生效，挂起续轮沿用原Attempt |
| companions.go | 稳定伙伴Profile、固定Skill来源、群成员/范围快照与隔离会话；独立mutation及可选删除历史/keyset浏览插口，不扩大ExecutionStore |
| companion_skill_scope.go | 实际伙伴Skill装配的有界固定来源/SHA允许列表；nil普通会话与明确空限制区分，普通配置导入不得扩大 |
| workspace_views.go | 逐会话资源标签/顺序及左、上、下分组选择、来源身份、查询/分页/滚动及有界宽度偏好CAS；记录 Git、浏览器、后台进程、后台 Agent、仅凭分支及相对路径定位的 git-file 删除项、记录仓库相对路径及比较侧的 git-diff、按工具块ID+历史序号定位的tool-diff等标签位置，纯观察位置不授予执行权 |
| git_review.go | 桌面只读审阅与独立后端写入的 Git 纯值合约：GitReviewStatus（分支/HEAD/上游ahead-behind、进行中的合并/变基、≤500条GitChangedFile及全量计数、暂存集+HEAD指纹），列表可选返回各侧实际文本行统计GitLineStats、GitFileDiff（有界两侧，二进制/超大/符号链接/子模块只给摘要）、GitCommitReceipt；GitReviewSource/GitReviewSessions端口、路径/说明/指纹校验与ErrGitReviewNotRepository；资料栏使用只读状态与差异。后端保留暂存、取消暂存与显式提交，无 push/pull/merge/rebase/reset/丢弃/切分支 |
| navigation.go | 独立可选只读workspace目录/精确子会话分页与全库有界自动化索引；已存路径位置过滤不冒充项目来源事实，不扩大ExecutionStore或创建会话；普通侧栏另有OrdinaryNavigationStore，按归属排除开发会话；全局PageSessions仍可检索，ExecutionStore不增加读取职责；可选LastSessionStore只存一个「上次显示的会话」视图位置（空=新任务页，ValidLastSession限长），读取不选中/恢复/执行任何东西 |
| navigation_attention.go | 可选有界侧栏活动读取与已读回执：返回会话状态、活动 Attempt 身份、首次使用基线后可见版本的最新未读助手回复序号与未归档标签归属；写入只保存实际查看的回复身份，不变更历史或执行 |
| developer_workspaces.go / developer_workspaces_test.go | 显式Repository、approved Git实时Worktree与conversation-tab纯值DTO/端口；tab/derived home draft身份跨worktree全局归属且归档不释放，scope/revision/active/archive；开着(未归档)的tab最多1024、已归档另有4096存储保护上限，关闭即归档并释放名额，首Send只原子绑定一个真实Session，不接管ExecutionStore或资源Tabs；ConversationTabOwnerStore按Session查回归档owner；Unavailable仅为删除事实的只读投影、不写入第二份删除事实 |
| turn_changes.go / model.go（Turn.Changes） | 可选普通Turn工作区前后快照、文件变化与revision事实；skipped状态（只留原因，首条且终态，存储同事务追加TimelineTurnChangesSkipped提示）与TurnChangesSkip（超出保存点上限/证据存储满时这一轮照常运行、不记保存点）；独立TurnChangesStore/Recorder，不扩大ExecutionStore；RuntimeOption由bootstrap显式装配，原生事实/工作区外副作用不在撤销范围 |
| composer_drafts.go / composer_drafts_test.go | home/会话逻辑范围的共享手动输入、显式引用回执与单调revision CAS；首次创建身份独立原子插口，清空保留版本，不执行、过期或删除原件；可选Options保存路由/计划/权限意图并深拷贝，不能代替下一Turn准入与宿主批准 |
| composer_files.go | 首会话前不可变本地文件catalog、显式来源scope与分块SHA DTO；独立只读ownership插口读取真实home→session grant，原件不重归属，ID/URI/hash不代替会话授权 |
| runtime_options_test.go | 冻结参数传给真实adapter、配置能力不支持时零Execute |
| permissions.go | 产品Ask/Auto/Full值与校验；Settings仅保存下一Turn意图，真实宿主执行政策不进入SDK |
| model.go | 产品事实、分开的ExecutionStore/SessionStore/SettingsStore与产品Store组合接口与版本化交接索引；HistoryEntry.TurnSequence读取时填充、不写入事件；等待继续/放弃与Alva审批已决定(approval_settled，每attempt最多256条，带工具展示)的时间线kind/ApprovalSettled值及可选ApprovalSettledStore端口供消息流投影；RouteKey对连接路由归一化（旧值 connection:<id>@<n> 照常命中），RouteResolver/RouteFacts与可选RouteRecorder/FallbackNotifier/TurnRecoverer端口；分支身份=（会话，引擎），同引擎换模型复用分支与原生会话；NotStarted（空状态）表示会话还没跑过Turn、没有结果可显示，首个Turn把它变为Running |
| preferences.go / preferences_test.go | 应用级固定面板类型、外观与左栏折叠/有界宽度DTO、三组选项与唯一纯值政策、稀疏revision CAS端口；消费者修改选项不改变共享校验，布局不覆盖独立外观；DefaultModel为应用默认模型（ModelRoute/RouteOf：Target去掉逐轮授权与能力字段，按RouteKey匹配；零值=自动，指向占位或已退役demo路由拒存；PreferenceUpdate传零值指针即清除） |
| wait.go | 可选WaitStore、分支最近Turn观察、显式同Turn继续与输入冻结政策，不增加SDK状态 |
| search.go | 全局消息搜索契约：可选MessageSearchStore（有界页SearchMessages、可续传BackfillMessageIndex、≤256个会话的ArchivedSessions）、keyset游标（Before=产品历史序号，0=最新）/命中（会话标题、目录、归档标记、序号锚点、角色、片段与高亮区间、时间）/进度DTO；纯函数ParseMessageQuery（≤256字节、≤8个词、去控制/格式字符）、MatchMessage（每个词都要出现，忽略大小写）与MessageSnippet（首个命中附近约120字的单行片段、两端省略号）；只搜已提交的用户与回复正文，不含工具输出与私下推理 |
| runtime.go / runtime_identity_test.go | ActiveExecutions/ExecutionView：跨会话的实际执行owner内存拷贝（会话、执行身份、当前引擎与原生会话，含未提交准入），不读存储、不启停；独立Descriptor/engine registry、串行执行与流式增量合并写入、绑定实际owner身份的取消/审批与授权fallback；fallback只服务当轮（不改活动分支）、执行前经RouteResolver复验、跳过/切换失败写fallback_unavailable、过长错误先经注入的SetErrorRedactor脱敏（bootstrap接platform/storage/redaction，hub不直接依赖）再保留4096字节前缀并带截断标记；ModelPreferenceKey对连接路由按（连接ID，模型ID）取键，与RouteKey一致、FinishTurn失败后重试interrupted或下一条消息先RecoverSession；权限四项binding原子分派、同run fallback拒绝旧审批及准入/替换/取消收尾身份回归 |
| runtime_coalesce_test.go / export_test.go | 1000增量合并且逐字节一致、穿插工具保序、停顿期内可见、契约拒绝与持久化错误锁存后零写入；仅测试可调短合并窗口 |
| descriptor_test.go | 第五engine声明/不可替换、纯冷读与snapshot切片隔离、关闭后拒绝注册 |
| settings.go / aep.go | next-turn私有MCP（本地进程或远程Streamable HTTP：地址/请求头/认证无或OAuth，OAuth要求https、loopback除外）/AEP snapshot、native SubAgent及项目兼容配置文件的opt-in纯值与预算，不引入protocol/进程依赖 |
| app_settings.go / app_settings_test.go | 应用级能力意图（MCP/AEP/工具/Hooks/浏览器/媒体/子Agent/记忆）、新任务默认权限档DefaultPermission（只在创建会话时复制一次，已有会话保留自己的档，空=Ask）、按工作区+配置指纹的批准事实（可按工作区或全部列出）与唯一ResolveSettings：会话覆盖（含旧会话已有配置）优先，否则应用意图仅在精确批准的工作区运行；应用设置落盘不含批准位 |
| tools.go | Shell/Web显式配置、独立access批准与Planning/Notebook/Interaction/Utility下一Turn可选开关纯值 |
| commands.go | lifecycle Hooks/diagnostics明确argv/env/timeout与独立host批准纯值，禁止内核进程政策 |
| media.go | 默认关闭媒体工具、两条显式decoder路径和独立host批准纯值，不推测模型视觉能力 |
| browser.go | 默认关闭browser的明确exe/env/headless/proxy/timeout与独立host/network批准纯值 |
| workspace.go / workspace_test.go | 有界公平workspace共享/独占租约、actual admitted lease可显式retain至后台physical reap；seal拒绝late retain，不重排reader造成writer死锁 |
| workspace_action.go / workspace_action_test.go | 显式文件mutation复用双方workspace独占租约、Runtime关闭真实取消/join、重叠路径去重 |
| team.go | Team/Worker/Task及原branch pin；可选ComposerWorkerDraftStore保存冻结文件/Skill与原始手动正文，复用原FIFO/执行owner，不扩大TeamStore |
| team_snapshot.go | handoff的真实Team/Worker/head/last outcome小索引，不转移正文或native日志权限 |
| worktree.go | Worker私有工作树binding、固定SHA/path evidence、revision/adoption/明确删除审阅及removed/unknown纯产品事实合约 |
| team_runtime.go | FIFO任务同事务认领并复用唯一Hub Runtime执行owner |
| automation.go | 默认暂停、固定branch/route的本地计划事实与独立AutomationStore，同普通Turn原子准入而非第二runtime |
| local_engines.go / local_engines_test.go | 用户明确「使用本机账号」启用的本机Agent CLI纯值：LocalEngine（vendor、绝对command、运行所需PATH、CLI自己的配置目录——Codex的CODEX_HOME、Pi的PI_CODING_AGENT_DIR、Claude在本机HOME下自行解析的~/.claude、Antigravity在本机HOME下自行解析的~/.gemini/antigravity-cli——、transport与Codex原生默认策略，不含凭据）、LocalEngines（revision CAS）、LocalEngineCandidate检测结果与独立LocalEnginesStore插口；DefaultLocalEngine给出与--codex-*旗标相同的默认值；不扩大ExecutionStore |
| workspace_features.go / workspace_features_test.go | 「Git 与改动保存点」应用级纯值：WorkspaceFeatures（revision CAS；GitAccess=用户确认批准的绝对Git可执行文件+显示版本+批准时间，空即关闭；TurnChanges保存点开关），即--git-executable+--git-host-approved与--turn-changes的设置版；GitCandidate检测结果（NeedsCommandLineTools表示只有macOS /usr/bin/git占位程序）；独立WorkspaceFeaturesStore插口（不放进AppSettings：后者静止时永不保存主机批准且会复制进会话覆盖）；不存凭据 |
| localcli | 本机CLI与Git可执行文件定位与GUI PATH解析（登录shell的PATH变量+常见安装目录），在该PATH下`--version`跑通才算检测成功；Git优先真实安装、从不运行macOS /usr/bin/git占位程序；不读CLI/Git配置/登录/会话 |
| sqlite | migrations.go 在恢复前完成事务迁移与校验；私有耐久产品store、事务认领、历史、外观singleton原子迁移/CAS与崩溃修复；消息全文索引（FTS5 trigram 管≥3字的子串，另一张单字 CJK 索引管任意长度的中日韩词，都随消息同事务写入、后台有界回填）；保存点skipped记录与其消息流提示同事务写入 |
| product | UI无关L7共享服务（含应用级新任务默认权限与工作区批准列表/撤销）、消息流内容块投影/字节有界窗口与窄TranscriptService、工具事件Display→ToolView折叠（不认工具/引擎名）、审批与问答块（两条交互路径合成一个视图、统一回答入口）与attempt用量块、图表与表格数据块及HTML块格式/严格解析与唯一模型说明（HTML块另含离线预览文档与CSP/内容规则）、执行轨迹窄TraceService/TraceWindow（Inspector元数据分页、配对、产品轮次锚点、时间轴排布）、子智能体只读对话SubagentTranscriptService（子会话原生记录经引擎EventInspector有界分页，复用同一消息流窗口与投影）、独立应用外观owner、真实文件/历史/Inspector/Skill与SDK配方；路由准入及显式fallback政策共用一份；附件/项目引用按显式DraftID/版本集合重验及精确消费，伙伴删除索引与完整只读分页；数据与存储的会话导出（ExportConversations：当前或全部会话、Markdown/JSON，按128条分页前向读取，只含可见文字与工具一行摘要、附件名）与存储占用（StorageUsage有界目录统计，只读不清理）；当前Turn子智能体面板（TurnService.Subagents/StopSubagent与纯函数ProjectSubagents，只读owner内存与已有块，按执行身份只停一个子Agent并join） |
| bootstrap | Hub共用实际装配和安全关闭，图表格式说明在装配期送入引擎（Alva插件提示、Claude追加式系统提示；Codex/Pi的通道会替换用户配置故不注入），Connections以精确revision进入独立Developer目标源，显式CLI配置路径来源与实际adapter一致；已保存的本机CLI选择与--codex-command等旗标走同一外部引擎注册（旗标优先），启用可在运行中生效；MCP/AEP等exact attempt资源重试与facts释放顺序，desktop/server不各造recipe；ownedRunner把本attempt的根subagent插件暴露给执行owner（Children/StopChild，声明ChildControl） |
| desktop | 草稿内图片可辨认、放大和单独移除。粘贴片段按编号和首行区分，文本可分页预览。原生窗口按钮与36px共享页头组成的正式工作台/输入区（设置·权限与安全不选任务即可改新任务默认权限、撤销工作区批准），按真实titlebar安全区布局且侧栏完全隐藏/恢复。右侧添加与标签操作归资料栏，项目文件与固定标签从已批准 Git 只读更新状态和选中文件差异，协作在右栏内展开，后台 Agent 跨轮次观察所选会话，后台进程按本会话和关联子 Agent 分组；会话操作归中间页头。消费共享产品服务与虚拟消息（经Transcripts按块窗口、滚到顶部自动加载；回复中的chart数据块自绘为图表，table数据块与Markdown管道表共用一个原生表格（排序、翻页、复制Markdown/CSV），mermaid围栏闭合后离线绘图并支持切换原文，html块为卡片，点运行才在原位用唯一的不可信断网WebView运行、其余显示截图）；中间窗口「对话/轨迹」切换，轨迹只经Traces读取，工具块按ToolView类型呈现（命令/读/改/搜索/子Agent卡片/待办）并跳到对应步骤、右栏文件/单次调用差异或子会话；子智能体面板的行打开该子智能体只读对话（同一套块渲染，可切到其轨迹）；审批与问答在对话里是卡片（卡内操作、处理后折叠一行），回复底部一行淡色用量；共享保宽/保焦点Loading、Foundation Switch、ModelRow整行状态与独立操作及ComposerMenu/General布局回归、一小时opt-in稳定性、paint-only减弱动效与平台发送快捷键准入；已提交模型参数观察与表单草稿分别持有；群编辑不污染执行事实，scope切换隔离旧历史；应用外观及左栏折叠/宽度稀疏CAS跨窗同步（Density/语言入口暂隐藏，减弱动效真实消费），首发/设置返回/Stop/等待保留真实上下文；问答/审批独立读错、防重及迟到回执隔离，不拥有执行；设置·数据与存储提供「在 Finder 中显示」、存储占用与会话导出；输入框上方「N 个智能体」细条与子智能体视图（子会话轨迹+状态条，查看不Stop，行内「停止」只停该子Agent） |
| worktree | 显式approved Git、live repository/worktree只读发现、no-checkout直读blob、pin父目录原字节diff/采纳；「Git 改动」与项目文件仅消费有界状态和差异。独立的暂存、取消暂存与提交由后端保留，忽略规则及后端提交的身份与签名读用户全局 Git 配置；不运行filter/hook，不自动commit/reset；Turn保存点对超出上限的工作区报TurnChangesSkip（可读原因），其余失败仍拒绝 |
| server | 认证 loopback HTTP/SSE，同源 product 服务与耐久游标，不接客户端 host path |
| devtools | 独立只读stdio MCP诊断；显式Hub/token fd，真实bounded历史index/typed Inspector/2KiB读取，不启动或修改Agent |
| composer_execution.go / composer_execution_test.go | 可选原子Composer准入端口、原始正文与模型输入分开、同Runtime typed文件/Skill冻结与能力安全fallback，不扩大六方法执行存储 |
| model.go（M2会话管理） | Session增Pinned/DeletedAt（软删除：列表、搜索、导航、通知都不再见，产品与原生数据保留）、MaxPinnedSessions=32、ErrSessionRunning/ErrPinnedBudget；SessionStore增PinnedSessions/LatestTurn/RenameSession/PinSession/DeleteSession；Turn与HistoryEntry增Origin（空或continue），ComposerTurnInput.Origin与Runtime.StartComposerOnBranchOwned（返回Stop需要的执行身份） |
| engine_interactions.go | 只观察已提交pending与实际owner四项binding；成功回调仅隐藏原请求到真实resolved事实，失败可重试，旧回执不能重新发现替代owner |
| session_activity.go | 独立可选SessionActivityStore按会话观察全版本的Agent事件与实际分支身份，product的session_activity_observation.go按右栏观察生命周期保存游标，增量读取持久事实并刷新实际执行、原生子链与应用后台进程；不扩大ExecutionStore |
| children.go / children_test.go | Runtime.ChildRuns：从实际owner内存读运行中执行的子Agent（ChildRunsView带执行身份、引擎是否声明ChildControl），不读存储；Runtime.StopChild：须匹配已观察的执行身份，按该owner当前引擎/原生会话转交，等待期间不持control锁（父Stop不被子join阻塞），未声明能力返回ErrChildControlUnsupported；测试证明过期身份不触达引擎、父执行不被取消 |
| versions.go | 版本线与持久队列的产品事实：Line/LineSegment（可见事件序与轮序区段，活动线恰一个开放区段）/LineGroup（分叉位置，同位置的不同轮即「‹2/3›」的各版本）/LineFork（在准入事务内切线）/VersionStore/SessionFork/VersionTurn；PendingInput（queued/interjecting/uncertain，每会话至多8条、每条16 KiB）/PendingStore；ErrVersionBusy/ErrVersionUnsupported/ErrVersionBudget/ErrPendingFull/ErrPendingGone；上限64线、每线64段 |
| model.go（M2版本与分叉） | Session增ActiveLineID（空=无版本，读路径与原来逐字相同）与ForkedFrom（来源会话、轮、来源最后事件序）；Branch增Fork（持久化的「复制原生会话」意图，原生会话建好后清除）与Index（不支持原生分叉的引擎只带的有界轮索引）；ComposerTurnInput增Line/QueueID（分叉线、派发排队输入都在准入事务里完成） |
| runtime.go（M2排队与插话） | Runtime.CanInterject/Interject（执行身份须匹配；引擎未声明插话或原生会话未就绪给出明确错误，由产品降为排队）、SetExitObserver（执行owner释放会话后的单一观察者，用于派发排队队首）、按Branch.Fork向引擎发Request.Fork（引擎不能分叉则整轮失败，不静默丢上下文） |

bootstrap的显式DefaultEngine只选择新会话与空Tab初始目标，未配置拒绝且不暗回退；既有route／草稿不因安装默认变化而重写。桌面演示标记只对应真实内建demo route。

2026-11-16：资料栏项目文件按59系列落地：product提供逐层有界列出/名称优先搜索与64KiB文件读取，desktop持有逐标签目录展开、缓存及最多1MiB预览；不改变执行owner、SDK或WorkspaceView存储结构。

插件可声明探测参数、传输和本机账号策略；内置五项分别位于 engine_codex.go、engine_claude.go、engine_pi.go、engine_agy_acp.go、engine_agy_cli.go。

| ui_plugin_preferences.go / preferences.go | 以单项修订写入保存界面插件选择，旧偏好默认启用，未安装插件的选择随本机应用偏好保留。 |
| workspace_views.go / workspace_views_test.go | plugin: 标签保存窗口位置，限定 ASCII 标识并拒绝文件与 Git 比较载荷。 |
