# 桌面 Agent 日常任务对照

2026-12-04。选了三个日常任务作为起点：带着一组材料提问，在项目里完成一次改动，第二天回到同一个任务。下表把桌面端的行为落实到可以复演的动作。Alva 真实窗口的历史记录和本次自动化结果分开标明。[Alva 九条验收旅程](acceptance/JOURNEYS.md) · [此前的同题编码回执](acceptance/2026-11-22-交接.md)

## 一次发送多份材料

| 动作 | Cindy 与 ORCA 的依据 | Alva 当前行为与证据 |
|---|---|---|
| 连续贴两段长文本 | Cindy 的会话编辑器保存独立的粘贴片段，点开能修改并保存。ORCA 用原生聊天的草稿范围暂存每份粘贴文件。 | 草稿显示「文本片段 1」「文本片段 2」及对应首行。点开可前后翻段，单独移除一段会保留另一段和正文。当前预览只读。用独立文档事务测试 Cindy 安装包中的片段编辑函数，改第二段、拒绝过期修改、移除第一段均可分别复现。 |
| 贴两张截图后切换会话 | Cindy 保存会话草稿和图片。ORCA 为图片创建独立预览，移除或退出时回收预览。 | 原图单独保留。切换 A → B → A 可以找回，长图可按原始大小滚到末尾，关闭后回到原输入位置。两张图中只删除一张再发送，回执只包含保留项。上轮已跑 MyGo Tester。 |
| 一次贴含两个 PNG 项的剪贴板 | 多个图片文件、分别粘贴的截图、单次粘贴的多个原始位图，是三种输入形式。竞品最后一种尚待前台复演。 | 本轮用独立的 macOS NSPasteboard 写入两个不同的 PNG，MyGo v0.9.1 的 Darwin 后端按顺序读回两份原始字节。在隔离的 Tester 中只接入这块原生剪贴板，向输入框发出一次粘贴命令，两份草稿原件均与对应 PNG 逐字节相同。普通 Tester 的有格式过滤路径只保留首个 PNG。系统前台快捷键仍待实窗核对。 |
| 先核对视频，再发送 | Cindy 的 FileLightbox 处理视频和音频。ORCA 已定位聊天附件上传、图片预览、通用文件预览入口，聊天草稿内视频能否直接播放仍待实窗确认。 | MP4 和 QuickTime MOV 按内容识别。点开所选视频停在第一帧，可播放、暂停、拖进度。删除用户选择的源文件后仍能从留存原件播放。macOS 解码器已实测，草稿卡当前显示名称、大小及播放图标。 |
| 核对两段音频 | Cindy 的附件查看器区分音频与视频。ORCA 的聊天内音频试听入口仍待定位。 | WAV 和 MP3 可分别从草稿点开试听，默认暂停，能拖进度，退出后释放解码器。两段录音及其草稿顺序保留。 |
| 混发两图、两个视频、两段文本 | Cindy 的会话编辑器维护附件集合，ORCA 按会话准备多条附件路径。本轮在 ORCA 安装包的上传适配器传入六条路径，用替身接收调用，核对顺序、会话与运行时归属。两款竞品的整窗发送与引擎回执仍待复演。 | 已跑两条入口。第一条分次贴图、成组拖视频、分次贴长文本。第二条一次拖入六个文件。删除外部源文件再点击「发送」，SQLite 会话记录中的六个 ID 唯一，顺序、媒体类型、SHA-256 逐件相符，消息正文仍是用户输入。 |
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
| J7 找到设置并修改 | Cindy 可以索引到具体设置控件。ORCA 按标题和关键词区分精确、前缀与子串匹配。 | Alva 本轮加入分类搜索。搜「Git 保存点」可打开「数据与存储」，Esc 恢复分类；离开设置自动清空查询。 | 当前命中到分类。下一步比较直达具体开关、保存并跨窗口生效的完整操作。 |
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

## 参考版本如何复核

- **Cindy 0.1.143**　安装包 `cindy-source.json` 记录 `e125ce6219d3b53b3645326180a597a96937e632`。本次查看 `app.asar/.vite/renderer/main_window/assets/` 中的 `CCAgentSessionView-3gGLCvW_.js`、`FileLightbox-dOEEZrcL.js`、`ProvidersSection-MIqjemgc.js`、`ReviewTabBody-AL2W3WFH.js` 和 `ComputerUseSection.settings-search-DU1YsAz7.js`。
- **ORCA 1.4.287 arm64**　安装包 `orca-local-build.json` 记录 `010d60b4e557381473bb7667f1f8d689e183b1ba`。在 `app.asar.unpacked/out/renderer/assets/` 搜索 `stagePastedText`、`releasePreview`、`prepareNativeChatSessionAttachmentUpload`、`NativeChatStructuredQuestionCard`、`agent-session-history-modal`、`runtime-git-diff-client`、`native-chat-resume-failure-guidance` 和 `settings-search-B4yaqrn1.js` 可定位上述路径。
- **Alma 0.4.573**　版本来自安装包 Info.plist。此次辅助核对 `Resources/renderer/assets/generative-ui-block-BkqZY5iE.js`、`PdfPreview-CKl1YAZh.js` 和 `ExcelPreview-CtIsQB0p.js`。首次配置沿用此前按官方指南记录的流程。[首次配置参照](acceptance/JOURNEYS.md)
