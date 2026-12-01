# L7 · Local Agent CLI and Git detection
> 查找本机已安装的 Agent CLI（codex，其次 claude、pi、antigravity/antigravity-cli 共用 agy）与 Git 可执行文件，以及它们在 macOS GUI 进程里真正能跑起来的 PATH。
## 地位
Hub 产品层叶子包，只依赖标准库与 apps/hub 纯值；由 bootstrap 注入 product.LocalEnginesService，desktop 只经该服务触发。根 AGENTS.md 的明确例外（2026-11-15）：只看可执行文件位置与 `--version`，不读 CLI 的配置、登录信息或会话。
## 逻辑
Finder 启动的 App PATH 很短，npm/mise 安装的 CLI 是依赖 node 的脚本。搜索目录依次为：登录 shell 的 PATH 变量（先 `-i -l` 再 `-l`，只取标记包围的 $PATH，其余输出丢弃，5 秒超时）、本进程 PATH、常见安装目录（~/.local/bin、~/.agy/bin、Windows `%LOCALAPPDATA%\agy\bin`、mise installs */latest/{node_modules/.bin,bin}、nvm、mise/asdf shims、volta、bun、npm-global、pnpm、Homebrew、/usr/local/bin、系统目录）。候选 PATH = CLI 所在目录 + 上述目录；在该 PATH 下 `<cli> --version` 成功退出且有首行输出才算检测成功，并把这个 PATH 交给调用方保存。shim 链接保留链接路径本身（mise 按名字分派）。只用 os.Stat 报告 CLI 自己的默认配置目录（~/.codex、~/.claude、~/.pi/agent、~/.gemini/antigravity-cli）是否存在，不打开其中任何文件。
Git（F7a，2026-11-15 由用户要求，沿用同一「只看路径与 --version、用户确认后才启用」规则）：同一搜索目录里第一个能跑通 `git --version` 且不是 macOS `/usr/bin/git` 占位程序（或指向它的链接）的 git 胜出，Homebrew 等真实安装因此优先；占位程序从不执行（缺 Xcode 命令行工具时它会弹系统安装框）。只有占位程序时问 `/usr/bin/xcode-select -p`（只打印、不安装；失败再看 /Library/Developer/CommandLineTools），用其中 usr/bin/git 本体；都没有则报「需要安装 Xcode 命令行工具」且不运行任何 git。`git --version` 以清空的环境运行（无 HOME、GIT_CONFIG_NOSYSTEM、GIT_CONFIG_GLOBAL=/dev/null）。
## 约束
不写入、不登录、不读取配置内容；每次 `--version` 有超时与 4KiB 输出上限，孙进程占管道最多再等 1 秒。只接受 zsh/bash/sh/ksh/dash 登录 shell。测试必须用假可执行文件与替换的 Environment，不运行开发者真实 CLI。
## 业务域清单
| 文件 | 职责 |
|---|---|
| detect.go | Environment/CurrentEnvironment（含测试用 GitShims 与 DeveloperDirectory 替身）、Detect（每个 vendor 一个候选）、Probe（手动选择的绝对可执行文件）、LoginShellPath 与有界 `--version` 运行 |
| git.go / git_test.go | DetectGit：真实Git优先、占位程序（含链接）从不执行、只有占位程序时用已安装开发者目录里的git本体、缺命令行工具零执行报告、未找到/--version失败；测试全用假git与会留标记的假占位程序 |
| detect_test.go | node 脚本 CLI 需要 PATH 里的 node、GUI PATH 无 node 不算检测成功、shim 路径保留、缺配置目录、Claude/Pi 配置目录为 000 不可读时仍只凭存在性报告、手动路径校验、登录 shell 标记解析与 PATH 去重回归 |

detect.go 的 DetectSpecs 和 ProbeSpecs 按调用方选择的可执行文件规格探测。
