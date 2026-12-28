# Alva Hub 桌面界面入口清单

2026-12-27 · 源码静态盘点 · 面向 [Hub 桌面](../../../cmd/alva-hub-desktop/) 的产品验收。范围含原生窗口、主内容、设置、资料栏、主要对话框和菜单。后台服务、CLI、独立客户端和插件自定义的内部页面另列。业务结果沿用 [J0–J8 用户旅程](../../acceptance/JOURNEYS.md) 和 [项目编码与审阅](../../acceptance/HUB_ADE.md)，视觉要求见 [分区设计说明](./requirements/)。

- **入口**表示找到用户操作到目标视图的代码路径。**条件**表示需指定服务、数据、平台或状态。**仅注册**表示找到构建或诊断入口，尚未找到普通用户入口。均不代表实机走通。
- 从 [NativePage.Build → buildWorkspaceBodyInner → buildWorkspaceMainContent](../../../apps/hub/desktop/app_desktop.go) 读分发顺序。终端连接工作台先接管窗口，设置单独布局，其余由侧栏、聊天或终端、停靠区和资料栏组合。[workspacePaneBuilder](../../../apps/hub/desktop/workspace_view_desktop.go) 只覆盖部分页面。空 `pane` 也能显示欢迎、对话、轨迹和子 Agent。
- 表中路径按用户动作阅读。验收时记录打开前所在项目、任务和分支，再核对操作结果、取消、返回及重开后的状态。测试文件是查证入口，本文未运行测试或操作窗口。

## 1. 打开窗口、项目和任务

| 用户从哪里进入 | 看到什么、检查什么 | 代码入口 |
|---|---|---|
| 启动应用，或左下「本地工作台」→ 新窗口 | **入口** 工作台窗口共享服务，窗口内选择和草稿分别检查。窗口总数上限 8。应用包启动失败时另有原生提示 | [run](../../../cmd/alva-hub-desktop/main.go) · [nativeWindows.open](../../../apps/hub/desktop/windows_desktop.go) |
| 资料标签右键 → 在新窗口打开资料，或移到其他窗口 | **条件** 已保存的资料可在独立窗口呈现。检查来源窗口关闭、资料窗口关闭、移回和原任务不变 | [buildWorkspaceResourceTabMenu](../../../apps/hub/desktop/workspace_resources_desktop.go) · [openResourceFrom / prepareResourceReturn](../../../apps/hub/desktop/windows_desktop.go) |
| 文件菜单「关闭」或 ⌘W，窗口关闭、退出、通知回跳 | **条件** 焦点决定返回终端连接页上一级、请求关闭终端、关闭资料标签或窗口。区分关闭最后窗口与退出，观察运行中任务及终端 | [installCloseMenu / closeFocusedResourceOrWindow / installLifetime / openAttention](../../../apps/hub/desktop/windows_desktop.go) |
| 侧栏新任务或 ⌘N → 空白首页 → 目录按钮 | **入口** 选择项目文件夹、切回私有工作区，已绑定工作树时可定位目录。无连接时可添加模型连接 | [buildWorkspaceSidebar / buildWorkspaceWelcome / buildWorkspaceFolderMenu](../../../apps/hub/desktop/workspace_shell_desktop.go) · [buildWorkspaceComposerModel](../../../apps/hub/desktop/workspace_composer_desktop.go) |
| 侧栏「项目」＋ → 选择文件夹或 Git 仓库 | **条件** 原生目录选择器、仓库路径导入框。展开项目或工作树找任务与项目文件。查项目右键的新建任务、刷新工作树等动作和空目录状态 | [buildSidebarProjectsHeading / buildSidebarProject / buildSidebarWorktree](../../../apps/hub/desktop/workspace_navigation_tabs_desktop.go) · [buildWorkspaceDeveloperImport](../../../apps/hub/desktop/workspace_conversation_tabs_desktop.go) |
| 最近任务、项目子项、工作树会话标签与历史菜单 | **入口** 切换、搜索历史、关闭标签。会话行更多或右键 → 重命名、置顶或取消置顶、删除确认。关闭标签与删除任务分开验收 | [workspaceNavigationRows](../../../apps/hub/desktop/workspace_navigation_desktop.go) · [buildWorkspaceConversationTabs / buildWorkspaceConversationHistory](../../../apps/hub/desktop/workspace_conversation_tabs_desktop.go) · [buildSessionMenu](../../../apps/hub/desktop/workspace_session_ops_desktop.go) |
| 侧栏搜索或 ⌘K | **入口** 搜索弹窗区分已存任务和消息命中。检查切换、定位消息、空结果、Esc 后草稿及焦点 | [buildWorkspaceSearch](../../../apps/hub/desktop/workspace_search_desktop.go) · [buildWorkspaceSearchMessages](../../../apps/hub/desktop/workspace_search_messages_desktop.go) |

