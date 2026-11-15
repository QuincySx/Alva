# L7 · Hub native UI product
> 独立Hub产品UI，复用基础自绘controls但不污染直接harness入口的依赖图。
## 地位
仅通过 apps/hub/product 共享 UI 无关业务；共享 apps/ui/chat 与 apps/ui/modules 控件包不依赖 direct、Hub 或执行 owner。
## 逻辑

正式工作台复用21/22设计并落B3统一壳：根四边/列间8，Header36在圆角面外，内容面从y52开始；左右辅助面subtle+16圆角+1px border，中间纸张surface+16圆角无描边。220可完全隐藏侧栏，SidebarTools在SidebarSurface外，Conversation标题行在ConversationSurface外，ResourceTabs/动作在ResourceSurface外；普通聊天/目录单标题，工具按钮/Tab28、icon16、正文13。MyGo原生窗口按钮由OS/window owner持有；macOS使用原生TrafficLightPosition，真实TitleBar事实决定顶部、左右安全区和右侧高于常规band时的底部guard，native band只消费一次。160ms原生布局过渡、壳层稳定控件身份，减弱动效立即切换、拖动直接跟手；左开关从侧栏右上移到红绿灯右侧，右开关始终固定于窗口右上且不随资源宽度移动，More只在打开资源栏后出现；窄窗专注仍保留同一窗口壳收起动作。首页右侧入口只打开空视图，不跳任务选择、不创建会话；实际选择任务须明确操作。首页Build/建议/新任务导航不创建会话，明确首条Send才经既有Create、可选Switch、所选文件逐项Upload、初次Detail和冻结prompt的Submit准入；初次及同会话重载完成前禁发，准入隔离此前旧观察；失败保留草稿和已提交身份。项目目录仅通过原生显式选择用于新会话，不改变已有会话或授予权限。已有高级面板/故障切换/播放收尾仍有明确入口。

应用设置拥有独立导航壳和同一返回来源；分类切换不覆盖来源，返回保留会话/Inspector定位及草稿，媒体离开仍真实join并释放正文，返回只恢复冷索引位置。Stop按本窗session和不可变执行owner身份记录未完成请求，跨会话导航不丢失，实际终态才清理；提交回执仅清理匹配的捕获草稿，不覆盖后续输入。

General是会话外的应用偏好页；聊天字号12/13/14/16/18与阅读间距紧凑/标准/宽松分别消费唯一Preferences纯值政策，正文和Markdown/段落/轮次间距跨窗随成功Save更新；本窗预览可以先看草稿，按钮与图标几何不跟着字号变化。原生Select只编辑本窗草稿，明确Save/Reload复用共享PreferencesService与有版本的原子保存。Build/观察仅读已提交内存快照，theme/body size在所有窗口生效；Density正式两档布局未区分、语言暂固定，两者按确认隐藏入口并保留已有值。外部修改、冲突与存储失败保留草稿，实际保存返回前阻止关闭其窗口。Reduced motion复用同一CAS偏好；已提交应用开关与系统要求取或，框架动画及共同Loader同时消费，编辑未Save不改变动效。

Developer options是会话外页面，Integration tests与Model evaluation使用不同用例/报告，冷预览后显式运行。保存的Connections实时成为精确revision目标；编辑/禁用跨窗撤销旧选择/预览，已冻结job仍可观察/停止。所有窗口观察同一Developer owner；不借用聊天历史/工具，关闭非最后观察窗不Stop，最后窗有开发者请求时须明确Stop并等待实际收尾。

AEP pane区分原生JS/Python的完整host访问与嵌入式WASIp1的无目录/环境/网络运行，二者都先检查disabled pin并单独批准下一Turn；空interpreter仅选择manifest=wasm。
apps/hub/product.HubService拥有产品认领与原始文件耐久保存；本窗仅持有自己的上传/项目准备回执，发送捕获明确DraftID/版本集合，成功仅清理匹配集合，不借用或清除其他窗口或HTTP暂存引用。关闭本窗释放其未提交暂存claim，实际prepare/upload/Submit返回前保留在途引用；晚到回执仍由原窗口owner登记并收尾，已取消且未被UI采纳的项目准备释放claim，原件保留。UI只提交引用清单与读取有限产品历史；本包仅拥有页面交互、轮询与展示转换。
消息流只经HubService.Transcripts（Tail/Newer/Older）读取，按块累积在product.TranscriptWindow并转成共享行（ID=Block.ID）；上一帧可见首行<5且MoreBefore时自动加载更早内容，Key保证可见行不动；每次应用后按是否停在底部Trim，窗口裁掉最新端（MoreAfter）时暂停跟随新文字，滚到底部附近再重新加载最新。不再直接调用Store.History*，菜单只保留“最新消息”。
中间窗口页头有「对话/轨迹」切换，两个视图各自保持滚动位置。轨迹只经HubService.Traces读取并累积在product.TraceWindow：泳道时间轴（chart.Plot+Painter自绘当前窗口步骤，点击选中），时长/轮次/调用/子调用排布切换，ui.List虚拟步骤列表（Key保持可见行，顶部按钮或滚到顶自动加载更早，窗口未到最新时滚到底向前翻页，运行中轮询Newer），详情「第N轮·第M步」与概述/预览/原始内容（2KiB分页加载更多），字面搜索跳到步骤，子Agent步骤进入子会话并保留父窗口返回；引擎无Inspector时只显示说明。对话里工具块只按product.ToolView（engine.ToolDisplay的kind）呈现，桌面不出现工具名/引擎名判断（tests/architecture闸）：折叠一行为命令+退出码、读取路径、修改路径+增删行数、搜索关键词+命中数、其他工具名+状态；点击展开/收起，展开状态与已读正文按会话+分支+块ID存在workspaceToolBlocks（滚出虚拟列表、加载更早历史及Send/Stop/改权限/切计划导致的generation变化后都保持，会话或分支变化即重置）；命令输出等宽显示尾部，Display标明OutputInTrace的（Alva shell回执）只显示整理后的状态/退出码并保留轨迹跳转，不显示原始JSON；正文读取失败不缓存，再次展开重试（窗口更新不重试）；视图载入前请求的右栏标签在读取失败或会话/分支变化后丢弃；diff用MyGo editor.DiffView（FitContent），搜索结果是可点列表，读文件片段与子Agent摘要经Traces.Raw异步有界读取（≤4×2KiB，展开动作或窗口更新触发，不在Build中发起，迟到结果按epoch/binding丢弃）；「在右栏打开」经WorkspaceFileTab钉file标签（钉不住时退到项目文件搜索），子Agent为卡片（任务/运行中·完成·失败/摘要），「进入子会话」先选中调用步骤再经TraceWindow.ChildStepOf进入子会话并沿用轨迹返回；同轮较早待办折成「待办已更新」一行，最新清单完整显示。工具块的“在轨迹中查看”按工具自身native分支切到轨迹并选中步骤（带Block.Turn/History），替换原打开旧Inspector面板的入口；旧Inspector面板仍由设置页「数据与存储」、页头菜单与调试命令使用，未删除。
原生窗口独立250ms观察时钟最多一个排队UI closure，进度/审批与终态查询不依赖Build或compositor重绘；关闭observer取消时钟，过期closure不查询或Stop。自绘Build仅呈现当前状态。
等待pane复用同一观察时钟冷读已提交checkpoint；其他窗口保存/继续/放弃会更新本窗，只为同branch/Turn、同请求ID与binding的未解决请求保留草稿。revision变化撤销旧放弃确认，明确操作/刷新后的旧读不得回盖；读失败禁用checkpoint操作，成功后恢复，不自动执行。
持久问答复用同一binding草稿与既有interaction.Answer，提供无默认选项的单选/多选/自由文本；显式保存后仍暂停，不授予文件/进程/网络权限。结果按实际编码后的16KiB限制；到期请求只展示不再接受回答或审批。
每个问题用请求ID建立独立控件容器，输入标签带问题header；同一检查点的其他问题消失时，剩余问题的草稿/焦点不得串到别的请求。
审批与问答进入对话（workspace_interactions_desktop.go）：投影时把现有三路pending读取经product.CombineInteractions/BindInteractions放进消息行，等待中的请求是强调色边框卡片（卡内允许/拒绝、选项按钮、自由输入（秘密时掩码）、提交/可跳过时跳过，键盘可达，按钮忙状态保宽保焦点，失败在卡内显示错误并恢复），已处理的折叠成一行「已允许 · 运行命令 `…`」「已回答 · 选择了 B」等；卡片经HubService.RespondInteraction回答，同时把该请求在原路径标为提交中并推进其观察epoch，旧轮询不能恢复它，面板入口对同一请求同样忙；回执只在发出时的会话+分支（卡片epoch）有效，切会话/分支后迟到结果丢弃。按钮忙状态同时读卡片与原路径面板的提交中状态；草稿/错误记住来自哪一路读取，只有该路读取成功且请求确实不在列表时才删除（读取失败不丢秘密输入）；对话视图显示三路pending读取的错误并提供「重新读取请求」；pending集合不变时轮询不重投影。对话视图不再显示置顶审批/问答面板；轨迹视图只留一行「有 N 个请求等待处理」，各pane/设置保留原面板并加这一行，点击回到对话并滚到卡片；有等待卡片不在视口内时显示「有请求等待处理」跳转，从不自动滚动。回复底部一行淡色小字「输入 X · 输出 Y · 缓存命中 Z%」，引擎未报告缓存时不显示命中率。
即时问答与native审批分别保存提交中状态和观察epoch；请求在途禁重复提交，回执绑定session/generation/branch，成功后移除实际请求，旧轮询不得恢复它。两条冷读独立失败、分别清空失败链旧控件，不能阻断另一链或真实执行终态刷新；校验失败保留问题草稿。
普通会话Send走既有Submit；选中真实Worker会话时，Send捕获该Worker的文件/Skill及手动正文，经共享冻结器入既有FIFO，再请求原pump继续。入队本身不执行，提交后才消费捕获的匹配回执；dispatch失败保留已提交task并明确不得重发。重开不自动恢复执行，Waiting仍须先显式继续同Turn，再明确Resume队列。
等待面板顶部固定Refresh/Continue，完整请求、回答与放弃审阅位于独立滚动区；长问题/已保存结果不能把唯一继续按钮挤出视口。
会话侧栏在selected detail的UpdatedAt不旧于当前列表项时投影其真实状态，避免正文已完成而侧栏卡running；不修改冻结列表的顺序、成员或分页cursor，也不拿较旧detail覆盖较新列表。
输入区浮层按实际边界定位：/与@在整卡上方6px，控件菜单优先在各自触发器上方；不足时在视口内翻转/滚动。MyGo AttachTo同时绑定焦点与几何，picker保留Message作为owner，以实际frame差值定位整卡外沿；仅几何变化时补一帧，不能加入额外Tab停靠点或持续重绘。输入区8px对称内距、工具栏32px，Send/Stop为32px圆形。

