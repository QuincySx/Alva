# 12 月 8 日 Pi 与 Alva 流错误复核

原报告中 Alva 的 11 次未分类流错误，现已全部与本机 Magpie 路由记录中的 **OpenCode Go 429 限流**逐条对上。同批 Pi 遇到 9 次，分布在 8 个最终通过的题次。每次 Pi 都在网关结束失败请求后 2.037–2.051 秒发起下一次请求。Alva 的 11 次都是各自会话的最后一次请求。本次只核查既有真实运行并进行本地错误回放，原始成绩保持为 Alva 11/26、Pi 18/26。[原始计量结果](pi-bench-2026-12-08.json)

## 两侧都收到了什么

计量器与 Magpie 之间的 HTTP 状态是 200，错误在 SSE 响应体中。Magpie 与上游之间记录的是 429，错误正文包含 `Rate limit exceeded`。Magpie 的排队保活可以提前向客户端发送 200，等上游报错后以客户端所用协议的错误事件结束流。Chat 编码路径可返回通用的 `api_error` 类型并携带可供客户端分类的消息。原计量器只记录“推理耗尽”或“其他”，没有保存错误正文，也没有保存用于联表的请求 ID。[Magpie 同版本保活回归](https://github.com/yetone/magpie/blob/423341cc2d30290c32a1d0dcf4af9bb70e5208a4/internal/gateway/queue_keepalive_test.go#L440-L473) · [流内错误编码](https://github.com/yetone/magpie/blob/423341cc2d30290c32a1d0dcf4af9bb70e5208a4/internal/gateway/gateway.go#L11951-L11992) · [计量器](../../tools/qa/pi_bench/meter.py)

| 网关结束时间（台北，约） | Alva 最后一次模型调用，括号内为请求序号 | Pi 限流后继续的调用 |
|---|---|---|
| 09:48 | p09-task-01 (6)、p09-task-04 (8)、bugfix-duration (5)、bugfix-invoice (7)、durable-job-queue (7)、cancel-async-tasks (2) | p09-task-01 (6)、bugfix-duration (5)、bugfix-invoice (6)、durable-job-queue (5)、cancel-async-tasks (2) |
| 09:50 | p09-task-06 (5)、p09-task-07 (2)、debug-limiter (2)、regex-log 第 1 轮 (3) | p09-task-07 (2) |
| 09:52 | p09-task-08 (7) | p09-task-07 (13)、p09-task-08 (12)、regex-log 第 3 轮 (1) |

核对使用当日 Magpie 路由日志 `routing/2026-12-08.jsonl`、应用日志与每题 `result.json`。先以相邻成功请求的输入、输出、缓存及推理用量在指定模型、客户端和基准时段内找到唯一网关记录，再按网关会话标识与时间顺序定位相邻失败请求。Alva 的失败请求在前一成功请求结束后 20–56 毫秒发出。Pi 的正则第 3 轮在第一请求就遇错，用下一成功请求反向对齐。20 个错误均只有一个候选，匹配到 20 个不同网关请求，全部结束于 429，错误消息均指向限流。三个时段的 Alva/Pi 分布分别为 6/5、4/1、1/3。每分钟请求数、账户并发或其他哪条上游额度触发了限流，现有记录没有区分。

## 同一错误在客户端的处理

Alva 的 Chat 解码器识别推理耗尽后，会给 harness 一个专门的错误。对于此次限流，它只返回 `model stream reported an error`。harness 只为前一种错误安排恢复，所以此处直接退出。HTTP 层已经取得 200，非 2xx 的 HTTP 429 分类没有机会处理这个流内错误。[解码](../../integration/llm/codec/decode_chat.go) · [恢复条件](../../harness/output_limit.go) · [HTTP 状态分类](../../integration/llm/provider/errors.go)

Pi 1.7.0 保留网关错误消息，在会话层按临时错误特征判断能否重试。默认开启，最多追加 3 次，分别等待 2、4、8 秒。失败的助手输出被排除在下一次请求的上下文之外，此前完成的工具结果继续保留。文本模式的最终输出看不到这些中间重试。[错误判定](https://github.com/earendil-works/pi/blob/fb0fe823539f6d04850f6e34748c01f01f212e1f/packages/ai/src/utils/retry.ts#L315-L323) · [默认预算](https://github.com/earendil-works/pi/blob/fb0fe823539f6d04850f6e34748c01f01f212e1f/packages/coding-agent/src/core/settings-defaults.ts#L18-L26) · [会话恢复](https://github.com/earendil-works/pi/blob/fb0fe823539f6d04850f6e34748c01f01f212e1f/packages/coding-agent/src/core/agent-session.ts#L3936-L3977)

本地用真实 Pi 和 Alva CLI 接入回环 HTTP 服务，使用临时工作区。服务先发 200 和保活注释，再发含网关限流措辞的 SSE 错误；响应序列由夹具控制。

| 回放 | Alva | Pi |
|---|---|---|
| 首次限流，下一次成功 | 发 1 次，退出码 1 | 发 2 次，相隔 2.012 秒，请求体逐字节相同，退出码 0 |
| 持续限流 | 发 1 次，退出码 1 | 发 4 次，间隔 2.012、4.006、8.037 秒，退出码 1 |
| 已成功写文件，下一次模型调用限流 | 写 1 次，随后退出 | 保留写入结果，只重发失败的模型请求，文件写 1 次 |
| 收到部分工具调用后流报错，尚未确认完成 | 未执行写入 | 未执行该写入，重新请求后正常结束 |

普通不透明错误、明确的计费配额错误在 Pi 回放中也会终止。已公开部分文本的回放里，Alva 的 stdout 保留了该文本，Pi 的最终 print 文本只有成功回答。对 Alva 最小的改动是给**可识别的暂时限流**保留类型，在默认 harness 里仅对尚未发布内容、未执行该次工具调用的模型请求做可取消、有上限的退避重试。用首次失败后成功、持续限流、取消等待和工具只执行一次这四类用例验收。实际能挽回多少道题，需要真实模型复跑。

## 与上下文开销的关系

这 11 次的直接故障在网关限流和客户端恢复。更少的模型往返可能降低请求压力；对上下文策略的收益应另用同一批文件任务计量。[context-mode 源码与 Alva 适用性](context-mode-fit-2026-12-08.md)
