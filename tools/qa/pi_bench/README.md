# Pi 对照验收

以真实 Alva direct CLI 和 Pi CLI 在同一模型端点上的配对结果作为产品验收证据。历史 Pi 成绩用于选题、核对判卷、定位差距。每套题分别出分，同一题在不同数据集可能出现多次。

| 公开实验 | 已核对的历史 Pi 成绩 | 本地支持 |
|---|---:|---|
| Pi 作者，Terminal-Bench 2.0，Opus 4.5 | 89 题 × 5，213/445 | 全部任务的逐题通过次数、Harbor 汇总文件复核、本地 regex-log 和 cancel-async-tasks 原题对照 |
| NaC-L，Kimi K3 high | 10 题 × 3，18/30 | 全套原题、初始仓库、隐藏测试、参考解。原实验 Pi 有 8 次配额拒绝 |
| elvinagam，GLM-5.2 | 8 道短题 8/8；2 道项目题 2/2 | 两套均可执行。短题使用原始判卷器；项目题分别验证持久队列及浏览器行为 |
| FrontierHarness v1，Kimi K3 / Fireworks | 30 题，18/30 | 逐题结果和公开题干；原实验使用 Runta 私有检查点。21 道取自 Terminal-Bench 2.1，9 道取自 DeepSWE |
| Soket，SWE-bench Lite，GLM 5.3 | 300 道真实 issue，274/300 | 锁定 test split 全部实例 ID。原报告汇总输入约 2.42 亿、输出约 460 万 token；未据此反推逐题成绩 |