## 2. 发起、观察和继续工作

| 用户从哪里进入 | 界面或状态 | 代码入口 |
|---|---|---|
| 欢迎页、对话底部输入区 → ＋、`@`、`/` | **入口** 文件、图片、视频选择与草稿预览，文件或路径、命令与 Skills 选择器及详情。**条件** Alva Agent 的计划模式与新建或选择目标 | [buildWorkspaceAttachmentMenu](../../../apps/hub/desktop/workspace_composer_desktop.go) · [buildWorkspacePicker](../../../apps/hub/desktop/workspace_picker_desktop.go) · [buildWorkspaceAttachments](../../../apps/hub/desktop/workspace_attachments_desktop.go) · [buildWorkspaceGoal](../../../apps/hub/desktop/workspace_goals_desktop.go) |
| 模型按钮 → 模型行与选项 → 模型设置，输入区权限按钮 | **条件** 搜索、收藏、来源、执行器、推理强度、当前会话与模型默认参数弹窗。区分原生权限选择与其他引擎能力说明 | [buildWorkspaceModelPicker](../../../apps/hub/desktop/workspace_models_desktop.go) · [buildWorkspaceModelOptions](../../../apps/hub/desktop/workspace_model_options_desktop.go) · [buildWorkspaceModelDefaults](../../../apps/hub/desktop/workspace_model_preferences_desktop.go) · [buildWorkspacePermissionMenu](../../../apps/hub/desktop/workspace_composer_desktop.go) |
| 发送后看对话 → 工作过程、工具、消息的更多菜单 | **条件** 流式、停止、失败恢复、历史定位。用户消息可分叉与查看本轮改动，回复可复制、分叉、查模型和用量。核对菜单定位到原消息 | [buildWorkspaceTranscriptMessage](../../../apps/hub/desktop/workspace_transcript_desktop.go) · [buildWorkspaceUserActions](../../../apps/hub/desktop/workspace_thread_desktop.go) · [buildTurnChanges](../../../apps/hub/desktop/workspace_turn_changes_desktop.go) · [buildToolDetail](../../../apps/hub/desktop/workspace_tool_blocks_desktop.go) |
| 回复中的媒体、操作卡、模块、图表、表格、Mermaid、HTML | **条件** 内容格式和插件状态决定可用性。查流式到完成、禁用回退、停止预览、显式操作和回填草稿 | [bindMiddlePlugins](../../../apps/hub/desktop/workspace_middle_plugins_desktop.go) · [replyMenu](../../../apps/hub/desktop/workspace_html_blocks_desktop.go) · [actionPanelPlugin](../../../apps/hub/desktop/genui_desktop.go) |
| Agent 请求权限或追问 → 消息内卡片，或其他页面的待处理入口 | **条件** 审批、拒绝、选项、补充回答、回到原请求。核对原始任务、一次提交和失效状态 | [buildApprovals](../../../apps/hub/desktop/approvals_desktop.go) · [buildQuestions](../../../apps/hub/desktop/tools_desktop.go) · [jumpToInteraction](../../../apps/hub/desktop/workspace_interactions_desktop.go) |
| 对话上方切换「轨迹」→ 分支菜单，子 Agent 行 → 详情 | **条件** 轨迹和子 Agent 独立于 `pane`。查分支、子会话内容、执行轨迹、回到父任务 | [workspaceShortcuts](../../../apps/hub/desktop/workspace_shortcuts_desktop.go) · [buildWorkspaceTrace / buildTraceBranchMenu](../../../apps/hub/desktop/workspace_trace_desktop.go) · [buildSubagentView](../../../apps/hub/desktop/workspace_subagents_desktop.go) |
| 对话上方「会话操作」 | **条件** 等待中的任务 `waits`、路由与故障切换 `routing`、媒体资料 `media`、交接记录弹窗、交接给智能体的目标选择器、最新消息 | [buildWorkspaceConversationActions](../../../apps/hub/desktop/workspace_shell_desktop.go) · [buildSessionPaneBack](../../../apps/hub/desktop/workspace_view_desktop.go) · [buildHandoffs](../../../apps/hub/desktop/handoff_desktop.go) · [openGUIHandoff](../../../apps/hub/desktop/workspace_transfer_desktop.go) |
| 已选任务 → 设置 → 开发者 → 调试 → 会话记录与导出 | **条件** `inspector`，来源、搜索、子记录下钻、记录详情弹窗与导出。调试区也能打开等待、路由、交接记录 | [buildDeveloperDebug](../../../apps/hub/desktop/developer_desktop.go) · [buildInspector / buildInspectorRecordDetail](../../../apps/hub/desktop/panes_desktop.go) |
| 侧栏底部运行状态 | **入口** `runtime`，轮次、子 Agent、Shell、引擎、MCP 与后台任务。**条件** 停止确认，此页隐藏资料栏开关 | [buildRuntimeIndicator / buildRuntimeStatus / buildRuntimeStopDialog](../../../apps/hub/desktop/runtime_status_desktop.go) |
| 侧栏 Alva Bot | **条件** `companions` 下的总览、伙伴与群、新建或编辑、对话、群协作方式、知识与经验、触发器、等待恢复。没有伙伴服务但有团队服务时转 `bot` 总览 | [openWorkspaceBotUnified / buildWorkspaceCompanions](../../../apps/hub/desktop/workspace_companions_desktop.go) · [buildWorkspaceBot](../../../apps/hub/desktop/workspace_bot_desktop.go) · [openWorkspaceBotTriggers](../../../apps/hub/desktop/workspace_bot_triggers_desktop.go) |
| 侧栏自动化 → 新建或选一条已有计划 | **条件** `automation-index` → `workspace-scope` → `automations`。新建可选任务，管理已有计划须定位所属任务，再检查计划表单与操作结果 | [buildWorkspaceAutomationIndex](../../../apps/hub/desktop/workspace_automation_index_desktop.go) · [openSelectedWorkspaceScope](../../../apps/hub/desktop/workspace_settings_scope_desktop.go) · [buildAutomationEditor](../../../apps/hub/desktop/automation_desktop.go) |
| 团队整页与结束团队确认 | **仅注册** `team` 有构建及诊断入口。未找到普通菜单调用 `openTeam`。资料栏「协作」读取 `tasks`，不能据此判定团队整页可达 | [openTeam / buildEndTeamDialog](../../../apps/hub/desktop/team_desktop.go) · [Diagnostic](../../../apps/hub/desktop/debug_desktop.go) |

