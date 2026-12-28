# Alva 项目交接 · 2026-12-28

**接手请从 `feat/m1-message-stream` 分支开始，确认包含 `4b48a85b`。** 原交接稿中的 345 个待提交路径已分 17 批提交，包含 276 个修改、66 个新增和 3 个删除。Bot 触发器、群协作和桌面接线都已进入这个基线，不需要另找补丁。[第二阶段计划](design/alva/proposals/hub-module-plan.md)仍按独立任务交付。

## 1. 交接现场

| 对象 | 核对结果 | 接手时注意 |
| --- | --- | --- |
| 交付基线 | `2fa38156` 是整理前的交接稿，`4b48a85b` 是整理后的功能基线 | 本文与实施计划的状态更新在其后。代码变更见下方第 4 节 |
| 并行工作 | 整理期间本机另有第二阶段模块与方案在编辑 | 该工作未计入上述 345 个路径。开始任务 1 前先向集成人核对最新进度 |
| 本机 Alva Debug | `~/Applications/Alva Debug.app`，构建基线 `f116478f` | 早于本轮 Hub 解耦，未重装 |
| 本机 Alva 正式版 | `~/Applications/Alva.app`，版本 `2026.12.27`，构建基线 `a9757d34` | 两个二进制的 Go 构建信息均为 `vcs.modified=true`，仅凭哈希无法复原安装包 |

在项目根目录执行以下只读检查。第三条命令返回 0 表示当前分支已包含这批交付。

```sh
git status --short --branch --untracked-files=all
git log -8 --oneline
git merge-base --is-ancestor 4b48a85b HEAD
git diff --shortstat 2fa38156 4b48a85b
```

在原机器继续工作时，保留其他人的未提交文件和已有的 `autostash`。无需复制整个仓库、正式数据或编译缓存到 TMP。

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
| `5c451a45`、`15b61cc8`、`ccf3fe58` | 宿主设计、发布阻断项、下一阶段实施计划 | 计划中的统一装配与模块拆分已在第二阶段完成（见下行） |
| `448f9e12`..`2761edf9` | **第二阶段完成**：显式模块生命周期（`modules.go`）、`CoreProductStorage`、普通自动化脱离 Bot、`StartBackground` 入口统一、无 Git 保存点模块、Bot 触发器独立留驻、调度器窄依赖构造、Server 启动失败不宣告就绪与 A/B 切换基线 | 第二阶段任务 0–6 闭环 |
| `75e20597`..`75fcf3ec` | **协议兼容闸门 + 第三阶段底座收口**：`desktopapi.ProtocolRevision` 升至 `-2` 并锁定握手/全量线格式指纹 + 新旧双端互连测试；`Search`/`Plugins`/`Remote`/`Developer`/`Gateway`/`GitWorktrees` 全部迁入显式模块生命周期；核心只读「待办 / 需要你（`AttentionService`）」聚合投影与可选贡献槽位（`WithAttentionSources`） | 正式发版前仍须用新旧两版实际 `.app` 二进制在真实窗口完成一次互连复核；后续可在此底座上直接接入桌面侧栏待办 UI、GitHub PR 可选模块与远端资源提供方 |

## 4. 分批提交索引

以下按功能列出相关提交。跨层功能需要一起检查实现、接线与测试。路径相对仓库根目录。

| 工作组 | 建议一起核对的文件与风险 |
| --- | --- |
| Bot、Team 与群协作 | `2c204327` 任务依赖和信箱，`382cb04f` 自动协作、经验范围、触发器与后台留驻，`9546d4eb` 桌面入口，`4b48a85b` [使用说明](USAGE.md)。目录包含 [Bot 触发器类型](../apps/hub/bot_triggers.go)、[调度](../apps/hub/product/bot_trigger_runner.go)和[建表](../apps/hub/sqlite/bot_triggers.go)。旧六模式测量不足以证明全部候选模式的质量 |
| 共享组件与桌面 | `a7bc909c` 组件与设计变量，`01fe0a5c` Hub 控件，`db0064e9` 审批与开发者界面，`c9d7bf89` [界面清单](design/alva/desktop-surface-inventory.md)与离线审查工具 |
| 模型与连接 | `d776b54a` Codex 订阅模型发现，`e786f444` 模型选择、连接表单与设置搜索。真实账户验收另列 |
| 资源面板 | `68dcee92` SmallPen 组件预览，`5fe0c927` 浏览器元素检查与阅读，`9c979fe2` 两者的桌面交互 |
| 会话、轨迹与项目 | `0fa3b4c2` 私有目录过滤，`de963c64` 外部执行器轨迹，`c307fbc9` 消息跳转、时间线与项目导航 |
| 终端 | `4c128e9c` 统一使用 herdr-core，覆盖桌面、TUI 和 Relay。移除了 `integration/protocol/herdr/` 下的 `classic.go`、`classic_test.go`、`repaint.go` |