每组的来源版本、历史模型和证据地址见 [基线目录](baselines.json) 和 [SWE-bench Lite 清单](swe-lite.json)。另外，elvinagam 披露了单 Agent 在 incident 项目的 7/8 项契约，以及 CSVQ 的 47/49 个公开检查和 81/84 个不透明检查。这些数字是项目内检查点，通过比例的分母与完整任务通过率不同。[项目对照汇总](https://github.com/elvinagam/coding-harness-benchmark/blob/bb237ca33bdab2903d3d4dcdb83820db16974169/BENCHMARK_RESULTS.md)

首批真实成绩与失败分析见 [2026-12-07 同模型验收](../../../docs/acceptance/pi-bench-2026-12-07.md)。
引用与模型输出上限恢复修复后的配对复测见 [2026-12-08 同模型验收](../../../docs/acceptance/pi-bench-2026-12-08.md)。
限流重试修复后的通过率、配对 Token 用量和 CLI 回放见 [2026-12-08 限流重试验收](../../../docs/acceptance/pi-bench-2026-12-08-rate-retry.md)。
双方输出上限为 16,384 的全量成绩和前次触顶六个题次的对照见 [2026-12-08 输出预算复测](../../../docs/acceptance/pi-bench-2026-12-08-output-16384.md)。
四道触顶题的续跑行为、输入缓存命中率与用量见 [2026-12-08 触顶续跑对照](../../../docs/acceptance/pi-bench-2026-12-08-cutoff-resume.md)。
迭代预算与 UTF-8 引用偏移修复后，四题的判卷、缓存、Token 及逐会话请求差额见 [2026-12-08 迭代与引用复测](../../../docs/acceptance/pi-bench-2026-12-08-iteration-reference.md)。
文件首屏与目录字节数上线前后，四题的通过率、引用读取次数及两侧累计用量见 [2026-12-08 文件读取复测](../../../docs/acceptance/pi-bench-2026-12-08-read-size.md)。
Alva 单页增至 100 KiB 或 5,000 行后的同模型对照和实测文件页大小见 [100 KiB 四题复测](../../../docs/acceptance/pi-bench-2026-12-08-read-100k.md)。

## 复跑

已验证环境为 macOS arm64、Docker Desktop、Python 3.13、仓库固定 Go 工具链、Pi 1.7.0 的完整 node_modules 安装。容器通过 host.docker.internal 访问仅绑定本机回环的计量服务。两侧均使用文件工具；Alva 使用 accept_edits，Pi 开启 read/edit/write。可运行终端命令的原作者设置、推理强度、机器、模型及 Pi 版本都可能与此处不同。原始题干保留要求执行测试的文字，最终统一由外部判卷。两道 Terminal-Bench 原题使用上游测试断言，当前 Python 判卷环境为 3.11 和 pytest 8.4.2，不产生官方排行榜成绩。

从仓库根目录准备环境。题面与测试由 prepare 下载到 build/qa，保留原文件及上游 canary；仓库记录固定 revision 和准备后的 SHA-256。第三方代码仅在容器内运行。

```sh
bench=tools/qa/pi_bench
work=build/qa/pi-bench
mkdir -p "$work"
python3 "$bench/run.py" list
for suite in harness-bench coding-short coding-medium terminal-regex terminal-cancel; do
  python3 "$bench/run.py" prepare --suite "$suite"
done
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -o "$work/alva-linux" ./cmd/alva
docker build -t alva-pi-bench-pytest:8.4.2 -f "$bench/grader.Dockerfile" "$bench"
docker build -t alva-pi-bench-browser:1.56.0 -f "$bench/browser.Dockerfile" "$bench"
python3 "$bench/run.py" verify --out "$work/verify-new" --jobs 2
```

verify 对 10 个工程题分别跑原始代码和参考解。判卷容器禁网。每个原始起点必须失败，每个参考解必须通过。输出目录必须是新目录。

执行前显式设置 MODEL_ENDPOINT（完整 chat/completions 地址）、MODEL_ID、KEY_FILE 和 PI_NODE_MODULES（包含 @earendil-works/pi-coding-agent 的目录）。每个 trial 单独创建工作区、模型连接令牌与容器，不读个人 Pi 配置。服务端凭据仅在主机计量服务使用。

```sh
suite=harness-bench
python3 "$bench/run.py" run --suite "$suite" --trials 3 --jobs 2 \
  --trial-token-limit "$TRIAL_TOKEN_LIMIT" --out "$work/$suite-new" --endpoint "$MODEL_ENDPOINT" --model "$MODEL_ID" \
  --key-file "$KEY_FILE" --alva "$work/alva-linux" --pi-modules "$PI_NODE_MODULES"
python3 "$bench/report.py" "$work/$suite-new" --gate
```

默认保留每个产品的输出上限。要控制每次请求的输出预算，追加 --output-cap 16384，两侧记录原始上限与转发上限。不同预算的批次分开比较。

同一入口支持 coding-short、coding-medium、terminal-regex、terminal-cancel。spread-plate 由上游 Playwright 判卷器检查浏览器行为，教育和视觉质量需要独立评审。--task 可选子集。原始输出包含 manifest.json、各 trial 的 agent.log、grader.log 及 result.json；后者只记录模型请求状态、provider usage、耗时和判卷结论。日常单测不会触发真实模型。运行中也可以查看 report.py；缺少的结果占用原计划分母。

## 验收口径

- 质量分为通过次数除以计划尝试次数。另列实际记录数、已判卷次数、超时、保护文件被改、执行错误、双方都过、只有一方过。一次尝试只计一次，试跑和事后补跑保留独立目录。
- 用量来自同一转发层收到的 provider 回执。总 token 为输入加输出；缓存命中已含在输入，推理已含在输出。缺回执时只报告已知小计、覆盖率和双方计量完整的配对用量。每次成功的平均消耗包含失败尝试。单价未经确认时不估算账单。
- 建议初始质量门槛为同套完整题、每题至少三次、同场通过率追平 Pi。默认容差为零个百分点，--margin-pp 可显式设置。漏跑、执行错误、输入输出回执缺失返回 inconclusive。--gate 对未满足条件的批次返回非零。门槛是产品回归规则，不代表统计等效；报告保留逐题波动。若还要求单位成功任务的 token 消耗不超过 Pi，追加 --max-token-ratio 1.0；允许的倍数由验收方指定。耗时单列供权衡。
- Terminal-Bench 全套历史复核读取 Harbor 导出的 result.json，按 task/trial ID 合并有奖励与有异常的记录，保留未评分尝试。该文件没有逐请求用量。使用全套运行自己的逐题记录之前，两道本地子题的分数只描述相应子题。

```sh
python3 "$bench/terminal_report.py" /absolute/harbor/result.json \
  --evaluation pi__claude-opus-4-5__terminal-bench
```

真实对比请按每题预设预算，分题传入 `--trial-token-limit N`（输入含缓存，加上输出）。超过预算的调用已实际发生，下一次模型请求由本地中继拦截。已发出的 200 响应缺少完整用量时同样停止后续请求。报告保留 budget_stopped 和产物单独判卷的结果。
