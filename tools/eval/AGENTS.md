# Public evaluation helpers
> 显式运行外部公开题目的隔离验收工具。

## 地位

手工评估入口，独立于生产产品与普通测试。

## 逻辑

从仓库根目录使用现有 Go module。一次执行绑定公开任务、模型配置、容器与本地产物。

## 约束

不会由产品或 CI 隐式调用。有实际运行与完整报告时才给出本地成绩。

## 业务域清单

| 路径 | 职责 |
|---|---|
| [kittytrial/](kittytrial/AGENTS.md) | 固定 SWE-Atlas-QnA kitty 题的 Alva SDK 本地试验及隔离判卷 |
