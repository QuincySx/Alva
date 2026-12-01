# L7 · Shared native Hub assembly
> Desktop与HTTP使用同一实际装配；不依赖MyGo，不创建第二runtime或facts store。
## 地位
L7产品配方：组合apps/hub/product、共享存储profile、integration/engine/alva、外部engine和可选插件。
## 逻辑
Open仅接显式存储工厂/目录/provider/approved executable snapshots，验证但不联网、不起CLI/MCP/任务。每次Alva装配绑定实际Hub owner/nativeID、同一审批Guard/ToolLockRegistry、native refs、History/Team/Skills/MCP；Close先Team pumps与owner执行再adapter再store。Config.Demo仅测试/smoke/独立CLI夹具；Demo=false且无ProviderKind即connections-only（无内建route，DefaultTarget为hub.UnconfiguredTarget占位且不入Targets，指向已移除demo route的保存Alva route被明确拒绝）。真实demo echo实例来自Builder.DeclaredTools，不用同名假对象或放宽unknown。
外部Codex/Claude/Pi可显式指定已存在的absolute CLI配置目录；Open只验证canonical目录元数据，由实际adapter返回SHA256 AccountSource绑定产品target。目录变化后旧branch来源在adapter执行前拒绝；已批准Codex app-server按Cindy继承本机HOME/工具链环境并单独设置CODEX_HOME，未选择配置时CODEX_HOME仍为产品私有目录；其他transport/vendor仍私有HOME，Pi仅传对应PI_CODING_AGENT_DIR并保留禁自动发现选项；唯一例外是已确认「使用本机账号」的Claude：ExternalEngine.NativeProfile让stream-json以本机HOME、无CLAUDE_CONFIG_DIR运行（设置该变量即换钥匙串项与全局配置，见integration/engine/process），Open在storage I/O前拒绝非Claude stream-json或无目录的NativeProfile。所选目录代表完整CLI配置复用，由CLI自行读取，不读取/复制/链接凭据，不写CLI信任文件。
Native SubAgent必须显式opt-in，其Plugin也进入exact attempt资源registry；递归child的setup失败owner和physical cleanup持续保留，绑定actual parent identity ceiling及子会话独立facts/审批，不冒充Hub Worker。AEP仅已检查pin+独立host批准后下一TurnStage/Open；未知native风险先耐久commit，失败构建仍绑定已知native日志供Inspector；factory/SDK终态均owned Close，cleanup强失败不降为取消。
持久memory默认关闭，仅显式opt-in后lazy调用程序选择的MemoryFactory；opaque namespace由saved canonical workspace path派生，模型不能选择其他project namespace；无远程embedding/自动scan/extract，不自动委派给child。Hooks/diagnostics同样显式disabled edits+独立host批准，下一Turn装配实际Plugin；Hook pre-input仍重新HITL，diagnostic exit0不冒充零问题。
媒体默认off，启用仅下一Alva Turn注册actual media Tool；可选decoder只消费明确两exe+独立host批准的snapshot，不发现程序。模型视觉支持仅由operator Config.ImageCapable声明并绑定exact provider/model，未知拒绝select，demo不能自称支持；原始上传不自动投递，实际JPEG选择只进入一个请求副本。
明确Send的typed captured images可在MediaEnabled=false时装配inputs-only同一media middleware：最多2个PNG/JPEG/GIF/每个20MiB，只从已存catalog和认证bounded chunks完整重验SHA/path/route。product原件保持不变，额外native input-attachment副本用于Library要求的实际session原件authority与派生provenance；既有ProcessImage/JPEG/selection/receipt一次投递，不启用media Tool/decoder、不读取未选历史上传、不伪称原件直接进入模型或视觉理解。
Browser只消费显式批准snapshot并注册actual7个Tools，同Guard/先耐久risk；每run fresh private profile，不读用户浏览器、登录、keychain或已有配置。构造/保存不启动，正常结束/取消/early失败都由exact attempt资源registry收尾，清理未完成不关facts。未委派给native child。
Alva持久等待使用同一个native journal、Guard/问题Handler和实际Controller；factory在插件启动前获得native claim，直到真实资源收尾才释放。恢复绑定route/canonical workspace/设置与process配方hash；只有实际装配的内建文件和 execute_shell 实例支持同一 JSON 参数对象重新编码后的审批匹配。冷读/Resolve不启动Agent，UI/HTTP只调用共享Service。
## 约束

