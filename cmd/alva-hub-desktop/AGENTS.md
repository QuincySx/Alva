# L7 · Go native Hub desktop entry
> 独立产品入口，真实装配产品 SQLite 与原生会话 SQLite，再经 Alva EngineRuntime 运行完整 harness。
## 地位
位于 Hub 产品层；不是直接 alva-desktop 的替代桥或历史兼容层。
## 逻辑
外部引擎参数由 cmd/internal/hubcli 注册并校验，初始快照交给 bootstrap。

`--help` 输出启动参数并以状态码 0 退出。

普通CLI显式选择 `--data-dir` 或 `--use-app-data`，两者互斥。默认无内建模型，模型来自已存Connections与已配置外部引擎。`--demo` 仅在smoke构建与包测试可用。`--live` 是可选的额外显式开发route，必须显式 endpoint/model，可从可取消pipe/regular文件stdin提供≤8KiB key。flags之后委托apps/hub/bootstrap.Open唯一配方，入口不复制引擎/插件装配。
可选 --codex-config-dir/--claude-config-dir/--pi-config-dir必须配对应--*-command及外部host批准，指定absolute已存在的完整CLI配置目录；仅CLI读取其内容。已批准Codex app-server按Cindy继承本机环境/HOME、单独设置CODEX_HOME；Claude及显式Codex exec仍保留私有HOME。canonical目录SHA256绑定实际产品账户route，换目录后须明确选择新route；不宣称只复用登录，不编辑CLI配置文件，rules/hooks仍由CLI负责；app-server本次sandbox/approval由下述显式参数决定。
显式--codex-command默认app-server双向stdio；--codex-transport exec明确选择旧打印协议，不按失败回退/重放。app-server默认--codex-sandbox workspace-write与--codex-approval-policy on-request，可明确选read-only、untrusted/never；这些原生策略不冒充Alva Ask/Auto/Full。写根仅saved canonical cwd，关闭network与默认tmp写根；策略flag只接受对应显式Codex/app-server，非法组合在storage I/O前拒绝。不增加登录、凭据读取或账户发现。
Pi默认--pi-transport rpc经原生双向协议与产品审批处理；显式exec保留只读print，非法transport或没有对应command在存储I/O前拒绝；不按失败切换协议。
正常build仅当无参数且实际executable位于*.app/Contents/MacOS时，读取同bundle唯一固定Resources/alva-launch.json；显式终端flags完全替代profile，普通CLI不搜索安装、HOME或旧配置。严格version=1 JSON包含arguments数组和可选external_environment；后者只接受已选择且host-approved引擎的PATH绝对目录列表。profile不可请求stdin秘密，不包含API key；实际CLI配置只交给所选CLI。已存Connections目标由下一Turn按原有产品服务解析为真实Alva route，指向已移除demo route的旧会话要求用户显式重选模型。bundle（*.app/Contents/MacOS无参数启动）可无profile或arguments为空，且无--data-dir时，和生产 `--use-app-data` 共用当前用户 os.UserConfigDir()/Alva（macOS为~/Library/Application Support/Alva，owner-only创建）。该根目录还没有product数据库而早期Go开发版的Alva/go-hub已有时，原地沿用go-hub（不复制、不移动、不转换），根目录一旦有自己的product即以根目录为准。安装 profile 自定义目录时，开发版显式传同一 `--data-dir`。
真实桌面交互和Provider验收沿用正式账号已保存的模型连接、会话及配置。`Alva.app` 与 `Alva Debug.app` 默认顺次打开同一数据目录。数据已有 owner 时，后打开的版本会提示先退出当前实例。清库、造数和失败注入使用独立临时目录。QA smoke默认新建隔离目录，显式 `--data-dir` 必须是新的或已存在的空私有测试目录。Smoke 在打开数据库前拒绝使用已有内容的目录，启动目标仅为本地确定性 fixture，拒绝 `--use-app-data`、`--live`、外部引擎和 Git/保存点旗标，也不读取安装profile。
正常桌面构建开启bootstrap.Config.WorkspaceFeatures：设置「数据与存储 › Git 与改动保存点」里用户确认启用的Git（检测只看路径与`git --version`，从不运行macOS /usr/bin/git占位程序）在下次启动时与--git-executable+--git-host-approved等价，保存点开关与--turn-changes等价且立即生效；旗标优先，此时设置行显示由启动参数配置。双击安装包（无参数）启动因此也能用Git仓库、Worker工作树隔离/采纳与每轮改动撤销。
正常桌面构建开启bootstrap.Config.LocalEngines：设置「模型与连接」里用户确认「使用本机账号」的本机CLI（Codex、Claude Code、Pi；检测只看可执行文件路径与`--version`，保存其运行PATH与CLI自己的配置目录位置）在下次启动时与对应--*-command旗标等价注册，启用当次即实时注册；显式旗标对同一vendor优先。Claude Code的本机账号不是--claude-config-dir：后者设置CLAUDE_CONFIG_DIR会换钥匙串项与全局配置，故保存的选择改以本机HOME、无CLAUDE_CONFIG_DIR运行（仍是stream-json审批通道与--safe-mode）；Pi即--pi-config-dir ~/.pi/agent的同一私有HOME配方。
安装manifest示例（路径由安装者明确填写，不作机器扫描）：
```json
{"version":1,"arguments":["--data-dir","/absolute/private/alva","--codex-command","/absolute/bin/codex","--codex-config-dir","/absolute/codex-config","--pi-command","/absolute/bin/pi","--pi-config-dir","/absolute/pi-agent-config","--pi-transport","rpc","--external-host-approved"],"external_environment":{"pi":{"PATH":"/absolute/node/bin:/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin"}}}
```
可选 --debug-listen 数字loopback与 --startup-secrets-stdin 精确JSON独立token；默认off/只读，controls/execution分别授权。prepare只构造冷owner，进入UI前显式监听；诊断先join再关产品，诊断独立shutdown不Stop Agent。
## 约束
无 WebView/React/npm。窗口关闭后由 owner 先关automation admission，再有界关闭执行/external adapter绑定库及独立存储。外部引擎必须显式 executable+host确认；managed MCP按会话enabled/approved snapshot和同一Guard按需启动，模型只拿引用。项目Skill只从明确启用的saved cwd受管根加载metadata；AEP检查pin与独立host批准下一Turn生效，进程/代码snapshot owned cleanup。四provider走canonical Build，持久route必须匹配实际model/provider/account/billing。--image-capable仅operator明确当前live route支持图片，未知默认拒绝选图；媒体工具/decoder另外独立opt-in，原件不自动投递。已有typed递归Inspector、真实独立Worker FIFO/生命周期及opt-in SDK child、引用Team handoff、paused-first自动化和显式静音派生视频自绘播放与有界PCM音频voice；实机窗口可观察验收尚未通过。
受管工作树额外需--git-executable+--git-host-approved；新Worker首Turn前显式隔离，SHA/path diff与二次确认literal采纳。不执行repo filters、不自动commit/merge/reset，未知不重放/回滚；不是OS原子hash-CAS/敌对sameUID隔离。HTTP已复用同product服务，多轮rebase/原件恢复UI为原Rust尚未实现的后续增强。

