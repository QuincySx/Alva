# L7 · Local Agent CLI detection
> 查找本机已安装的 Agent CLI（codex，其次 claude、pi）可执行文件，以及它们在 macOS GUI 进程里真正能跑起来的 PATH。
## 地位
Hub 产品层叶子包，只依赖标准库与 apps/hub 纯值；由 bootstrap 注入 product.LocalEnginesService，desktop 只经该服务触发。根 AGENTS.md 的明确例外（2026-11-15）：只看可执行文件位置与 `--version`，不读 CLI 的配置、登录信息或会话。
## 逻辑
Finder 启动的 App PATH 很短，npm/mise 安装的 CLI 是依赖 node 的脚本。搜索目录依次为：登录 shell 的 PATH 变量（先 `-i -l` 再 `-l`，只取标记包围的 $PATH，其余输出丢弃，5 秒超时）、本进程 PATH、常见安装目录（~/.local/bin、mise installs */latest/{node_modules/.bin,bin}、nvm、mise/asdf shims、volta、bun、npm-global、pnpm、Homebrew、/usr/local/bin、系统目录）。候选 PATH = CLI 所在目录 + 上述目录；在该 PATH 下 `<cli> --version` 成功退出且有首行输出才算检测成功，并把这个 PATH 交给调用方保存。shim 链接保留链接路径本身（mise 按名字分派）。只用 os.Stat 报告 CLI 自己的默认配置目录（~/.codex、~/.claude、~/.pi/agent）是否存在，不打开其中任何文件。
## 约束
不写入、不登录、不读取配置内容；每次 `--version` 有超时与 4KiB 输出上限，孙进程占管道最多再等 1 秒。只接受 zsh/bash/sh/ksh/dash 登录 shell。测试必须用假可执行文件与替换的 Environment，不运行开发者真实 CLI。
## 业务域清单
| 文件 | 职责 |
|---|---|
| detect.go | Environment/CurrentEnvironment、Detect（每个 vendor 一个候选）、Probe（手动选择的绝对可执行文件）、LoginShellPath 与有界 `--version` 运行 |
| detect_test.go | node 脚本 CLI 需要 PATH 里的 node、GUI PATH 无 node 不算检测成功、shim 路径保留、缺配置目录、Claude/Pi 配置目录为 000 不可读时仍只凭存在性报告、手动路径校验、登录 shell 标记解析与 PATH 去重回归 |
