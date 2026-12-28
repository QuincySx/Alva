# companions

相关讨论见 [Agent、Bot、项目与群聊的产品共识](../bot-collaboration.md)（2026-12-27）。其中区分了已选的默认行为和仍待验证的协作方式。本文继续记录现有需求与实现范围。

> 来源：旧 JSON 包的 `requirements/companions.json`（该包已于 2026-11-09 删除，见 git 提交 690c4525）。本文件是这些需求的正本；页面位置按新包路径和元素 `data-name` 链给出。

## 群组知识库 · 2026-11-14

状态：用户确认的群组基础能力；界面与产品服务待设计、实现。知识库归群组持有，独立于当前参与机器人、群内成员会话和单轮执行；换成员、归档会话或开启新的消息范围不删除群组知识。它与成员配置、工作文件夹和群聊记录一起构成群组的持续资产。目录或成员变化后仍须重新核对来源可读性及当前成员权限。

工作文件夹保存原始资料与制作成果，知识库管理明确纳入的资料、笔记及已确认结论，并维护来源、版本和可检索索引。通过明确添加或保存纳入知识库；聊天中的结论先作为候选，确认后再沉淀为知识。资料原件、知识条目、检索索引和聊天记录分别保留其归属，移除知识条目不自动删除外部原文件。

群内机器人按当前成员权限和任务需要检索群组知识，只将必要内容或引用投递给本轮上下文，保留来源与真实投递回执。机器人自己的知识或资料须明确共享并校验来源后才供群组使用，不自动带入独立会话或私人记忆。知识共享与Skills的GroupAllowed、工具执行权限及账号审批分别处理，不能借知识库放宽现有政策。

实现由共享产品知识服务管理，界面与执行入口消费同一能力，沿用已有文件／引用和存储契约；知识库归属按群组划分，不为每个群重做一套服务或向SDK内核添加产品默认。界面入口与检索实现单独验收，当前设计稿、SQLite或模型执行均未因本条需求而自动获得知识库能力。

**Wave 11.5 实现定稿（2026-12-26）**：
- 存储权威为 Hub `product.sqlite` 迁移 `v13`（`hub_companion_group_knowledge`，按 `(owner, group_id)` 归属，独立于 `scope_revision`；状态 `candidate | confirmed | stale | archived`，来源 `note | file | message`，含 `revision` CAS 与 `source_sha256` 校验；单群上限 512 条 / 64 候选 / 16 KiB 文本 / 512 KiB 原件）。群聊文件夹保留原文件，不隐式创建 `.ailoom/` 或目录扫描。
- 每轮开始前仅将 `confirmed` 且通过 `*os.Root` + SHA-256 复验的条目冻结为有界引用快照（`KnowledgeFrozen` / `KnowledgeCitations`），并在 Turn 准入事务按 `PendingPromptSHA256` 原子写入真实投递回执（`KnowledgeDeliveries`）；移除知识条目不删外部原件，修改 `g.Workspace` 时事务性标记受影响文件条目为 `stale`。
- 页面入口：`pages/伙伴/29 伙伴群聊.html` → `Header / GroupKnowledge`（`Book` 图标打开群组知识库）、消息菜单（`保存为候选`）与回合紧凑引用徽标（`KnowledgeCitation`）；`pages/伙伴/30 新建群聊.html` → `Form / KnowledgeField / ManageKnowledge`（已保存群聊的知识库管理入口）。

## 智能体与群聊的对象及目录归属 · 2026-11-14

