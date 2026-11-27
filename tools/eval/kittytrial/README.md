# 运行 SWE-Atlas-QnA kitty 本地试验

从 Alva 仓库根目录执行以下命令。需要仓库固定 Go 工具链、支持 Linux amd64 的 Docker、Python 3.9 以上，以及能访问指定模型的本机 Magpie 服务。

```sh
docker pull --platform linux/amd64 ghcr.io/scaleapi/swe-atlas-v1.1:qa-6905333b74f22949d97ba9e3-815df1e-v1.01.99@sha256:e99ced1f496ee8efa04c9d09d640108df1b21f3026da0474db8860b13ad20689
kitty_trial_root="$(mktemp -d "${TMPDIR:-/tmp}/alva-kitty.XXXXXX")"
go build -mod=readonly -o "$kitty_trial_root/kittytrial" ./tools/eval/kittytrial
kitty_trial_endpoint=http://127.0.0.1:3425/v1/chat/completions
kitty_trial_model=opencode-go/deepseek-v4.1-flash
"$kitty_trial_root/kittytrial" -out "$kitty_trial_root/kitty-baseline-a3" -endpoint "$kitty_trial_endpoint" -model "$kitty_trial_model"
"$kitty_trial_root/kittytrial" -out "$kitty_trial_root/kitty-evidence-guidance-b3" -endpoint "$kitty_trial_endpoint" -model "$kitty_trial_model" \
  -guidance 'Before writing your final answer, distinguish what you observed in a real execution from what you inferred by reading source. Give exact command output where it helps, and verify that you removed your temporary files and left the working tree clean.'
```

A3 与 B3 使用同一个固定题目、镜像、SDK、模型、协议和调用预算。B3 追加一条关于实测证据和清理的过程指导。每次运行最长八分钟及 32 个模型响应，使用新的 Docker 容器。前 24 次响应可以调用终端。若剩余时间降至 150 秒，终端阶段提前结束。收尾期间模型收到不带工具的请求，由 runner 将 SDK 落定的纯文本原样写入 `/logs/agent/answer.txt`。运行时间线记录实际进入的阶段、发出的通知与答案落地步骤。

每轮包含 `trial.json` 和 `receipts.jsonl`。前者保存试验条件、模型用量、步骤和答案哈希，后者保存实际命令、退出码和有界输出。出现有效 UTF-8 的答案文件时，`answer.txt` 保存原始字节。运行即使超出预算，也会捕获已有的有界答案与工作树状态。目录为本机私有文件。每次试验的产物保留在本机，允许在评测工作台导入相应的 `trial.json`。

最初的 A1/B1 两轮在 24 次响应上限前没有生成答案文件。A2/B2 补充了预算通知并使用当时的 16,000 B 终端单命令上限。A2 留下 527 B 草稿，其后终端适配器拒绝了一次工具输入。当时的回执未区分参数为空、JSON 无效与超长。B2 在 SDK 返回轮数上限前写下 11,194 B 完整格式的答案。当时的本地 judge 为这个答案的全部 7 项给出通过，候选运行仍保留轮数耗尽。本工具现在允许单命令 72 KiB，并把无效参数记为可修正的工具失败。两次实际运行的状态仍保留。

候选需要使用 `-endpoint` 和 `-model` 明确选择 OpenAI Chat API 地址和模型。示例使用经授权的本机 Magpie 与 `opencode-go/deepseek-v4.1-flash`。连接需要凭据时，可用 `-api-key-stdin` 从已授权的文件重定向或管道读取。

## 本地判卷

```sh
python3 tools/eval/kittytrial/grade.py "$kitty_trial_root/kitty-baseline-a3" --endpoint "$kitty_trial_endpoint" --model "$kitty_trial_model"
python3 tools/eval/kittytrial/grade.py "$kitty_trial_root/kitty-evidence-guidance-b3" --endpoint "$kitty_trial_endpoint" --model "$kitty_trial_model"
```

判卷使用已收录的 upstream `test.sh`、rubrics 和 verifier，每项一票。同一 `opencode-go/deepseek-v4.1-flash` 模型作为本地 judge，使用模型默认推理强度。这个本地成绩的判卷条件与 upstream 默认 GPT-6.1-Sol、high、三票公开协议不同。它用于审阅实跑证据与逐项判决，单次 A/B 无法估计指导的稳定效果。

判卷在另一份无网络的临时容器完成。只将原始答案和 verifier 文件移入，并经固定桥接转发本机模型请求。候选阶段不能访问 rubric、参考答案或判卷路由。判卷每次最多四分钟及 40 个请求。只在 verdict 完整、seal 成功且所有 rubric 已评分时生成 `graded-trial.json`。原始 verifier 报告和失败时的日志保存在对应试次的 `verifier/` 中。当候选只因耗尽 SDK 轮数退出但已写出最终答案，可以显式添加 `--allow-captured-answer` 判卷该原件，报告保留候选运行失败状态。

## 这次运行的结果

| 试次 | 运行结果 | 模型请求 / 终端回执 | 答案 | 本地判卷 |
|---|---|---|---|---|
| A3 | 第 24 个探索请求等待模型响应时达 90 秒上限 | 24 / 44 | 572 B 草稿 | 未评分 |
| B3 | SDK 正常完成，第 25 次响应进入收尾，并成功写入答案路径 | 25 / 40 | 14,142 B | 7/7 项通过，verifier seal 成功 |

两次运行结束时工作树均通过 `git status --porcelain` 检查。A3 有实测工具回执但未完成答案，因此这次配对没有两份可直接比较的最终评分。
