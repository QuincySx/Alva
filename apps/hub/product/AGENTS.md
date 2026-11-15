# L7 · Hub shared product services
> Headless与native共用同一产品业务、DTO与事实权威，不依赖desktop/MyGo。
## 地位
位于纯 Hub core 之外的 L7 产品服务层；可消费 harness、platform/host、platform/storage 与显式 integration，不能被 SDK 反向依赖。
## 逻辑
认领HubSession后绑定native owner。上传原件耐久保存，模型仅收小引用和真实处理说明；Inspector和历史按目标归属有界只读。消息流内容块投影与窗口在本包：TranscriptService只依赖History/HistoryBefore两方法分页（Tail/Older每页128往前读到≥32个用户/回复/工具块或16页，Newer最多8页），TranscriptWindow按块而非事件累积、无I/O，同ID增量追加、最终消息替换、页边界块合并，按64MiB估算字节从离视口远的一端整块裁剪且不裁运行中块及其Turn。UI的行/Markdown/滚动呈现留apps/hub/desktop。工具块呈现由各engine adapter在事件里给出归一的engine.ToolDisplay（ADR 0013 §3）；本包tool_view.go只把各事件的Display折成ToolView（后到字段覆盖、先到补缺，事件到达时算一次，值发布后不可变、变更换指针），派生展开来源（Output引用或Text）与跳转（file/child/trace），页边界合并取当前值补旧值，字节计入窗口上限，同一Turn较早的待办块标Superseded；不含任何工具名或引擎名，无Display的旧事件按other显示名字与正文。审批与问答进入消息流（interactions.go）：外部引擎已提交的PermissionRequest/UserInputRequested投影为BlockKindInteraction块（ID为attempt/permission|question/请求ID），InteractionResolved按适配器的Resolution落为已允许/已拒绝/已回答/已跳过（旧事件无Resolution为“已处理”），attempt结束仍未处理的为已过期/已取消；页边界把请求与结算合并。Alva的审批/ask_human历史里没有交互事件：只由现有broker pending快照生成等待块，紧跟提问的工具调用块（按native会话+call ID匹配，该工具块显示等待）或浮动在末尾，处理后以该工具调用自己的结果落位。两条路径由CombineInteractions/PendingInteractions合成同一Interaction（私有句柄只来自pending读取，不进历史），BindInteractions把pending对到块上；RespondInteraction只是另一个入口，分派到原有RespondApproval/RespondQuestion/RespondEnginePermission/RespondEngineUserInput，一次性同意、句柄冻结、迟到拒绝与分支归属校验不变，第二次点击明确失败。文本有界：名称128B、说明1KiB、标题128B、问题1KiB、≤4题、≤16选项×256B、回答≤16值/512B，截断标Truncated并计入窗口字节；回答按存储内容显示（外部引擎只存选中的提供选项，自由文本/秘密只显示“已回答”）。回答以选项序号（InteractionAnswer.Options）提交，Interaction私下保留完整标签，RespondInteraction发送完整标签，截断只用于显示。Completed.Usage投影为attempt/usage状态块（Usage为副本，缓存未报告保持nil、全零不建块）。WaitCheckpoint.Calls列出的工具块在waiting结束后显示等待，按调用结算：记下让出序号，只取同Turn中序号晚于它的第一个wait_resumed（完成）或wait_abandoned（已取消），同一Turn的第二次等待与崩溃后的放弃互不影响（跨页合并同理）；没有Calls的旧回执保持原失败显示。
执行轨迹在本包：TraceService只经HubService既有inspectionTarget路由（≤8跳typed child、引擎无Inspector或未声明BackwardPages时返回Unsupported结果而非错误，避免把忽略Before的Inspector误读成会话开头）读Inspector元数据页（Tail/Older向后、Newer/Around向前，每页20条），正文只在Detail/Raw按2KiB页读取；TraceWindow无I/O，按元数据重建步骤（model按RequestID、tool按RunID+CallID配对，工具时间优先StartedAt/EndedAt否则用提交时间并标近似，intent缺失的outcome等它进窗再出现），4MiB估算字节从远端裁剪，只释放被裁一侧的产品证据：该侧扫描边界移到最近的保留锚点、超出的锚点/起点丢弃，另一侧锚点与边界保留，下一页在该侧重扫所需范围。轮次号来自产品History中引用native序号的事件（TurnSequence锚点）：native run以用户输入记录分段，段内任一锚点给整段定轮次；无锚点段只在两侧同轮或候选Attempt数恰好相等时推断，否则留0。产品History只在窗口附近有界扫描（越过首个窗外锚点所在整轮即停，≤16页），不扫描整个会话。
## 约束
无MyGo/WebView/React；不靠build tags隐藏UI传递依赖。读取Inspector不restore、不启动Agent/MCP。History/Team工具验证actual Tool与非空matching call、精确字段/重复键/Unicode；产品归属由已存branch重审，不凭同名Tool或nativeID字符串推断。设置仅下一次装配消费。Skills限定saved cwd与可恢复归档；项目级管理按已存项目（有已存任务的workspace）进行，无需会话，写入前确认项目内无运行/等待任务；没有全局/用户级Skills根。
伙伴限制（已定保留）：伙伴Profile不能授予Full；Alva引擎的每次伙伴发言都经SetPermissionPolicy重写会话权限档为Profile所设，并同时关闭计划模式；外部引擎的伙伴只能是Ask且不带Skill。
ServiceStore组合hub.Store与必须的NativeOwnerResolver；审批直接消费声明的路由插口，不靠具体store附带方法。事实Repository、DTO/错误均来自共享storage契约。可选Team/Automation能力仍显式按既有契约发现；私有目录只依赖system/privatefs，不带SQL。

