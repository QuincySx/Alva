@/Users/smallraw/.codex/RTK.md

# Alva
> Go AI Agent SDK、可选扩展与独立产品。

## 地位

Go 是唯一受维护的实现，项目名为 Alva。go.mod 位于仓库根目录，module path 为 `github.com/QuincySx/Alva`；没有外层 go/ 容器。
进入代码前先读 [README.md 的可点击分层地图](./README.md#先看地图l0--l7)与程序入口表，再进入对应目录的 AGENTS.md。
Rust 实现、旧前端及配套工具已按用户明确要求提交归档并退出工作树；历史标签为
`archive/rust-final-2026-10-18`。不得为了参考历史重新引入运行桥或旧路径 alias。

## 逻辑

保留细分职责与依赖方向。稳定 SDK 内核只拥有通用机制；可选行为通过 Tool、Plugin、
Middleware 注入。确有缺陷可审计修复；抽象合并须先说明独立职责、实际消费者、收益与损失，
未有明确结论则保留。AgentLoop、Graph、EngineRuntime 是不同执行模型，不合成统一 runtime。

- Tool 是模型可调用的能力；Plugin 提供工具、中间件、服务、提示词与命令贡献；Middleware 拦截执行流程。
- SDK 入口在 `sdk/agent/core`，默认 harness 在 `harness`；同名 Plugin 替换对应默认项。
- Bus 仅保留类型化能力注册与显式独立 Topic；组件内已知依赖优先构造传参，服务生命周期由 owner 负责。
- direct CLI/desktop 直连 harness/host；Hub core 仅看 engine 根契约，具体 adapter 在 bootstrap 装配。
- 原始 native facts 与 Hub 产品事实分别持久化；UI/Inspector 是观察者，退订不等于 Stop。
- 共享存储契约从内到外贯穿：消费者只接能力插口，返回值仍是共享接口/DTO；实际组件由程序/插件装配选择。禁止具体后端downcast、SQL错误协议和失败后默认库fallback。

## 约束

- SDK 不得直接或传递依赖 integration/platform/extension/harness/apps、MyGo 或具体 Provider；kernel 不反向依赖 agent。
- 不将产品默认、权限、凭据、存储后端或可选能力塞入内核；不增加 ad-hoc 默认能力 setter。
- 取消须传播并等待真实收尾；未完成的进程/回调清理仍由原 owner 持有，不能伪报完成或自动重放副作用。
- 文件、媒体、大工具结果、MCP 和历史引用优先；原件保存、派生、选择投递与真实回执分别记录。
- 不隐式发现旧配置、凭据或会话，不添加历史格式/数据兼容桥，不删除用户数据或外部共享缓存。
  例外（用户 2026-11-15 确认）：可以查找本机已安装 Agent CLI（如 `codex`）和 Git 的可执行文件位置并列给用户；只看路径与 `--version`，不读其配置、登录信息或会话，用户明确确认（"使用本机账号"/启用 Git）后才启用；macOS 未装命令行工具时不调用 `/usr/bin/git` 占位程序。
- Agent Skills/项目规则/Claude基础Agent文件通过显式可选 `extension/compatibility` 转换，默认关闭；不导入厂商授权/执行政策，不改变SDK内核。
- **界面文案禁令（Alva 全部产品界面及 SmallPen）**：禁止常驻解释性文案，包括操作教程、重复按钮含义、实现机制、草稿保留说明和例行免责声明。优先删掉；必要说明附到对应控件的悬停和键盘焦点提示，没有合适控件时才用一个小叹号。常用工具栏动作用可辨认的图标，保留可访问名称和提示。禁止为了容纳这些说明堆卡片、描边或胶囊。字段名、实际数据、需要处理的错误及需用户确认的后果要能辨认。验收同时看默认画面、鼠标与键盘。
- 桌面外壳与原生 UI 采用固定 MyGo 自绘；WebView 只允许作为中间窗口的 HTML 内容块（[ADR 0013](./docs/adr/0013-module-freeze-and-v1-scope.md)），无需 Rust/React/npm。QuickJS-NG 的固定 WASM 资产及 C 重建桥属于当前 Go 宿主能力，必须保留来源、哈希与许可。
- 遵守 [FRACTAL-DOCS.md](./FRACTAL-DOCS.md)：源码三行头、逐级 AGENTS.md 及级联地图更新。
- 公开面变化须显式更新 `tests/architecture/testdata/public-surface`；依赖和分形闸在 `architecture`。
- 测试、构建、真实平台/UI/外部账户验收分别报告；Go 转正不等于所有平台或产品验收完成，状态见 [MIGRATION](./MIGRATION.md)。
- 小步提交，每个逻辑改动独立 commit；使用 feat:/fix:/refactor:/chore:，非显然原因写入 body。
- 维护 AGPL-3.0-only 与第三方许可/归属；见根 LICENSE、NOTICE。

### 开发、验收与发布

日常开发默认无窗口，UI 用 MyGo Tester。桌面改动通过相关检查后，本机只原位更新 `~/Applications/Alva Debug.app`。正式发版生成分发包，已安装的正式版由用户通过官网、Homebrew 等渠道自行更新。按任务选择命令、数据目录和验收方式，统一见[开发与测试手册](./tools/qa/AGENTS.md)。

## 业务域清单

| 路径 | 层级/职责 |
|---|---|
| `cmd/` | 八个可执行程序入口，internal 下分通用启动辅助与 Hub 专属外部引擎旗标；direct CLI承接选项/Other问答、独立审批、显式插件控制与可选等待恢复，另有桌面、HTTP、MCP 调试桥与 WASIp1 Worker |
| `sdk/` | L0 wire/bus/沙箱 ABI；L1 kernel 契约；L2 通用循环；L2.3 Agent 语义；L2.5 装配；L3 能力库 |
| `extension/` | L4 可选 Tool/Plugin/Middleware；planning/interaction/utility 根包是可独立安装的普通能力（引用输出可选），native/ 才绑定原生会话政策 |
| `harness/` | L5 默认配方、同名替换、引用/历史选择/摘要压缩/子会话政策；durable/为可选可插拔等待恢复 |
| `apps/` | L6 direct/Gateway、共享 developer test/eval、独立只读项目浏览 apps/projectfiles 与 L7 Hub；入口在cmd，Hub desktop/server共用bootstrap/product、应用外观及同Turn等待恢复 |
| `integration/` | 模型/协议/引擎适配及注入模型的契约eval；仅engine根契约为L4.5，具体adapter是产品桥接 |
| `platform/` | host 执行/审批 owner、独立 workspace 文件能力、system 底层原语、storage共享契约及独立facts/memory/bindings/blob实现、sandbox |
| `tests/` | architecture 静态闸/公开快照/分形检查与独立 extensibility 消费者实验 |
| `examples/` | 独立go.mod的SDK消费者与standalone WASIp1 AEP插件；不进入生产依赖 |
| `tools/` | 显式维护与窗口验收；产品开发者测试/评估位于apps/developer，由CLI/Hub调用 |
| `docs/` | 当前架构、使用说明、桌面产品逐项对照、治理/ADR、MyGo候选混合界面验证、SmallPen桌面原型与完整 history；实现状态以根 MIGRATION.md 为准，设计原型不改变生产栈 |
| `.github/` | 唯一维护的 Go CI，无 Rust 构建/测试工作流 |
| `CONTEXT.md` | 领域词汇，不替代实际接口或验收记录 |
