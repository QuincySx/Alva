# 内部公共包 · 外部协议 Stdio 帧与观测
> 为外部进程 JSON-RPC 协议复用严格有界换行读帧与 stderr 观测包装。

## 地位

`integration/protocol/` 内部共享原语，供 `mcp`、`acp` 等 stdio 协议客户端消费；AEP 因公开导入面快照约束保持独立。

## 逻辑

`ReadFrame` 在追加分片前按帧上限裁剪，避免跨缓冲区超读；`ReadStderr` 将 `process.ReadLines` 的完整/截断/部分行映射为统一 stage 并保留观测失败原因。

## 约束

仅依赖标准库与 `platform/system/process`；不得引入产品策略、脱敏逻辑或隐式全局状态。

## 业务域清单

| 名称 | 文件 | 职责 |
|---|---|---|
| Stdio 帧与观测 | `stdio.go` | 有界换行读帧、`ObserverError` 与 stderr 行转发 |
| 回归测试 | `stdio_test.go` | 帧上限不超读、部分行与观测错误保留测试 |
