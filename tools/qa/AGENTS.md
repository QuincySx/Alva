# 开发与测试流程
> 从仓库根目录运行以下命令。开发者按改动选入口，把验收结果和实际运行的步骤一起交接。

## 地位

这里是开发、测试和发版的流程入口。日常开发从无窗口检查开始。

## 逻辑

### 日常开发与回归

| 场景 | 固定入口 | 数据与结果 |
|---|---|---|
| 改业务逻辑、存储、CLI、Provider 协议或工具 | `tools/qa/check.sh test ./受影响的包`，可列多个包或使用子树 `/...` | Go race 回归；测试用临时存储、本地假服务或子进程 fixture |
| 改桌面布局、控件、聊天或交互 | `tools/qa/check.sh ui`（不传参数也运行此项），再运行受影响包的 `test` | MyGo `ui.NewTester` 内存渲染；检查控件几何、点击、键盘、焦点、可见内容，可按需通过 Tester 取帧 |
| 工作台视觉复核或需要给用户看画面 | `tools/qa/check.sh screenshots` | MyGo 在内存中生成 960/1440 宽度、明暗主题的工作台截图，写入 `build/qa/screenshots/` |
| 改 Hub 冒烟启动或数据隔离 | `tools/qa/check.sh smoke` | 运行 `desktop,smoke` 启动测试，使用临时目录 |
| 调试 HTTP 或 Devtools MCP 协议 | `tools/qa/check.sh test ./apps/debug ./apps/hub/devtools ./cmd/alva-devtools-mcp` | 本地服务与管道 fixture。检查真实视图回调时使用下节的原生窗口探针 |
| 跨层改动、合入或发版前的全仓检查 | `tools/qa/check.sh full` | 全仓 desktop race、vet、模块校验及脚本保护回归。Hub 桌面整包的上限为 12 分钟，其他包为 6 分钟。平台专项检查由 CI 执行 |

### 实机验收、模型评测与发布

| 场景 | 固定入口 | 数据与结果 |
|---|---|---|
| 交付桌面改动、用户要看实际产品 | 相关测试通过后运行 `tools/package/macos/install.sh debug`。需展示窗口时从 `~/Applications/Alva Debug.app` 打开 | 固定 Debug 原位更新，共用已有模型连接、设置和会话；同一数据目录的两个版本轮流使用 |
| 必须验证 macOS 窗口、系统启动或原生回调 | `python3 tools/qa/native_window.py --run --app hub`，direct 产品选择 `--app direct` | 显式打开并回收本轮单独构建的临时 demo，使用独立数据。保留本轮日志与画面证据，回收临时程序和启动凭据 |
| 改真实 WebKit HTML 预览 | 按 [WebKit 验收命令](../../docs/MYGO-WEBVIEW-VALIDATION.md) 在 macOS 运行 | 需要 `desktop,e2e` 及 `ALVA_HTML_SPIKE=1`，使用探针自己的窗口 |
| 模型与工具实测 | 在 Debug 中选择已配置模型，或使用 [Developer CLI](../../docs/USAGE.md#cli模型评估) 按配置先预览再显式执行 | 独立记录模型、用例、实际调用、回执与失败步骤。连接目录探测、模型生成和工具调用分别计结果 |
| 改评测题或判分规则 | C03 校准用 `sh docs/design/eval-c03/verify.sh`；SWE-Atlas 候选运行与判分按 [kittytrial 说明](../eval/kittytrial/README.md) 单独执行 | C03 在临时副本比较初态、部分修复和参考解；真实模型评测另行指定模型、容器及输出目录 |
| 发布 | `ALVA_CHANNEL=release tools/package/macos/build.sh` | 产物写到 `build/macos/`，本机正式版由用户自行通过分发渠道更新 |

## 约束

- 「测一下」「重测」运行相关无窗口检查。「看截图」用内存渲染。「运行给我看」打开已更新的 Debug。系统输入法、系统对话框和原生 WebView 等行为用真实窗口验收。
- 清库、造数、首次启动和故障注入使用测试专用目录。手动打开已安装 Debug 才沿用正式数据，编辑会实际保存。切换前先保全草稿和运行中的任务并正常退出当前版本。
- 探针只操作本次自建的进程和数据。自动化负责关闭自建探针窗口，用户正在使用的窗口由用户控制。可执行的旧版本不作为测试回执保存。
- 交接时写明实际运行的命令、结果和失败项。全仓失败后只复跑了受影响的包，就分别记录全仓结果和单包复验结果。截图、真实窗口和真实模型调用各自记录。

## 业务域清单

| 路径 | 职责 |
|---|---|
| check.sh | 无窗口 UI 与截图、按包回归、全仓检查、隔离 smoke 测试 |
| test_workflow.py | 通过独立临时目录和替身进程验证安装渠道、窗口显式启动和进程归属 |
| native_window.py | 显式 macOS 原生窗口诊断，可用 `--launchservices` 验证临时应用包的系统启动 |
