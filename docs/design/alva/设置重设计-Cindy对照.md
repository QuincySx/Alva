---
repo: makecindy/cindy
type: implementation-study
generated: 2026-11-22
accessed_at: 2026-11-22T10:05:43Z
source_ref: main
resolved_sha: 520e2cf0a3dca9d6c0a1d5feac765344570866b0
---

# Cindy 桌面设置与 Alva 对照

用户打开设置时，要能看出正在改哪一项、影响谁、何时生效。Cindy 最值得借鉴的三个细节是搜索直接定位控件、普通设置行只提供一个操作目标，以及选择连接后始终围绕同一个对象编辑。下述 Cindy 行为按桌面 renderer 源码与对应单测核对，未启动 Cindy 客户端或调用真实账户。研究基线见[固定提交][revision]。

| 要解决的问题 | Cindy 的做法与证据 | Alva 设计取舍 |
|---|---|---|
| 从哪里找到一项设置？ | 设置位于主窗口。左侧分类用图标和文字标识当前页。搜索按可见分类构建，点结果携带分类与设置项 ID；定位后短暂高亮。明细隐藏时可定位到可见父项，用户开始滚动就停止自动跟随。[侧栏][nav] · [结果选择][search] · [定位与单测][target-test] | 保留工作台返回入口，列表中每项展示实际名称。如果引入设置搜索，“聊天字号”应直达字号行；“工作区批准”应定位批准记录或相应的范围选择入口。搜索结果的选中只负责导航。 |
| 一页有十几个控件时怎样读？ | 组标题放在卡片外，组内设置行用内缩分隔线；名称和可选说明在左，当前值、开关或箭头在右。可点击的导航行只有一个点击目标。窄区可把长控件放在下一行。[设置行实现][rows] | 主题、字号、阅读间距使用行内选择；“编辑连接”进入表单。主内容已有清楚的组标题时移除重复标题，只有生效范围或后果需要解释时才加说明。沿用现有偏好的本窗预览与明确保存。[Alva 偏好契约](requirements/preferences.md) |
| 如何从连接列表进入配置？ | 左栏以已加供应商为主，并有自营服务、推荐等例外；右栏随选中对象展示认证和模型。添加入口先选来源，订阅、API Key 预设与自定义端点进入对应表单；完成后按返回的供应商 ID 选中并刷新。[管理器][providers] · [向导][wizard] · [完成回调][done] | 列表以已保存连接为主，添加入口与编辑分开；编辑保留既有身份，成功后选中回执对应的连接。测试结果只说明所测试的访问，模型启用另行呈现。本机 CLI 只按 Alva 已有显式确认流程接入。[Alva 连接契约](requirements/providers.md) |
| 模型行的开关表示什么？ | Cindy 普通对话模型的开关控制在选择器中显示；高级菜单里的停用操作另有准入状态和已停用分组。[模型行][models] | Alva 的模型启用会影响后续选择与准入，应直接标“启用”。详情按需要显示模型支持的能力；两条不同连接即使提供同名模型，也须保留各自身份。[Alva 模型目录与启用](requirements/providers.md) |
| 工具、服务器和权限应该在哪里改？ | 内置工具页并列工具与自定义 MCP 区。工具可切换“新对话默认”或项目，按所选范围写入、重新读取并显示结果。MCP 另开编辑器，保存后刷新，删除需确认。此版自定义 MCP 编辑器提供 HTTP/SSE，列表加载失败时会清空列表。[页面组合][tools-page] · [范围与写入][tools] · [MCP 列表][mcp] · [MCP 表单][mcp-form] | Alva 可借鉴“列表 → 单项编辑”，同时保留本机命令、远程 HTTP、启用、工作区批准、OAuth 授权各自的操作。读取失败显示错误和重试，只有成功读到零项才显示空态。工作区批准记录显示真实路径和撤销入口。[Alva MCP](../../../apps/hub/desktop/settings_mcp_desktop.go) · [工作区批准](../../../apps/hub/desktop/settings_security_desktop.go) |
| 项目设置与新任务默认有什么区别？ | 通用设置的默认权限写入新对话草稿，恢复默认会清除覆盖。该版本单测断言直接选择 Full access 即保存。项目资料另开对话框，按项目键、所有者版本和变更字段提交名称、图标与目录。[新对话默认][permission] · [权限选择单测][permission-test] · [项目保存][project] | 行旁标明“应用”“工作区”或“当前任务”。需要任务时以明确选择、核实后的身份打开。工作区批准与单次执行审批分别显示；Alva 的权限模式、厂商沙箱和本地 CLI 账户继续遵循各自的产品契约。[Alva 范围选择](../../../apps/hub/desktop/workspace_settings_scope_desktop.go) · [Hub 流程](../../HUB-FLOWS.md) |

返回也属于编辑流程。Cindy 的 Esc 先交给弹层、搜索或输入法，单次按键最多退一层；主动换分类会移除旧的连接、向导等临时导航参数。Alva 的检验场景是从会话进设置、打开编辑器、取消后回到原连接，再回到原会话。需要保存的操作沿用 Alva 的提交与冲突规则。Cindy 的自动探测、推荐模型预选、跨设备借用供应商及 Electron IPC 都有自身产品前提，Alva 的交互可以独立采用上述导航与呈现方法。[退出处理][escape] · [切换分类][switch] · [Alva 设置导航](requirements/navigation.md)

[revision]: https://github.com/makecindy/cindy/commit/520e2cf0a3dca9d6c0a1d5feac765344570866b0
[nav]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/SettingsSidebarNav.tsx#L121-L151
[search]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/SettingsSearchBox.tsx#L48-L73
[target-test]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/__tests__/settingsSearchNavigation.test.tsx#L90-L140
[rows]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/ui/settings-rows.tsx#L125-L175
[providers]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/ProvidersSection.tsx#L22-L37
[wizard]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/AddProviderWizard.tsx#L5-L17
[done]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/ProvidersSection.tsx#L4257-L4279
[models]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/UnifiedModelList.tsx#L4-L26
[tools-page]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/SettingsView.tsx#L786-L801
[tools]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/BuiltinToolsSection.tsx#L94-L151
[mcp]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/McpServersSection.tsx#L139-L205
[mcp-form]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/McpServerDialog.tsx#L2-L14
[permission]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/NewChatDefaultPermissionSection.tsx#L7-L26
[permission-test]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/__tests__/NewChatDefaultPermissionSection.test.tsx#L40-L55
[project]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/features/cc-agent/sidebar/ProjectSettingsDialog.tsx#L234-L298
[escape]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/useSettingsEscape.ts#L20-L55
[switch]: https://github.com/makecindy/cindy/blob/520e2cf0a3dca9d6c0a1d5feac765344570866b0/apps/desktop/src/renderer/components/settings/SettingsView.tsx#L247-L277
