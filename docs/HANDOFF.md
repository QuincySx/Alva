# Alva 项目交接 · 2026-12-28

**接手第一件事是确认拿到的代码版本。** 本机 Git 提交、未提交工作区、已安装应用三者不同。当前工作重点是 Hub 的可选模块与后台任务。第一阶段已有实现，第二阶段已有[分工和验收计划](design/alva/proposals/hub-module-plan.md)，尚未按该计划实施。

## 1. 交接现场

下表记录写入本文之前的状态。本文单独提交，代码基线不变。

| 对象 | 核对结果 | 接手时注意 |
| --- | --- | --- |
| 本地分支 | `feat/m1-message-stream`，HEAD 为 `ccf3fe58` | 最近的实现提交是 `01541937`，其后是计划文档 |
| 远端跟踪引用 | 本机记录的 `origin/feat/m1-message-stream` 为 `a9757d34`，落后本地 16 次提交 | 未联网刷新，未推送。异机接手先检查能否取得交接提交 |
| 未提交工作区 | 345 个路径，276 个修改、66 个未跟踪、3 个删除，暂存区为空 | 这些内容不会随提交自动交付。另有一条 `autostash`，归属未核实，保留原状 |
| 本机 Alva Debug | `~/Applications/Alva Debug.app`，构建基线 `f116478f` | 早于本轮 Hub 解耦，未重装 |
| 本机 Alva 正式版 | `~/Applications/Alva.app`，版本 `2026.12.27`，构建基线 `a9757d34` | 两个二进制的 Go 构建信息均为 `vcs.modified=true`，仅凭哈希无法复原安装包 |

在项目根目录执行以下只读检查。若缺少 `ccf3fe58`，先从持有本地分支的人取得提交。若只有该提交，可以推进普通自动化与保存点，Bot 的工作区版本需另行交付。

```sh
git status --short --branch --untracked-files=all
git log -8 --oneline
git rev-parse --verify 'ccf3fe58^{commit}'
git branch --contains ccf3fe58
git diff --cached --stat
git diff --stat
git ls-files --others --exclude-standard
```

不要整体重置、清理未跟踪文件或一键暂存。按功能核对依赖和差异，同一文件可按改动块拆提交。单独导出 `git diff` 会漏掉 66 个未跟踪文件。无需复制整个仓库、正式数据或编译缓存到 TMP。

## 2. 已确认的产品和架构决策

- **Session 是最小执行上下文。** Hub 管执行归属、等待、恢复、取消和实际收尾。聊天 UI 可替换，视频编辑器一类宿主也能复用这些能力。继续使用现有 Agent Core 和 Hub Runtime。
- **可选能力按模块装配。** 内置模块也要能移除。Bot、群、定时任务、保存点、GitHub、浏览器、文件树逐项拆分。现有第三方插件权限沿用 [ADR 0015](adr/0015-plugin-lifecycle-and-html-preview.md)。新增后台能力不应顺带给模型增加工具。
- **五个位置可以不同。** 界面、Hub、执行器、项目文件、审批端分别确定。执行器全局可选，文件访问受当前项目授权约束。外部执行器无法安全访问目标时明确说明限制。项目数据隔离，跨项目经验复用须区分授权范围。
- **GUI 各端独立排版。** 手机无需向电脑同步宽度。终端 TUI 共享 PTY 行列数要单独设计。桌面采用 MyGo。用户偏好紧凑、清楚的层级，低频动作放菜单或悬停，通用规则放设置。项目切换带动会话标签，右侧面板放编辑器及文件树、终端、浏览器、Diff 和轨迹。Bot 与群按最近聊天混排，Bot 模型在自身设置中修改。这些是交互方向，完成度需逐项验收。

完整背景见[宿主与扩展边界](design/alva/proposals/hub-host.md)。代码判断以 [AGENTS.md](../AGENTS.md)、[README](../README.md) 和[现行架构](ARCHITECTURE.md)为起点。

## 3. 已提交成果及限制

| 提交 | 已有行为 | 尚需注意 |
| --- | --- | --- |
| `a4664157`、`f116478f` | [通信目录](desktop-storage.md)迁出系统 TMP，按数据目录复用，停止成功且空闲时回收空目录 | 活跃套接字不能清理。增加会话不会每次新建通信目录 |
| `d50421c0` | [构造文件工具](../extension/files/files.go)时绑定工作区，保留模型可见的名称、说明与参数 | 已用本地目录和测试替身验证。远端适配、双根真实模型消融待做 |
| `1d857d11` | [客户端布局](../apps/hub/desktop/internal/viewstate/layout.go)与共享资源分开。宽度、停靠、选中项、搜索和滚动由客户端保存 | 两个独立配置的测试已通过。未接真实手机。缓存为 `desktop-core/panel-layouts-v1.json`，最多 128 个会话、2 MiB |
| `b3e52a2b`、`01541937` | [桌面断开](../apps/hub/desktopapi/host.go)后保护执行与收尾、普通定时任务、有效分享和终端恢复。每 30 秒复查，重连使旧检查失效 | 查询失败保留并重试。「保留终端」开启且允许恢复时，设置本身就能留驻。进程内嵌模式仍随进程退出。没有开机自启或跨机接管 |
| `5c451a45`、`15b61cc8`、`ccf3fe58` | 宿主设计、发布阻断项、下一阶段实施计划 | 计划中的统一装配与模块拆分仍待实现 |