程序入口负责选择实际存储组件：direct显式打开后传Config.Storage；Hub明确传LocalStores/LocalMemory/LocalBindings配方。下层消费者只看共享插口，错误不触发默认后端fallback。

## 业务域清单

| 文件 | 职责 |
|---|---|
| --turn-changes | 可选显式普通Turn文件保存点（默认off；设置里的保存点开关等价，旗标给出时保持开启且设置不可改）；只在Send准入后读取工作区；普通文件夹支持有界快照，Git根须既有明确Git批准。失败拒绝启动，后续字节/权限变化拒绝撤销；不启用模型/网络/可选工具 |
| main.go | 可取消的冷启动/显式配置、唯一bootstrap装配与资源关闭；进入窗口前还原启动signal handler；双击安装包（无参数bundle）启动失败时先弹原生中文说明再以原错误退出（exit 1） |
| production_desktop.go | 常规构建显式flags（含--use-app-data）或无参数已安装profile的启动入口与普通窗口runner；showStartupFailure只为一条启动失败说明运行原生应用并弹一个提示后退出，不开窗口、不碰产品数据（smoke构建为空操作，只看stderr） |
| launch_profile_desktop.go / launch_profile_desktop_test.go | 固定bundle Resources严格manifest、明确外部PATH、三engine冷注册与非法来源零存储回归；bundle默认目录与--use-app-data共用0700策略，且有隔离库回归覆盖模型连接、会话与设置复用（显式--data-dir从不改动，严格检查不放宽） |
| startup_failure_desktop.go / startup_failure_desktop_test.go | 以本地存储的独占锁结果提示先退出当前 Alva 实例。数据目录权限过宽时标出目录并给出 chmod 700 修复命令（stderr原因也带上目录）。测试覆盖正式版和 Debug 的共用数据与独占启动、默认目录755→0700、显式755目录拒绝、提示文字及路径转义（G2-15） |
| automation_e2e_desktop.go | 仅desktop&&e2e导入MyGo官方automation插件；只有显式MYGO_AUTOMATION私有Unix socket才监听，普通发布无入口 |
| smoke_desktop.go / smoke_desktop_test.go | 仅desktop&&smoke隔离数据目录、本地demo与own-window readiness诊断；回归覆盖非空目录原样保留、真实数据/模型/本机集成旗标拒绝与空目录启动 |
| demo_fixture_desktop_test.go | 包测试启用demo fixture + 发行默认无demo回归 |
| workspace_features_desktop_test.go | 桌面入口打开Config.WorkspaceFeatures：已保存的Git批准与保存点开关冷启动即建Git owner与记录中的保存点服务且不运行Git；同时给--git-executable/--git-host-approved/--turn-changes时旗标优先、行状态为由启动参数配置 |
| local_engines_desktop_test.go | 桌面入口打开Config.LocalEngines：已保存的「使用本机账号」Codex选择冷注册为唯一codex route且不起CLI；同时给--codex-command时旗标优先、行状态为由启动参数配置；已保存的Claude Code/Pi（假HOME profile为000）冷注册为native HOME profile与Pi配置目录路由，--claude-command时Claude旗标优先且保持私有HOME |
| Startup regressions | `main_test.go` | 实际open pipe无EOF取消/不关闭借用stdin、拒绝超限key且零模型/窗口/Store、启动context结束后真正Send仍可执行；Codex app-server默认/显式exec冷装配与独立native policy映射，不启动用户CLI |

--default-engine codex（或其他已显式配置的外部引擎）仅选择新任务／新Tab初始route，不替代--live的内建Alva provider配置；已存会话和草稿保持原选择。优先级：启动参数 > 设置里的应用默认模型 > 第一个可用模型（连接按保存顺序，其后外部/本机引擎）；--default-engine alva把默认/自动规则限定在Alva路由。安装profile可以明确默认Codex；发行构建没有本地演示目标。
