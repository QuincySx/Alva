# navigation

> 来源：旧 JSON 包的 `requirements/navigation.json`（该包已于 2026-11-09 删除，见 git 提交 690c4525）。本文件是这些需求的正本；页面位置按新包路径和元素 `data-name` 链给出。

## 更多菜单的作用范围

每个「…」只列出针对触发位置所指对象的操作。会话页头对应当前会话，任务行对应那条任务，消息行对应该条消息，文件或资料工具栏对应正在看的内容，技能行对应该项技能。查看子智能体的对话时，父会话菜单随父视图一起收起，返回父会话后恢复。工作台设置、新窗口和开发者工具从工作台自己的入口进入。

- 行主体、展开箭头与「…」各自响应。打开行菜单时，保留当前选中项和草稿。
- 菜单操作绑定打开时的对象。如果该对象已经关闭、移除或切换到另一个会话，旧菜单不能把操作转给新对象。没有适用动作时省去菜单入口。
- 验收时先选中 A，再打开同列表 B 的菜单操作 B，检查 A 的选中状态与内容。右栏另按[窗口规则](./resources.md#中间聊天区与右侧资料区)验收：标签操作归目标标签，阅读操作归当前资料。

## req_alva_navigation_settings — 设置返回工作台

设置侧栏留白：固定标题栏下，导航表面到第一组标题留 20px；各组之间 24px，组标题与首项 8px。同组导航项高 32px，间距 4px。短窗口滚动分类列表，标题栏保留。


状态：主设置页头 HeaderReturn（复用 Ghost/Leading Button）是既有设计契约，原生General/Developer及本波Models and connections复用同一设置壳；静态原型只演示页面跳转，真实OS焦点验收另列。
触发：主设置页头左上箭头+返回工作台，高36，与原生标题栏按钮中心同线；设置分类切换不是退出，不用浏览器历史逐类后退。首次进入设置记录原工作台/会话及视图来源，分类切换不覆盖来源。
动作/owner：UI只改变视图，保留会话/文本/引用草稿、Inspector位置与原执行owner；导航不创建会话、不保存配置、不测试模型、不Stop。媒体离开仍由原owner真实join并释放正文，返回只恢复原冷索引位置，不自动恢复播放。
未保存：General与连接表单各自保留本窗草稿；明确Save才写共享产品服务，显式Reload读取已保存值并替换本窗编辑，冲突/失败不得冒称已保存。连接Cancel是明确放弃未存表单；一般设置分类导航不等同Cancel。保存未实际返回时禁止关闭承载窗口，不能把隐藏/退订当已完成写入。
禁用/异常：缺少对应共享服务的分类说明不可用；读失败不显示空成功、不启用依赖旧revision的写入。原入口会话/视图已不匹配时安全回工作台，不恢复另一会话的私有定位。
验收：通用→模型→开发者连续切换，左上始终可返回最初工作台/会话；草稿/Inspector位置仍在，任务无Stop；媒体没有自动播放。General的CAS失败/跨窗同步与连接CRUD分别用各自共享owner回归，不能由原型跳转代替。

绑定位置：
- `pages/设置/33 规则与 Skills.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/36 Gateway.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/35 权限与安全.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/32 插件与工具.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/37 开发者测试.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/31 通用.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/34 数据与存储.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/23 模型与连接.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/38 开发者评估.html` → `SettingsRegion / ReturnRow / HeaderReturn`

标注：
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/33 规则与 Skills.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/36 Gateway.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/35 权限与安全.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/32 插件与工具.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/37 开发者测试.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/31 通用.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/34 数据与存储.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/23 模型与连接.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- [behavior-contract] req_alva_navigation_settings — HeaderReturn 位于导航最上方，箭头+返回工作台。静态原型回22；运行产品回打开设置前的工作台/会话，不停止任务，不用浏览器历史逐项退设置分类。 — `pages/设置/38 开发者评估.html` → `SettingsRegion / ReturnRow / HeaderReturn`

## 桌面浮层的交互约定

- 按钮的选项、模型列表、输入补全等使用锚定弹出层，从触发处展开，贴近窗口边缘时调整位置。弹层内部的键盘操作跟随组件语义，输入补全继续由原输入框接收文字。
- 需要填写、审阅或确认的操作使用居中对话框。遮罩后保留当前界面，交互焦点限于对话框。长内容仅滚动正文，标题和主要操作保持可见；小型确认按内容确定高度。
- 同一项任务在步骤之间沿用外框。返回保留该流程约定的草稿，取消和 Esc 回到发起处；正在写入时由原保存操作结束后解除关闭限制。
- 浮层的边缘、背景、圆角、阴影、遮罩和窗口边距由 Alva Kit 统一绘制。系统文件选择器和系统菜单沿用操作系统的行为。

## req_alva_navigation_wizard — 连接表单的返回与退出

状态：24来源选择+25/26共用表单，静态连线不执行网络/账户检查/保存。新建和编辑以caller/mode/稳定ID/revision及返回目标区分，不靠标题推断。
新建：23 Add→24；OpenAI/Anthropic/Gemini预设进入25同一结构，Custom/Local进入26同一Custom结构。24关闭回到发起处；25/26左上Back→24且保留同一未存草稿，二者不是顺次第二/三步，没有必须Fetch模型的第三步。Back不测试、不保存、不创建会话。
编辑：23连接设置→原ProviderForm，带已有ID/revision/值；返回/Cancel直接回23，不回来源选择，不分配新ID。Key输入为空表示保留已存Key；Cancel释放本窗新秘密草稿、不清除持久凭据。
保存：显式Save经共享product连接服务一次提交字段和手填模型；只有成功回执才回23并定位该ID。失败保留表单与可恢复内容，冲突要求Reload，不自动覆盖；忙碌时禁重入与关闭，等待实际回执。
取消：创建Cancel/关闭明确丢弃本次未保存表单回23；编辑Cancel只放弃修改回23。取消不是上一页，不能保存半成品、删除既存连接或Stop当前任务。普通设置分类切换保留本窗草稿，不等同Cancel。
来源切换：创建Back回24后再次选择同一来源保留全部未存草稿；选择不同来源按新预设重新初始化本次表单，丢弃前来源未存字段与秘密，不写任何持久配置、不跨账户迁移Key。这是本波实际行为，不声称存在每来源独立草稿；真正Cancel才清空本次草稿，普通设置分类切换/返回工作台保留本窗编辑便于继续。
owner：UI持有导航来源、mode与未存草稿；共享product服务校验ID/revision并提交；bootstrap装配路由和存储。原型25仅代表共用布局，不证明运行时创建/编辑或焦点保持。
验收：24→25/26→24→原来源草稿保持；编辑返回仍同一ID；Save失败留原页、成功才回管理；Cancel零写入；分类切换/返回工作台不Stop执行。切换不同来源不把旧Key/headers带入新账户，未保存草稿重置与同来源保留分别覆盖。

窗口壳：24/25/26复用req_alva_navigation_native_shell的native-safe顶部36返回行，保留原WizardBack节点ID和既有返回目标，移出居中卡片而非复制按钮；卡片在返回行下的剩余区域居中。运行端pending问答也在该行之后，不能覆盖系统按钮区。保存中沿原owner禁用返回/关闭。

绑定位置：
- `pages/连接/24 选择供应商.html` → `SheetBody / Dialog / DialogHeader / Close`
- `pages/连接/25 配置连接.html` → `SheetBody / Dialog / SheetReturnRow / WizardBack`
- `pages/连接/26 自定义连接.html` → `SheetBody / Dialog / SheetReturnRow / WizardBack`

标注：
- [behavior-contract] req_alva_navigation_wizard — 创建Back回24保留草稿；编辑Back/Cancel回23保持ID；Save成功回管理，Cancel放弃未存表单，分类导航不等同Cancel。 — `pages/连接/25 配置连接.html` → `SheetBody / Dialog / SheetReturnRow / WizardBack`
- [behavior-contract] req_alva_navigation_wizard — 创建Back回24保留草稿；编辑Back/Cancel回23保持ID；Save成功回管理，Cancel放弃未存表单，分类导航不等同Cancel。 — `pages/连接/26 自定义连接.html` → `SheetBody / Dialog / SheetReturnRow / WizardBack`
- [behavior-contract] req_alva_navigation_wizard — 关闭来源弹窗后回到打开它的位置；选择 API 来源进入连接表单。 — `pages/连接/24 选择供应商.html` → `SheetBody / Dialog / DialogHeader / Close`

## req_alva_navigation_native_shell — 原生标题栏与可隐藏导航壳

状态：2026-11-06 用户已批准 B3 并授权正式回写。本节是工作台导航、标题行、会话标签与开关的单一权威正文；与旧静态样例冲突处以本节为准，设置返回、草稿和审批政策仍由既有设置/资源 requirements 维护。

窗口壳：静态样例使用 36 高原生工具行，按钮中心 y26；左右/底部/栏间与工具行下沿到内容卡片均绑定现有 ui.space.2（实际 8）。顶部安全区读取 MyGo TitleBarHiddenInset 的真实 c.TitleBar.Left/Right/Height，不自绘红绿灯，不把 ui.size.header 误绑成 52。左开关保持在原生安全区右侧或左栏右上两个既定端点；整个窗口只有一个右栏 Panel 开关，在右栏展开时位于右栏 header，关闭时保持窗口最右同一边缘锚点。右栏「+」只添加资料，单个标签的操作从该标签的右键菜单进入。当前会话的等待、Inspector 与路由等入口在中间页头的「会话操作」。左栏底部「本地工作台」提供「新窗口」和「开发者」，旁边齿轮打开设置。新任务和 Git 导入分别从左栏工具行与项目标题的加号进入。右栏行为见 [资料栏契约](./resources.md#req_alva_resources_layout)。

左栏整理提案（2026-11-13，设计审阅中，尚未实施到 APP）：侧栏只保留「项目」与「最近对话」两组内容；伙伴与群聊、自动化仍是固定功能入口。项目区统一容纳 Git 项目与普通目录，二者产品身份与存储服务不合并。Git 项目根用 Code 图标，默认只列 Worktree；每行可显式展开其已打开标签的快切列表，规则见下文；普通目录根用 Folder 图标，展开列该项目的普通会话。Worktree 的 Agent 会话继续位于主标题栏 Tab，默认不展开会话层；用户显式展开单个Worktree时允许可选第三级快切。示例使用一个 alva-agent Git 项目与一个产品资料目录，避免同名假数据造成重复印象；示例默认展开不构成运行端自动展开策略，实际展开状态独立持久化。

项目添加入口：项目标题右侧的 Plus，名称「添加项目」，代替常驻的「导入 Git 仓库」列表行；现有 Git 导入服务由此动作承接。点击复用现有 Dialog、目录选择／路径 Input 与确认 Button，选择本机现有目录后由产品服务识别 Git；Git 目录进入仓库／Worktree 流程，普通目录进入普通项目流程。明确确认才加入导航，打开／取消／输入不写入、不建会话或启动模型；读取或导入失败保留输入和重试。不得把项目添加和顶栏「新任务」混为同一个动作。待本提案确认后再调整运行端入口及公共应用服务装配。

缩进与层级：所有一级项目名与固定导航的文字左边界一致；项目根只保留一个16px类型图标，14px展开箭头置于行尾，右／下分别表示收起／展开，整行可切换。子行通过 NavItem.Depth=Child 左16／右8，相比 Root 左8 只多8px，不再叠加外层缩进或左侧 disclosure 保留列。使用既有字阶、28高行和主题；项目名加重，子项保持常规字重。分支完整标识和路径归 tooltip／菜单，不为每项加说明行。

场景归属提案：普通目录内会话在项目下找，无项目的日常会话归「最近对话」；Git Worktree 会话归主区 Tab／历史，保留既有关闭不 Stop、显式找回和草稿隔离。此处是下一轮运行端导航梳理的设计目标，不冒称当前普通导航查询已经完成新分类。分页、运行／等待／失败标识、更多菜单、键盘和权限能力仍须保留，禁止只展示示例中的几个成功状态。

入口绑定：工作台21与22共用 `Sidebar / SidebarSurface / Navigation / ProjectHeader / AddProject`。此动作定义写在本 SPEC，不为每处重复画 Popover 或新增业务页面；静态稿不执行本机目录选择。空项目区只保留标题和添加动作，不制造假项目或常驻说明；没有最近对话时隐藏该分组。


开发项目工作区：侧栏中的Git项目默认保持“仓库 → Worktree”两级；可选会话层仅由用户点击该Worktree行尾箭头展开，不默认展开。每个 Worktree 独立保存并恢复自己的打开会话 Tab 集合、顺序和当前项；点击 Worktree 直接恢复该 Worktree 上次由用户选择的会话，不先要求挑选 Session。标题行使用该 Worktree 当前 Agent 会话 Tab（28 高、16 图标、13/11 字号），加号紧跟 Tab；右侧一个下拉入口承载全部会话、历史与已归档会话找回，不保留永久“全部标签/归档”文字按钮。+ 只创建独立新草稿；Send 前不建立 HubSession、不启动执行。关闭或归档 Tab 只移出视图并保留 Worktree；不 Stop、不删除 Worktree。“历史”下拉可找回原会话。后台 UpdatedAt 更新不得抢占当前选择或重新打开已归档会话；只有用户明确恢复时才重开。长标题优先保留关闭位置；运行端应自动省略并提供完整标题 tooltip，静态样例仅用短标题与省略号，tooltip 行为尚待平台验收。

可选Worktree会话层（2026-11-13用户确认，设计目标，APP尚未实施）：这里的“右边”专指左栏Worktree行尾的展开箭头，不是窗口右侧资料面板。Worktree正文继续选择／恢复该工作区；行尾28px独立动作只显隐它的会话快切列表。初次进入／没有已保存偏好的Worktree默认收起，只有明确展开才出现第三级；状态按仓库身份+Worktree路径独立保存在既有产品导航视图状态中，不与其他工作区、普通目录或右栏开关捆绑。项目折叠和窗口切换不丢掉已明确保存的展开意图；持久化失败／冲突沿既有视图CAS处理，保留本窗选择和展开状态，不冒称保存，旧回执不覆盖后续意图。

列表只镜像该Worktree已经打开的顶部Tab（包括未发送草稿），以同一稳定Tab ID关联；顺序、标题、状态和当前项共用一个来源，不再查询或维护另一套“会话集合”。点击列表项只激活原Tab，双向同步选中，保留该Tab草稿、引用、路由、权限和滚动位置；不新开会话、不执行Agent、不触碰其他Worktree的选择。已归档／关闭Tab不混入此列表，仍从原历史入口显式找回；后台UpdatedAt不抢焦点、不重开归档项。

展开时当前Tab作为选中叶子，所属Worktree用字重表示当前路径；收起后选中样式回到Worktree行，真实选中身份不变。层级标题x48→x56→x64，每级仅8px；复用NavItem.Depth Root/Child/Grandchild（左8/16/24、右8）及既有State，不新增字号、颜色、宽度或Token。展开子节点的可见性属于父级视图状态，与TreeRow既有约定一致，不把每个Worktree的开关乘成全局Sidebar配置轴。静态样例仅给登录改造Worktree的两个已打开Tab，不代表其他工作区没有会话。

收起箭头不关闭／归档任何Tab，不Stop、不改变任务执行／审批owner；归档和关闭继续走原Tab操作。运行、等待审批、失败等真实状态不能因新增快切而丢失；键盘聚焦行尾后Enter/Space切换展开，工作区正文Enter选择工作区，列表项Enter选择原Tab，按树导航惯例处理左右键；收起前焦点在被隐藏子项时，返回该Worktree正文或行尾箭头，不遗留隐藏焦点。0个打开Tab时不画空会话假行；加载／失败沿既有树列表状态呈现，失败可重试。

列表并入既有有界／虚拟化导航模型，折叠只保留轻量索引；不为10或100个标签常驻独立内容页、渲染器、轮询器或执行订阅。只让当前Tab拥有内容观察者，迟到回执不能强行展开、改选或复活旧标签。此规则复用既有产品导航/Worktree标签服务与SQLite视图状态，不向SDK内核加产品默认或setter；没有新增右侧面板。

绑定：`Sidebar / SidebarSurface / Navigation / WorktreeList / LoginWorktreeRow / LoginWorktreeToggle` 与 `... / MainWorktreeRow / MainWorktreeToggle` 为独立展开动作；`... / LoginSessions / LoginSessionPrimary|LoginSessionBoundary` 镜像主区 `Main / WorkspaceTabs` 的两个打开标签。默认正式页收起，展开示意使用同一组件命名部件覆写的隔离预览，不另存一套正式业务页面。

### 左栏的未读与待处理

同一任务可以有新回复，也可以正在等用户处理。蓝点使用设计色 `color.unread`，表示有未读结果。橙色文字使用 `color.warning`，分别写「待审批」「待回答」。在前台会话中看到该版本的回复后清掉蓝点，并在本机保存阅读回执。首次使用从已有历史末尾开始，此后未读可以跨窗口和重启保留。是否仍显示待办取决于对应请求是否仍有效。普通运行或等待外部结果使用其自身状态。

收起 Worktree 时，在名称下汇总可展开的子任务，例如「3 个子任务 · 1 项待审批」。同时有审批和提问时，窄行先显示「N 项待处理」，悬停说明与辅助功能描述列出各自数量。展开后，状态回到各任务行；草稿计入子项数，没有 Agent 执行状态。行主体仍负责选择，行尾箭头负责展开，已有任务菜单保持独立。两类状态都是信息，在鼠标悬停、键盘焦点或整行选中时仍可辨认。SmallPen 的「工作台 / 40 等待用户回答」展示已读待回答、后台未读和折叠工作树待审批三个场景。

普通聊天/普通目录项目：标题行使用同高 36 单标题，不显示会话 Tab、不增加第二/第三行目录副标题；正文仍是标题行下 gap 8 的圆角内容面板。目录/工作区来源信息归侧栏、菜单或项目入口，不占用标题行。

Worktree 接线补充（2026-11-12）：每个未发 Tab 以稳定 Tab ID 派生自己的耐久草稿范围，分别保存手动正文、引用、选定路由、计划意图与权限档；切换、窗口重开和失败重试不得借用另一 Tab 或普通首页的草稿。保存意图不授予执行/主机权限，Send 仍经过现有路由、设置与权限准入。首次 Send 的 Tab/草稿/会话身份须原子绑定；此后的切路由、加载或提交失败保留同一会话与未发内容，再试不重复创建。后台回执只有在捕获的范围和版本仍匹配时才能更新当前视图。

导航与查找补充（同批）：开发工作区拥有的会话不重复出现在普通目录子项或最近/置顶导航中；全局搜索仍能查到这些会话，包括归档会话。明确选择结果时回到其所属 Worktree，必要时恢复原 Tab；搜索、后台活动或 UpdatedAt 变化不能自行解除归档。关闭或切换后，仍在运行/待审批的会话可从历史入口找回；归档不接管其执行、审批或 Stop owner。

接线验收：两个未发 Tab 的正文/附件/路由/权限/计划互不串用并可关闭重开恢复；首次 Send 后各阶段失败重试仍只绑定一个会话；普通导航不重复展示、全局搜索能明确找回归档项；切换/归档运行中或待审批 Tab 不 Stop，找回后仍对应原请求。仅当前会话持有内容视图和观察者，不为大量后台 Tab 常驻独立页面或轮询器。实现、自动化与真实窗口/账号验收分别记录于根 MIGRATION；本契约不代替运行证据。

视觉：Main/RightWorkspace 外层透明；标题行独立在窗口 chrome 上。中心 ConversationSurface 使用既有 ui.color.surface + ui.radius.card，无描边；左 SidebarSurface 与右 ResourceSurface 使用既有 ui.color.subtle + ui.radius.card + 内侧 1px ui.color.border。两侧同结构，不新增 Token、手写颜色或装饰。右侧资源 Tab 的关闭/More 只影响资料视图；关闭右栏不归档会话、不 Stop，也不改变左栏。所有静态颜色、圆角、间距和几何只证明设计版本，不证明 App、OS 红绿灯、动画、IME、焦点或真实会话恢复已通过。

全局搜索（2026-11-06 用户确认）：状态：设计契约，运行端尚未实现；不为它新增页面或状态画板。
触发：左栏工具行的 Search 或 Cmd+K 在窗口正中打开同一个统一 Dialog；两侧栏、标题行与内容面板保持原状，不新建第二入口、不跳转独立页面。当前查询真实会话标题与目录（有界、分页、取消旧查询，迟到结果不覆盖新查询）；未来设置、命令与资料复用同一入口同一结果行样式，不复制多套弹层。
边界：打开/取消保持原页面、侧栏过滤状态、左右栏展开状态与草稿；只有明确选择结果才导航到该会话。搜索本身零模型、零工具执行、不改会话状态。加载、空、错误、快速改词与关闭后重开的旧回执互相隔离，迟到响应不能覆盖新查询或重新打开已关闭的弹层。一般 Dialog 复用现有基础样式（含 21/22 标题行与工具行锚点），不新增颜色、尺寸 Token 或组件。
验收：从 21 与 22 打开搜索后取消，原页/草稿/栏位不变；输入 A 后输入 B，A 的迟到结果不覆盖 B；未选择结果时零会话、零模型执行；选择结果只导航到被选会话。运行端此行为尚未验收，本节只固定设计与契约。

绑定位置：
- `pages/工作台/21 新任务.html` → `Main / PageTitleRow`
- `pages/工作台/22 对话与面板.html` → `Main / WorkspaceTabs`
- `pages/设置/23 模型与连接.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/连接/24 选择供应商.html` → `SheetBody / Dialog / DialogHeader / Close`
- `pages/连接/25 配置连接.html` → `SheetBody / Dialog / SheetReturnRow / WizardBack`
- `pages/连接/26 自定义连接.html` → `SheetBody / Dialog / SheetReturnRow / WizardBack`
- `pages/设置/31 通用.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/32 插件与工具.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/33 规则与 Skills.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/34 数据与存储.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/35 权限与安全.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/36 Gateway.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/37 开发者测试.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/设置/38 开发者评估.html` → `SettingsRegion / ReturnRow / HeaderReturn`
- `pages/工作台/21 新任务.html` → `Sidebar / Brand / Search`
- `pages/工作台/22 对话与面板.html` → `Sidebar / Brand / Search`

标注：
- [behavior-contract] req_alva_navigation_native_shell — 36工具行、动态native-safe避让、导航真隐藏与PanelLeft开关位置。 — `pages/工作台/21 新任务.html` → `Main / PageTitleRow`
- [behavior-contract] req_alva_navigation_native_shell — 36工具行、动态native-safe避让、导航真隐藏与PanelLeft开关位置。 — `pages/工作台/22 对话与面板.html` → `Main / WorkspaceTabs`
- [behavior-contract] req_alva_navigation_native_shell — SearchAction 打开窗口正中统一搜索 Dialog，不新增页面；当前查真实会话/目录，未来复用同入口。 — `pages/工作台/21 新任务.html` → `Sidebar / Brand / Search`
- [behavior-contract] req_alva_navigation_native_shell — 同一 SearchAction 契约；取消保留原页、栏位与草稿，选择结果才导航。 — `pages/工作台/22 对话与面板.html` → `Sidebar / Brand / Search`

## 原生Worktree可选层接线 · 2026-11-15

单一项目标题与添加入口复用现有工具按钮／选单，文件夹与Git仓库选项只调已有选择／导入服务。Worktree主体负责进入，行尾箭头独立展开顶部同一Tab集合，默认收起；普通文件夹会话保持既有owner，不能因物理路径与仓库相同而隐藏或隐式迁移。非当前范围只作一次冷索引读取，最多16个范围；采纳Header快照／收起／驱逐取消旧读并隔离迟到回执。查看、展开与关闭披露不创建会话、不归档、不Stop。

仓库已有节点的后台读取保持其行位置与hover，不在整棵树前插入临时状态行；真实读取中的仓库在既有行尾槽展示Loader，结束后恢复箭头。未读过的空列表可以显示首次加载状态。不会为只读刷新把全部缓存仓库切换成disabled外观。

## 仓库展开与显式刷新 · 2026-11-15

展开／收起是本窗视图操作：已有Worktree快照立即显示，不重新读Git，不先换成loading；首次展开或右键「刷新 Worktree」才读一次。读取期间旧树保持原位，只在对应仓库行尾显示既有Loader；用户可收起，回执只更新数据、不擅自展开。失败保留已显示快照，用同行错误图标／tooltip说明并从同一刷新入口重试，折叠重开不自动重试。其他已读仓库不被阻塞。

首次成功显示所有返回的Worktree，不造假分页。主动刷新若发现新路径，保持当前列表，行尾用现有Ghost Button `+N` 提示「显示新增的N个Worktree」，明确点击或同一右键菜单选择才采纳该最新批次；新的成功刷新替换旧批次，失败保留最近成功批次，旧按钮不能采纳未展示的新批次。没有新增路径的刷新直接更新已有事实／移除已不存在项。此处「显示」只是本窗缓存选择，不是新增持久import实体，不创建／归档会话、不改Tab／草稿、不授予Git或执行权限；所有实际操作仍经既有live校验。缓存随本窗生命周期，重开窗口首次重读，不引入定时扫描。