## 4. 必须保住的未提交工作

以下是按路径核对的线索，**不能据此认定功能已完整或可发布**。路径均相对仓库根目录。

| 工作组 | 建议一起核对的文件与风险 |
| --- | --- |
| Bot 触发器 | `apps/hub/bot_triggers.go`、`product/bot_trigger*.go`、`sqlite/bot_triggers*.go`、`desktop/workspace_bot_triggers*.go`，后三组相对 `apps/hub/`。同时查装配、建表、产品入口、Server、桌面与测试。当前 `sqlite/background_work.go` 直接查询新表，单独移走这一段可能让普通调度查询失败、Hub 持续留驻 |
| 群协作 | `apps/hub/product/companions_auto.go`、`companions_collab.go`、`companions_handoffs.go` 及其测试、SQLite 持久化、管理工具和选择器。当前目录已有更多候选模式，旧的六模式测量不足以证明现有全部模式的质量 |
| 桌面与模型 | `apps/hub/desktop/` 有 171 个变动路径。优先检查 Codex 订阅、推理强度、模型选择、连接表单、标签、菜单和终端。共享组件在 `apps/ui/`，同时影响其他客户端 |
| 轨迹、浏览器、SmallPen | `apps/hub/product/trace_external.go`、`apps/hub/sqlite/trace_history.go`、桌面消息跳转和瀑布图、`integration/protocol/browser/inspect.go`、`apps/smallpen/`。跨存储、协议和 UI 验收，不能只看截图 |
| 终端协议 | `integration/protocol/herdr/` 中 `classic.go`、`classic_test.go`、`repaint.go` 已在工作区删除，另有客户端及流式测试改动。先审查替代路径与相关用例，避免误恢复或漏交删除 |

**正式 Release 阻断项**：工作区的 `apps/hub/desktopapi/ports.go`、`client_gen.go` 和编码测试有改动。现有协议修订值 `-1` 无法单独识别方法编号和位置编码的变化。用户同意 Debug 暂缓，正式版发布前必须完成[新旧桌面与常驻 Hub 双向兼容检查](acceptance/JOURNEYS.md)，保护在途任务和分享。不要拿混合版本连接正式数据验证。

## 5. 第一轮接手操作与验收

1. 先核对第 1 节并归档本次交付的提交列表。明确是干净的提交基线还是含未提交功能的工作区。集成人负责公共装配文件，其他人按[任务 0–6](design/alva/proposals/hub-module-plan.md)分工。
2. 用隔离临时数据跑下方快速回归，记录原有失败。首个开发目标是**没有 GUI、没有 Bot，仍能完成一次到期的普通 Session 任务**。目前普通自动化仍随 Bot 端口装配，入口分别启动调度器，保存点仍由 bootstrap 直接构造。
3. 合并前验证最小配置、完整配置、启动中断、重复启动、收尾超时与重连。完整命令和真实进程验收见实施计划第 6 节。涉及 GUI 时另验明暗、窄窗和实际点击。安装 Debug 与替换正式版分开安排。

```sh
tools/qa/check.sh test ./extension/files ./harness/coding ./apps/hub/desktop/internal/viewstate ./apps/hub/desktopapi ./cmd/alva-hub-desktop ./tests/architecture
```

**已有验证记录**来自当时的本机工作区。文件工具绑定、双配置布局、桌面六分片、架构检查、相关竞态和 vet 在各自阶段通过。最后一轮在隔离数据上启动了真实 hc 与 Hub，验证了关闭终端保留时分享仍可访问、重连撤销、同一套接字复用及清理 TMP 后重开。另一次临时测试停掉最后一项计划后约 30 秒自行退出。该长周期测试用临时覆盖运行，仓库内保留了短周期回归。

**仍缺的证据**包括干净检出全部提交后的完整回归、正式发行兼容性、最新代码的真实桌面窗口、真实手机、跨机文件和双根模型消融。真实模型评测先按仓库规则设置逐题累计 Token 中断线。不要将离线用例、真实进程、真实窗口和外部账户测试混为同一次验收。