AEP native与独立WASIp1沿同一配方装配。OpenPlugin返回非nil+error时保留至pending runner resources，重试Close完成后才能移除快照；不能用失败后的native fallback或重新执行代替清理。
无全局配置/凭据读取。持久route必须等于实际构建的model/provider/account/billing。Close超时不能关掉活跃执行下的事实存储，可显式重试。UI与HTTP仅消费同一Service，不复制recipe。
Open装配SearchService并立即在后台开始有界的消息索引回填（不阻塞打开），Application.Close最先停止并等待它，再关其他owner。Open只构造AutomationCoordinator不Start；native UI/HTTP入口显式Start其本地timer，Application.Close在Teams/Runtime之前关admission owner，保留已认领普通Turn的runtime所有权。
独立Shell Sessions资源owner显式延长actual attempt的Hub workspace lease及SDK global lease到reap；每轮Lease只拥有generation reservation，不把observer退出当Stop。正常Turn可跨轮读/写；fresh Guard/reporter只在idle重绑，实际exe/env/cwd/authority不可变；Application.Close在Runtime之后、facts之前取消/join所有Shell owner，strong journal error和physical completion分开。Hooks同样注册actual attempt资源，独立Notify/finalizer未退出不得关facts，run-end join超时保留强失败且owner Close不重放final hooks。MCP同样注册actual attempt资源，不仅靠OnRunEnd；审批/工具回调、worker/process和native journal均完成后才允许关facts。Native resource registry保留真实未完成physical cleanup的factory/runner，阻止同product新Turn，并让Application.Close先重试精确owned资源（包含SubAgent）再关facts；journal强错误和物理cleanup完成是两个事实，不能互相覆盖。
受管Worker worktree仅显式GitExecutable+GitHostAccessApproved（或Config.WorkspaceFeatures下用户已确认保存的Git批准，旗标优先）构造（不执行），首Turn前用户独立批准才创建新private目标；实际session.Workspace与native tool根一致，已有native历史不得retarget。Runtime.Close先取消/join双方workspace租约的文件操作，再Close Git manager；未知mutation不重放/回滚、不reset/delete旧worktree。Git cwd是canonical+前后identity检查，Darwin未有进程级fchdir，不声称敌对sameUID下原子cwd或OS隔离。
OpenStores为必传插口，OpenMemory/OpenBindings只在相应组件启用时需要；不存在或失败不选默认后端。stock Local*配方集中storage.go，普通assembly/tools只看同一共享契约。ProductStorage显式声明原生路由resolver，防止换实现后审批能力丢失。工厂部分资源、adapter未接管binding和Close失败均保留真实owner；构造清理未完成时返回Application及error供Close重试。
ProductStorage另显式组合应用级PreferencesStore、ConnectionsStore、LocalEnginesStore与WorkspaceFeaturesStore；Open从已选组件读取并校验一次，失败不生成默认或换库。desktop/server共用独立PreferencesService/ConnectionsService，通用会话ServiceStore和Runtime六方法依赖不扩大。Close先关闭应用配置准入、取消并等待实际读写；超时保留owner及存储供重试，不重放写入。

## 业务域清单

