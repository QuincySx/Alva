# L6 · Shared developer options
> CLI与Hub共同消费的开发者接入测试、独立模型评估及执行owner。

## 地位
产品外围能力，不是SDK、Agent runtime或第九个命令程序；不依赖Hub、EngineRuntime、MyGo或具体存储。

## 逻辑
test使用真实interaction声明检查单响应工具选择/参数，不输出模型质量分。
eval使用独立版本化任务集、exact_text/exact_json和1..100权重；默认五个可审阅基础任务，可显式替换。
二者复用注入模型的integration/llm/eval执行/预算，不共用用例或成功含义。eval按重复trial出加权分、全部trial通过的任务数、延迟和实际usage；数据集含评分/权重的SHA与请求SHA共同归因。
RunCLI由alva developer test/eval调用，默认冷计划，--run才执行；测试失败exit1，评估低分正常出报告，执行故障/中断仍失败。
Service绑定程序提供的明确模型route及可选目标源，Plan/Targets/Snapshot冷读；Start原子准入后立即返回，由唯一异步job在首请求前冻结全部选中配方，跨窗口共享观察/Stop。目标编辑/禁用不改变已冻结job；解析失败给failed/canceled快照，解析阶段也由同一owner取消/join。
各模式共享逐轮步骤记录。Plan 列出每个检查，运行中发布当前请求或工具执行，结果记录可观察调用名称、失败阶段、后续跳过与未运行的用例。未知工具名归为 unknown；不记录原始输入、输出和工具参数。
tools 复用同一 job owner 和单响应测量，每试次只执行内置数据集规定的真实文件/引用工具，逐步把实际回执给模型。每个用例在新建的临时工作区运行，同题也有无工具对照。冷计划预留所有后续请求，报告分别给出工具机会、选择、参数、执行和任务结果。
agent 在单独的临时工作区运行 SDK 多轮 Agent。T06 只给出发布报告任务和可用工具，实际步骤取自运行回执，独立评分器核对文件。CLI 和桌面使用相同的模型路线、调用预算和验收项。
T06 可显式启用审计，保存任务与环境条件、操作人预置和运行中追加的指导、对应的请求、写入记录与有界发布报告原件。审计报告可保存到明确选择的本地文件，离线打开和比较。
独立 HTML [评测工作台](workbench/AGENTS.md) 可离线双列审阅 T06 审计与 kitty 本地试次。T06 支持从桌面显式导出当前审计视图，kitty 判卷来自随试次 JSON 导入的本机记录。

## 约束
配置32KiB、数据集64KiB/最多64任务、prompt/期望各8KiB；8 routes/8名称、每例20trial、总调用默认32/最多256；默认输出2048/最多16384token、30秒/最多2分钟。
秘密仅显式CLI stdin映射或程序Provider配置，不发现环境/账户。普通报告只含脱敏记录。审计明确披露本题的任务、合成输入、人工指导和交付物，Provider URL、凭据、原始模型回复、工具参数和思考均不进入记录。
工具名称使用ASCII字母/下划线开头、后续字母/数字/下划线/连字符的64字节子集，get_weather保留；CLI/UI共用校验。
先验证完整矩阵/全部route与凭据再调用，无retry/fallback。修改UI预览内容须重新预览；打开界面不调用模型。
API错误不混入质量分母，未执行无分，报告必须同时显示执行覆盖/错误；小型单响应任务分不证明多轮Agent、权限、Other回填、视觉或持久恢复能力。
Service取消/Close等待实际HTTP退出；超时仍保留owner可再Close，不用未退出goroutine假装硬超时。最新报告仅进程内保留，存储政策由产品另行选择。

## 业务域清单
| 文件 | 职责 |
|---|---|
| cli.go | 产品CLI前端、严格配置/凭据、完整调用预算及分开的报告/exit语义 |
| contracts.go | 五类真实问答工具契约检查与单名称变体，无工具执行 |
| dataset.go | 独立Task/Dataset、任务grader、评分与覆盖/版本指纹 |
| tool_evaluation.go / tool_evaluation_test.go | 内置 workspace-tools v1、真实文件/引用工具、参数白名单和隔离临时区、无工具对照、后续请求预算与逐工具报告 |
| agent_fixture.go / agent_fixture_test.go | T06 合成发布材料、任务要求、独立的最终文件验收与反例 |
| agent_run.go / agent_run_test.go | 临时工作区内的真实多轮 Agent、受限文件工具与模型预算、执行步骤和取消回归 |
| agent_evaluation.go | T06 计划与调用预算、每轮实测步骤、模型用量汇总和最终判定，CLI 和桌面共享 |
| agent_audit.go / agent_audit_test.go | T06 可比实验条件、当前试次指导的投递与状态、工作区报告的有界采集及回归 |
| audit_file.go / audit_file_test.go | 显式本地审计文件的保存、校验与离线对照 |
| [workbench/](workbench/AGENTS.md) | T06、kitty 离线双记录审阅与当前 T06 审计的显式 HTML 导出 |
| trials.go | 从已验证计划编译逐轮检查，观察单响应评分和工具执行，将安全的步骤结果供 CLI 与 Hub 使用 |
| service.go | UI无关共享job owner、静态route/可选动态目标源、全矩阵冻结、冷计划、进度/结果观察与解析/HTTP真实Stop/Close |
| dynamic_test.go | 动态目标冷预览、后续配方解析/构造失败零HTTP，解析中Stop/Close超时保留实际owner |
| cli_test.go | 四协议实际HTTP、工具名称矩阵、行为/接入故障、预算/隐私/取消回归 |
| service_test.go | 冷UI服务、测试无质量分/评估独立任务、加权重复评分/失败语义、深拷贝与实际HTTP取消join |