## 3. 打开终端、并排工作和分享

| 用户从哪里进入 | 操作与条件 | 代码入口 |
|---|---|---|
| 标签栏 ＋ → 新建 Alva 对话、新建本机终端 | **入口** 直接新建。**条件** 平台支持本机终端时可创建 Shell，根据已启用的本机智能体显示相应对话或终端。左下「本地工作台」也有终端入口 | [quickButton / quickRoutes](../../../apps/hub/desktop/terminal_tabs_desktop.go) · [buildWorkbenchActions](../../../apps/hub/desktop/workspace_shell_desktop.go) |
| 标签栏 ＋ → 已有终端，或本地工作台 → 查看本机已有终端…、连接远程终端（SSH）… | **入口** 先进入连接工作台，再列出和选择目标。查本机与 SSH 切换、空列表、连接失败、返回原任务。只有确认连接才允许在所选主机按需启动服务，初始只读 | [openTerminalConnection](../../../apps/hub/desktop/terminal_tabs_desktop.go) · [buildTerminalWorkspace / buildTerminalConnect](../../../apps/hub/desktop/terminal_view_desktop.go) |
| 终端标签、标签列表、标签右键、并排按钮、关闭按钮 | **条件** 切换、查找、分屏、合并、会话绑定、返回对话、附终端画面到草稿。检查关闭确认的取消与结束是否分别保留和结束原进程 | [managedTabs / splitMenu](../../../apps/hub/desktop/terminal_tabs_desktop.go) · [toggleTerminalSplit](../../../apps/hub/desktop/workspace_shortcuts_desktop.go) · [agentHandoff](../../../apps/hub/desktop/workspace_transfer_desktop.go) · [buildTerminalCloseDialog](../../../apps/hub/desktop/terminal_notice_desktop.go) |
| 本地工作台 → 分享 | **条件** 已选会话，视运行方式和配置可分享当前会话或工作台。分开检查只读、可操作、链接复制、过期和撤销。外部连接需要独立验收环境 | [workspaceShare.menu / hostMenu](../../../apps/hub/desktop/workspace_share_desktop.go) |