## 约束
工具、AEP、Hooks/diagnostics、MCP/SubAgent/Memory、受管Skills/compatibility、browser与decoder配置均显式冷读；Build不装配能力或启动执行。异步读取与mutation回执只发布到捕获的session/generation/预期pane；实际后台写入照常收尾，迟到成功或失败不拉回旧页、不覆盖新草稿或错误。Gateway只呈现冷观察，Bearer与Stop控件绑定监听generation；一次指针手势也不能跨owner复用，诊断等待对应新帧。

SmallPen正式设计是视觉依据：先核对Foundation Tokens与组件variant，再装配Product页面；复用本目录shared controls，不能直接用框架默认外观替代已有设计。实现改动以同主题/同尺寸导出和控件几何对照验收；业务测试不代替视觉核对，不能为迁就实现反改设计。未实现的产品能力必须如实标识，静态样例数据不能成为运行事实。
用户预览只保留一个明确的客户端与数据目录；更新前核对未发送草稿、待导入文件和真实运行状态，保全后正常退出再更新，不逐轮另起预览客户端。自动化画面检查优先使用独立无窗口宿主。
沿用唯一Alva.app安装入口原位更新；checkpoint保留回执、源码差异与检查证据，不再逐轮留可启动的旧客户端或构建副本。启动后核对实际进程路径与构建ID，再报告最新版已运行；只完成build不能报已更新预览。清理旧程序用废纸篓，保留数据目录。
无WebView/npm/React。只在用户显式选择/粘贴/拖入时读取原件；ComposerFile文件流式捕获技术上限256MiB/文件、单次至多8个引用，PNG粘贴另限合计20MiB及既有8192边/16MP验证。原Upload接口仍保留20MiB/文件、每会话共享8条/40MiB暂存与选择集合重验，不能混淆两条输入预算。捕获不自动送模型，明确Send后的媒体处理仍按既有引擎能力/回执，不假称OCR/理解。消息呈现不是模型历史权威。
媒体evidence只开4条metadata页，显式manifest/selection/receipt点击才读有界JSON，Preview/显式Play才读全SHA核验派生BLOB；一个bitmap、最多一个pending帧UI closure。仅单独批准decoder后Play播放已验证静音MP4；已保存canonical WAV可独立显式播放，MyGo拥有共享系统output，window只拥有一条voice；声音故障不报成功。Pause/Seek/导航须join自身voice或真cancel/reap decoder，未完成保留owner并阻止关窗；无autoplay/WebView/模型投递，5fps播放clock不冒充source PTS，diagnostics非持久receipt。真实OS窗口可观察QA仍待完成。
## 业务域清单

