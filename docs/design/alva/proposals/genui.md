# Alva 生成式界面与插件边界

## 取舍

工作台里最常见的是读数据、选对象、继续同一个任务。一个分支回归结果只需要分支、统计值和可选操作。不应该把 DOM、按钮坐标、会话令牌或者可执行代码一起发给所有设备。Alva 使用已有消息历史作为事实来源，终端仍由 CLI 和 herdr 管理。

### 对照 Alma

核对 [yetone/alma 的固定版本](https://github.com/yetone/alma/tree/efd703147b6b1be5ba3d18e2f35052c28f50c6bc)。以下是该版本的实现观察，不代表所有发行版。

| 场景 | Alma 的实现 | Alva 的选择 |
|---|---|---|
| 模型获得生成说明 | [widgetReadme](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/genui.go) 按模块取说明并去重，[指南](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/genui_guidelines.json)分为艺术、原型、交互、图表、图解 | 目前用一段固定的简短示例，不增加请求或调用。和图表、表格、媒体、HTML 合并后有 4 KiB 上限。若类别增多，再按需读取指南 |
| 图表与数据 | [原生注册表](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/bp_genui.go) 将工具输入交给组件，执行结果很小。[圆饼和条形图](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/bp_genui_charts.go)用 MyGo 绘制 | 复用现有五类图表、表格、Mermaid、媒体和消息模块。新增操作面板只表示数据和选择，不把声明变成工具权限 |
| 流式预览 | [原生 Widget](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/bp_genui_widget.go)先载入外壳，约 150 ms 合并一次 DOM 更新，完成后运行脚本，支持明暗主题。[高度记忆](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/ux_genuiheight.go)减小恢复时的滚动跳动 | 编辑中的脚本与截断声明不激活操作。桌面沿用单个离线 WebView、截图和高度保留。代价是要等完整回复才能交互 |
| 组件回传 | [消息队列](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/bp_genui_widget.go#L415)处理尺寸、外链与后续提示词 | 保留尺寸测量，只允许附带一个短标签。没有外链和发送接口。用户点击页面外的原生按钮写入草稿，确认发送后沿用正常的 Agent 审批 |
| 插件与发现 | [插件交互](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/w7_plugin_ui.go)和生成式组件是两套机制。[PM-126](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/postmortem/126-generative-ui-active-tools.md)及 [PM-127](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/postmortem/127-generative-ui-active-tools.md)记录了激活工具列表被重建后遗漏渲染工具 | 由 Hub 的 DataBlocksPlugin 统一提供协议。检查最终模型请求和示例可解析性。可复用面板使用本地注册表和设置，无需把已安装面板回填给模型 |

## 生成与绘制

Hub 通过 `product.DataBlockInstructions` 给支持产品提示词的模型提供稳定的生成规则。原生厂商终端保留自己的提示词和绘制方式。模型的输出仍须经过原有解析和权限检查。

- 简单比较优先用 `alva-ui`。互斥值用 `choose`，后续动作用简短的动词短语，通常给一到两个即可。四个操作仍是协议上限。不要把图标、勾选状态或操作教程写进标签。
- 客户端负责对齐、换行、选中、禁用和焦点。生成操作只填入草稿。重试同一操作用刷新图标和轻量按钮，新建用加号。危险色留给有破坏性的操作。
- 自包含的 `alva-visual` 用语义化控件和可访问标签。流式预览与成品共用默认样式，取工作台正文、控件高度和圆角 Token。操作随内容就近排列，窄屏允许换行。页面显式样式可覆盖默认值，项目 HTML 文件和普通代码预览保持原样。

## 从一次性回复到可复用操作

1. 助手回复末尾给出一个完整的 `alva-ui` 围栏。只包含用户能看到的字段，不另设隐藏 prompt。分支名、状态等内容是模型陈述，不能用来替代系统审批、执行结果或身份。
2. 在对话或资料栏选择对象，点击操作。桌面与远端均保留原草稿。点击发送才提交，目标和权限沿用当前会话。旧回复没有可提交的操作。
3. 资料栏标签记录当前分支和面板 ID。最新完整回复使用同一 ID 就能更新面板。不会修改上一轮的消息，也不会向前扫描完整历史查找过期内容。
4. 可以单独收藏操作，也可以点击“安装为操作面板”。安装只保留标题和可见的操作文字，不带选项、统计结果、脚本和工作区授权。插件在同一配置的所有工作区可用。不要收藏带有敏感信息的文字。每个插件有独立的资料栏入口、标签页、固定和开关。在“界面插件”里可以移除。
5. 这是数据声明插件。第三方 Go 渲染器仍由可信宿主注册，不提供运行任意模型代码或改变主窗口布局的接口。

## 消息和远端

```alva-ui
v1|review|分支回归
fact|main|通过 64 项
fact|feat/relay|通过 57 项
choose|分支|main|feat/relay
ask|分析差异
ask|重新测试
```

首行是版本、稳定 ID 和标题。ID 为 1 至 32 个小写 ASCII 字母、数字、短横线或下划线。正文最多 2048 字节，允许 0 至 8 个 fact、0 或 1 个 choose（2 至 6 个选项）、1 至 4 个 ask。标签最多 64 个 UTF-8 字节，不接受控制字符、方向控制符或竖线。每份偏好最多保存 12 个快捷操作、8 个操作面板。相同标题不能静默覆盖。无效声明回退到原文。

消息是模型写出的正文，经现有二进制事实流传输一次。没有新增 RPC、页面事件流或后台轮询。浏览器在短消息逐行到达时展示已完成的数据行，整条消息校验通过后才提供操作。只读链接展示数据，不运行 HTML，不安装插件。长消息分页或不支持的客户端保留原文。选择状态仅属于当前客户端，发送后的文本才进入历史。原生手机端和跨设备插件安装同步不在本次实现内。

对于需要连续变化的图形，桌面离线 `alva-visual` 可以在 body 上设置 `data-alva-draft`。宿主在已有高度测量中读取一个标签，交给当前回复的原生按钮。页面不能自行点击该按钮，也不能直接修改输入框。切换预览、分支或窗口后受实例和会话校验约束。

## 流式生成与高度恢复

- 桌面和浏览器可以先展示 `alva-ui` 标题与已换行的事实。操作、选择器、收藏和安装入口要等最终消息完整通过验证才出现。浏览器保留原始文本以校验最终正文，截断和分页不授权操作。
- 桌面仅对当前主对话最新的内联 `alva-visual` HTML 启用预览。相对文件路径等回复完成后才读取，普通 `html` 示例仍需手动运行。远端不接收 DOM 变更，不执行网页脚本。
- 每个窗口最多有一个活页面，生成时只留最新一版源文本，约每 150 ms 合并一次。无新内容时等待通知。离线临时页使用禁止脚本的响应头和不可交互的正文，在模板中解析并移除可执行元素和事件，复用相同的顶层节点前缀。每次仍需解析最新 HTML，嵌套在同一容器中的变化可能导致该容器重建。
- 提交时先销毁临时页，再在新的临时会话中加载最终内容。原有离线网络限制继续生效。未完成的页面不生成可回放截图，不提供操作。关闭、切换会话或停用插件会取消页面工作。
- 每个窗口独立缓存最多 512 个 HTML 组件的实测高度，键包含会话、分支、子会话、消息行和块位置。高度按 64 至 1600 个逻辑像素限幅。截图淘汰不清理高度。再次呈现时先使用上次尺寸，页面重新测量后更新，旧实例的异步结果无权写回。缓存不跨进程，不写入会话，不参与同步。原生文本与表格沿用 MyGo 布局。

## 验收入口

- `go test -tags desktop -run 'Test(GenUI|ActionSheet|ActionKit|ChartInstructions)' ./apps/hub ./apps/hub/product ./apps/hub/desktop`
- `go test -tags desktop,relaybrowser -count=1 -run TestGenUIBrowser ./apps/hub/workbench/relay`
- `ALVA_HTML_SPIKE=1 go test -tags desktop,e2e -count=1 -run 'Test(InlineVisualInNativeTranscript|NativeVisualStream|HTMLPreviewSpike)' ./apps/hub/desktop`
- macOS 的 `TestGenUINativeWindow` 和 `TestGenUIModelRefresh` 从显式指定的 `ALVA_GENUI_DIR` 读取受控样例 reply.txt 和 next.txt，写入 draft.txt 和 native.png。前后两份回复使用相同 ID，第一份包含分支 feat/relay 与“分析差异”操作。点击在 MyGo 测试器内执行，原生窗口只在后台显示和截图。
- `TestVisualStreamModelCapture` 使用 `desktop,e2e`、`ALVA_HTML_SPIKE=1` 和 `ALVA_VISUAL_CAPTURE_DIR` 下经人工检查的 visual.txt。样例需包含两个顶层 div（各含数值 span）和 id 为 delta 的段落。测试按首组、第二组、完成、清除位图后重开四个阶段抓取 WebKit 画面，检查页面恢复时的初始占位高度。
