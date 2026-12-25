# Alma 的 Agent 和工具调用

核对 [yetone/alma 的 efd7031 快照](https://github.com/yetone/alma/tree/efd703147b6b1be5ba3d18e2f35052c28f50c6bc)。这是源码分析，未运行 Alma 或请求 DeepSeek。远程终端的观察与输入另见 [herdr 任务](./alma-remote.md)。

## 谁在执行

Alma 自己编排内置对话。用户在 herdr 里启动的 Codex、Claude Code、Pi 等 CLI 各自拥有自己的 Agent 循环。两类会话可以出现在同一工作台。不能从某个终端标签推断内置对话也使用了那个 CLI。

- [Electron 主路径](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/electron/server.ts#L33074)和[子任务执行器](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/electron/tools/agentExecutor.ts#L2168)使用 Vercel AI SDK 的 `streamText`。子任务可选独立模型，执行时有剩余步数限制。
- [Go 的 turn runner](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/runner.go#L1713)调用项目自己的 [ai.StreamText](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/ai/stream_text.go#L215)。这条路径也有 Node 桥，能将需要 Node 的工具交还给它。快照中两条路径共存，不能据此断定每次请求都走同一条。

## 一次工具调用的去向

1. 准备模型、历史、可用工具和输入约束。每步可以调整上下文、启用工具和停止条件。
2. Provider 流返回文本、推理和工具调用。以 [DeepSeek 适配器](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/ai/deepseek/deepseek.go#L500)为例，`reasoning_content` 与 `tool_calls` 是两个字段。工具调用按增量拼接。
3. [调用解析器](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/ai/parse_tool_call.go#L104)按名称查找工具、解析参数和校验 schema。配置了修复回调时可以尝试修复并重新验证。无效的本地调用产生错误事件。
4. [工具调度](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/runner.go#L3065)根据工具和运行条件选择 MCP、Go 原生实现或 Node 桥。模型服务端已执行的调用有独立标记。结果通过调用 ID 配对，下一步使用这些结果，直到停止或达到预算。

## 容易混在一起的三个机制

| 机制 | 解决的问题 | 进入流程的位置 |
|---|---|---|
| [Hermes](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/runner.go#L597) | 模型没有原生函数调用能力 | 把工具描述交给模型，再从约定格式恢复调用 |
| [DSML](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/dsml.go#L22) | DeepSeek 或路由将调用标记泄漏到正文 | 模型输出兼容层识别调用名和参数。该模块还处理旧版特殊标记和部分 Qwen 格式 |
| [PTC](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/electron/tools/ptcExecutorTool.ts#L1) | 多次工具往返消耗上下文 | 模型调一次 run_script，在沙箱里组合多个工具、筛选中间结果。[会话管理](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/ptchost/ptchost.go#L1)记录内部调用 |

## Alva 的接入边界

保留 Alva 自己的 AgentLoop。已有 [模型与工具中间件](../../../../sdk/agent/core/middleware.go) 和 [Chat 编解码](../../../../integration/llm/codec/internal/magpie/upstream_chat.go)。[格式中间件](../../../../extension/toolcalling/model.go)按显式配置开启，原生结构化调用优先。正文示例、代码块、推理文本、截断标记和双份调用由测试覆盖。所有恢复的调用仍需经过同一套参数、授权和去重检查。

[PTC](../../../../extension/ptc/script.go) 是独立的可选工具。[工作区配方](../../../../harness/coding/calls.go)将已注册的三个只读文件工具委托给 QuickJS。内部调用必须同时满足本轮工具清单、实际实例、参数校验、授权和工作区约束。开启原生生命周期钩子时，内部调用也经过已注册的钩子。中间数据留在沙箱与主机，工具结果记录调用名和脚本输出。详见[启动方式与边界](../../../USAGE.md#工具调用格式与脚本)。

## Alma 的窗口、插件与生成式 UI

Alma 在 [desktop-native/go.mod](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/go.mod) 依赖 MyGo，并通过 replace 指向其仓库内的定制版本。Electron 与原生实现同时存在。窗口、插件贡献和消息内容由不同模块管理。

| 入口 | 谁决定结构 | 怎样渲染 |
|---|---|---|
| [插件命令](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/palette_plugins.go)和[插件交互](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/w7_plugin_ui.go) | 插件贡献命令、输入请求、选择与确认 | 宿主根据焦点选择窗口，使用已有的原生控件 |
| [生成式图表](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/bp_genui.go#L21) | 模型生成 pieChart、barChart 的输入 | MyGo 端按工具名查表，绘制已注册的组件 |
| [交互组件](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/desktop-native/internal/app/bp_genui_widget.go#L415) | 模型生成 widgetRenderer 的 HTML 内容和交互逻辑 | 消息内的独立 WebView 展示，宿主处理高度变化、打开链接、发送提示词三类消息 |

服务端的 [genui.go](https://github.com/yetone/alma/blob/efd703147b6b1be5ba3d18e2f35052c28f50c6bc/server-go/internal/turns/genui.go#L62) 将渲染工具的执行结果与展示输入分开。模型可以生成当前消息的交互，窗口外壳的布局仍由宿主掌握。

后续实现与对照见 [Alva 生成式界面与插件边界](genui.md)。