## 4. 更改设置

左下齿轮进入设置。偏好服务存在时可按 ⌘,。⌘F 查分类或具体控件，Esc 先退出当前交互。「返回工作台」检查原页面、消息、草稿与选中任务。[settingsGroups / workspaceSettingsPane / buildWorkspaceSettings](../../../apps/hub/desktop/workspace_settings_desktop.go) 定义下列 3 组 8 类。需要指定任务时复用 [settings-scope 任务选择页](../../../apps/hub/desktop/workspace_settings_scope_desktop.go)。

| 分类与 pane | 页面、子页和弹窗 | 代码入口 |
|---|---|---|
| 基本设置 → 通用 `preferences` | **条件** 偏好服务。外观、阅读预览、恢复工作台、保留终端、恢复默认、放弃更改与保存 | [buildPreferences](../../../apps/hub/desktop/preferences_desktop.go) |
| 基本设置 → 模型与连接 `connections` | **条件** 连接服务。连接列表及详情、来源选择、添加或编辑表单、密钥、获取与手动添加模型、模型弹窗、本机智能体检测与启用确认。区分保存配置和真实调用 | [buildConnections / buildConnectionSources](../../../apps/hub/desktop/workspace_connections_desktop.go) · [buildConnectionForm](../../../apps/hub/desktop/workspace_connections_form_desktop.go) · [buildConnectionModelDialog](../../../apps/hub/desktop/workspace_connections_model_dialog_desktop.go) · [buildLocalEngines](../../../apps/hub/desktop/workspace_local_engines_desktop.go) |
| 能力与数据 → 插件与工具 `settings-plugins` | **入口** 扩展下有 MCP 服务器 `settings`、界面插件 `ui-plugins`、扩展插件 `plugins`。工具与自动化下有工具 `tools`、Hooks 与诊断 `commands`、浏览器工具 `browser-settings`、媒体工具 `media-settings`。另有子 Agent、持久记忆开关和有服务时的项目记忆 `memory-settings` | [buildPluginsCategory](../../../apps/hub/desktop/settings_pages_desktop.go) · [buildUIPluginSettings](../../../apps/hub/desktop/settings_ui_plugins_desktop.go) · [buildSettingsStatus](../../../apps/hub/desktop/settings_form_desktop.go) · [buildProjectMemory](../../../apps/hub/desktop/workspace_memory_desktop.go) |
| 能力与数据 → 规则与 Skills `settings-rules` | **入口** 添加或切换项目、规则、Skill 编辑器和更多菜单，停用并归档、恢复。**条件** 当前任务的来源和开关 | [buildRulesSettings / buildRulesSkillRow / buildRulesTask](../../../apps/hub/desktop/skills_desktop.go) |
| 能力与数据 → 权限与安全 `settings-security` | **入口** 当前任务选择与工作区审批。检查是否只影响授权对象 | [buildSecuritySettings / buildWorkspaceApprovals](../../../apps/hub/desktop/settings_security_desktop.go) |
| 能力与数据 → 数据与存储 `settings-data` | **入口** 数据目录、空间用量、任务导出。**条件** Git 检测、启用确认、保存点，重启后核对实际状态 | [buildDataSettings](../../../apps/hub/desktop/workspace_settings_desktop.go) · [buildConversationExportGroup](../../../apps/hub/desktop/workspace_data_settings_desktop.go) · [buildWorkspaceGitConfirm](../../../apps/hub/desktop/workspace_git_savepoints_desktop.go) |
| 开发与服务 → Gateway `gateway` | **入口** 无服务时显示不可用。**条件** 启停本机模型 API、访问凭据。截图与记录应遮蔽凭据 | [buildGateway](../../../apps/hub/desktop/gateway_desktop.go) |
| 开发与服务 → 开发者 `developer` | **入口** 接入测试、模型评估、工具评估、Agent 评估与历史对照。**条件** 目标、运行报告与已选任务调试区。也可从本地工作台进入 | [buildDeveloper / buildDeveloperDebug](../../../apps/hub/desktop/developer_desktop.go) |

