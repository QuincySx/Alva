# L6/L7 · 可执行程序入口
> CLI、桌面、HTTP 服务、MCP 调试桥与 WASIp1 Worker 的启动代码。

## 地位

进程资源所有者；direct harness 与 Hub 多 engine 入口互相独立，不是可复用 SDK。

## 逻辑

cmd 表示可执行程序入口集合，CLI 是其中的终端交互形态。每个程序目录是独立 main 包，按显式参数装配对应产品并拥有启动/退出流程；Agent 产品创建 runner/controller，Gateway 只处理模型 API，Worker 在 WASIp1 guest 中运行。退出按所属资源 owner 执行 cleanup。

## 约束

默认无外部模型请求、不发现配置或凭据；不依赖旧二进制、Tauri IPC 或 React。

## 业务域清单

| 名称 | 文件/子目录 | 职责 |
|---|---|---|
| 共享辅助 | internal/ | cliutil 提供输入与服务退出，hubcli 只向 Hub 入口提供外部引擎旗标，pluginexec 提供独立插件验证与执行器 |
| CLI | `alva/` | headless/REPL、独立developer test/eval、单选/多选/Other与权限审批、JS/WASIp1插件冷控制/持久等待恢复；可选compatibility |
| 独立开发 CLI | `alva-dev/` | 独立开发者评测/测试 CLI（无 Hub 或 SQLite 依赖） |
| 独立终端 TUI | `alva-tui/` | 独立 herdr-core 交互终端工作台（无 Hub、SDK、harness 或 SQLite 依赖） |
| 插件执行代理 | `alva-plugin-exec/` | 独立插件进程验证与执行器（直连 `plugins/registry.sqlite`，无 bootstrap/harness/workbench 依赖） |
| 独立插件 CLI | `alva-ailoom/`、`alva-smallpen/`、`alva-deck/` | AILoom、SmallPen、Artideck 纯标准库 Go 核心 + CLI + stdio MCP 入口 |
| WASIp1 Worker | `alva-worker-wasm/` | 有界host ABI注入环境/模型、同SDK实际循环与显式guest目录能力 |
| Desktop | `alva-desktop/` | `desktop` build tag 的 MyGo 自绘入口 |
| Hub Desktop | `alva-hub-desktop/` | 独立多engine native产品入口；无参已安装bundle读取固定显式Resources profile，生产CLI可用--use-app-data打开同一默认数据目录；Codex/Claude/Pi配置来源与Pi RPC审批，desktop&&e2e使用上游automation，不发现或复制认证 |
| Hub CLI | `alva-hub/` | 共用bootstrap/product的one-shot/REPL，冷读sessions/history/handoff、耐久resume/手动切换、显式CLI配置目录，实际成功后才输出最终答复 |
| Hub Server | `alva-hub-server/` | 同源product/native的认证loopback HTTP/SSE、外部引擎配置、默认引擎与改动保存点；Codex 默认 app-server，Pi 默认 RPC，均可显式选择 exec |
| 公网中继 | `alva-relay/` | 独立 TLS 服务与注册文件初始化，配对工作台和查看器，无 Hub 数据或终端执行能力 |
| Model Gateway | `alva-gateway/` | 独立显式route/stdio key、真实Magpie跨协议HTTP/SSE，非Hub或Agent loop |
| Kit Gallery | `alva-kit-gallery/` | `desktop` tag 的原生画廊窗口，浏览 Alva Kit 全部设计变体；不碰存储、网络或模型 |
| Devtools MCP | `alva-devtools-mcp/` | 显式numeric-loopback Hub/UI+独立token fd或私有文件，默认只读stdio；UI controls另需operator双端授权 |
