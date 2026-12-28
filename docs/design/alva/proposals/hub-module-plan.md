# Hub 第二阶段实施计划 · 可选模块与后台工作

2026-12-28 · **已完成交付（提交 `448f9e12`..`2761edf9`，基于 `4318341a`）**。产品方向见[宿主与扩展边界](hub-host.md)，现行约束见[仓库架构](../../../ARCHITECTURE.md)和 [ADR 0015](../../../adr/0015-plugin-lifecycle-and-html-preview.md)。

> **第二阶段收口状态**：任务 0–6 已全部落地并完成单元、桌面 6 分片、`-race`、`go vet` 与真实 `hc` 托管进程验收（详见 [HANDOFF.md](../../../HANDOFF.md)）。后续演进按顺序进入：① 正式发布阻断项（[JOURNEYS.md](../../../acceptance/JOURNEYS.md) `desktopapi` 新旧双端兼容）；② 底座第三阶段（拆出 `assembly.go` 剩余内置模块与能力发现）；③ 底座之上的 A/B 可切换形态（统一待办投影、GitHub PR 决策台与多选提案 Offers）。

## 接手后先看这里

**目标**是让同一个 Hub 可以只运行 Session，也可以按需加上定时任务、Bot 或文件改动保存点。新增一种后台能力时，开发者只在模块内定义依赖、启动、关闭和留驻条件，再在装配处接入一次。桌面、Server、通信循环都不需要认识它的名字。