路由选择/故障切换消费product/routing同一政策；既存branch按产品ID导航历史，过期账户不能因此新建执行。`workspace_routing_desktop_test.go`覆盖高级入口的动态停用与历史可访问，原普通模型菜单共用同一准入。
| 文件 | 职责 |
|---|---|
| workspace_composer_transfer_desktop.go / workspace_composer_transfer_desktop_test.go | 明确粘贴优先系统FileList、其次PNG、再原文字路径；只读选中格式、20MiB图片总量/64KiB列表/8项、加载忙碌拒绝；Composer原生Copy与legacy文件drop共用既有捕获owner，hover不读原件、无重复帧捕获，不新增Token或卡片样式 |
| workspace_automation_index_desktop.go / workspace_automation_index_desktop_test.go | 首页常驻自动化真实全库冷索引、稳定ID虚拟行与明确原owner选择；实际CRUD仍走原会话服务，不创建空会话/不启动调度 |
| workspace_density_desktop_test.go | 同尺寸真实MyGo多任务容量/字号/按钮/限宽选择器验收与可选fixture PNG；不发模型、不读取用户目录 |
| workspace_metrics_desktop.go | 单一正常密度的Foundation映射：界面13/辅助11/小标题14/标题20，普通控件32、图标动作28/图标16/小图标14、导航行28；阅读字号仍由原偏好控制，不增加密度模式 |
| workspace_layout_desktop.go / workspace_layout_desktop_test.go | B3根四边/列间8、Header36与y52纸张、三栏共享16圆角及有界原生布局过渡、左移开关/标题与固定右开关；左右辅助面subtle+1px border、主面surface无描边；Foundation220导航展开/完全隐藏与220–432有界宽度，左右共用8px指针/键盘splitter、方向键/Home/End；实际扣展开24/隐藏16壳宽且窄窗只约束显示不改偏好，右侧保留432阅读/320资料，专注常驻返回且折叠不Stop；无窗口控件验收与OS鼠标验收分开 |
| workspace_layout_preferences_desktop.go / workspace_layout_preferences_desktop_test.go | 左栏布局复用共享应用偏好逐字段稀疏CAS与250ms防抖；宽度/折叠独立gesture版本与旧回执隔离、未改字段投影远程回执，并发外观合并、失败再调重试和真实保存收尾后放行关闭；SQLite重开/跨窗与无窗口控件验收，不Stop执行owner或重置未存设置表单 |
| window_chrome_desktop.go / window_chrome_desktop_test.go | MyGo0.7.4使用macOS HiddenInset及TrafficLightPosition=(16,19)/其他平台Hidden、保留OS按钮与原生窗口边缘；按实时TitleBar.Left/Right/Height放置同中心36内容行，52/Left86得top8、y52纸张、collapsed开关x94；Right band统一补`max(0,Height-(top+36+8))`的列底guard，60/80高band同步下移所有列且不重复加native band；原Close守卫不变，无窗口几何与真实OS拖动/窗口按钮验收分开 |
| workspace_connections_desktop.go / workspace_connections_desktop_test.go | 连接来源/表单/手填模型与CRUD；每个模型行目录声明的上下文窗口只读显示（优先），否则给小输入框手填（空=未声明，非法文本保存时由校验拒绝）；表单外层共享实际剩余高度并有界滚动，pending审批/问答不被挤成零高，保留553基础高度并受原生安全36返回行后的实际剩余Body约束；RequestID创建/明确恢复保留后来编辑，删除审阅锁定ID/revision，失踪编辑不借其他账号metadata；表单自动填的模型目录随请求地址换源，用户手填的不覆盖；不再选认证方式，密钥留空即无认证（官方预设OpenAI/Anthropic/Gemini标「API Key」+获取位置提示，自定义/本地仍标「API Key（可选）」，后端校验不变）；新建连接默认勾选「启用此连接」，编辑沿用已存值；秘值掩码、失败保稿；sources/form真实返回移到同一native-safe页头并保留原handler/保存禁用，无卡片重复返回；sources固有卡片继续居中，pending挤压时仅外层viewport收缩并滚动完整来源列表，native左右安全区下逐项选择/返回与问答可达且零隐式回答/保存；表单头部为头像+「编辑连接/添加连接」，底部删除连接（仅编辑，沿用两步确认）/取消/保存修改，测试结果条每个密钥一行且全部失败时仍显示结果；管理页=左连接列表+右详情（头像/已连接徽标/密钥与端点摘要/按已启用·未启用分组并可折叠、可筛选搜索的模型开关列表，视觉徽标只来自显式声明，开关走原revision保存且不动密钥）；页标题右侧为「默认模型」选择器（workspace_default_model_desktop.go） |
| workspace_default_model_desktop.go / workspace_default_model_desktop_test.go | 设置·模型与连接页标题旁的「默认模型」（设计23 DefaultSelection）：kit Secondary按钮（尾随下拉图标）+向下展开共享模型选择器，首行「自动（第一个可用模型）」清除显式默认并注明当前会用哪个；显式默认显示「模型 · 引擎」，失效时加警告图标与「· 不可用」并说明不会自动替换；保存经HubService.SetDefaultModel（读到的快照CAS，冲突/不可用/失败给中文原因），保存中阻止关窗；只改应用默认，不动已存会话/草稿。新任务输入区：未明确选择时跟随NewTaskRoute（首个连接出现即自动采用），明确选择或已存草稿路由不变，占位路由不算选择；默认失效时模型芯片显示「（不可用）」并阻止发送、提示换模型。headless回归走真实首连接表单、选择器保存/失效/清除与离开再回首页，ALVA_F3_SCREENSHOT_DIR可选截图 |
| workspace_connections_keys_desktop.go / workspace_connections_keys_desktop_test.go | 有序密钥列表编辑器（已存密钥只显示末4位/「密钥 N」，替换/删除/备用密钥上限8，首位输入框=替换使用中密钥）、仅在列表真有变化时生成ReplaceKeys+Keys（Keep>=0沿用已存位次，<0为新值）、测试结果条（当前结果或LastTest，revision不符显示「配置已修改，需重新测试」）与多密钥/分组/截图回归（ALVA_CONNECTIONS_SCREENSHOT_DIR） |
| workspace_connections_manager_desktop.go | 模型与连接管理页：左栏自上而下「我的连接」→「检测到本机 CLI」同一滚动区、「添加连接」固定底部；零连接时右侧空状态（还没有模型连接+添加连接+本机CLI一句）；详情头/不可选原因提示（连接停用、无模型、无启用模型、官方预设未设密钥，均由已存连接推导、不阻塞）/访问摘要/模型分组筛选搜索与单模型启停保存 |
| workspace_git_savepoints_desktop.go / workspace_git_savepoints_desktop_test.go | 「数据与存储 › Git 与改动保存点」（放在数据与存储：受管工作树与保存点都存于数据目录下，且该页不按任务覆盖）：进入该页检测一次Git（可重新检测），显示版本/路径或「需要安装 Xcode 命令行工具」（说明不会运行/usr/bin/git占位程序）；「启用 Git 访问…」先弹Kit确认框，文案取自hub.GitAccessDisclosure（用途、每次隔离/采纳/移除单独确认、不自动提交/合并/推送/重置、不跑hooks/过滤器、不读全局配置与凭据、refs/alva/turns），并说明保存后重启生效；状态药丸已启用/重启后生效/重启后停用/无法启用/由启动参数配置；保存点开关（启动参数配置时锁定）附hub.TurnChangesDisclosure的范围、上限、保存位置与撤销核对说明，立即生效，本次未启用Git时提示Git仓库里的发送会被拒绝；消息上的「查看改动」只在保存点记录中显示；无头截图回归 |
| workspace_local_engines_desktop.go / workspace_local_engines_desktop_test.go | 设计稿23「检测到本机 CLI」：进入模型与连接时检测一次（可重新检测），每行名称/版本/路径摘要与「使用本机账号」或「已启用 · 停用」/「重启后生效」/「即将支持」（Codex/Claude Code/Pi现均可启用）；未检测到时手动填写可执行文件并检查；启用前必须确认，文案取自hub.LocalEngineDisclosure按vendor如实说明（desktop不按引擎名分支）：都以系统权限在工作区运行命令且Alva不读取登录；Codex为CLI登录目录与默认策略，Claude Code以用户目录运行、用终端同一登录与设置并自存会话记录、用户允许/拒绝规则先生效其余走审批卡、安全模式不加载CLAUDE.md/Skills/插件/hooks/MCP/自定义命令，Pi用~/.pi/agent登录与模型设置、不带入终端API Key环境变量、bash/编辑/写文件每次审批而读取/搜索直接执行、不加载扩展/MCP/Skills/模板/上下文文件；确认后才保存并出现在模型选择里（外部引擎行显示引擎名「Codex/Claude Code/Pi · 本机 CLI」）；无头截图回归 |
| workspace_models_desktop.go / workspace_models_desktop_test.go | 共享模型选择器（workspaceModelPickerHost：输入区与设置「默认模型」两个宿主，只是选中后的动作不同；后者向下展开、带「自动」首行、不显示收藏/参数动作与「配置模型」）；Foundation ModelRow整行hover/选中、28px收藏/参数独立动作、真实路由筛选/搜索与16384项虚拟键盘列表；本机CLI（engine-default）以引擎为身份，各占一行与一个终端图标筛选「<引擎> · 本机 CLI」；失效路由及不兼容参数拒绝 |
| workspace_model_preferences_desktop.go / workspace_model_preferences_desktop_test.go | 收藏、默认Agent及参数独立Save/Reload；真实会话导航/重开/跨窗参数观察、旧poll与保存回执隔离、显式空覆盖和dirty草稿保护；取消/冲突保稿、保存期间关窗守卫，不选择或执行 |
| workspace_model_options_desktop.go / workspace_model_options_desktop_test.go | 39行内参数组件与主选择器外侧12px浮层；独立已提交会话参数观察按session/branch/revision/epoch采纳，失败不退默认；Agent/思考草稿保留，Context未知禁用与已声明Vision只读 |
| workspace_controls_desktop.go / workspace_controls_desktop_test.go | Foundation Button/Input/TextArea/Select/Checkbox的内部原生映射；共用32px控件、保宽/保焦点与防重Loading、只重绘共享Lucide Loader及系统减弱动效、Ghost/Danger和焦点环；Disabled意图构建前传入，统一subtle填充/描边与secondary字（Ghost透明），真实Disabled保持MyGo整树0.5，正式设计0.6未声称精确复现；Loading优先且保焦点防重；无窗口键盘/几何/像素/重绘回归，不依赖框架默认外观 |
| workspace_switch_desktop_test.go | Foundation Switch的38×24/16px滑块真实像素与pointer/键盘checked语义回归，避免裸SwitchBase不可见 |
| workspace_companions_desktop.go / workspace_companions_desktop_test.go | 独立伙伴/群真实CRUD、明确账户/计费、稳定Skill与有限回合；已删除身份冷入口及成员原文只读、消息/轮次真实keyset继续加载；可选浏览缺席保留live CRUD及带有界警告的原观察/真实owner Stop；保留完成后pending reload |
| workspace_companions_wait_desktop_test.go | 真实本地HTTP等待、SQLite重开及原生继续群回合按钮的同Round/Turn补投回归 |
| workspace_companions_edit_desktop_test.go | 实际群设置取消后仍按已提交回复策略发送、失败保留独立表单、scope变更清除旧正文/轮次/审阅并冷读新事实；旧异步回执与A→B→A导航隔离 |
| workspace_resources_desktop.go / workspace_resources_desktop_test.go | 与Main同级的subtle+16圆角+1px border资源面（工具块在视图载入前请求的标签载入后再打开），ResourceTabs/动作在面外、36px Tabbar与原生右侧避让、28px关闭及More内弹出/收回；首页空态、无服务明确提示、零标签显式开合和高级导航暂时隐藏观察；32px路径/当前载入内容查找、文档阅读内距；实际4KiB Markdown/原始内容/校验入口、有界页与实际空错态，真实bootstrap/SQLite组合回归；来源身份消歧、排序/改宽CAS、关闭/选中/拖放及ABA隔离，不Stop |
| workspace_voice_desktop.go / workspace_voice_desktop_test.go | 显式系统本地录音、独立Stop/Cancel和真实Done收尾；结果绑定原草稿/会话，晚到或已改保留待采纳，32KiB预算，不自动发送 |
| workspace_goals_desktop.go / workspace_goals_desktop_test.go / workspace_goal_submission_desktop_test.go | 共用目标Dialog、幂等回执与项目/当前会话的冷cursor分页浏览重选；旧范围回调隔离，重开后显式首发引用真实原件 |
| workspace_permissions_desktop.go / workspace_permissions_desktop_test.go | 原生Ask/Auto/Full（三档文案与bootstrap执行一致，菜单与设置页共用）、Full范围确认、首页未明确选择时跟随应用默认档（换项目/路由回到默认）、明确选择才在首发写入，保存会话真实持久；选档退出Plan、开关Plan不改权限档，失败不伪报成功；非原生引擎的权限芯片按其声明的PermissionCallback能力显示（有则“逐次审批”，无则“此引擎不会询问”），不按引擎名 |
| workspace_engine_permission_desktop_test.go | 两个仅PermissionCallback不同的已注册引擎：标记随能力出现/消失，芯片说明与之一致 |
| workspace_picker_desktop.go / workspace_picker_desktop_test.go | 原生输入/显式菜单触发的命令、Skills及项目/最近/绝对路径文件候选和目录导航；取消/迟到结果隔离、Enter选取仅准备草稿；平台Cmd+Enter复用Send准入，菜单/IME/运行等待不误发，旧回执保留新草稿 |
| workspace_plan_desktop.go / workspace_plan_desktop_test.go | 首页本窗计划意图与已存会话真实下一Turn策略，成功保存才更新branch缓存；开关计划模式保留权限档，说明里写明关闭后仍是哪一档 |
| workspace_prepared_desktop.go / workspace_prepared_desktop_test.go | 捕获typed/DraftID版本选择、首发Create前复用目标范围/Plan校验；本窗引用owner在真实在途操作返回后释放关闭或未采纳claim，失败保留与匹配消费，不覆盖新草稿 |
| workspace_shell_desktop.go / workspace_shell_desktop_test.go | B3导航顺序：SidebarTools36在SidebarSurface外，只留开搜索对话框的28图标与28新任务按钮，旧侧栏内联搜索行已移除，欢迎/会话页同一入口；壳层同一左开关在侧栏右上与原生左区右侧之间移动，Main/标题同步向左、PanelLeft28真隐藏侧栏/分隔器；右开关独立于动画父容器保持每帧同位，主页头只预留28槽；普通聊天/目录单标题、位置只作tooltip，会话页头右侧放「对话/轨迹」视图切换，窄窗专注不换owner，More菜单由资源Tabbar呈现；真实本地模式Footer、40px品牌/24字号限宽首页及Ghost建议；首页Panel只打开空右栏，保留草稿/会话/业务pane，不Create/Send |
| workspace_search_messages_desktop.go / workspace_search_messages_desktop_test.go | 搜索对话框的消息部分：每条命中显示会话标题、已归档标记、我/回复与时间、两行内带高亮的片段；“加载更多消息”按游标再读一页（最多保留200条，迟到页按epoch丢弃）、出错就地重试、回填未完成时在命中上方说明进度；两边都空时显示“没有找到”；点击命中设置pendingAround并经navigateWorkspaceConversation打开，会话按Around窗口落在该消息处，导航查找失败时清掉锚点；测试：两次按键一次读、Esc取消计时、标题先于消息、高亮/归档/加载更多/进度/空状态、跳转落点、1–2字中文词在2100条更新消息之前也一页命中且不出现“继续搜索更早的消息”（短英文词仍保留这一步）；ALVA_F4_SCREENSHOT_DIR开启截图 |
| workspace_search_desktop.go / workspace_search_trace_desktop.go / workspace_search_trace_e2e_desktop.go / workspace_search_desktop_test.go | 居中DialogBase搜索已存任务与消息：停止输入300ms后自动提交（每次按键只重置计时器，Enter立即提交并取消计时，Esc/关闭同样取消），标题/目录结果在前、消息结果在后，标题结果与消息结果共用唯一一个结果行；真实`Store.PageSessions` 32/页游标前进后退（翻页不重读消息）、Enter经MyGo官方`OnSubmit`一次投递（一次Enter只发一次共享读、被hold的读不自我取消、同文再次Enter是合法刷新）、typed query未提交不沿用旧页、替换/Escape/Cmd+K重开以epoch取消迟到读、失败显示真实错误并按原请求重试、结果行仅从当前有效页经既有selection owner导航且保留草稿；结果行中心落在有界滚动视口内，无窗口验收不冒充OS窗口或已模拟队列迟到回调；一次已验证等待的稀疏数值诊断：同一epoch覆盖初次/翻页/重试的request与store-start/done耗时与错误布尔/计数、ctx-skip、dispatch-enqueued、UI dispatch内epoch-drop、applied及Build侧epoch/loading去重的render快照，只记epoch/字节长度/布尔/耗时/计数，不记查询文本、路径、会话ID或原始错误；普通build仅在已有diagnostic owner时输出否则静默，e2e仅复用MyGo既有MYGO_AUTOMATION opt-in回落到共享stderr logger，无新设置/env flag/协议/timer/polling/repaint/retry或行为变化 |
| workspace_panes_desktop_test.go | 左右独立开合、左控件/Main/标题同向无起跳及右控件每帧固定、Main实际收窄、窄窗资源专注同位返回、首页零创建/执行、SQLite零标签开合及高级pane/草稿保持；三栏圆角像素、真实动画中间帧/反向/结算停止与减弱动效回归 |
| workspace_developer_desktop.go / workspace_developer_desktop_test.go | approved Git共享Dialog绝对路径确认导入与仓库→Worktree两级导航，稳定Tab home草稿/Options、首发绑定及保留同一身份的设置重试；独立冷查询/迟到范围隔离，关闭归档不Stop，查找/通知/新窗口经共享归属恢复；普通首页与空Worktree暂存分离，无每Tab页面或轮询器 |
| workspace_conversation_tabs_desktop.go | 既有36标题行内的28会话Tab，复用Kit Ghost Button/InlineAction与资源Tab的纸张样式；加号只建草稿，单一下拉经虚拟列表找回，会话软删除投影项不显示；仓库导入复用Kit Dialog/Input/Button并保留失败输入 |
| workspace_navigation_desktop.go / workspace_navigation_desktop_test.go / workspace_navigation_boundaries_desktop_test.go | 独立共享项目索引8条/展开任务16条及最近页的单一虚拟导航；项目复用TreeRow展开/收起箭头，子区域外缩进4px，箭头占位保留在行内padding，子会话标题比目录标题内缩4px且选中/hover底色不再整块远离左缘；文件/状态/分页共用子区域缩进；新增pager请求的cursor/query/back成功一起采纳、失败保留原重试目标；冷Build与project epoch/子state隔离，父刷新失败保留map时旧子读仍结算加载且拒绝旧页；真实Detail回执按session/branch/generation验证，不以当前页冒充全库或读取文件正文 |
| workspace_picker_layout_desktop_test.go | Foundation Commands等宽双栏/References单栏、28px图标行与搜索页脚、窄窗纵排及General800px左对齐扁平布局的无窗口几何回归 |
| workspace_composer_geometry_desktop_test.go | 首页/对话短长输入的浮层上方锚点、工具栏不被覆盖、28px圆形操作与8px对称内边距、紧凑菜单触发点回归 |
| composer_stability_desktop_test.go | 默认跳过的本地墙钟 soak：实际 bootstrap/SQLite/MyGo 无窗口 Send/Stop、文件读取搜索、跨窗 CAS 草稿与 Close/reopen；独立记录内存/RSS、PDF worker 与真实清理，不以短测冒充一小时或 OS 窗口验收 |
| workspace_composer_desktop.go / workspace_composer_desktop_test.go / workspace_enter_desktop_test.go | Enter发送、Shift+Enter换行（Cmd/Ctrl+Enter仍发送）；输入法组字时Enter只选候选、候选菜单打开时只选条目、空白草稿Enter不发送也不加行、被准入挡住（运行/等待/忙碌等）时Enter仍是换行且草稿保留；多行输入、真实附件/路由/权限说明及发送/停止；内部描边保持四边8、28工具栏与8标签间距、16麦克风；IME、32KiB正文/超长粘贴附件、浮层、草稿和双轴对齐（粘贴由picker单一回调分派）；控制行在模型芯片前留上下文用量表插口；草稿提示后留MCP待批准一行插口 |
| workspace_mcp_approval_desktop.go / workspace_mcp_approval_desktop_test.go | 输入框上方一行「N 个 MCP 服务器在此工作区待批准 · 批准」（含Hook；覆盖会话设置的任务不显示）；点批准先二次确认，再复验配置未变并走SettingsService.Approve；Alva已决定审批留「已允许/已拒绝 · 工具展示」一行与等待卡不显示原始工具名的回归及截图 |
| workspace_context_meter_desktop.go / workspace_context_meter_desktop_test.go | M4 上下文用量表：芯片只显示引擎实测值（声明窗口时百分比，未声明只显示 token 数，无报告不显示），≥80% 警示；弹层列系统/工具定义/摘要/最近消息（标明按实测总数等比估算）、最近一次请求的输入/缓存/输出，引擎声明 ContextCompaction 时给「压缩」/「取消压缩」（经产品服务设一次性意图，芯片显示「下次发送前压缩」）；消息流压缩状态行（已压缩/无需压缩/压缩失败/摘要记录损坏）及「查看记录」跳到所属原生分支轨迹；无界面截图由 ALVA_CONTEXT_SCREENSHOT_DIR 输出 |
| workspace_drafts_desktop.go / workspace_drafts_desktop_test.go | 同逻辑home/会话跨窗同步的耐久手稿、250ms防抖CAS与导航/关窗flush；严格准备/文件回执冷恢复、冲突保稿和版本绑定消费，首次Create原子绑定身份后重开不发送 |
| workspace_composer_files_desktop.go / workspace_composer_files_desktop_test.go | 首会话前@/原生文件与>32KiB且≤8MiB粘贴共用捕获owner/预算/文件回执；原件与草稿恢复同链，粘贴失败重贴且不长期留存大字符串，其他待保存来源保留；迟到失败不覆盖新视图，选择不发送或授予目录权限 |
| workspace_attachments_desktop.go / workspace_attachments_desktop_test.go | Foundation Attachment与Badge、长路径Wrap/共享126px引用滚动区；首页待导入、明确发送时复用Upload、部分失败只重试剩余、原件/引用与分支准入不变 |
| workspace_settings_desktop.go / workspace_settings_desktop_test.go | 设置复用B3共享壳：导航Header36在左subtle+16圆角+1px border面外，主表面y52无border；8类SettingsNav使用native-safe行，唯一返回位于主面Header36，应用级与实际会话级配置分开；connection sheet使用8 inset且保留原表单内容；规则与 Skills 按已存项目直接管理（不需选任务）；会话类复用原MCP/插件/工具/权限/导出入口，数据与存储页可滚动、数据目录只读并承载Git 与改动保存点，不伪造清理功能；同一审批/问答在设置壳及连接表单仍可操作，设置主体另有「有 N 个请求等待处理」一行入口回到对话卡片，原会话/视图与媒体冷索引恢复，草稿/运行/播放收尾回归；真实pending与展开连接表单在1240×850/960×680及原生左右safearea下均可滚达动作且不隐式回答/保存 |
| workspace_settings_scope_desktop.go | 设置/资源/自动化共用有界已存任务选择器及exact owner冷验证；选择统一校验当前结果成员/加载owner，显式select经原导航保存草稿并等匹配Detail回执再Open；隐藏读取按epoch结算和缓存、不抢导航，普通后台poll不撤销已验范围；不Create/Send或扩大权限 |
| workspace_lifecycle_desktop_test.go | 真实取消收尾期间跨会话保持Stopping与防重Stop、延迟准入期间新输入不被旧回执擦除 |
| workspace_actions_desktop.go / workspace_actions_desktop_test.go | 明确首发的真实Create/Detail/Submit、部分失败身份保留、草稿导航、同会话重载禁发与持久fallback可取消回归 |
| workspace_view_desktop.go / workspace_routing_desktop.go / workspace_project_desktop.go | 高级面板分派（workspacePaneBuilder同时回答当前是否显示对话）、保存分支与账户/计费归属的fallback批准/禁用、原生项目目录选择 |
| workspace_assets_desktop.go / assets/ | 一次注册有平台回退的设计字体、固定Lucide原始SVG与语义表面色；包含来源哈希、完整OFL/ISC/MIT许可 |
| preferences_desktop.go / preferences_desktop_test.go | 无会话General页、共享选项的实际原生Select与明确Save/Reload、保留冲突/失败草稿；跨窗theme/body size、未定义布局的Density禁选和只读系统reduced motion，SQLite/bootstrap重开、冷Build与保存期间关窗守卫的无窗口回归 |
| developer_desktop.go / developer_desktop_test.go | 无聊天会话的开发者测试/评估入口、动态Connections目标刷新/旧预览失效、明确模型选择/预算/任务集、冷预览绑定与运行/停止/分开报告；1240×850实际保存连接至推理、跨窗禁用及阻塞解析时Stop可达/实际join的无窗口控件回归 |
| wait_desktop.go / wait_desktop_test.go | 默认off等待面板、完整请求/已保存结果与可复制Turn ID、跨窗观察/绑定草稿/旧读排除/读失败禁用；只保存结果、同Turn继续和重新审阅后放弃，1240×850无窗口控件回归 |
| wait_question_desktop.go / wait_question_desktop_test.go | 持久单选/多选/文本与编码限额，拒绝空白保存；重开/明确继续同Turn、过期禁用、独立写审批、多问题草稿隔离及滚动动作可达，不要求手写JSON |
| app_desktop.go | 正式工作台装配（消息流单独一份带chart钩子的Markdown选项，轨迹沿用不含该钩子的选项）、共享虚拟消息或执行轨迹（trace状态随会话切换重置、轮询时跟随运行中轨迹）、异步会话/观察/发送与明确审批；会话参数已提交观察独立于高级配置编辑态，真实导航/轮询复用已有Settings读取；高级面板由workspace入口分派；打开/轮询/更早内容分别走Transcripts Tail/Newer/Older，MoreAfter取代旧reviewing |
| panes_desktop.go | 固定高水位Inspector、typed child钻取/返回父页与2KiB原文（入口在「开发者」调试区与页头菜单） |
| workspace_trace_desktop.go / workspace_trace_desktop_test.go | 对话/轨迹切换、时间轴与排布切换、虚拟步骤列表与向前/向后分页、详情三标签、搜索跳转、子会话进入/返回（含子Agent卡片的待进入跳转）与不支持说明；页读取被丢弃时（epoch仍匹配）也结束loading，generation变化（Send/Stop/上传）则按当前位置重开轨迹；搜索/详情/原始读取各有独立epoch，丢弃时同样结束busy；选中的未完成步骤配对后重读详情；运行结束后在途读取完成再补一次Newer；分页出错后滚动不再每帧重试，等用户操作或下一次轮询；原始内容按记录序号定位；测试覆盖切换保持两侧滚动、加载更早不跳动、详情与原始分页、子会话、无Inspector引擎、搜索与时间轴点击，以及丢弃读取/搜索不卡住、未完成步骤配对后刷新、结束后补读、同角色原始记录按序号、出错退避，ALVA_UI_BENCH=1时轨迹滚动帧CPU p95≤8ms门 |
| export_desktop.go | 已选branch/typed子路径的实际JSONL私有导出；可选真实关联child，失败不报成功，Close等待写入；分类只筛当前metadata页 |
| shell_desktop_test.go | 真实应用内后台job冷列表与native显式Stop等待reap，不启动模型 |
| tools_desktop.go | 对话之外（pane/设置）的置顶真实单选/多选/Other/自由回答、失败保稿和提交中防重；问答不增加权限；工具页下方后台Shell列表/Stop/idle reset复用应用owner |
| tools_desktop_test.go | 七个设置页冷读与开关/保存回执的原pane/task/generation/epoch隔离、真实提交保留与零执行；问答独立读错、防重、实际答案格式/纠错和重开后旧回执回归 |
| gateway_desktop.go / gateway_desktop_test.go | 显式Gateway Start/绑定generation停止与一次Bearer可见性；跨窗停启/晚回执清过期凭据，冷观察和Closed/Stopping守卫，旧按下控件不能停止替换owner |
| media_desktop.go / media_desktop_test.go | cold来源/产物/selection/receipt分页、显式实际JPEG预览/释放及MyGo无窗口回归 |
| handoff_desktop.go / handoff_desktop_test.go | 仅当前消息窗口内时间线块的handoff ID→显式读取exact已保存脱敏snapshot，不恢复或执行 |
| playback_desktop.go / playback_desktop_test.go | actual ffmpeg+MyGo Play/Pause/seek、单Bitmap.Update或audio mixer position、one-closure背压、导航回收；fixture双流排空后回收，失败也清理；真实OS窗口另验 |
| audio_desktop.go / audio_desktop_test.go | canonical WAV→有界in-memory MyGo voice、显式Play/seek/Close，设备错误不冒充可听成功；冷构造/非发声fake voice测试，不声称真实声学验收 |
| automation_desktop.go / automation_desktop_test.go | 普通会话paused-first CRUD、固定账户/计费确认、冲突保存保稿/重开已提交事实、编辑暂停与ID/revision绑定二次config-only删除；刷新撤销旧审阅，不私自Tick或执行 |
| app_desktop_test.go | MyGo无窗口启动/输入/停止状态与selected侧栏终态/新旧快照/cursor隔离回归；共享workspaceStaticView固定既有业务测试的结算帧，真实动效另由panes测试使用原生时钟检查 |
| observer.go / observer_test.go | 独立时钟的有界UI观察；无重绘仍刷新，慢UI不堆积，关闭不迟到读或Stop |
| debug_desktop.go / debug_desktop_test.go | 独立默认关闭诊断owner注册实际产品视图与Send/绑定实际执行owner的Stop，select_route调用当前模型菜单handler；草稿仅长度/SHA、路由有界、controls/execution分开；Gateway过期凭据撤销后须新帧才可截图，真实HTTP/MyGo回归不冒充OS窗口验收 |
| windows_desktop.go / windows_desktop_test.go | 最多8个同app观察窗共享product/runtime；资源收回走真实Close守卫后聚焦来源，来源关闭则原位/现存工作台，清除双向关系不保留旧缓存；关闭不冒充Stop |
| workspace_session_ops_desktop.go / workspace_session_ops_desktop_test.go | 左栏会话行「任务操作」菜单（也可右键）：重命名/删除确认使用apps/ui/kit的Dialog/DialogHeader/DialogFooter/Button，同会话在置顶组与项目组同时出现时行key带区域前缀；重命名对话框、置顶（「置顶」组，用星标图标，最近列表不重复）、删除二次确认（软删除，说明数据仍保留在本机；运行中的会话菜单项禁用并提示先停止）；已停止的回复在对话下方出现「继续」条，点击走TurnService.Continue，消息流显示「继续生成」状态块；管理与继续只经Conversations/Turns服务，UI不碰产品行。系统菜单不进无界面截图，对话框/侧栏/继续条的截图见ALVA_SESSION_SCREENSHOT_DIR |
| attention_desktop.go / attention_desktop_test.go | 应用级（非每窗）系统通知：窗口都不在前台时，回复完成/失败、等待处理、需要审批、需要回答各发一条（通知ID session:<id>，同会话新通知替换旧的，标题固定为「Alva」、正文是固定短语，不含会话标题、审批或提问内容；状态表随会话离开观察页而清理；点击已删除会话的通知被忽略）；首次观察只建立基线不回放历史，用户自己停止不通知；点击通知选中该会话并把窗口前置（无窗口则新开）；只读Conversations/PendingApprovals/PendingQuestions，不替用户作答 |
| skills_desktop.go / skills_desktop_test.go | 设置›规则与 Skills（任务菜单「项目技能」同页）：不需选任务；已存项目选择器（有任务时默认其项目，私有工作区也列出，否则最近使用），无项目时空态复用添加项目菜单；项目Skills列表（来源/版本/调用方式，开关=在用/已归档，⋯编辑/停用并归档/恢复，旧版本单列）、按名称搜索与内联编辑表单；项目规则按任务经兼容配置显式开启；「当前任务」区只在选中任务时给出本任务的项目技能开关、兼容配置与其启用的规则文件；换项目/重开丢弃旧回执，不建全局Skills根、不扫描、不执行；测试覆盖无项目、无任务项目、选中任务、开关/归档/编辑/搜索与可选截图（ALVA_F1_SCREENSHOT_DIR） |
| compatibility_desktop_test.go | MyGo实际配置路径输入/明确启停、未初始化native Skills仍可用、换项目/重开页面隔离迟到的Skill原文与零执行回归 |
| workspace_interactions_desktop.go | 审批/问答卡片（等待时卡内操作、处理后一行）、按块ID的可操作请求与草稿/忙/错误、经RespondInteraction回答并同步原路径提交中状态与epoch、会话+分支范围外的迟到回执丢弃、等待请求跳转与其他视图一行入口、用量行；只按块类型与Display kind呈现 |
| workspace_interactions_desktop_test.go | 各状态卡片文字（含无正文已回答）与用量行（有缓存/无缓存）、对话里的读取错误与重试、读取失败保留卡片草稿（native与Alva问答）、面板在途时卡片忙、pending不变不重投影、Alva审批卡允许/拒绝调用到执行owner且对话里不再出现置顶面板、外部引擎卡片拒绝/选项+秘密输入回答且失败在卡内显示并保留草稿、切分支后迟到回执丢弃、等待请求跳转/轨迹与pane入口、Alva多选问答、Markdown表格渲染；ALVA_INTERACTION_REVIEW_DIR时保存审批/问答卡等待与已处理的无窗口截图 |
| workspace_tool_blocks_desktop.go / workspace_tool_blocks_desktop_test.go | 按ToolView的engine kind画工具行/子Agent卡片/待办清单，按块ID展开状态、有界异步正文、DiffView、右栏打开文件与进入子会话；测试覆盖各类型折叠文字/展开内容/跳转目标、读文件片段与右栏、迟到读取丢弃、子Agent进入与返回、待办折叠、滚动后展开保持、shell回执显示状态、失败重试、generation不重置而分支重置、待开标签丢弃，ALVA_UI_BENCH=1时21k行含工具块滚动帧CPU p95≤8ms门 |
| workspace_transcript_desktop.go / workspace_transcript_desktop_test.go | product内容块（含绑定进来的pending请求）→稳定ID行与工具/来源投影（类型来自Block而非引擎名，工具块交workspace_tool_blocks，交互块与用量行交workspace_interactions，压缩状态块交workspace_context_meter）、截断块明示只显示开头、可见行驱动的自动分页；共享有界列表独立top16、左对齐最大960与输入边界一致，正文默认14/1.6/段8/轮16且消费已保存阅读设置；用户气泡hug/560约束、对称8/12内距，普通消息无头像槽和重复身份行，已存来源在消息更多入口读取；沿同一Markdown注册，回复正文构建时把会话/行ID/是否流式交给图表钩子；工具披露的“在轨迹中查看”切到该工具自身分支的轨迹步骤，拒绝旧会话/分支/行绑定、未知owner不猜当前分支，不用composer目标给历史贴模型 |
| workspace_chart_blocks_desktop.go / workspace_chart_blocks_desktop_test.go | 仅消息流Markdown的`chart`代码块钩子（轨迹详情/导出仍为原文）：product.ParseChart结果按块文本缓存（≤32条/≈8MiB，LRU；字节估算含键文本、标签、几何与绘制缓冲/路径上限），每块的「查看数据/查看图表」与选中状态按会话+行ID+块序号保存（≤256），滚出再回来保持；ui/chart绘制bar(Rect+NewBand，可堆叠)/line(MinMax按像素列降采样)/area(同样按像素列取首/最低/最高/末点但保留下标，上下沿对齐，复用路径与缓冲不逐帧分配；堆叠时null在自身带上断开)，长度为1的连续段画圆点，pie(Pie/Sector+值图例，超7项折叠「其他」，第8项起选中时在图例下读出)/scatter(Point)，多series图例，chart.Select悬停/键盘读数（饼图按同样规则：指针移动才改选、方向键在悬停时仍有效、离开清空），经验证的8色分类色板随主题明暗切换；图区固定220px。流式中未闭合或解析失败显示「正在生成图表…」；回复结束后，仍无效则原文代码块+「图表数据无效：原因」，块到消息完整正文末尾仍未闭合（停止/失败/60KiB截断）则原文+「代码块未闭合」——以完整row.Text判断，完成后约250ms的逐字显现期间不闪错；测试覆盖五类型绘制与明暗截图、占位/回退/未闭合、显现期不闪错、孤点、堆叠缺口、饼图折叠读数与悬停键盘、切换、滚动保持、暗色像素、缓存估算与上限，ALVA_UI_BENCH=1时5个2000点折线、5个双series面积图同屏滚动p95≤8ms门 |
| workspace_process_desktop.go / workspace_process_desktop_test.go | 显式公共commentary与工具连续段的四层披露，最终/未知/部分回复及交互保留在外；真实attempt终态、CallID分页锚点、每页32与状态键总预算256，私有推理不当公共说明；查看不执行或Stop |
| workspace_repository_navigation_desktop_test.go | 计数／阻塞式假Git源和真实SQLite／Kit行：已读展开零I/O、首读／刷新不强开、错误保快照、+N明确采纳与旧批次隔离；不调用账户或用户Git |
| workspace_navigation_tabs_desktop.go / workspace_navigation_tabs_desktop_test.go | 单一项目分组、8px层级与独立Worktree行尾会话披露；默认两层、当前Header顺序、非当前冷读，最多16个范围索引并取消/隔离迟到回执，关闭披露不归档/Stop |
| workspace_transcript_scroll_desktop_test.go | 真实SQLite历史下滚到顶部自动加载且首个可见行不变、往上翻时新内容不拉回底部、裁剪窗口滚到底部重新加载最新、无“更早的消息”菜单；ALVA_UI_BENCH=1时2万行无窗口滚动帧CPU p95≤8ms门 |
| team_desktop.go | 原生collaboration、真实Worker会话focus；捕获该Worker文件/Skill与手动正文入原branch的typed FIFO，提交才消费匹配回执；队列编辑/取消/分页、显式resume/stop和持久生命周期 |
| team_desktop_test.go | MyGo建Team/Worker零执行、typed文件/Skill入队重开/防重/显式FIFO与同Turn等待继续、原件/派生损坏在HTTP前失败且保留新稿；跨pane审批及真实Stop等待owner清理并保留后续队列 |
| workspace_turn_changes_desktop.go / workspace_turn_changes_desktop_test.go | 消息动作的Kit改动Dialog，按Turn/revision读取最多128文件及8KiB原件/后态页；先审阅再显式撤销，过期拒绝保稿，独立epoch隔离与实际动作收尾；不在Build查询或启动模型，不新建Token/浮层壳 |
| worktree_desktop.go / worktree_desktop_test.go | explicit首Turn前隔离、冷SHA/path索引与8KiB raw diff页、二次确认真实采纳及整树删除审阅/独立确认/Worker退休；离开释放正文、未知不重试，无OS窗口验收主张 |
| approvals_desktop.go / approvals_desktop_test.go | 对话之外（pane/设置/资源专注）的置顶one-call审批，完整正文有界滚动/动作行独立；Allow/Deny共享Loading保焦点尺寸，实际回执防重、问答隔离与旧读排除 |
| workspace_engine_interactions_desktop.go / workspace_engine_interactions_desktop_test.go | native审批/多问题opaque handle及poll/epoch（读取更新后重投影卡片）；对话之外的置顶面板；完整请求滚动、动作可达/保焦点、Other空白拒绝、秘密掩码、失败保稿、成功隐藏原请求且不伪造resolved事实；Build无I/O |
| preferences_motion_desktop_test.go | 应用减弱动效的真实Save/CAS/跨窗投影及paint-only Loader停止请求帧；系统减弱要求始终有效 |
| settings_form_desktop.go | 设置表单唯一owner：作用域条（应用设置/仅本会话/改回应用设置；权限页只编辑应用设置）、冷读与按pane/task/generation/epoch隔离的保存/开关/批准/恢复默认，确认卡、字段错误与路径/列表/只写密钥（遮罩）控件；每次读回同步本窗的新任务默认权限 |
| settings_security_desktop.go / settings_security_desktop_test.go | 设置·权限与安全（不选任务也可用）：新任务默认权限三档（QuestionOption行，草稿→保存→回执，升到完全访问先确认范围，读值CAS），选中任务时「当前任务」显示其已保存档并复用输入区权限菜单修改（下一轮生效，Plan开启时注明权限档不变），各工作区已批准的宿主项（MCP/插件/Hook等，配置变化标为不再生效）逐条撤销；本窗冷读应用默认供首页输入区（首页可见时最多3秒刷新）；不改已有会话、不授予宿主访问；无界面测试覆盖有/无任务、Full确认、撤销与首发取默认/明确选择，截图见ALVA_F2_SCREENSHOT_DIR |
| settings_pages_desktop.go | 「插件与工具」概览与能力开关，工具、Hooks与诊断、浏览器、媒体、扩展插件中文表单；保存不启动进程，主机项启用先确认并只批准当前任务工作区 |
| settings_mcp_desktop.go | MCP 服务器列表/编辑（本地命令或远程HTTP、请求头遮罩、认证无/OAuth）、明文传输提示、显式测试连接与工具列表、OAuth授权/取消/撤销 |
| settings_pages_desktop_test.go | 表单保存不自批、启用先确认、编辑撤销批准、中文字段错误与草稿保留、恢复默认需确认的无界面回归 |
| workspace_thread_desktop.go / workspace_thread_desktop_test.go | 运行中Enter排队、⌘Enter插话（引擎不支持则服务降为排队并在输入区内联提示）、输入区上方的排队条（状态徽标、修改、取消、暂停后「发送队首」）；用户消息悬停的「编辑并重新发送」「从这里分叉」与「‹2/3›」切换器（只空闲可切）、最后一条回复的「重新生成」、分叉来源条与跳回来源位置；禁用时给出原因；全部经 TurnService/ConversationService，控件用Alva Kit，无新增kit_adoption条目 |

部分长Turn在窗口首部折成过程行时，使用明确「加载更早记录」每次经同一有界Older服务读取；不得以可见行数少为由自动排空旧历史。工具scope清理独立于过程是否展开。

仓库展开／收起只切换本窗已读快照，不再次读Git；首次展开或右键「刷新 Worktree」才读取，失败仅明确刷新重试。读回执不拥有展开状态，迟到完成不能重新展开。刷新新增路径先在行尾以既有Ghost Button显示+N，明确选择才显示最新批次；旧批次按钮不采纳后来结果，不改会话／Tab／草稿或执行权限。快照是本窗视图缓存，窗口重开首次重读，不新增持久import状态或定时扫描。

仓库后台读取不在已有树之前插入loading行，也不对全部缓存仓库行切换disabled外观；读取中的仓库在同一行尾显示有界loader，节点位置保持。workspace_navigation_motion_desktop_test.go使用真实动画／静止指针验证刷新几何与展开稳定性。演示标记只属于已注册的内建本地demo route（发行版无此route）。无任何可用模型时输入区上方显示“添加模型连接”引导且发送禁用并说明原因；指向已移除demo route的旧会话提示重选模型、不静默改选；Gateway无route显示“Gateway 暂未开放”，与外部默认引擎选择独立。
