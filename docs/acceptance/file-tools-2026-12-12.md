# Alva、Pi 和 MiniMax Code 的文件工具

本文比较编程版的文件操作。其他版本可以复用[文件工具实现](../../extension/files/files.go)，按各自任务选择对模型开放的接口和提示词。

## 模型要做几个决定

以修改三个已有文件、其中一个文件改两处为例。Pi 可以在同一个模型回复里发出三次 `edit`。每个调用只带一个路径，改两处就传两个替换项。旧 Alva 即使只改一处，也要先在 `write_files` 和 `edit_files` 之间选一个，再构造 `files[].edits[]`。新 Alva 只要选 `write`，用 `edits` 表达局部替换，用 `content` 表达完整文件。多个文件既可各发一次调用，也可放入同一个 `files`。

| 设计 | Pi 1.8.0 | MiniMax Code | Alva 编程版工具 |
|---|---|---|---|
| 文本读取 | `read`，按行传 `offset/limit`，首行是 1，默认上限 2,000 行或 50 KiB | 本地 `read` 的这两个参数也按行，正文带行号 | `read` 返回原文页及快照引用。按行用 `start_line/max_lines`，按字节用 `offset/limit`，上限 5,000 行或 100 KiB |
| 一个文件改多处 | `edit(path, edits)`，每项是 `oldText/newText`，在原文定位 | 本地兼容接口接受一对 `old_string/new_string`，`replace_all` 可替换全部相同匹配。内部委托 Pi 编辑器 | `write(path, edits)`，每项是 `old/new`，同一原文上一次定位，全部成功才替换 |
| 跨文件 | 同一回复可以包含多次 `edit` 和 `write` | 本机实测顶层是 `run_code`，一次脚本可调用多个子工具。独立读取可以并行，编辑、写入和命令按顺序执行 | `write(files)` 可以混合局部修改与整写，逐文件回执。一个调用最多 32 个路径 |
| 降低重试成本 | 接受部分非标准参数形式，先精确匹配，再尝试规范化文本 | 核心本地实现处理误粘贴的行号前缀。另有参数适配层将旧式单个替换折进数组 | 严格匹配原始 UTF-8 文本，区分未找到、多处匹配与重叠，指明失败项。返回哈希、备份引用及有界改动片段 |