**与 A/B 形态自由切换的关系**：本阶段的正交模块化是后续在参考 A（`huacnlee/noop` @ `38af7cd09f01ca81c68bf5b4427adee9e214f06d`，独立 PR 工作台 + 多角色 Bot 团队）与参考 B（`LVtomatoJ/noob` @ `1779b4fdf3cd647477df9b80b813073e112aba65`，单 Agent + Today 统一收件箱）之间自由切换的前置地基（详见[宿主与扩展边界 · 场景 D](hub-host.md#场景-d--在形态-a-与形态-b-之间自由切换参考对比基线)）。因此本阶段明确要求：
- **单 Agent 定时（形态 B）与 Bot 协作（形态 A）彻底解耦**：关闭 Bot 仅保留普通自动化、或两者自由开关组合，均不丢数据、不触发另一模块的存储查询。
- **模块契约同时兼容“有后台留驻模块”与“无后台循环模块”**：普通自动化与 Bot 定时属于前者；保存点与未来按需拉取的 GitHub PR 决策台属于后者（关闭桌面时不留驻 Hub）。
- **新增模块不扩张通用 RPC 与必选存储大接口**：后续接入统一待办投影或 GitHub PR 模块时，只增加专属窄端口和模块装配项，不污染最小核心。

**第一份可交付成果**是运行一个没有 Bot、没有 GUI、能按时完成一次 Session 任务的 Hub。第二份是暂停记录保存点后仍能正常读写文件、查看旧记录，并在版本校验通过后撤销改动。最后用一个只存在于测试里的模块，证明接入新能力不必再改所有入口。

| 建议负责人 | 任务 | 开始条件 | 交付范围 |
| --- | --- | --- | --- |
| 集成人 | 0 → 1 → 3 → 6 | 先核对基线 | 独占公共装配、入口切换、合并和最终验收 |
| 自动化开发者 | 2 | 0 后可先写用例，1 后接接口 | 普通自动化、独立存储端口和留驻查询 |
| 保存点开发者 | 4 | 0 后即可开始 | 保存点工厂、记录策略、关闭顺序 |
| Bot 开发者 | 5 | 1 完成，核对已提交的 Bot 端口 | Bot、Team、群、触发器的接入与回归 |

单人按 0 → 1 → 2 → 3 → 4 → 5 → 6 做。多人时，2、4、5 各自在专属文件里提供构造入口与测试。由集成人合入公共文件，避免多人同时改 `assembly.go`、`features.go`、`product/service.go` 和三个启动入口。Bot 触发器已经随基线交付，任务 5 负责接入统一生命周期。

## 0 · 建立可复现基线

- 记录分支、`git rev-parse HEAD` 和 `git status --short`。执行 `git merge-base --is-ancestor 4b48a85b HEAD` 确认具备[交接清单](../../../HANDOFF.md)中的功能基线。第二阶段另有并行工作，先核对集成人已接手哪些任务。
- 普通自动化与 Bot 触发器已共存，参见 [bootstrap](../../../../apps/hub/bootstrap/background_work.go)、[SQLite](../../../../apps/hub/sqlite/background_work.go) 和桌面、Server 启动路径。保留既有行为，先补测试再拆分。不要只摘取 SQL 查询或直接提交整个工作区。
- 先跑文末的定向回归，记录已有失败。全程使用隔离数据目录和本地 Demo，禁止复制正式数据库、凭据或会话。每个任务单独提交，交付时写明依赖的提交号。

## 1 · 集成人先确定模块如何装配和退出

现有 [FeatureSet](../../../../apps/hub/bootstrap/features.go) 可以选择配置。[ProductStorage](../../../../apps/hub/bootstrap/storage.go) 仍要求实现多种可选端口，[HubService 构造函数](../../../../apps/hub/product/service.go) 还会根据存储实现了哪些接口自动创建协调器。保留完整配置的便利，消除「底层恰好支持就自动启用」这一行为。

建议先在 `apps/hub/bootstrap` 内用 Go 的显式构造和类型化依赖完成。先把下面的行为用测试固定，再确定内部命名。

| 阶段 | 责任与约束 |
| --- | --- |
| 选择 | 从现有配置得到本次启用的模块。缺少必需依赖时在启动前报告模块名和缺项。禁用项不构造、不启动、不查询后台工作 |
| 构造 | 按依赖顺序传入窄接口。构造成功或部分取得资源后立即登记归属。普通 `Open` 不得启动定时执行 |
| 启动 | 由持有 Application 的进程显式启动。重复请求、并发请求、桌面重连都只能有一套调度器。中途失败时停止已启动项，未完成清理的资源仍归原持有者 |
| 留驻 | 只有需要后台工作的模块提供只读查询，返回有工作、无工作或查询错误。任一有工作就留驻，无法确定时保留并重试。查询不触发执行、不消费任务、不创建目录 |
| 关闭 | 先阻止新增工作。彼此独立的模块可并发收尾，依赖方先于被依赖方释放。超时后保留资源并允许再试。所有使用者实际结束后才能关闭存储 |

沿用 [Application.Close](../../../../apps/hub/bootstrap/assembly.go) 的分阶段收尾。无后台循环的模块无需实现启动和留驻。禁止用一个通用注册表传递所有依赖，禁止把整个 Application、数据库连接或 GUI 对象交给每个模块。

**完成标准**：用两个测试模块验证第二个启动失败能收回第一个，单个关闭超时不会阻止其他模块收到取消，重试不会重复释放。未挂载的模块即使底层存储支持也不会被调用。

## 2 · 自动化开发者先拆普通 Session 定时任务

入口在 [automation.go](../../../../apps/hub/product/automation.go)、[存储写入](../../../../apps/hub/sqlite/automation.go)、[留驻查询](../../../../apps/hub/sqlite/background_work.go)。

1. 让普通自动化可以脱离 Bot 单独装配。建议为现有配置增加显式覆盖，未指定时保持现有默认行为，避免改变已有 `FeatureSet{Bot: true}` 和最小配置的含义。
2. 把普通调度器需要的执行、存储和授权能力显式传入。保留授权指纹、模型路由、并发准入和繁忙跳过语义。最小配置应能用不实现自动化存储的测试替身启动。检查工厂返回类型，不能只隐藏已构造对象的指针。
3. 普通自动化只查自己的计划，按索引判断是否有启用项。将 Bot 定时查询留给任务 5。两个来源都由同一处合并。暂停、禁用或缺少授权时不能靠留驻查询激活任务。

**完成标准**：无 Bot、无 GUI 的宿主运行一次到期任务，同一批次并发触发只产生一次执行。开启 Bot、关闭普通自动化也能聊天。关闭两者后，库中残留的启用记录不会留住宿主。重新启用后原记录仍在。

## 3 · 集成人统一进程入口

把逐项调用调度器的逻辑收回装配处。应用入口只选择是否启动后台工作。对照下表逐个迁移。

| 调用路径 | 预期 |
| --- | --- |
| [托管桌面 Hub](../../../../cmd/alva-hub-desktop/host_desktop.go) | 创建宿主时启动一次。桌面连接、重连、窗口增减均不再启动 |
| [进程内桌面入口](../../../../cmd/alva-hub-desktop/main.go) 与 [GUI](../../../../apps/hub/desktop/app_desktop.go) | 持有 Application 的入口决定是否启动。移除 GUI 对具体调度器的调用，核对 Smoke 和直接运行入口 |
| [Hub Server](../../../../cmd/alva-hub-server/main.go) | 显式启动已选后台模块，随 Server 停止。启动失败不得对外宣告就绪 |
| [Hub CLI](../../../../cmd/alva-hub/main.go) | 普通查询、历史读取和一次性执行不启动常驻调度器 |

[桌面连接](../../../../apps/hub/desktopapi/host.go)继续负责连接、断开、正在执行的轮次和重连保护。保留有效分享、终端恢复设置、30 秒离线复查、查询出错后重试及显式重启保护。模块查询总预算沿用现有 2 秒，不能按模块累加。持有连接锁时不得查询存储。

**完成标准**：上述入口不再分别点名启动 Automations 或 BotTriggers。后台启动能力不会出现在桌面 RPC 中。关闭桌面后仍有工作就继续，最后一项解除且没有其他留驻条件时，下一次复查退出。复查中重连不会被旧结果关闭。

## 4 · 保存点开发者验证无后台循环的模块

参照 [工作区开关](../../../../apps/hub/bootstrap/workspace_features.go)、[记录接口](../../../../apps/hub/turn_changes.go)、[保存点实现](../../../../apps/hub/product/turn_changes.go) 和 [快照存储](../../../../apps/hub/worktree/turn_snapshots.go)。

- 将构造、快照依赖和记录开关集中到保存点模块。Runtime 沿用现有同步记录接口，取得工作区占用权后开始，在释放前结束。关闭时先等 Runtime 收尾，再释放记录器。
- 区分「未装配」与「暂停记录」。未装配时不建快照目录。暂停时保留旧记录的查看和受检撤销，允许按现有设置恢复。保留启动参数优先级、跳过原因和冲突保护。
- 模块不得要求 Git 必须启用，不注册后台定时任务，不扩大文件权限，不更改已有快照格式和回收策略。

**完成标准**：对同一隔离项目依次验证未装配、开启记录、暂停记录、重开、查看旧记录、撤销、外部改动导致拒绝撤销。关闭保存点不影响普通写文件，也不会删除历史。

## 5 · Bot 开发者接入第二个后台来源

先核对 `apps/hub/product/bot_trigger_runner.go`、`apps/hub/bot_triggers.go`、`apps/hub/sqlite/bot_triggers.go` 和对应测试是否都已交付。已有 Bot、群、Team 与委派保持当前产品行为，不在这次重写协作策略。

- 明确 Bot 触发器依赖的目标、授权、认领与调度端口。目标能力缺失时拒绝该配置。仅启用普通自动化时不能读取 Bot 表。
- 只对已启用且有有效下次运行时间的定时触发器报告留驻。Webhook 沿用已有监听入口，单凭一条 Webhook 配置不启动常驻桌面 Hub。
- 保留并发认领、权限变化、繁忙跳过、取消与真实收尾。停用某个模块不得关掉另一模块的调度器，也不得改变其他项目的数据范围。

**完成标准**：仅 Bot 定时、仅普通定时、两者同时启用、两者均关闭四种组合都通过。分别暂停两类任务，最后一项解除后才能退出。重连不重复分派。

## 6 · 集成验收与交付

| 必验场景 | 可观察结果 |
| --- | --- |
| 最小配置 | 可创建 Session、完成一轮、重开后读取历史。无可选模块专属目录、调度循环或多余工具 |
| 完整默认配置 | 既有入口和开关行为不变。授权失败、重复执行、存储关闭过早均阻断合并 |
| 测试用扩展 | 在装配处加入一个只需要后台留驻的测试模块。无需改桌面、Server、协议或 Runtime 即可留驻、释放和收尾 |
| 故障与重连 | 覆盖启动中断、后台查询超时、断线、复查中重连、关闭超时再试。保留原会话与执行身份，无副作用重放 |

定向检查按任务选择，集成前统一运行。另补每项新增用例，不以已有用例全绿代替新增场景。

```sh
tools/qa/check.sh test ./apps/hub/bootstrap ./apps/hub/product ./apps/hub/sqlite ./apps/hub/desktopapi ./cmd/alva-hub ./cmd/alva-hub-server ./cmd/alva-hub-desktop ./tests/architecture
tools/qa/check.sh test ./apps/hub/desktop
tools/qa/check.sh race ./apps/hub/bootstrap ./apps/hub/product ./apps/hub/sqlite ./apps/hub/desktopapi ./cmd/alva-hub-desktop
go vet -mod=readonly -tags desktop ./apps/hub/... ./cmd/alva-hub ./cmd/alva-hub-desktop ./cmd/alva-hub-server
```

在具备私有 `hc` 的 macOS 上，另用本次构建的桌面可执行文件验证真实进程。使用隔离目录，测试后删除本次临时产物。

```sh
(
  set -e
  mkdir -p build/qa
  bin="$(mktemp "$PWD/build/qa/hub-check-XXXXXX")"
  trap 'unlink "$bin"' EXIT
  go build -mod=readonly -tags desktop -o "$bin" ./cmd/alva-hub-desktop
  ALVA_HOST_BINARY="$bin" go test -mod=readonly -tags desktop -count=1 -v -run '^(TestHostedHubReal|TestHostedHubAfterTempCleanupReal)$' ./cmd/alva-hub-desktop
)
```

每份交付写明提交号、启用组合、测试命令和结果、未验项、回退方式。按模块回退提交，保留用户业务数据和历史记录。真实进程、真实窗口与真实模型单独报告，跳过的用例不能算通过。

**本期范围**限于内置模块的装配与生命周期。保留 Session、现有 SDK、文件工具参数、桌面通信格式和产品插件包权限。第三方包加载任意 Go 代码、重做设置页、跨端授权、远端文件适配、双根工具消融、保存点自动删除和新协作策略均另立任务。协议兼容性继续按[正式发布检查](../../../acceptance/JOURNEYS.md)处理。