## 5. 打开、移动和关闭资料

点右上「展开资料栏」。未选任务时先走 `workspace-scope`，已有任务从空栏列表或资料标签 ＋ 打开。[bindWorkspacePanels](../../../apps/hub/desktop/workspace_panels_desktop.go) 注册 10 个内置插件，共 10 个候选启动项、15 种视图，[buildWorkspaceResourceLauncher / buildWorkspaceResourceMenu](../../../apps/hub/desktop/workspace_resources_desktop.go) 共用过滤后的入口。插件、启动项、详情页分别计数。禁用的插件和未满足 `Available` 的启动项不会出现。

| 入口与插件 ID | 用户动作、视图 kind 与条件 | 代码入口 |
|---|---|---|
| 项目文件 `right.files` | **入口** `files`，也可从项目下「项目文件」进入。树或搜索结果 → 文件预览 `file`、`git-file`。右键路径、Finder 定位、文件内查找、刷新、选区引用 | [bindWorkspaceFilesPanel / buildWorkspaceFileMenu](../../../apps/hub/desktop/workspace_files_desktop.go) · [buildWorkspaceFilePreviewMenu](../../../apps/hub/desktop/workspace_file_preview_desktop.go) · [buildFileSelectionPopover](../../../apps/hub/desktop/workspace_excerpts_desktop.go) |
| Git 改动 `right.git`、Git 对比 `right.git-pinned` | **条件** `git` 查工作树和差异。单击选择，双击有可用差异的文件固定为 `git-diff`。后者仅有详情视图，无单独启动项 | [openWorkspaceGitTreeFile](../../../apps/hub/desktop/workspace_git_tree_desktop.go) · [buildWorkspaceGitPinned](../../../apps/hub/desktop/workspace_git_pinned_desktop.go) |
| 浏览器 `right.browser` | **入口** `browser`。静态阅读、停止、刷新、历史、失败重试、正文与链接拾取、引用或问这块。区分请求未完成与只返回加载提示，转系统浏览器需显式点击 | [buildWorkspaceBrowser / browserPageStatus](../../../apps/hub/desktop/workspace_browser_resource_desktop.go) |
| 协作 `right.team` | **条件** 团队服务。`tasks` 成员 → 成员任务 → `task` 详情。检查空列表及带回正确成员任务 | [bindWorkspaceTeamPanel](../../../apps/hub/desktop/team_desktop.go) · [WorkspaceTask](../../../apps/hub/product/workspace_views_resources.go) |
| 后台进程、后台 Agent `right.activity` | **入口** `processes`、`agents` 两项。**条件** 命令输出 `command-output` 由工具记录进入，错误位置可转源码 | [bindWorkspaceActivityPanel](../../../apps/hub/desktop/workspace_resource_activity_desktop.go) · [buildWorkspaceCommandOutput](../../../apps/hub/desktop/workspace_command_output_desktop.go) · [buildCommandLocations](../../../apps/hub/desktop/workspace_locations_desktop.go) |
| 知识库 `right.ailoom`、设计稿 `right.smallpen`、协作工件 `right.artideck` | **入口** 分别为 `plugin:ailoom`、`plugin:smallpen`、`plugin:artideck`。逐个检查无数据、有效内容、失效文件、切换任务和重开 | [BindWorkspaceAiloomPanel](../../../apps/hub/desktop/workspace_ailoom_panel_desktop.go) · [BindWorkspaceSmallPenPanel](../../../apps/hub/desktop/workspace_smallpen_panel_desktop.go) · [BindWorkspaceArtideckPanel](../../../apps/hub/desktop/workspace_artideck_panel_desktop.go) |
| 快捷操作 `right.actions` | **条件** `plugin:actions` 仅在固定、有收藏或最新有效操作卡时出现。安装后的操作面板和包提供的面板另按运行时登记 | [actionPanelAvailable / syncActionKits](../../../apps/hub/desktop/genui_desktop.go) · [syncInstalledPlugins](../../../apps/hub/desktop/workspace_panels_desktop.go) |
| 工具详情 → 在右栏查看差异 | **条件** `tool-diff` 由资料内容分发单独处理，不在上面 10 个插件中 | [openToolDiff / buildWorkspaceToolDiff](../../../apps/hub/desktop/workspace_tool_diff_desktop.go) |