持久等待从已存active branch及该branch自己的Turn派生owner；冷读不运行Agent。Resolve绑定完整请求/revision且不执行，Resume绑定不变配方并交唯一Hub Runtime；Abandon在实际claim内重置native并协调产品边，保留未知/外部效果说明。

输入区的命令/Skills选择与项目引用共用同一产品服务：选择只准备草稿，明确Send在同一准入锁下重验typed来源、应用真实Plan意图并复用原Submit/Worker入队。每个窗口只持有本窗回执的DraftID/SHA256集合，Send必须显式携带捕获集合；空集合无附件，未知、重复、版本或branch不匹配拒绝且不执行，成功只消费该集合。项目引用和上传共用每会话8条/40MiB暂存总上限，选中集合另重验相同单轮上限，尚非每窗独立暂存预算。原件存既有Artifact，按session/branch/workspace绑定；目录只保留有界metadata，不增权限。草稿列表由独立短时读写锁发布；观察者不等待准入或文件I/O，移除不删除原件。Plan选择只通过共享setPlanModeLocked校验空闲和native checkpoint，再由已选store原子保存，不能绕过冻结配方。

## 业务域清单
| 文件 | 职责 |
|---|---|
| composer_images.go / composer_images_test.go | 显式粘贴PNG复用私有原件捕获；20MiB/8192边/16MP先探测再完整解码验证，保留原字节/SHA，无派生、会话创建或模型投递；坏图/尺寸/取消/scope及冷重开回归 |
| turn_changes.go / turn_changes_test.go | 普通Turn快照记录、精确live owner/写回执校验、有界文件页与显式审阅撤销；暂停间隔重验、真实共享lease重叠永久unknown；复用Runtime独占文件动作，undoing→undone/unknown，未知不重放、不改会话历史；SetRecording/Recording为设置开关的实时闸（零值=记录即--turn-changes）：只有开着时被接纳且从头记录的Turn才有记录，等待中途打开的Turn不补半截快照，已开始记录的Turn在关闭后仍记完 |
| workspace_features.go / workspace_features_test.go | WorkspaceFeaturesService：「Git 与改动保存点」冷快照（Git行：未检测/可启用/需要命令行工具/未找到/已启用/重启后生效/重启后停用/无法启用/由启动参数配置；保存点：开/关/由启动参数配置/存储不支持）；DetectGit经注入检测器（只看路径与`git --version`）；EnableGit（须可运行的检测结果）/DisableGit/SetTurnChanges走revision CAS，启动参数配置的一项拒绝修改；Git的批准只保存、下次启动生效（Git owner由多方共享且在Runtime之后关闭，运行中不替换），保存点保存后经bootstrap注入的开关立即生效；Close停准入、取消并等待在途操作 |
| navigation.go / navigation_test.go | 真实保存workspace与精确子会话冷分页、managed路径显示政策、可选port回执/游标校验与100计划索引；不退回最近页、不扫描目录、不Tick执行；NavigationPage/NavigationPinned经独立插口读取普通侧栏，保留独立全局Page搜索，校验范围/游标/预算回执 |
| connections.go / connections_test.go | 独立连接owner与完整保存回执校验；可选RequestID创建/明确恢复共用Apply/provider校验，精确重试不重复创建，编辑/删除不被重放覆盖；聊天/开发者共用凭据插口与取消/join；ContextWindow 按精确路由返回声明的上下文窗口（不读秘值）；ResolveTargetKeys另给剩余备用Key（ResolveTarget仍只返回第1个，网关/开发者路由不扩散）；LastTest(id)返回已持久的最近目录测试及其revision（启动时从可选ConnectionTestStore载入，删除时清除） |
| default_model.go / default_model_test.go | 新任务初始路由唯一政策NewTaskRoute（先到先得）：①启动参数（非占位的DefaultTarget，即--default-engine指名的外部引擎或--live/demo启动路由）；②应用默认模型，失效（连接/模型停用或删除、协议变更、引擎消失）时返回该默认并标Unavailable，绝不换成同名模型或其他账户；③FirstAvailableTarget：已启用连接按保存顺序（created,id）、每个连接内已启用模型按保存顺序，其后启动配置的外部引擎，最后用户启用的本机引擎（Claude/Codex/Pi）；④占位。LaunchEngine（显式--default-engine，含alva）把②③限定在该引擎。Create/首发CreateComposerSession在新路由上建会话，默认失效或无路由时仍落占位（不能开轮）；已存会话与草稿从不套用。SetDefaultModel按读到的快照保存/清除（自动），只接受当前可用路由；别的偏好字段并发修改合并一次，默认模型本身被另一窗口改过则ErrPreferenceConflict不覆盖 |
| routing.go / routing_test.go | 连接路由按（连接ID，模型ID）匹配并要求协议未变，改名/移端点仍有效；完整账户/计费/能力route的一份准入政策；显式Switch/Fallback与既存branch历史选择分别表达，过期route在新Turn前拒绝，不把历史访问当执行授权 |
| connection_catalog.go / connection_catalog_test.go | 明确同源目录GET/测试、四协议分页/预算、来源绑定凭据及取消/join；保存不联网、不声称完成推理测试；候选只在目录明确给出整数时带 CatalogContextWindow；TestConnection对每个Key依次GET并给出脱敏分类与耗时（全部失败时结果与最后错误同返），仅当草稿是未改协议/端点/目录/认证/凭据/请求头的已保存连接才按其revision持久 |
| connection_keys_test.go | 逐Key测试结果/耗时、仅未改已保存连接持久、旧revision保持过期、重开/删除及ResolveTargetKeys回归 |
| connection_context_test.go | 目录上下文窗口只认文档化整数字段（Gemini inputTokenLimit、网关 context_length/max_model_len），其他取值不声明且不让目录失败；保存的路由窗口目录优先、手填次之、越界拒存 |
| context.go / context_test.go | M4 手动压缩：ContextService 按产品会话存一次性「下次发送前压缩」意图（进程内存：它是一次性 UI 选择而非产品事实，持久化需改产品 schema 且可能在重启多天后意外触发；丢失只意味不压缩，芯片如实显示）；HubService 仅在当前分支引擎声明 ContextCompaction 时接受，可取消，由装配在请求被引擎接纳后 Clear；测试还覆盖压缩状态块与用量表投影 |
| local_engines.go / local_engines_test.go | LocalEnginesService：本机CLI检测结果、已保存选择与本进程状态（可用/已启用/重启后生效/无法启用/由启动参数配置/即将支持）的冷快照；Detect/ProbeExecutable经注入的检测器（只看路径与`--version`），Enable（缺CLI自己的登录目录、未支持vendor、启动参数已配置均拒绝）与Disable走revision CAS后调用bootstrap注入的Register；Targets并入AvailableTargets，停用即刻从模型选择与Send校验消失；注册失败只标在该行、不阻止启动；Close停准入、取消并等待在途操作；回归含Claude/Pi缺各自目录拒绝、按stream-json/rpc保存与单独停用 |
| model_preferences.go / model_preferences_test.go | 收藏/Agent/默认参数独立保存、已提交快照、未知回执显式Reload和真实关闭，不改变连接版本或选择模型 |
| session_model_options.go / session_model_options_test.go | 当前会话参数读/CAS保存/清除、实际Descriptor和完整回执校验；复用连接owner取消/join，不改当前或挂起Attempt |
| companions.go / companions_receipts.go / companions_test.go | 伙伴/群CRUD真回执、稳定Skill来源与私聊/群成员隔离；有限回合复用既有Runtime和真实审批/Stop，取消/join后再关闭存储 |
| companions_browse.go | 可选删除身份冷索引、绑定owner/group/scope的keyset页回执与当前tombstone只读gate；浏览不创建或执行 |
| companions_rounds.go | 固定成员与Turn的同回合进度、等待审阅/明确继续/终止、已知回复幂等补投；未知效果不自动重放 |
| companions_history_test.go | 较新Turn占满历史页时仍找到原成员回复；真实私聊/群聊删除重开后可发现历史，普通Submit/direct Runtime均零执行 |
| workspace_views.go / workspace_views_resources.go / workspace_views_test.go | 逐会话标签/顺序/宽度CAS与严格回执；真实文件/任务/原件/Inspector有界读取、WorkspaceFileTab把工具路径（工作区内绝对或相对，Rel前对根与目标都解析软链接、失败用原值）钉成active分支file标签，只读metadata不授权、来源重验及独立观察I/O取消/join，固定共享metadata预算保留浅层根文件与partial分页范围回归；ABA不覆盖新位置，不重放执行 |
| developer_workspaces.go / developer_workspaces_test.go | 显式Repository/approved Git Worktree导航与worktree-scoped conversation tabs；Worktrees先只读复验保存的Path/CommonDir identity，changed common-dir以repository conflict拒绝且不列成员；tab/home draft身份跨workspace唯一且归档不释放，纯view metadata CAS/归档/重开；首Send显式注入DeveloperWorkspaces owner，写库前verify-only确认scope仍存在且canonical等值并仍是同repo实时成员（缺能力fail closed、绝不创建目录），再复用home draft原子Session准入并在取消时join，不启动模型、不Stop或删Git/session；LookupSession冷读精确Session→Tab owner；首发采用捕获Options中的选定路由、仍只建身份不执行，Unavailable仅影响呈现、不允许恢复删除身份 |
| goals.go / goals_test.go | Create核对精确canonical请求及已存不可变事实，Read核对Goal ID；坏/取消回执不自动重试，显式原RequestID恢复唯一目标。范围冷keyset分页、原件引用/首发同锁绑定与Send重审；创建/移除引用不执行或删原件 |
| permissions.go / permissions_test.go | 与Plan共用空闲native/checkpoint gate；显式Full范围确认、下一Turn策略持久且不启用可选能力 |
| composer_commands.go / composer_commands_test.go | 冷命令/受管Skills目录、有限参数、来源/branch/SHA绑定的typed preparation，选取不启用不执行 |
| composer_home.go / composer_home_test.go | 首发前显式项目受管Skill目录/原文与workspace/SHA准备；创建后复制绑定真实branch，Send产生精确typed Skill输入，不扫描HOME或开启全目录 |
| composer_draft.go / composer_draft_test.go | 明确Send重验全部选择、应用计划意图并共用普通/Worker准入；变动或篡改拒绝保留稿 |
| composer_drafts.go / composer_drafts_test.go | 显式逻辑范围的耐久手稿owner、严格保存既有准备DTO、跨窗已提交缓存与匹配revision消费；取消/join真实I/O，旧Send回执不清新稿；普通首Send与开发tab首Send共用只校验已存在canonical目录的gate，普通空workspace仍按原策略创建私有目录，开发tab绝不创建目录 |
| composer_files.go / composer_files_candidates.go / composer_files_documents.go / composer_files_test.go / composer_files_pdf_darwin_test.go | 首会话前显式本地文件或粘贴文本共用流式捕获/哈希/catalog提交，CaptureComposerText的来源为private关联原件；本地文件仍复验来源身份，有界Office文本派生、SQLite不可变catalog、项目/最近/绝对路径fuzzy候选与精确scope/SHA的Read/Search；短文本4KiB/总16KiB及上下文预算；PDF可注入系统独立worker，扫描/锁定/越界及媒体未处理状态真实记录 |
| composer_file_submission.go / composer_file_restore.go / composer_file_ownership.go / composer_file_submission_test.go | 真实持久草稿关联恢复原scope文件回执、仅atomic home→session的不可变grant、foreign session拒绝；普通Send/Worker共用typed engine.InputFile冻结器，原始正文/模型manifest分开，经原路由/Plan/准入，不从prompt解析授权 |
| workspace_references.go / workspace_references_test.go | saved项目有界分页搜索、文件原件/目录metadata artifact、共享附件预算和分支准入 |
| plan_mode.go / plan_mode_test.go | 下一Turn只读计划配置，空闲native/checkpoint校验与普通配置批准保留 |
| preferences.go / preferences_test.go | application级偏好共享owner、取消感知的串行存储及非阻塞已提交快照；Close停准入/取消并等待实际I/O、超时保留owner可重试，失败/旧版本不覆盖缓存，不选择后端或启动会话 |
| settings_forms.go | ApproveExact：按用户确认时的配置指纹批准，比较与写入同锁，配置已变则拒绝（ErrSettingsChanged）；MCP待批准行使用它 |
| wait.go | Alva journal专属的共享UI/HTTP等待DTO、persistent（新会话默认开启）、陈旧/跨分支拒绝、结果保存/同Turn继续/审阅放弃 |
| service.go | 产品session/Turn服务（Transcripts/Traces两个窄读取服务由bootstrap装配）、expected-branch原子准入、独立DraftID/版本显式选择与精确消费、20MiB UploadReader原文件引用与显式审批，持有独立Gateway/问答/会话外Developer及可选DeveloperWorkspaces/ConversationTabs owner；Transcripts为窄消息流读取服务，由bootstrap用实际store装配；Search为全局消息搜索服务，同样由bootstrap装配 |
| search.go / search_test.go | SearchService：FindMessages（先校验搜索词再读一页已提交消息）、Archived（标题结果的归档标记）、StartIndexing（只启动一次、立即返回的后台回填，每批2048个序号、批间让出写连接，出错即停并记录原因，下次打开从持久游标继续；同一个回填也为已有trigram索引的库补上CJK单字索引，进度一并显示）、Progress与Close（取消并等待当前批真正结束，超时保留owner）；不选择或打开会话、不执行；测试：启动不等待、Close等真实批次、进度到完成、长会话命中经TranscriptService.Around落在窗口里而Tail看不到 |
| service_test.go | 真实双store/local harness、双观察者捕获/迟到发布/失败重试、上传/权限/历史/Inspector和其他engine等待不借Alva authority回归 |
| history.go | 产品绑定的有界metadata/字面关键词/正文range Tool与Plugin |
| tool_view.go | engine.ToolDisplay→ToolView折叠（overlay/merge）、ToolBody/ToolJump派生、字节估算、ToolTail/ToolLineSummary；不认工具名或引擎名 |
| tool_view_test.go | 起止Display折叠且不改事件值、各kind的展开来源与跳转、无Display旧事件为other、截断结果、Superseded待办（含向前翻页）、页边界合并与无Display部分补全、字节计入与WorkspaceFileTab只钉工作区内普通文件（含软链接拼写的工作区路径） |
| transcript.go / transcript_window.go | UI无关Block/BlockKind/BlockStatus、显式公共MessagePhase和真实AttemptStatus（未知最终phase不继承早期commentary，Older合并遵守相同规则）（Block.History为折入的最新产品History序号，供轨迹跳转绑定轮次；Block.Tool为工具块ToolView，Block.Interaction为审批/问答视图，Block.Usage为attempt用量，Block.Context为压缩结果状态块（Name "context"，失败/摘要损坏为failed）；TranscriptWindow.Context()给出窗口内最新的实测上下文用量，较新的attempt结束却未报告时置为未知，向前翻页只补未决定的窗口）、交互请求/结算/过期与跨页合并、让出调用的等待与继续/放弃、TranscriptStore窄端口、TranscriptService分页（chunk条目不导出）与TranscriptWindow；迁入原desktop投影的用户输入/时间线/执行活动/思考与内容块/增量与最终回复/工具起止与引用/错误与重试（被fallback救回的失败尝试降为灰色fallback_notice并带Block.Failure）/路由通知状态块notice（连接地址更新、fallback不可用；route_resolved不入消息流）/Completed状态传播/按attempt来源歧义，不是模型上下文 |
| titles.go / conversations_manage_test.go | 标题规则唯一处：SessionTitle（以LF/CR/U+2028/2029分行并剔除控制与bidi格式字符；显式标题优先，否则取提示首个非空行、32字加省略号，都没有则「新任务」）与RenameTitle（单行、≤64字，空或过长拒绝不静默截断）；desktop首发、server创建、alva-hub CLI共用，将来改成模型生成只改此文件。ConversationService增Pinned/Rename/SetPinned/Delete（Detail对软删除会话返回ErrNotFound；Delete在执行身份未释放或会话运行/等待时拒绝）；TurnService.Continue只在最新一轮被停止（cancelled）且空闲时开新轮（Origin=continue、固定ContinuePrompt、无用户正文，消息流在该点显示「继续生成」状态块，不显示成用户消息），只依赖引擎已有Resume，返回Stop所需执行身份 |
| chart_blocks.go / chart_blocks_test.go | 图表数据块唯一格式：ChartInstructions（给模型的唯一说明，635字节）与纯函数ParseChart放在一起、同步修改；bar/line/area/pie/scatter严格token解析，重复/未知字段、非有限数与|值|>1e300（防止范围/堆叠/饼图总和溢出）拒绝，标签禁换行/NUL/双向文字控制字符（U+061C、U+200E/200F、U+202A–202E、U+2066–2069），JSON≤32KiB、series≤8、bar/pie类别≤100、line/area点≤2000、scatter点≤500、标签≤80字节，错误为简短中文原因；null一律是缺口（堆叠时不占高度、自身断开）；ChartBlocksPlugin只追加一段独立系统提示，不占会话SystemPrompt及其8KiB；数据只含数字与短标签，不执行、不加载外部资源 |
| transcript_test.go | 迁移的稳定ID/工具原owner/来源歧义回归，3000增量流式保留用户块且文字完整、最终消息替换、ApplyOlder边界合并、两端整块裁剪与字节上限、旧格式未合并数据、Turn传递与分页上限 |
| transcript_long_session_test.go | 长会话CI门（合成历史的工具事件带有界参数与Display）：真实BeginTurn/Record/FinishTurn写20轮×300增量并插入旧格式行，断言增量删除、Tail≥20条消息、流式用户块不丢、连续Older 50次不超字节上限；ALVA_LONG_SESSION_GIB合成GiB历史并断言Tail<100ms、输出Record p95 |
| inspector.go | 消费registered EngineInspector；分支/最多8hop真实typed child授权、向前/向后（InspectorBeforeAt，0=末尾）小索引/搜索/2KiB正文DTO/背压live metadata、默认禁用MCP导入 |
| trace.go | TraceService（Tail/Older/Newer/Around、Detail正文64KiB预算、Raw 2KiB页、向前字面Search）、TraceTarget/Child、TraceHint、TraceChunk；HubService.traceTarget区分无native记录的空分支与不支持的引擎 |
| trace_window.go | TraceStep/TraceRecord投影与TraceWindow：按元数据配对、ChildStepOf按link记录的parent找子Agent调用的子会话步骤、产品锚点轮次标注与无锚点段推断、轮内序号（窗口未含轮起点时标非精确）、远端字节裁剪且只收窄被裁一侧的产品扫描范围 |
| trace_layout.go | LayoutTrace：时长按真实时间，轮次/调用/子调用按组压缩（组宽按步数、组间留隙、组内保留真实相对时间，无时长时按序等分），输出与界面无关的0..1坐标与泳道 |
| trace_test.go | 真实双SQLite：跨页配对（向后/向前）、两端裁剪保留另一侧锚点、未声明BackwardPages的Inspector视为不支持、旧记录近似时间、轮次号与消息流Block.Turn一致、失败无锚点run推断、窗口裁剪后翻回不改标、子会话进入/返回与非link拒绝、工具intent查子步骤、无Inspector引擎与空分支、搜索跳转与详情/原始页、排布 |
| trace_long_session_test.go | 长会话轨迹门：从尾部打开固定10次元数据页、零正文读取、窗口字节与历史大小无关；ALVA_LONG_SESSION_GIB合成GiB native历史并断言首屏<100ms |
| export.go | 精确branch/typed child授权的bounded JSONL；HTTP只返回bytes，native显式保存到私有exports，不接受client host/native path |
| approvals.go / approvals_test.go | 真实running Alva root/typed child权限路由；首次读前冻结实际Runtime四项binding，替换owner与native同名字符串均不借用外部engine权限回调，不接受UI childID或借用父权限 |
| interactions.go | InteractionView/状态/有界问答与回答摘要、Interaction（两条路径的pending项与私有句柄、Approval/Question/Engine读取身份）、CombineInteractions、PendingInteractions、RespondInteraction（分派到原有各路径方法）与BindInteractions（历史块变为可操作、Alva请求跟在提问的工具调用后或浮动）；不认工具名或引擎名 |
| interactions_test.go | 外部引擎审批/提问各状态（允许、拒绝、旧事件、过期、取消、单选、多选、自由输入、脱敏回答、无正文已回答、跳过）、同Turn两次等待与崩溃后放弃按调用结算、超长选项按序号/显示标签都发完整标签、上限截断、跨页合并、用量有缓存/报告0/无缓存/空/旧事件、让出的工具先等待再完成或取消（跨页）与旧回执保持失败、pending放置；真实broker的Alva审批允许/拒绝一次性（第二次与面板入口都明确失败、结束后迟到拒绝）、Alva提问单选/多选/自由输入/非选项拒绝、外部引擎路径对到历史块并一次性回答 |
| engine_interactions.go / engine_interactions_test.go | 非Alva的已提交native审批/问题冷快照、session/branch与完整physical binding的opaque handle；响应重审原handle、种类隔离，迟到点击不重新发现替换owner；不借用Alva broker |
| aep.go / aep_test.go | native/operator-only显式source检查、JS/Python解释器或嵌入WASIp1模式绑定、disabled pin/批准/变更拒绝；不执行检查或开放HTTP任意path导入 |
| commands.go | native/operator-only显式Hooks/diagnostics JSON disabled编辑，不读取或执行命令，也不作为HTTP任意命令导入 |
| tools.go / questions.go | native严格工具JSON编辑与显式下一Turn开关；actual root/typed ancestry过滤的独立真人问题/回答，不借用审批授权 |
| browser.go | native/operator-only browser严格JSON disabled编辑，不发现exe/启动进程/导入用户profile，不是HTTP任意host-path入口 |
| skills.go | saved cwd受管技能初始化、精确文档、Install/Archive/Restore；openManagedSkills为会话与项目两种作用域共用的受管目录打开/显式创建 |
| project_skills.go / project_skills_test.go | 无需任务的项目级Skills：ProjectSkills列出受管技能与归档版本，ProjectSkillForm/SaveProjectSkillForm/ArchiveProjectSkill/RestoreProjectSkill；只接受有已存任务的workspace，写入前分页确认项目内无运行/等待任务，首个技能显式创建目录，恢复只认本项目受管目录里Archive生成的receipt且不覆盖同名在用技能 |
| skills_form.go / skills_form_test.go | 技能名称/说明/正文表单：中文字段校验、ComposeSkill经共享解析校验；会话与项目作用域共用同一保存路径，编辑保留其他frontmatter与资源文件，先归档、安装失败自动恢复，从不覆盖同名技能 |
| compatibility.go | saved cwd内显式JSON来源冷检查与下一Turn启停；不读取全局目录、不执行模板/脚本 |
| media.go | 已存branch→native的冷媒体索引/manifest/完整哈希预览/receipt，共用Library且不启动decoder/model |
| playback.go | 显式本地Play的product/branch/transcode-only归属；视频需独立decoder批准并构造caller-owned Playback，音频返回SHA/canonical验证PCM bytes；不发模型/新receipt |
| skills_test.go | 完整frontmatter、归档receipt与symlink祖先拒绝 |
| locks.go | 同一实际SDK ToolLockRegistry装配Plugin，非第二执行runtime |
| team.go | 有界owned Worker队列pumps、显式resume/stop、drain边界kick与账户路由准入；Stop先冻结pump，再由Runtime join实际owner，涵盖独立同Turn等待续轮；StopExecution保留UI身份，旧ID不取消replacement或pump |
| team_test.go | 实际完整Alva Worker FIFO/同native续轮、observer detach与byte-only上传预算；等待续轮Stop超时保留真实清理与后续队列，Stop成功发布前禁下一claim、迟到旧ID拒绝后FIFO继续 |
| team_tool.go | 绑定实际Lead/native的hub_team Tool/Plugin，mutation HITL（非只读效果声明Billable，任何权限档都问）、roster与独立8KiB路由分页/绝对索引、selected task 2KiB读取 |
| team_tool_test.go | foreign native拒绝、mutation拒批零变更与显式批准真实Team回归 |
| automation.go / automation_test.go | 显式owned本地timer与真实SDK普通Turn；构造不执行、下一完整间隔、无补跑/OS daemon，连接被删除/停用/协议变更时零Turn暂停并经显式重审恢复（改名等外观编辑不影响），按计划自己批准的模型与连接运行、不随会话手动换模型而变，关闭先阻止准入再交既有Runtime收尾 |
| shell.go | 已存分支授权的应用内后台job冷状态/真实Stop/idle reset，无PID或nativeID客户端输入 |
| worker_draft.go / worker_draft_test.go | Worker引用及typed文件/Skill共用冻结器入原FIFO，重验真实Worker会话/branch，不借Lead/sibling/未采纳home原件；手动正文与增强prompt分别保存，失败保留稿、入队不执行 |
| worktree.go / worktree_test.go | 已认领Lead/Team/Worker隔离、冷SHA/raw diff与双workspace租约采纳；真实Git完成后按原binding/revision收尾，不重做fresh idle gate；Waiting阻止新写动作而保留只读审阅 |
| composer_references.go / composer_references_test.go | 实际owner校验与执行准备时原件/派生字节重验，context_read/search有界分页/长文检索；排队后损坏在HTTP前失败，不重放图像或扩大主机路径权限 |
| settings_forms.go / settings_forms_test.go | SettingsService：应用级/会话覆盖两种作用域的脱敏表单模型（秘值只给占位，附已提交的新任务默认权限档）、分节HMAC指纹CAS保存、开关、按工作区批准、仅本会话/改回、恢复默认；HubService.EffectiveSettings 是唯一生效设置入口（覆盖优先，否则应用意图+精确工作区批准）；SetCapability 是无单独批准点的调用方（HTTP）用的显式形式：启用宿主项须同调用带hostApproved，应用级同时登记工作区批准，被拒返回产品自有中文原因（ErrHostApprovalRequired/ErrUsesApplicationSettings/ErrUnknownCapability/ErrNoWorkspaceToApprove）；HubService.SessionSettings 只读会话快照（计划/权限/模型选项），入口不再直接碰Store |
| settings_security.go / settings_security_test.go | 权限与安全页的应用级入口：SaveDefaultPermission按读到的值CAS保存新任务默认权限档，完全访问须显式确认（ErrFullPermissionConfirmation），只影响之后创建的会话（含首发、Tab与分叉），伙伴会话不继承；WorkspaceApprovals列出全部工作区的宿主项批准并标出配置变化后已不再生效的，RevokeWorkspaceApproval逐条撤销，下一轮起不再运行 |
| settings_validation.go | 各设置分节的中文逐字段校验（标识/路径/地址/请求头/超时/环境变量），hub.Settings.Validate 仍是落盘权威 |
| settings_mcp.go | MCPConnector 窄端口（bootstrap实现）、内存中的测试结果与授权状态；测试连接只对已批准快照、授权一次一服务器，产品不接触协议/钥匙串/令牌 |
| queue.go / queue_test.go | 运行中输入：Queue/Queued/EditQueued/CancelQueued/SendQueued、Interject（引擎支持则交给引擎并持久为interjecting，否则或未就绪降为排队并给提示）、Capabilities/EngineCapabilities；Runtime退出观察者只在上一轮成功时派发队首，失败/停止/等待/崩溃后暂停，需用户显式SendQueued；并发手动发送与退出派发只会启动一轮 |
| versions.go / versions_test.go | Edit/Regenerate/SelectVersion（空闲才可，由准入事务切线）、Versions/VersionsOf（按分叉位置去重得到各版本与代表线，「‹2/3›」切换器）、VersionPolicy/VersionsDisabled（禁用原因）、Fork（新会话，原生分叉或降级为索引并标Degraded） |
| transcript.go（M2） | InputDelivered投影为「插话」用户块；Block.Rich标记带附件/技能的用户块；TranscriptService.Around按提交序读两侧，TranscriptChunk.MoreAfter，供分叉来源链接 |
