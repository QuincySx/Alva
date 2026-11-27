# 运行中补充消息
> 应用侧把补充消息送入已准入的根运行，harness 类型不进入原生执行宿主。

## 地位
应用内部实现。原生执行宿主只提供运行准入与 bus 访问，不解析 harness 服务。当前仅由本目录的 `ActiveRunBus` 准入集成测试使用，尚未接入任何生产 UI 或命令入口。

## 逻辑
Steer 与 Messages 先由 host.Controller.ActiveRunBus 确认当前运行仍为正在执行的根运行，再从 bus 解析 harness.PendingService。入队与快照以 PendingService 的运行归属为准，准入与入队之间的结束由其拒绝。

## 约束
只有当前运行可接收补充消息；已结束、已关闭或非当前运行统一拒绝，不回放历史输入。

## 业务域清单
| 文件 | 职责 |
|---|---|
| steering.go | 运行准入到 PendingService 的适配、入队与快照 |
| steering_test.go | 精确一次注入到下一次模型边界、外部运行与完成后拒绝 |