另查两组共用操作。文件预览按 [bindPreviewPlugins](../../../apps/hub/desktop/workspace_preview_plugins_desktop.go) 匹配 Excel、PDF、音视频、图片、二进制、Markdown 或源码。资料标签右键可按条件跨会话固定、移动到聊天区四侧、跨窗口移动、调整顺序、关闭当前、其他或全部标签。见 [buildWorkspaceResourceTabMenu / buildPanelPinMenu](../../../apps/hub/desktop/workspace_resources_desktop.go) 与 [buildGroupMenu](../../../apps/hub/desktop/workspace_groups_desktop.go)。

## 6. 把清单转成验收记录

当前源码有 19 处 `kit.Dialog` 调用。连接来源和编辑表单共用弹窗键，设置确认又会复用同一构建器。验收按触发动作区分，尤其是 [草稿文件预览](../../../apps/hub/desktop/workspace_draft_preview_desktop.go)、[图片预览](../../../apps/hub/desktop/workspace_composer_pictures_desktop.go) 和 [设置操作确认](../../../apps/hub/desktop/settings_form_desktop.go)。对每种弹窗先取消，再用隔离样本确认，检查焦点回到触发控件、取消无副作用、确认只生效一次。

| 已有检查入口 | 仍需单独留证 |
|---|---|
| [ADE 侧栏和快捷启动交互](../../../apps/hub/desktop/workspace_ade_interactions_desktop_test.go)、[窗口与资源归还](../../../apps/hub/desktop/windows_desktop_test.go)、[终端连接](../../../apps/hub/desktop/terminal_connection_desktop_test.go) | 真实窗口的焦点与点击命中、原生文件选择、窄窗菜单裁切、⌘W、最后窗口和真正退出后的进程状态。分别走新建、本机已有、远程三条路径 |
| [ADE 视觉场景](../../../apps/hub/desktop/ade_visual_audit_desktop_test.go)、[设置返回和搜索](../../../apps/hub/desktop/workspace_settings_desktop_test.go)、[模型选项](../../../apps/hub/desktop/workspace_model_options_desktop_test.go) | 明暗、宽窄与交互状态未成全组合。记录空数据、加载、失败重试、弹窗取消、保存重启，以及换一个会话后实际作用范围 |
| [内置面板注册与分发](../../../apps/hub/desktop/workspace_panels_desktop_test.go)、[浏览器读页](../../../apps/hub/desktop/workspace_browser_resource_desktop_test.go)、[元素引用](../../../apps/hub/desktop/workspace_inspect_and_menu_desktop_test.go) | 注册顺序断言和替身面板分发无法证明每种内容可用。逐项从空栏与 ＋ 打开，使用真实格式的临时样本，观察重开、禁用和跨任务隔离 |
| [机器人群协作](../../../apps/hub/desktop/workspace_companions_context_desktop_test.go)、[分享生命周期](../../../apps/hub/desktop/workspace_share_desktop_test.go)、[原生窗口探针](../../../tools/qa/native_window.py) | 分别留存离线交互、本机窗口、真实模型或外部服务证据。探针仅跑本地演示，不能代替真实点击。未授权的账号、发布、分享和远程操作记为未测 |

维护时从仓库根目录重查下列入口，并反查每个构建函数的用户调用处。新增、重命名或移除入口时，同步改对应行和回归用例。动态插件记录当次启用清单，诊断注入、直接设置 `pane` 和手工构造测试状态不计作正常入口。

```sh
rg -n 'workspacePaneBuilder|buildWorkspaceMainContent|settingsGroups|workspaceScopePane|bindWorkspacePanels|bindMiddlePlugins|bindPreviewPlugins' apps/hub/desktop -g '*desktop.go'
rg -n 'NewWindow\(|\.setPane\(|kit\.(Dialog|Popover)\(|\.(ContextMenu|Menu)\(|m\.Item\(' apps/hub/desktop -g '*desktop.go'
```

每条验收记录至少写明构建版本、平台和窗口尺寸、数据前提、实际点击路径、预期与观测结果、证据位置和未测项。涉及保存、授权、执行或停止的操作，另查重读结果或进程、任务状态。只看到按钮变化时，底层结果仍待确认。
