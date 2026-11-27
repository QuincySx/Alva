# SWE-Atlas-QnA kitty pilot
> 一个固定公开题目的 Alva SDK 实跑及可复现本地判卷。

## 地位

从仓库根目录显式调用的验收工具。使用当前仓库 Go module、公开题目和 pinned Docker 镜像。

## 逻辑

候选运行使用纯 SDK Agent、指定模型和一个容器终端工具。候选容器没有网络，`/app` 只读。收尾阶段停止广告终端工具，runner 将 SDK 落定答复原样交付。答案与工具回执落在明确指定的本地目录。判卷器在另一个新建容器运行已收录的 upstream verifier，通过本机显式桥接调用独立的本地判卷条件。

## 约束

不挂载宿主路径或 Docker socket。候选不接触 rubric、参考答案及 verifier。判卷与官方 leaderboard 的模型和票数条件不同。可选模型凭据仅由候选读取显式 stdin，不进入容器、回执或产物。留存实际运行和 sealed verifier 的结果，证据不足时保留未评分状态。

## 业务域清单

| 文件 | 职责 |
|---|---|
| main.go | 固定题目、独立候选容器、真实模型/工具回执、精确答案和摘要 |
| main_test.go | 终端参数拒绝保留实际失败回执并允许 Agent 修正 |
| grade.py | 另启镜像、复制确切答案及已收录的 verifier、本机模型桥接、真实 seal 和报告 |
| [README.md](README.md) | 复现命令、A/B 条件和报告含义 |
