# Alva 如何选择 Bot 协作方式

2026-12-27

先判断下一步缺什么。缺一份可查的事实，就读原件。缺独立判断，才增加评审。只有能分别验收的工作才值得并行。对每种方案都保留单 Bot 作为比较基线，记录从接收任务到验收通过的总成本。

## 常见协作方式

前两列归纳公开实现。后两列是针对 Alva 的选型建议和待验证风险。调度、交接和验收可以组合，例如按顺序完成构建和测试，随后让两名评审并行读取同一份改动。

| 方式 | 谁把什么交给谁 | 适用例子 | 代价与风险 |
|---|---|---|---|
| 单路由 | [LangChain Router](https://docs.langchain.com/oss/python/langchain/multi-agent/router) 先分类，再把请求交给选中的一个专长 Bot | 账单咨询、查项目文档 | 已知目的地时直接派发，省掉一次模型分类。误分会引入返工 |
| 动态分工 | [Claude Research](https://www.anthropic.com/research/multi-agent-research-system) 由主 Bot 决定子问题，分发目标、范围和输出要求，再汇总结果 | 故障范围未知，需按第一轮线索继续追查 | 主 Bot 要承担规划与汇总。职责重叠会重复调查 |
| 并行汇总 | [LangChain 并行路由](https://docs.langchain.com/oss/python/langchain/multi-agent/router) 将子问题发往多个来源，再合并结果 | 分查发布日志、依赖变更与用户反馈 | 可以缩短等待时间。并发请求各自占用上下文，峰值内存可能增加 |
| 转交控制权 | [OpenAI Agents SDK](https://openai.github.io/openai-agents-python/handoffs/) 让接手者继续对话，默认可见既往历史，可显式过滤 | 从故障分诊转入具体模块排查 | 转交本身不会缩短历史。过滤时要保留用户约束和待确认事项 |
| 群聊讨论 | [Microsoft Agent Framework](https://learn.microsoft.com/en-us/agent-framework/workflows/orchestrations/group-chat) 由协调者选择发言人，参与者共享讨论历史 | 需要相互追问的方案取舍 | 每次重读都会增加输入。应限制发言轮数，意见趋同也可能来自相互影响 |
| 固定流水线 | [Anthropic 工作流](https://www.anthropic.com/research/building-effective-agents) 逐步传递结果，中间可插入程序检查 | 构建、测试、核对上架材料 | 多步串行会拉长耗时。能由程序判定的步骤直接执行检查 |
| 生成与评审 | [Anthropic 评审反馈循环](https://www.anthropic.com/research/building-effective-agents) 将候选结果交给另一轮模型评估，按反馈修订 | 对照需求复核改动和测试证据 | 独立会话可以隔离作者的解释，同类模型仍可能漏掉相同问题。限制返工轮次，缺证据时暂停 |
| 共享工件与事件 | [Google ADK](https://adk.dev/artifacts/) 管理具名、带版本的工件。[A2A](https://a2a-protocol.org/latest/specification/) 定义任务状态及工件更新事件。[Claude Research](https://www.anthropic.com/research/multi-agent-research-system) 的子任务可直接保存结果并回传引用 | 多个步骤复用同一份大报告、差异或日志 | 接收者要能按权限读取指定版本。处理分块和重复通知时，须避免提前执行、重复执行 |

## 哪些量容易混淆

- **累计输入**取决于每次读多少。假设发言共 `n` 次，每次新增 `b` 字节，每次重新发送全部先前发言，仅历史就累计 `b × n × (n − 1) / 2` 字节。若每次只发至多 `k` 字节的交接内容，这一项至多 `n × k`。两式都未计入固定提示词、额外检索、失败重试与输出。若接手者最终都读了完整原件，引用的优势可能消失。
- **本机内存**要单独测。串行重读历史可能让累计输入很大，同时只保留一份请求。并行任务即使每份输入都短，也可能同时保留多个请求、工具结果和子进程。判断峰值需固定并发和负载，区分 Go 累计分配量、存活堆与进程驻留内存。
- **前缀缓存**要看模型实际返回的用量。以 [OpenAI 提示词缓存](https://developers.openai.com/api/docs/guides/prompt-caching) 为例，只有匹配且仍可用的前缀才可能复用。固定职责和工具定义放在前面，动态任务放在后面，有利于复用。没有真实用量记录时，无法从字节降幅推断 Token 成本或缓存命中率。

## Alva 的选择

把一项任务拆成几步前，先写清楚每一步的输入、验收依据和能产生的副作用。程序可以直接判断的条件交给程序，例如核对构建版本和测试退出码。只有需要不同工具、独立判断或处理互不依赖的材料时，才值得增加一次模型调用。把下一步需要的证据交给对应成员，避免让每个成员重复阅读整个讨论。

Alva 已有两条可组合的路径。

- **临时分工**沿用 [Team](../../apps/hub/product/team_tool.go) 的任务、批量进度摘要、按需读取和[有次数上限的唤醒](../../apps/hub/product/delegation_supervisor.go)。需要并行查不同模块时使用。最终核对具体任务及版本，不能用某个成员最近一次完成代替本次交付证据。
- **固定成员协作**沿用[群轮次](../../apps/hub/product/companions_rounds.go)。用户选定全员或点名，系统按已保存的发言顺序串行执行。新群默认由首位成员在本轮回复中[选择交接方式](../../apps/hub/product/companions_auto.go)，也可手动固定一种[消息交接策略](../../apps/hub/product/companions_handoffs.go)。已有群设置保持不变。选项、顺序、预算和 UI 入口见[使用说明](../USAGE.md#项目群如何交接)。

两种任务可用同一套判断方法。做代码变更时，一位作者负责写入，测试由程序执行。评审者需要固定版本的变更和测试记录。需要严格独立时另开只读会话，确认可读范围，避免把原作者解释带给评审者。做上架检查时，先固定构建编号，再汇集打包、隐私和签名检查各自的阻塞项及证据。版本不一致、回执缺失或长文存在省略时保留待核实状态。最终发布仍需实际授权。

**本轮交付的范围**是群内信息传递。分别作答省去本次主动附加的群消息，仍沿用成员已有会话、共享知识及工作区。共享摘要使用已经发布的群消息为来源，标出来源 ID 与原文、作者摘要或节选类型。原件保留在群记录。摘要不授予读取权限，也不能替代独立评审。跨会话读取原件、独立的流水线调度、自动返工和发布审批均不在本次新增项内。

## 本地测量

下表记录最初四种手动方式的测量。另有[自动选择的离线回归](../../apps/hub/product/companions_auto_test.go)，使用预设模型回复核对六条路径的消息可见性、调用次数、手动覆盖和中断恢复。它不衡量真实模型的选型准确率。

自动选择的指令为 675 字节，只附给多人轮次的第一位实际发言者。运行[原生会话集成测试](../../apps/hub/bootstrap/companion_auto_test.go)时，本机模拟服务先返回建群工具调用，批准后再返回建群结果。另行启动两人轮次后，服务收到两次请求，首位输出候选方案并选定评审，第二位收到去掉控制行的候选方案。选择方式没有增加一次模型请求。

2026-12-27，macOS arm64，Go 1.27.3。使用[可复现的四人夹具](../../apps/hub/product/companions_context_bench_test.go)和临时 SQLite。前三人依次给出实现、测试、复核结果。测量第四人开始前构造群上下文的成本，包括为此读取 SQLite 的开销。未计入写入、成员个人会话、固定角色、模型系统消息、工具、生成和后续追问。此处的成功条件是能在输入中找到指定文本，无法说明模型是否理解、核实或执行。

**四人汇总，有明确交接行。** 先保存七轮历史。本轮每份正文 4 KiB，首、中、尾分别放证据、阻塞项、风险，末尾另加一行重复这三项。各方式共用相同原始内容。每个模式在独立数据库中运行。Token 按 `tiktoken 0.12.0` 的 `o200k_base` 编码对整段群上下文分词一次，随机来源 ID 可造成小幅波动。Go 分配量取三次基准中位数，包含已回收的分配。峰值 RSS 是独立测试进程运行 500 次组装的三次中位数，包含启动及数据库准备，不代表完整 Alva 客户端内存。

| 方式 | 群上下文字节 | 离线 Token | 单次 Go 分配字节 | 峰值 RSS | 收到的本轮阻塞项 |
|---|---:|---:|---:|---:|---:|
| 群聊 | 21,806 | 5,412 | 576,745 | 32.61 MiB | 3/3 |
| 单步接力 | 549 | 181 | 20,746 | 30.73 MiB | 1/3 |
| 共享摘要 | 849 | 306 | 53,367 | 31.02 MiB | 3/3 |
| 分别作答 | 308 | 88 | 1,458 | 29.47 MiB | 0/3 |

要求一位成员汇总所有三份结果时，本例只有群聊和共享摘要符合信息需求。后者少传约 94% 的群上下文 Token，单次 Go 分配少约 91%，峰值 RSS 差约 1.6 MiB。单步接力适合下一步只依赖上一人的任务。分别作答根本不用读取同伴的群消息，适合各人先给独立意见，由用户对照。两者不宜直接用来汇总三份证据。

### 输入变化对证据保留的影响

| 输入变化 | 群聊 Token | 共享摘要 Token | 群聊收到的阻塞项 | 共享摘要收到的阻塞项 |
|---|---:|---:|---:|---:|
| 无历史，每人 256 字节 | 365 | 489 | 3/3 | 3/3 |
| 七轮历史，本轮每人 4 KiB，无交接行 | 5,346 | 3,255 | 3/3 | 3/3 |
| 七轮历史，本轮每人 28 KiB，无交接行 | 5,346 | 3,261 | 0/3 | 0/3 |

短消息中，标记和来源 ID 有额外开销。第一版摘要实验固定截到每人 1 KiB，第二行场景的三个中段阻塞项全部漏掉。当前版本优先采用明确的短交接行，缺少合适摘要时在总计 16 KiB、每人最多 4 KiB 的范围内尽量保留全文。第三行仍是明确的反例。原有群聊从最近 32 条中挑选总计 24 KiB 内的完整消息，三条 28 KiB 的回复全部落选，可能留下更早轮次的消息。共享摘要能保住三条的首尾，不能恢复未被作者提炼的中段信息。涉及放行决策时务必查原件。

### 复现

在仓库根目录执行下列命令。常规测试无需联网或分词包。仅复算 Token 时需要上述分词包及相应的词表。环境变量只让测试打印合成数据。

```sh
go test -mod=readonly -count=1 -run '^(TestBotContextInputs|TestCompanionHandoff.*|TestCompanionContextModeSurvivesRestart)$' -v ./apps/hub/product ./apps/hub/sqlite
go test -mod=readonly -run '^$' -bench '^BenchmarkBotContext$' -benchmem -benchtime=200ms -count=3 ./apps/hub/product
ALVA_BOT_CONTEXT_DUMP=1 go test -mod=readonly -count=1 -run '^TestBotContextInputs$' -v ./apps/hub/product | python3 -c '
import json, sys, tiktoken
enc = tiktoken.get_encoding("o200k_base")
for line in sys.stdin:
    if "BOT_CONTEXT " in line:
        sample, mode, raw = line.split("BOT_CONTEXT ")[1].split(" ", 2)
        print(sample, mode, len(enc.encode(json.loads(raw))))
'
```

在 macOS 上单独量测试进程峰值，取同模式三次 `maximum resident set size` 中位数，字节除以 1,048,576 得到 MiB。

```sh
bench_dir="$(mktemp -d)"
go test -mod=readonly -c -o "$bench_dir/product.test" ./apps/hub/product
for mode in history relay board independent
do
  for trial in 1 2 3
  do
    /usr/bin/time -l "$bench_dir/product.test" -test.run='^$' \
      -test.bench="^BenchmarkBotContext$/^labeled$/^${mode}$" -test.benchtime=500x -test.benchmem
  done
done
```

若要比较自动选择和手动指定方式的效果，应再对同一模型和工具权限下完成整题的试次独立判卷，分别记录漏项、误放行、累计输入与输出、缓存命中、额外回读、耗时和峰值内存。真实模型对照须先记录每题中断线并遵守[仓库评测规则](../../AGENTS.md#开发验收与发布)。本轮没有调用真实模型。