用户确认：列表展示的是具有各自配置的智能体，“伙伴”是称呼；与它的独立对话只是会话，不以“私聊”作为对象分类。群聊仍叫群聊，可围绕项目讨论或共同制作；不因此强制关联现有Project、Git仓库或新增项目层级。术语正本见根 [CONTEXT](../../../../CONTEXT.md#伙伴与群聊)。

每个智能体拥有身份、职责、模型／账号路由、权限、Skills等独立配置和自己的默认工作文件夹；每个群聊拥有成员、回复规则、独立上下文和自己的默认协作文件夹。相同智能体可以参加不同群聊；进入群时沿用其身份和本轮冻结的配置，在该群文件夹中工作，不把自己的独立会话或私人记忆自动带入群。群内制作成果归当前群聊的工作文件夹，不能因为加入群就改写智能体自身文件夹归属或隐式扩大权限。

默认目录分别分配；显式选择已有文件夹是一项明确配置，不把“各自有目录”误写成存储层保证物理独占。当前群保存时准备默认目录，智能体保存配置时可仍为空，首次明确打开会话并确认账号／计费路由后才准备默认目录。目录必须显示对应owner返回的canonical路径，不能用示例字符串或自行推导ID冒充已创建回执。已建立会话后，智能体文件夹按原契约固定。

现有实现核对：product/companions.go负责上述默认目录准备时点，当前SQLite BeginCompanionRound为成员Session明确使用群Workspace。源码核对不等于实际账户／文件系统／执行验收；本轮不创建文件夹、不改Go或数据库。APP适配仍需注意：Profile.Workspace为空时首次会话可以已有真实目录，应从该会话的已解析Workspace回显，不能仅留下禁用的空占位。Skills继续要求GroupAllowed及来源session／branch／SHA复验；当前还限制来源Workspace等于群Workspace，不能宣传为智能体的所有Skills自动跨目录进入任意群，本轮未放宽该政策。

页面27改名“智能体会话”、28改名“智能体配置”；更新全部当前页面跳转与需求绑定，不保留第二份旧页面。名册分组为“智能体／群聊”，字段分别为“智能体文件夹／群聊文件夹”；群聊名称保持，配置／会话／目录分开描述。布局、基础Token／组件与既有执行、取消、审批和存储owner均不变。当前只维护SmallPen Web所读的现行设计包，不导出静态HTML网站。

## 伙伴工作区视觉提案 · 2026-11-14

用户在完成运行端基线对齐后要求优化伙伴名册与右侧界面。本节是当前设计目标，下方39425049阶段的运行端布局基线仅为历史比较；新布局尚未实施到Go APP。当前审阅直接在SmallPen Web打开既有alva.smallpen，修改既有27–30四页，不新增画布、页面、Token、组件或变体，不再导出静态HTML网站。

名册与详情共用一个圆角工作区，移除外层24＋详情24叠加的留白和名册大块灰底。名册复用navigation208、panel-header52、24px头像／图标槽和上下4／左右8的行内距；搜索32，智能体／群聊仅用11px小分组，底部新建使用轻量Ghost32。整行承担选择，Avatar不意味着头像上传、在线状态或新身份数据。颜色和字体沿用既有Token，选中仅使用accent-soft与accent。全局左栏及顶部壳保持前轮已确认定义。

右侧头部复用52高栏，身份与设置是主操作；启停、删除收进已有MenuItem／Popup通用规则的更多菜单，沿用原对象ID、revision与删除确认，不添加弹窗展示页。群刷新继续显式可用。头像策略、左对齐与阅读宽度统一见 [消息身份与阅读排版](./home-composer.md#消息身份与阅读排版--2026-11-14)；单机器人只在顶部显示身份，群内发言保留成员头像和名字，正文及输入从16内边距起排。智能体会话和群聊都复用Composer的视觉与Idle／Running／Stopping等既有生命周期状态。伙伴当前没有接入的附件、模型切换、权限下拉和语音入口在此组合隐藏，不能因复用外观就继承未接线的功能或键盘行为。圆形发送32靠编辑区右侧；执行中原位切换Stop并绑定原智能体会话execution／群round owner，等待真实收尾，不能新开回合或用关闭界面替代取消。

本次27／29显示静态示例历史，供检查阅读密度；姓名、职责、消息、Codex／本机登录／账号计费均为展示样例，不来自真实账号、执行、账单或已保存回执，不读取或复制本机凭据。模型、账号来源、计费路由仍由真实Target数据完整呈现，不能把不同来源折成同一身份或暗示免费。27勾选仅代表示例中已明确确认；真实首次打开、修改Profile revision或切换路由仍遵守下方既有显式确认契约，不自动批准。

群的本轮成员选择与各自账号／计费路由排在同一行，按内容定高，不再固定112高成员区＋48高路由空槽；下方保留独立的整轮路由确认。示例为mentions模式、已选两位伙伴、回复上限2、确认未勾选且发送禁用。这里的勾选只选择本轮参与者，不修改已保存群成员、回复策略或发言顺序。all模式、人数限制、scope历史、成员原始记录、分页、等待恢复、停用／删除及迟到回执均继续使用原业务owner与下方既有契约，不能因版式收敛而省掉必要状态或授权信息。

智能体配置／群设置继续主区内编辑，顶部明确返回，正文独立滚动，内容上限680，表单间隔24、标签与控件间隔8，保存／取消固定底部。模型与账号／执行权限、响应方式／回复上限等相关字段并排；字段只是可读标签与内容格式变化，底层Target／Permission／ReplyMode／ReplyLimit值不变。智能体文件夹首次会话建立后锁定，Skills仍只能明确固定所选工作区中启用的来源；没有合适来源时禁用选择并给出原因。Skill不授予工具、文件、MCP或账号权限，Full仍在真实会话独立确认。返回／取消／新建／保存失败和迟到保存回执继续遵守本窗草稿契约。

静态稿只连接已有研究伙伴、群、设置与取消／返回；新建、保存、成员勾选、路由确认、菜单、搜索、刷新、发送、Stop等不假执行。无需为每个hover／错误／运行／弹层复制整页；实现从共享组件和该业务SPEC组合。SmallPen CLI原生图与几何检查用于内部QA，不等于真实Web端点击、Go APP、SQLite或外部账户已验收。

## 历史运行端布局基线 · 2026-11-14

本次27–30只同步现有伙伴主区，不重新设计功能；全局Sidebar保留已确认的项目／Worktree提案，尚未实施到APP。伙伴主区采用同一页面内的名册＋详情／表单：外层padding24，名册宽220、padding16、gap12，详情padding24、gap16。名册标题14/1，列表13/1.5、上下4／左右8、行间6；搜索为32高纯文本输入，刷新28，底部新建伙伴／新建群聊32。无头像、摘要卡、分组Tab或数量角标。详情标题20/1；表单gap12，普通标签14/1，控件32，保存／取消固定底栏，正文独立滚动。TextArea复用组件的12px四边padding，不用实例偏移补偿。

27代表已打开的私聊、空记录、已确认路由但未输入：显示账号／计费信息、确认框、96高文本域与右侧禁用发送。首次未打开时同位置改为职责正文＋“打开私聊”，必须确认路由；仅冷建会话，不运行模型。已有消息走真实共用消息渲染器，不另画假回复、假结果文件或Skills徽章。29代表空群、mentions未选、路由未确认：上方刷新／停止本轮，消息滚动区、112高成员选择、48高路由区、确认框、80高文本域及左侧禁用发送。姓名、工作区和路由是示例数据，不是实时账号状态。标题区域的设置／启停／垃圾桶与运行端一致；删除确认在详情内联显示，保留历史，不转成Dialog。

28代表首次私聊前编辑已有伙伴：名字、职责、模型及账号路由、私聊工作区、权限、Skills来源及必要权限提示；没有记忆／历史Tab、长期记忆开关、工具与MCP选择或学习卡。30文件名保留稳定路由，代表编辑已有群：群名、成员、回复模式、回复上限、共享工作区、隔离范围提示；顺序来自名册，不另设发言顺序选择。新建和设置在运行端复用同一编辑器，新建草稿为空／默认值，不能把静态示例误当新建后的真实对象。新建按钮不连到已填好的编辑示例；只有设置／取消和既有名册项提供静态页面导航。保存、授权、搜索、刷新、启停、删除、发送、Stop与新建均不在静态预览中假执行。

全局主区标题跟随真实全局session选择：未选session用Folder＋12px下拉，已选session用Chat且无下拉；标题均13/600。27选已打开私聊，其余三页取未选session的基线。Tester没有原生window会令Folder标题按钮半透明，这是离屏环境限制，不应固化成产品secondary标题政策。两端hug按钮的实测宽度仍有约2px差异（如取消44对42、保存伙伴70对68），本次不通过局部字体／padding补偿伪造一致；不声称逐像素平台一致。

来源为workspace_companions_desktop.go的真实控件和隔离Demo MyGo Tester同帧PNG＋Find坐标（1440×960、亮暗）；不读取实际SQLite或凭据，不启动第二客户端、不调用真实模型。首次打开私聊仅使用local-fixture/no-billing冷创建。离屏数据不等于真实系统窗口／IME／滚动交互验收；CUA本轮native pipe启动失败。代表状态之外的loading、错误、停用、删除、保存回执、分页与恢复遵守下方既有行为正本，不为每个状态增加整页。

## req_alva_companion_profile — 智能体配置与本窗草稿

状态：2026-10-27 已确认的伙伴/群产品契约；现有27–30静态页面不执行保存、授权或模型调用。
触发新建或设置后，仅编辑本窗资料：名字、职责、实际可用模型 / Agent、智能体文件夹、Ask / Auto 意图及明确固定来源的 Skill 引用。Skill 的源会话、分支与 SHA 固定；“允许在群使用”是独立选择。资料、Skill 或角色正文不授予工具、文件、MCP、账号或 Full 权限。已有智能体会话的文件夹固定。
明确保存才按原 ID / revision 提交；成功以真实已提交回执为准，失败保留表单。取消既有编辑还原已保存资料，新建取消不创建伙伴、会话或执行。返回工作台 / 设置再返回可保留本窗未存表单；改选另一身份后不继承原草稿。迟到保存回执仍归原对象，不覆盖后来选择。
控件：复用既有Foundation Button/SelectOption/Checkbox与原生共享控件，表单正文独立滚动，保存/取消区固定。
owner与来源：共享CompanionService/SQLite拥有资料、群、scope与回合事实；原始成员记录仍归各实际会话，UI为观察者。apps/hub/product/companions.go、apps/hub/sqlite/companions.go、apps/hub/desktop/workspace_companions_desktop.go及伙伴/群回归。
验收：失败保留全部输入；取消编辑还原保存值，新建取消零创建；迟到保存不替换后来选择。本轮范围为本地SQLite、deterministic engine/local HTTP与无窗口MyGo控件；真实OS/IME/设备/外部账户和新增原生画面验收分别记录，不由静态设计或测试通过推定。

绑定位置：
- `pages/伙伴/28 智能体配置.html` → `Main / CompanionSurface / ModuleRow / ProfileEditor`

标注：
- [behavior-contract] req_alva_companion_profile — 伙伴资料、明确保存及本窗身份绑定。 — `pages/伙伴/28 智能体配置.html` → `Main / CompanionSurface / ModuleRow / ProfileEditor`

## req_alva_companion_private — 智能体会话、名册与身份生命周期

状态：2026-10-27 已确认的伙伴/群产品契约；现有27–30静态页面不执行保存、授权或模型调用。
打开名册、搜索、刷新和读取已有智能体会话均为冷观察。首次明确“打开会话”可建立此伙伴独立的稳定会话，但不运行模型；模型执行仅由随后明确 Send 触发，并要求实际账号 / 计费路由确认。已审核的 Profile revision 发生变化时拒绝旧授权，要求重新检查。资料更新作用于之后明确的新轮，保留既有历史与执行 owner。
启停只改变后续准入，不停止正在执行的 owner。删除经确认后成为 tombstone，原会话 / 原件 / 群历史保留；已删除入口仅可浏览，不恢复身份或发送。已有物理执行仍由原 Stop 按真实 owner 取消并等待收尾。智能体会话读取或打开迟到时可保留实际会话回执，但不能把用户从设置或后来的会话导航拉走。
owner与来源：共享CompanionService/SQLite拥有资料、群、scope与回合事实；原始成员记录仍归各实际会话，UI为观察者。apps/hub/product/companions.go、apps/hub/product/companions_browse.go、apps/hub/desktop/workspace_companions_desktop.go及伙伴/群回归。
验收：搜索/刷新零执行，首次打开私聊只建稳定会话；停用/删除不Stop原owner，历史可读且旧导航不拉回当前页。本轮范围为本地SQLite、deterministic engine/local HTTP与无窗口MyGo控件；真实OS/IME/设备/外部账户和新增原生画面验收分别记录，不由静态设计或测试通过推定。

绑定位置：
- `pages/伙伴/27 智能体会话.html` → `Main`

标注：
- [behavior-contract] req_alva_companion_private — 冷名册与私聊；明确Send才执行，删除保留只读历史。 — `pages/伙伴/27 智能体会话.html` → `Main`

## req_alva_companion_group_settings — 群设置与隔离 scope

状态：2026-10-27 已确认的伙伴/群产品契约；现有27–30静态页面不执行保存、授权或模型调用。
新建 / 设置共用本窗草稿：群名、1..16 个伙伴、既有 mentions / all 回复模式、有限回复数与共享工作区。保存前不改变群执行事实。取消丢弃草稿。失败保留所有字段；成功按原群 ID / revision 回执更新。
发言顺序按已保存名册，mentions 只选择本轮明确勾选成员，all 使用已保存成员；参与人数不得超过保存的回复上限。已停用且原已选成员允许移出，移出后仍不能重新加入，直到伙伴启用。改变成员 / 共享工作区后开启新的隔离 scope；旧 scope 仍可只读访问。同 scope 的名称 / 回复策略更新不删除既有历史或未发消息。
控件：复用既有Foundation Button/SelectOption/Checkbox与原生共享控件，表单正文独立滚动，保存/取消区固定。
owner与来源：共享CompanionService/SQLite拥有资料、群、scope与回合事实；原始成员记录仍归各实际会话，UI为观察者。apps/hub/product/companions.go、apps/hub/sqlite/companions.go、apps/hub/desktop/workspace_companions_desktop.go及伙伴/群回归。
验收：取消后按已提交回复策略发送；保存失败保稿；停用已选成员可移出；scope变更立即隔离旧读取与恢复批准。本轮范围为本地SQLite、deterministic engine/local HTTP与无窗口MyGo控件；真实OS/IME/设备/外部账户和新增原生画面验收分别记录，不由静态设计或测试通过推定。

绑定位置：
- `pages/伙伴/30 新建群聊.html` → `Main / CompanionSurface / ModuleRow / GroupEditor`

标注：
- [behavior-contract] req_alva_companion_group_settings — 已提交群配置与独立草稿；成员/工作区变更隔离scope。 — `pages/伙伴/30 新建群聊.html` → `Main / CompanionSurface / ModuleRow / GroupEditor`

## req_alva_companion_group_round — 群回合、等待与同 Turn 恢复

状态：2026-10-27 已确认的伙伴/群产品契约；现有27–30静态页面不执行保存、授权或模型调用。
仅用户明确 Send 开启有限回合，并确认参与成员的实际账号 / 计费路由；固定本轮成员、Profile revision 和顺序。每个成员使用群 × scope × 伙伴的独立会话，不带入智能体独立会话正文或私人记忆；群只使用本群上下文及明确允许且重新核验的 Skill 来源。成员回复不自动开启下一轮；已有未完成回合阻止新回合和群配置变更。
Stop 只针对捕获的原 round / operation，传播取消并等待真实成员 owner 退出，不启动后续成员。关闭 / 退订观察者不等于 Stop。等待时保留 round、原 Turn 与完成游标；保存问题 / 审批结果不执行。用户重新确认固定伙伴和路由后，明确继续同一回合 / 原 Turn，已完成成员和已发布回复不重放。终止需先审阅并放弃原检查点，保留已发生或未知副作用说明；未知结果不自动重放。
群消息 / 回合支持按 owner、群、scope 的真实有界 keyset 页读取和显式加载更早页；成员原始记录有独立查看入口。已删除群仍保留只读发现和分页，不恢复执行权。切换 scope 立即隔离旧消息、回合、恢复批准和迟到读取回执。
owner与来源：共享CompanionService/SQLite拥有资料、群、scope与回合事实；原始成员记录仍归各实际会话，UI为观察者。apps/hub/product/companions_rounds.go、apps/hub/product/companions_browse.go、apps/hub/desktop/workspace_companions_desktop.go及伙伴/群回归。
验收：等待/重开仍是原Round/Turn且不执行；明确继续不重放完成成员；Stop真实join，删除后仍可有界分页查看历史。本轮范围为本地SQLite、deterministic engine/local HTTP与无窗口MyGo控件；真实OS/IME/设备/外部账户和新增原生画面验收分别记录，不由静态设计或测试通过推定。

绑定位置：
- `pages/伙伴/29 伙伴群聊.html` → `Main`

标注：
- [behavior-contract] req_alva_companion_group_round — 明确有限回合；原owner Stop与显式原Turn恢复，不重放。 — `pages/伙伴/29 伙伴群聊.html` → `Main`