独立插件验收：`portable_aep_test.go` 实际装配JS作者示例/Go编译WASIp1模块，检查无执行、明确批准、下一Turn状态回调、shutdown证据及快照收尾。
| 文件 | 职责 |
|---|---|
| connections.go / connections_test.go | 每attempt按已提交连接revision解析实际provider/模型/账户/计费与视觉声明；真实HTTP、重开续轮与过期路由零调用回归；剩余备用Key经Config.FallbackKeys带入 |
| key_relay.go / key_relay_test.go | 多Key接力：仅当错误是ProviderError且为RateLimited/Credential/HTTP 402且尚未向调用方交付任何输出时换下一Key重做同一请求；每次调用从第1个Key开始、不sleep/不记忆、取消立即返回、全部失败返回最后错误；500/400等原样返回。真实loopback HTTP按Key计数回归 |
| context.go / context_test.go | 每次Alva装配的压缩配方：窗口取已保存路由的声明值（未声明为0，harness按默认128K只作触发预算），Force=请求的CompactContext或产品一次性手动意图，Report经adapter的ReportContext转成engine报告；runner构造成功（请求被接纳）后才Clear意图。真实factory+本地HTTP回归：意图→摘要请求带首轮→主请求以摘要替换首轮→报告/用量/意图清除且不重复压缩 |
| permissions.go / permissions_test.go | frozen Ask/Auto/Full真实approval handler；Auto按效果判断(有资源声明的Write，路径已由Guard限在工作区，不看工具名)，Exec/网络仍问；Full不放宽Guard/独立host批准；工具自己声明的Billable效果(如Worker创建)在任何档位都问，真实HTTP文件执行和危险效果回归 |
| live_session_test.go | createLive助手（在线审批/提问测试显式关闭默认开启的持久等待）与新会话默认开启持久等待回归 |
| wait.go / wait_test.go | 同日志Controller、不可变配方hash、实际lease借用和跨重开同Turn/审批/问题闭环；继承应用配置且批准有效时可继续同一编辑，撤销工作区批准后阻止续跑；新Turn遇到上一个已终止Turn遗留的Running/Interrupted原生标记时自动复位为Idle（默认开启持久等待后失败/取消/崩溃的轮次不再卡死会话）；waiting回执列出让出的工具调用（超过256字节/非UTF-8/含NUL的call ID跳过而不让等待失败），回归让出的ask_human/写文件块先显示等待、继续后显示完成 |
| companion_skills.go / companion_skills_test.go | 实际伙伴Skill repo的name/原文SHA限制、四类读取重验及真实HTTP未共享Skill隔离；受限scope不接受compatibility导入 |
| session_model_wait_test.go | Waiting期间可编辑的下一Turn参数不改变原配方hash，真实重开续轮保持旧参数且新Turn应用新值 |
| wait_crash_test.go | 杀死真实Hub续跑进程后unknown/no replay、过期拒绝及显式审阅Abandon |
| plan_mode.go / plan_test.go / composer_checkpoint_test.go | 真实只读Guard配方、移除process/network可选集成而保留已存批准；实际模型拒写/Ask恢复和冻结checkpoint入口一致性回归 |
| workspace_features.go / workspace_features_test.go | Config.WorkspaceFeatures（仅desktop开启）：Open在建Git owner与Runtime之前读取一次已保存的「Git 与改动保存点」，未给--git-*旗标时把已确认的Git批准当作GitExecutable+GitHostAccessApproved交给同一worktree.New（可执行文件已不存在只标在该行、不阻止启动；旗标缺批准仍响亮失败）；存储支持保存点时总是装配TurnChangesService以便开关实时生效，初值=--turn-changes或已保存开关，--turn-changes始终保持记录；Git批准改动下次启动生效（Git owner被worktree/仓库导航/会话Tab/Git保存点共享且在Runtime后关闭，运行中不替换）；DetectGit经localcli；Close在关存储前关闭该服务。回归：假git只响应--version、其他运行留标记，验证Open零执行、旗标优先、缺失可执行文件、检测→批准→重启生效、保存点保存/实时开关/重开 |
| turn_changes_test.go | 显式Config.TurnChanges装配独立记录owner及实际RuntimeOption；真实Alva/本地HTTP文件工具→快照→撤销→SQLite重开，不重放模型；默认关闭，Git仍复用原明确批准owner，Close先Runtime后快照服务/Git/事实 |
| assembly.go | 显式Config、Open/Application和真实执行资源owned shutdown；Open只做编排：validateConfig→openCoreStoresAndServices（存储、Runtime、Git/保存点、仅依赖存储的服务，逐个记入Application.deps）→buildAlvaRunnerFactory（每次Alva尝试的装配闭包，经alvaRunnerServices显式接收store/repository/审批/连接/锁，HubService由最后一步构造故尝试开始时才从a.Service读取）→openExternalAndFeatureServices（外部引擎、本机引擎、Git/保存点、路由列表与默认路由、开发者工作区/Git审阅/标签页）→一次product.NewHubServiceWithDependencies并只赋值一次a.Service；失败的Open按a.deps关闭已建服务，Close同样经deps而不是半成品HubService；Config.DefaultEngine同时写入HubService.LaunchEngine，启动参数优先于应用默认模型（product.NewTaskRoute）；每次Alva装配追加product.ChartaBlocksPlugin，外部adapter以ProductInstructions接收同一段图表与表格格式说明（DataBlockInstructions）（装配期注入，不改engine.Request/会话SystemPrompt；adapter只在确认追加的通道送出，目前仅Claude，Codex/Pi不画图但照常运行）；HubService.Transcripts用实际产品store装配为窄消息流读取，HubService.Traces用同一store与该HubService的Inspector路由装配为窄轨迹读取；live仅构造cold Gateway与Developer，后者组合明确主/额外route与保存的Connections目标源；approved Git存在时追加DeveloperWorkspaces与GitReview（Git owner构造时捕获一次worktree.CurrentUserGit：用户 HOME/XDG 供「Git 改动」和活动文件视图只读查询时应用全局忽略规则，SSH_AUTH_SOCK/GNUPGHOME/TMPDIR 只传给独立的后端提交签名），ConversationTabs显式接收该owner（无Git为nil）使首Send能复验live worktree；Close先取消/join真实请求，依赖方ConversationTabs先于DeveloperWorkspaces关闭，GitReview随后取消并join等待签名的提交 |
| open_failure_test.go | 失败的Open（外部引擎缺身份存储）在搜索回填等服务已启动后仍先join这些服务再关产品store且不暴露半成品；成功的Open只在完整后赋值a.Service，其owner与a.deps（Close所关）一致 |
| local_engines.go / local_engines_test.go | Config.LocalEngines（仅desktop开启）：installExternal是旗标与已保存本机CLI的唯一外部引擎注册路径（开identity库、构造adapter不起进程、注册descriptor）；LocalEngineSupported为Codex/Claude Code/Pi/Antigravity ACP/Antigravity CLI五者（ACP与CLI两个入口可同时启用）；Open时把已保存的「使用本机账号」选择映射为与--*-command/--*-config-dir相同的ExternalEngine（PATH经Env、CLI配置目录canonical、ApprovedHostAccess来自用户确认；Codex app-server本机HOME+CODEX_HOME=~/.codex，Pi rpc私有HOME+PI_CODING_AGENT_DIR=~/.pi/agent，Claude stream-json与Antigravity ACP/CLI另设NativeProfile并先核对当前用户~/.claude或~/.gemini/antigravity-cli未变，变了只标在该行），之后的启用在运行中注册；同vendor旗标优先；Runtime不替换已注册引擎，故同进程内换成不同可执行文件/PATH/目录的选择标为重启后生效，相同快照重新启用复用原adapter；可执行文件或目录已不存在只标在该行不阻止启动；externalMu保护运行中注册，Close先关LocalEngines服务再关adapter。回归：假CLI只响应--version、其他调用留标记，验证Open零进程、实时启停/重启提示、旗标优先与缺失可执行文件 |
| local_accounts_test.go | Claude Code/Pi/Antigravity ACP与CLI本机账号：~/.claude、~/.claude.json、~/.pi/agent、~/.gemini/antigravity-cli全程000不可读的假HOME下真实localcli检测→同时启用→实时路由→实际启动记录argv/env的假CLI（Claude为本机HOME、无CLAUDE_CONFIG_DIR、manual+permission-prompt-tool stdio+safe-mode；Pi为PI_CODING_AGENT_DIR、私有HOME、rpc+唯一自带extension+禁发现/offline；Antigravity ACP与CLI均为本机HOME、过滤冲突Google/AGY环境变量、`AGY_CLI_DISABLE_AUTO_UPDATE=true`与`--settings {"useG1Credits":false}`，分别走`acp --disable-telemetry`与`--input-format stream-json --output-format stream-json --sandbox`），停用/重启用与冷启动重新注册不起CLI；HOME改指别处时Claude行标为无法启用，非法NativeProfile在建库前拒绝 |
| tools.go | 六类可选Plugin真实装配（planning/interaction/utility 显式导入 native 适配，普通 Tool 根包不再绑定原生产品）、same-session问题broker、actual tool信任与Shell跨轮Session owner/attempt Lease与Web物理收尾 |
| assembly_test.go | no-start、真实demo跨重启native resume、route绑定与未批准零副作用回归 |
| default_model_test.go | 真实Open+SQLite：connections-only首连接成为新任务路由、应用默认模型跨重开、删除后标不可用且新任务不换到其他账户；--default-engine codex优先于应用默认模型、去掉旗标后默认模型生效，已存会话不动，零CLI进程 |
| external_profiles_test.go | 显式CLI配置canonical来源、冷启动/非法目录零存储、跨重开账号目录变化的旧route零进程；Codex/Pi实际resume在header前Stop的cancelled/保留native/同branch继续与产品重开历史回归 |
| chart_prompt_test.go | 实际Alva factory→本地记录HTTP：请求体首条system消息先原样保留会话SystemPrompt（贴近8KiB上限）再追加DataBlockInstructions（图表与表格说明各一次），无会话prompt时同样只出现一次 |
| options_test.go | actual registered factory→local HTTP system role；opt-in请求轮数/系统prompt实际传给harness，不只改Descriptor |
| generation_options_test.go | 保存模型默认值→Attempt→Runtime→harness→真实本地HTTP；温度/输出token/推理/system及工具后轮数限制 |
| session_model_options_test.go | 保存当前会话覆盖→SQLite重开→真实HTTP；请求中修改不影响已发请求、下一Turn换新覆盖与清除恢复默认 |
| developer_test.go | 主/额外模型route的冷装配、独立开发者任务与应用Close实际取消/join HTTP、不创建聊天会话或切换账户 |
| developer_dynamic.go / developer_dynamic_test.go | 已提交Connections与设置页共用稳定的开发者目标ID；显式Run复用唯一凭据插口，SQLite重开/编辑禁用中冻结job/精确HTTP与真实工具参数评分回归 |
| developer_workspaces_test.go | 无approved Git时明确nil导航、普通chat不变；显式Git装配真实Repository/Worktree，临时draft首Send不绕过耐久tab/draft准入且启动零执行 |
| compatibility_test.go | 默认off、native/标准Skill一个目录一个Tool、真实模板child与独立HITL、规则变更拒绝同Turn恢复；Snapshot进attempt owner |
| subagent_test.go | 真实四次local model/root-child HITL、typed关系、引用隔离与冷Inspector闭环 |
| subagents.go | ownedRunner.Children/StopChild：把本attempt装配的根subagent插件暴露为alva.ChildRunner（含子Agent未提交回复草稿Reply/ReplyAfter；字段在resources.go），ErrChildNotRunning映射为engine.ErrSessionNotFound；装配声明FactoryOptions.ChildControl |
| subagent_transcript_test.go | F9b真实本地HTTP两个子Agent：SubagentTranscripts.Locate/Tail把A的任务与正在流式的草稿、B的任务与写文件工具块（edit/路径）及紧随其后的可操作审批块投影出来；经卡片同意后父Turn仍在运行时Newer跟进到B的完成工具块与回复；停止A后草稿消失；Turn结束后仅凭已提交卡片（无live链接）经有界查找定位到同一子会话 |
| subagent_runs_test.go | 真实本地HTTP两个并行子Agent：TurnService.Subagents与ProjectSubagents列出两行（A思考中可停、B的写文件审批落在B行为等待），过期执行身份不停任何子Agent，StopSubagent返回前A已记录运行结束与资源关闭、B与父Turn继续，父模型收到A的stopped/cancelled回执与B的完成结果，结束后保留观察且不再可停 |
| mcp_test.go | 明确本地真实MCP子进程、lazy启动、actual attempt资源注册及SDK/应用物理收尾 |
| mcp_connector.go | 唯一把MCP传输、OAuth与钥匙串接起来的地方：按快照生成stdio/Streamable HTTP配置，测试连接（stderr尾部脱敏），OAuth授权/状态/撤销，运行期Authorizer只从钥匙串读取与刷新、轮换后回写，从不弹浏览器；无钥匙串时拒绝OAuth |
| mcp_connector_test.go | 未批准不启动、应用级MCP仅在批准工作区进入Attempt、本地假授权服务器全流程、过期刷新轮换、撤销及数据目录无令牌字节回归 |
| aep_test.go | 实际本地AEP进程下一Turn启动、pin拒绝、握手失败真实日志/终态和snapshot清理 |
| memory.go / memory_test.go | lazy workspace-bound持久memory配方、真实HITL/跨重启/引用投递/不扫描/不同workspace隔离；可选桌面 catalog 沿同一保存工作区绑定共享契约，回归涵盖第二任务的记忆浏览、中文查找与编辑/删除版本冲突。 |
| commands_test.go | 实际本地命令/SDK/HITL、pre-input新权限、诊断来源/exit/reap证据和prior Activity |
| resources.go / resources_test.go | exact per-attempt资源注册、early-observer失败/physical cleanup重试、strong错误、实际native claim与facts关闭顺序，以及actual Hooks.Notify取消/Close超时重试 |
| media_test.go | 真实HTTP/SDK/SQLite原件保留、JPEG派生、未知route拒绝、单请求图、重启预览和无历史重放 |
| composer_images.go / composer_images_test.go | 显式typed捕获图的route/2张/20MiB/原文SHA与path核验、native provenance副本及inputs-only现有media装配；真实local HTTP验证图像实际一次投递、默认Tool off、receipt链、未知route/原件变化零模型调用 |
| browser_test.go | 显式真实Chrome/local HTTP、actual SDK/HITL、prior risk、文本/截图refs与实际reap/profile removal |
| worktree_test.go | 显式真实Git+HTTP/SDK write_file/HITL Worker隔离、显式原字节采纳、持久冷证据与重开不重放 |
| storage.go | 共享产品profile（含独立应用外观、应用级设置与工作区批准、消息搜索及可选repository/tab/admission端口）与显式Stores/Memory/Bindings工厂；仅Local配方选择具体provider |
| storage_test.go | opaque组件贯穿实际Turn、缺失/失败零fallback、部分资源与failed-close所有权 |
| preferences_test.go | 选定opaque外观端口贯穿共享owner、无会话冷读写、读取失败零fallback；实际写入忽略取消时Close超时仍保留组件直到完成，重开无重放 |
| composer_skills_test.go | 首发前选定Skill经过产品/SQLite/Runtime到真实本地HTTP的目录与Tool读取；全局SkillsEnabled保持false、兄弟来源不暴露 |
| fork_native.go / fork_native_test.go | Alva原生分叉：切点是记录意图时固定的绝对原生记录序号（BeforeSequence/ThroughSequence），在来源最新至多512条/8 MiB对话尾部里截断后写入新原生会话；插话消息不算提示；CheckFork预检切点可达，不可达返回engine.ErrForkUnreachable（不报任何事件），由Runtime就地降级为交接索引，绝不给空上下文；工厂另装InterjectionPlugin |

Config.DefaultEngine只在显式已注册引擎中选择新会话／空Tab的初始route；空／alva保留内建配方，未知或未配置引擎在storage I/O前拒绝，不暗回退、不触发CLI。已有branch与耐久草稿选择不迁移。

engine_plugins.go 定义每个 Application 的 EnginePlugin 装配；nil 选择内置插件，显式列表选择全部可用插件。