**正式 Release 阻断项**：`desktopapi.ProtocolRevision` 已由 `-1` 升至 `-2`（`75e20597`），握手包与 `a9757d34` 逐字节兼容，并已通过自动化 Schema 指纹锁定与新旧双端互连集成测试；正式版发布前仍须完成[新旧两版实际 `.app` 真实窗口互连复核](acceptance/JOURNEYS.md)。不要拿混合版本连接正式数据验证。

## 5. 第一轮接手操作与验收

1. 先核对第 1 节并归档本次交付的提交列表。确认当前任务依赖的提交已合入。集成人负责公共装配文件，其他人按[任务 0–6](design/alva/proposals/hub-module-plan.md)分工。
2. 用隔离临时数据跑下方快速回归，记录原有失败。首个开发目标是**没有 GUI、没有 Bot，仍能完成一次到期的普通 Session 任务**。目前普通自动化仍随 Bot 端口装配，入口分别启动调度器，保存点仍由 bootstrap 直接构造。
3. 合并前验证最小配置、完整配置、启动中断、重复启动、收尾超时与重连。完整命令和真实进程验收见实施计划第 6 节。涉及 GUI 时另验明暗、窄窗和实际点击。安装 Debug 与替换正式版分开安排。

```sh
tools/qa/check.sh test ./extension/files ./harness/coding ./apps/hub/desktop/internal/viewstate ./apps/hub/desktopapi ./cmd/alva-hub-desktop ./tests/architecture
```

**已有验证记录**来自当时的本机工作区。文件工具绑定、双配置布局、桌面六分片、架构检查、相关竞态和 vet 在各自阶段通过。最后一轮在隔离数据上启动了真实 hc 与 Hub，验证了关闭终端保留时分享仍可访问、重连撤销、同一套接字复用及清理 TMP 后重开。另一次临时测试停掉最后一项计划后约 30 秒自行退出。该长周期测试用临时覆盖运行，仓库内保留了短周期回归。

**本次交付复验**从 `4b48a85b` 导出隔离源码，覆盖本批改动涉及的 Hub、Direct、共享 UI、SmallPen、浏览器、终端、Relay、命令入口和架构检查。44 个有测试的包通过，含 Hub 桌面 6 个分片。原工作区对应范围的 `go vet` 也通过。

**第二阶段交付复验（`448f9e12`..`2761edf9`）**：
- `tools/qa/check.sh test ./extension/files ./harness/coding ./apps/hub/desktop/internal/viewstate ./apps/hub/bootstrap ./apps/hub/product ./apps/hub/sqlite ./apps/hub/desktopapi ./cmd/alva-hub ./cmd/alva-hub-server ./cmd/alva-hub-desktop ./tests/architecture` 通过；
- `tools/qa/check.sh test ./apps/hub/desktop`（6 分片）与 `go vet -mod=readonly -tags desktop ./apps/hub/... ./cmd/alva-hub ./cmd/alva-hub-desktop ./cmd/alva-hub-server` 通过；
- `tools/qa/check.sh race ./apps/hub/bootstrap ./apps/hub/product ./apps/hub/sqlite ./apps/hub/desktopapi ./cmd/alva-hub-desktop ./cmd/alva-hub-server` 覆盖全部通过；
- 真实 `hc` 托管进程验证（`TestHostedHubReal`、`TestHostedHubAfterTempCleanupReal`）通过。

**仍缺的证据**包括全仓竞态回归、正式发行兼容性、最新代码的真实桌面窗口、真实手机、跨机文件和双根模型消融。真实模型评测先按仓库规则设置逐题累计 Token 中断线。不要将离线用例、真实进程、真实窗口和外部账户测试混为同一次验收。
