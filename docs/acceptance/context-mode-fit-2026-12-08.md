---
repo: mksglu/context-mode
generated: 2026-12-08
accessed_at: 2026-12-08T03:12:20Z
type: comparison
source_ref: main
resolved_sha: eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd
alva_head: 5dc71c9a043ca4fd7a8bd22b673ff03d3f14ff92
---

# context-mode 的哪些机制值得在 Alva 测试？

优先试验**读取文件时一次取回明确请求的小段正文**。Alva 已经把大工具结果转成引用，连很小的文件也走引用。再压缩首条回执的收益有限；有机会省下的是模型收到引用后，再发一次请求才能看见内容的开销。其次才是对多个已知引用批量检索。以下是源码对照与待验证假设，本次没有运行上游软件或新增真实模型试验。[Alva 文件工具](../../extension/files/execute.go) · [工具结果投影](../../harness/context.go)

## 上游节省了什么

| 证据 | 计量对象 | 能回答的问题 |
|---|---|---|
| 2026-11-01 上游离线基准 | 固定场景中原始输出至少 10 KB 的 36 行，模型所见回复相对原始输出的字节数中位降幅为 99.4%。报告按每 4 字节折算一个 token，运行的是较早的开发版本及其本地改动。 | 预先知道要找什么时，脚本提取或检索能少交付多少数据。该分母是原始输出，Alva 默认传引用，两者的起点不同。[口径](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/README.md#L398) · [实验版本与方法](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/bench/results/2026-11-01-darwin-arm64.md#L1-L9) |
| 上游 Claude Code / Opus 5.5 配对实验 | 5 道计分题，每题 4 轮。客户端直连通过 20/20，按标价折算约 3.15 美元；v2 插件通过 18/20，约 3.63 美元，合计高 15.5%，20 对中 7 对更便宜。大 JSON 题核对指定记录全部字段，直连 4/4，v2 为 2/4。 | 工具回复变短后，额外工具调用、输出和任务正确率仍会影响整题收益。样本小，部分题只检查完成，费用来自标价折算。独立托管 Gateway 有自己的实验组。 [实验报告](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/bench/evidence/try-it/README.md) · [配对汇总](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/bench/evidence/try-it/ab.json) |

## 从工具调用到可核对的证据

1. **直接返回或索引后取片段。** `ctx_execute` 在没有检索意图、组合输出满足 16 KiB 预算时走直接返回路径；成功的小输出可只返回正文。超额时索引捕获的输出，对超额回执使用 4 KiB 预览预算，按意图选择片段，并提供继续查询的入口。上游测试在省略区放多个标记，验证每个都能再搜到。适合借鉴的是“一次取到够用的证据并保留回读路径”。[实现](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/src/core/tools/execute.ts#L138-L168) · [预算](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/src/core/contracts/constants.ts#L15-L18) · [恢复证据测试](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/tests/prd9-sandbox.test.mjs#L176-L189)
2. **一次请求多个查询。** `ctx_batch` 优先检索本次产生的来源，未命中才搜同会话。每条查询分到一部分总字节预算，重复命中按来源 ID 和片段序号去重。Alva 可单独试验多查询和去重，限定在调用者给出的同会话 URI 上；这样也能判断命中究竟属于哪份材料。上游会自动扩展搜索范围、可运行命令，Alva 目前字面检索只接受一个 URI 和一个关键词。[批量查询实现](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/src/core/tools/batch.ts#L189-L218) · [预算分配](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/src/core/tools/batch.ts#L253-L279) · [Alva 同会话检索工具](../../sdk/agent/context/reference_tools.go)

Alva 的普通工具回执按每个结果的文本总量判断是否超过 4 KiB；`read_file` 自身则保存 UTF-8 原文并直接返回 URI。`context_read` 默认读取 2 KiB，序列化后的读取和搜索结果各自受 4 KiB 上限约束。显式宿主 shell 已按帧脱敏并存引用。12 月 8 日与 Pi 的基准使用文件工具和外部判卷，改善 shell 长日志的假设需要独立任务才能检验。上游固定版本采用 ELv2，这里的试验只需要用 Alva 现有 Go 工具和存储接口独立实现。[文件读与测试](../../extension/files/files_test.go) · [shell 帧保存](../../extension/shell/job.go) · [基准配置](../../tools/qa/pi_bench/README.md) · [上游许可](https://github.com/mksglu/context-mode/blob/eddad0d46b906b0a8b6d72b4cae7dd44ccbc8dcd/LICENSE)

## 两个独立的 A/B 试验

| 顺序 | A 组 | B 组 | 判卷与反例 |
|---|---|---|---|
| 1 · 有界文件读取 | 现有 `read_file(path)` 返回引用，再用 `context_read` 分页。 | 在文件扩展上试验可选的显式范围。模型指定范围时从同一不可变引用返回一页、来源 URI 与下一偏移；纯路径调用沿用原行为。总回执含转义和元数据也须落在投影阈值内。 | 用原有文件工程题测整题交付，另用小文件、答案在大文件末尾、UTF-8 边界、只有文件身份可用四类夹具。短页逐字核对，缺页能续读。统计连续 `read_file → context_read` 请求减少多少，大文件盲读增添多少。 |
| 2 · 显式引用批量查询 | 同样的已授权引用，由现有 `context_search` 分别搜索；允许模型在一次响应中并发发出独立调用。 | 实验插件接受有界的 URI、关键词列表，沿用字面搜索，在同一回执总预算内按 URI 和字节范围去重，保留每项查询的命中归属、偏移及截断状态。 | 准备同词异源、同一片段被两个词命中、零命中、中文、跨会话同名资料。核对证据 URI、原文和遗漏项。并发已能合并的轮次单列，以免把工具调用数的减少计作模型轮次的减少。 |

**验收单位是一道完成的任务。** 使用相同 Alva 基线、模型、输出上限、权限、题目指纹和判卷器，按题交错运行 A/B，重复采样。先用离线夹具核对原文可恢复与工具配对，再用真实模型观察它是否选择新参数。分别记录全部题次的通过数、执行错误和回执覆盖率；对双方同过且用量完整的配对，列出逐题和合计输入、输出、缓存命中、请求数、耗时。缓存与推理按提供方回执标子集，缺失标未知；另列模型所见工具结果字节以解释机制。若输出更短却增加模型轮次、未取回必需证据或降低通过率，无充分依据改变默认配方。[既有多轮验收与缺失回执口径](pi-bench-2026-12-08.md) · [用量定义](../../sdk/llm/wire/message.go)