Pi 的[读取实现](https://github.com/earendil-works/pi/blob/867444aa64f64a5dd69efe74a620530fa5fd37ea/packages/coding-agent/src/core/tools/read.ts)、[编辑定义和提示贡献](https://github.com/earendil-works/pi/blob/867444aa64f64a5dd69efe74a620530fa5fd37ea/packages/coding-agent/src/core/tools/edit.ts#L18-L46)及[规范化匹配](https://github.com/earendil-works/pi/blob/867444aa64f64a5dd69efe74a620530fa5fd37ea/packages/coding-agent/src/core/tools/edit-diff.ts#L245)共同决定了调用行为。它会在系统提示里另外强调把同一文件的改动合并、减少不相关原文。

MiniMax 的[本地工具定义](https://github.com/MiniMax-AI/minimax-code/blob/bafeb38276f881d152fbb17848f81f3b063cdc9a/packages/agent-tools/src/core-tools/defs.ts)、[执行器](https://github.com/MiniMax-AI/minimax-code/blob/bafeb38276f881d152fbb17848f81f3b063cdc9a/packages/agent-tools/src/core-tools/write-edit-tools.ts#L98)、[参数适配](https://github.com/MiniMax-AI/minimax-code/blob/bafeb38276f881d152fbb17848f81f3b063cdc9a/packages/agent-core/src/tools/edit-prepare-arguments.ts)与[脚本调度说明](https://github.com/MiniMax-AI/minimax-code/blob/bafeb38276f881d152fbb17848f81f3b063cdc9a/packages/harness/src/agent-host/execution/ptc/run-code-description.ts#L45)分属不同层。之前的开放 Shell 实测中，16 次 `run_code` 对应 41 次子工具执行。第 13 次模型请求的一次脚本里就有三次编辑和一条命令。比较轮次、工具调用和实际文件操作时需要分开计数。

## 新的调用约定

以下每行是独立调用的参数。前两行给 `read`，后四行给 `write`。

```jsonl
{"path":"src/a.go"}
{"path":"src/a.go","start_line":20,"max_lines":30}
{"path":"src/a.go","edits":[{"old":"return 1","new":"return 2"}]}
{"path":"src/a.go","edits":[{"old":"alpha()","new":"beta()"},{"old":"log()","new":""}]}
{"path":"src/b.go","content":"package b\n"}
{"files":[{"path":"src/a.go","edits":[{"old":"oldName","new":"newName","all":true}]},{"path":"src/b.go","content":"package b\n"}]}
```

- 优先用工作区相对路径。续读使用页头给出的 `next_line` 或 `next_offset`。超长单行会切换到字节游标，续读从完整 UTF-8 字符开始。
- 同一路径只出现一次，`edits` 和 `content` 二选一。每个文件最多 64 个替换。默认要求原文唯一匹配，`all` 只影响对应的一项。新文本可以为空。单文件写入结果最大 1 MiB，整个调用参数最大 2 MiB。
- 先验证整批参数，再由宿主审查每条路径。单文件原子替换。执行中途失败会保留已完成文件，按 `applied/failed/skipped` 确定剩余工作。若宿主在替换后报错，先检查出错文件状态。
- 模型历史中，小于等于 100 KiB 的纯补丁参数可保留。混合整写仍沿用普通历史参数上限，超限通过引用保存。原始执行记录不变。
- 默认工具名改变，按名字匹配的外部 Hook、白名单和自定义提示需同步迁移。旧单复数文件工具的拒绝、询问规则仍可收紧相应路径的授权。单独的 `Edit` 或 `Write` 子代理授权不自动扩大成两项权限。旧模板仅授予其中之一时，默认目录没有该细分工具。显式使用 `SingleFileTools` 的集成保留原接口。

## 可复核的测量

对 OpenAI Chat 的 `tools` 只取读取、编辑与整写函数，按紧凑 JSON 的 UTF-8 字节计量，包含函数包装。原 Alva 和 Pi 来自历史请求重建，新 Alva 来自本地 CLI 发给模拟服务的请求。原 Alva 为 2,699 字节，Pi 为 2,297 字节，新 Alva 为 2,276 字节。新版减少 423 字节，约 15.7%。该指标不包含系统提示、工具回执、历史消息或推理。

原题 `hard-expr-eval` 的七份文件读取后，固定已有答案，转换路径和字段名，交给新 Alva CLI 在临时工作区执行。用独立、断网的 Node 22 容器运行公开和隐藏测试，按原始 23 个用例逐项核对。

| 离线回放 | 一轮中的写工具调用 | 结果 |
|---|---:|---:|
| 同一份 Pi 补丁，三个文件共四处替换 | 3 | 23/23 |
| 同一份 Pi 补丁，合成一次批量编辑 | 1 | 23/23 |
| 另一份已通过的答案，两个整写和一处替换 | 1 | 23/23 |

三者都只改动 tokenizer、parser、evaluator 三个源文件。批量减少了调用数，在这个例子里没有减少模型往返。回放验证了执行器能应用模型已经写对的修改。模型能否主动选择正确的操作，需要看独立采样。

## 真实模型短测

模型为 `opencode-go/deepseek-v4.1-flash`，推理强度 medium，单次输出上限 16,384 Token。沿用此前消融实验的 Alva 系统提示、题面、七份已读文件和回执。控制脚本只替换工具定义和历史读调用名。新 Alva 使用 `3c1d4395` 的工具实现。所有组均保留隔离 Shell。Pi 工具组使用的是 Pi 的整套工具，包括搜索和 Shell，不能把差异归到某个单独字段。

每次从干净工作区开始，最多观察三条模型回复。执行每轮调用后复制快照并独立判卷，结果不反馈给模型。三份目标代码均已改动、模型收尾、异常或达到中断线时停止。旧 Alva 和 Pi 工具组来自前次实验，新 Alva 另采三次。未锁定共享随机种子，服务端缓存和采样时点不同。结果只描述这道题的修改阶段。

| 固定 Alva 提示和读回执 | 首次输入 Token | 每次的总 Token | 中位数 | 末次快照满分 | 44,370 以内满分 |
|---|---:|---|---:|---:|---:|
| 原 Alva 工具 A | 6,797 | 54,054 / 23,181 / 34,206 | 34,206 | 1/3 | 1/3 |
| Pi 工具 C | 6,745 | 26,080 / 32,555 / 26,424 | 26,424 | 3/3 | 3/3 |
| 新 Alva 工具 N | 6,749 | 59,021 / 37,074 / 64,279 | 59,021 | 2/3 | 1/3 |

本次开跑前最近一次同窗口、全 Pi 成功对照 3-F 使用 22,185 Token，故每次的中断线为 44,370。按输入含缓存加输出，在请求之间检查。已发出的回复可越线，越线后禁止发出下一条。旧对照原本使用完整任务的预算，表格末列对历史结果按新线复算。九次试验中最后一条请求发出前均低于新线。原 Alva 第 2 次在首轮输出截断，短会话的总量因此偏低。

| 新试次 | 每轮通过数（共 23 项） | 操作和停止点 | 首轮推理 Token |
|---|---|---|---:|
| 1-N | 12 → 19 → 19 | 依次整写 tokenizer、parser、parser，漏掉 evaluator。第 3 轮从 37,997 增至 59,021，触线停止 | 10,790 |
| 2-N | 7 → 23 | 先列目录和执行命令，再同轮发三个单文件 `write`，分别替换 1、4、1 处。37,074 时三份源文件齐全 | 10,840 |
| 3-N | 7 → 19 → 23 | 先列目录和执行命令，再分两轮整写三个文件。第 3 轮从 40,918 增至 64,279，触线停止，保留满分快照 | 12,631 |

新试次合计 160,374 Token，输入 118,997，其中 58,496 命中缓存，输出 41,377，其中 34,345 为推理。三次都未出现文件写入错误，九次写调用的回执哈希与独立快照逐一匹配。有两次使用 `files`，各自只装了一个文件。没有一次主动用它合并多个文件。两次触线都未重跑。

### 这些结果支持什么判断

1. 这批样本的执行器能应用正确的补丁。1-N 的两次 parser 整写确实有不同内容，第二次继续改 parser 时仍有另一份必改文件未处理。这解释了该次漏题。
2. 首轮输入缩短 48 Token，和 Pi 工具组只差 4 Token。新 Alva 三次首轮的推理合计 34,261 Token，Pi 工具组为 17,738。进入下一轮后，前面产生的内容还会计入输入。工具定义长度解释不了两组总量差异。
3. 新接口具备批量能力。小样本仍不足以证明提高了任务通过率，也不能判定整写一定更差。下一项有区分度的实验是在提示、读取、回执、执行器和搜索权限都固定时，只比较单独的 `edit` 与 `write(edits)`，观察首轮修改覆盖了几个目标文件。
