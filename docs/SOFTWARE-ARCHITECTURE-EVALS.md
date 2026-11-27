---
repo: software-architecture-evals
generated: 2026-11-20
type: comparison
---

# 公开的软件架构评测原题

想看模型如何从需求写出一份设计，先看第一行的终端 Coding Agent 原题。想判断它能否读懂已经运行的软件，再看 kitty 和 MediaStore。下表的中文题意按原题概述，链接指向作者公开的材料。

| 想测什么 | 可以直接看的原题或数据 | 怎么判分，分数能说明什么 |
|---|---|---|
| 从需求设计一个系统 | **LLM System Design Benchmark** 要求设计一个能完成软件工程任务的终端 AI Coding Agent。可以对照原题、GLM-5.2 的完整答卷、架构图和三位模型评审的意见。[原题、答卷与逐项评语](https://nqbao.com/llm-system-design/models/glm-52/ai-coding-agent/) | 需求范围、容量估算、架构一致性、子系统设计深度、取舍与故障模式各评 0–5 分。作者说明这是个人项目，每个模型与评审各跑一次，评审分数未经人类校准。适合比较同一题的设计思路。[作者的评分方法](https://nqbao.com/llm-system-design/about/) |
| 解释现有系统如何运作 | **SWE-Atlas-QnA** 的 kitty 题 `6905333b74f22949d97ba9e3` 问：从另一终端执行 `kitten @ ls`，命令怎样找到正在运行的 kitty、分派给处理程序，再返回窗口列表？公开表含固定提交、题目、专家答案和逐项评分标准。[打开 kitty 原题](https://huggingface.co/datasets/ScaleAI/SWE-Atlas-QnA/viewer/default/test?row=0) | 124 道仓库问答中，作者将约 35% 归入架构与系统设计。模型判卷逐项核对事实，严格通过率要求一题的全部条目通过。该指标衡量对既有行为的解释。[Scale 的评测说明](https://labs.scale.com/leaderboard/sweatlas-qna) |
| 将架构文档追溯到实现 | **ArchBench CLI / ArDoCo v1.1** 的 MediaStore 文档第 8 句说 MediaManagement 协调其他组件通信。标准映射把这句话连到 `MediaManagementImpl.java`。可以遮住 CSV，先根据架构描述自己找实现。[第 8 句](https://github.com/ArDoCo/Benchmark/blob/v1.1/mediastore/text_2016/mediastore.txt#L8) · [标准映射第 6 行](https://github.com/ArDoCo/Benchmark/blob/v1.1/mediastore/goldstandards/goldstandard_sad_2016-code_2016.csv#L6) | CLI 加载五个项目，把预测和标准的「句子编号、目标路径」配对规范化后精确匹配，计算精确率、召回率和 F1。它能查出漏连与错连，架构方案的取舍不在评分项中。[数据加载](https://github.com/sa4s-serc/archbench-cli/blob/be4f389e93fc91dadb9ac7ea400c764b9f76cd1f/archbench/tasks/traceability/dataset.py) · [评分实现](https://github.com/sa4s-serc/archbench-cli/blob/be4f389e93fc91dadb9ac7ea400c764b9f76cd1f/archbench/tasks/traceability/grading.py) |
| 评审工程师提交的方案 | **SWE-Lancer Diamond / SWE Manager** 的 `16921-manager-0` 给出 Expensify 聊天里复制并粘贴一级标题时出现错误换行的问题，要从四份修复提案中选一份。公开任务 CSV 有 265 道经理题，可按题号查提案。[原始问题和提案讨论](https://github.com/Expensify/App/issues/16921) · [作者的任务 CSV](https://raw.githubusercontent.com/openai/frontier-evals/b78dab1da774a6456b1ed9c48c9ff194ee3ff36d/project/swelancer/all_swelancer_tasks.csv) | 选择与当时工程经理的决定一致即得分。它衡量给定候选方案时的判断，无法从单题得分判断模型能否独立提出更好的方案。Diamond 公开，作者另保留私有测试集。[OpenAI 的说明](https://openai.com/index/swe-lancer/) · [论文附录 A.11](https://openreview.net/pdf/331814b53b071c83ec35d3864cf158f8e273d50d.pdf) |
| 判断给定约束下的架构取舍 | **SAKE** 论文附录表 6 的质量属性题问：五个数据中心发生网络分区时，各区仍须累计流量，恢复后如何自动合并且不丢计数？四个选项中，作者给出的答案是使用可合并的 CRDT 计数器。公开 JSON 含 40 道验证题和 2,114 道测试题。[附录样题及答案](https://arxiv.org/html/2606.29520v1#Pt0.A1.T6) · [完整题库](https://github.com/francescodaghero/SAKE/blob/388e094d37d95beb0f6eccd8f42157f7e746d545/data/sake-dataset.json) | 按四选一正确率计分，覆盖八类架构知识。该分数反映在已给选项中识别合理取舍的能力。开放设计题还要求自行提出候选方案和论证。[作者论文](https://arxiv.org/abs/2606.29520) |
