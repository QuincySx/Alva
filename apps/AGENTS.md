# L6/L7 · Applications
> 面向用户的产品与进程入口，不是通用 SDK 或默认 Agent 配方。

## 地位

容纳 L6 独立产品入口与 L7 Hub 多引擎产品。目录分类不合并各产品 runtime、存储或授权边界；Go module 仍只有根目录的一份 go.mod。

## 逻辑

根 `../cmd` 容纳 CLI、桌面、HTTP 服务、MCP 调试桥与 WASIp1 Worker 的独立 main 入口，拥有参数/交互流程及进程启动退出；可复用能力留在产品与 SDK。direct CLI/desktop 直接消费 harness，Hub desktop/server 消费同一 `apps/hub/bootstrap` 装配，Gateway 则只处理显式模型协议请求，不启动 Agent。

共享自绘控件位于 `ui/chat` 与 `ui/modules`；direct 界面位于 `direct/desktop`，Hub 界面位于 `hub/desktop`。共享 UI 不依赖产品或执行 owner，direct 不进入 Hub/engine。Hub 核心产品事实只依赖 engine contract，具体存储、服务、装配与界面继续分包。

这些是源码职责目录。运行 direct 桌面时，根 `cmd/alva-desktop` 负责启动、`direct/desktop` 负责界面、`direct` 负责会话和执行资源；运行多引擎桌面则从根 `cmd/alva-hub-desktop` 进入 `hub`。`debug` 是默认关闭的观察能力，`gateway` 是独立模型 API 入口，均有独立生命周期。

## 约束

不把用户产品政策下沉到 SDK；不引入旧路径 alias、React、WebView（唯一例外：Hub 消息流的 HTML 块，见 ADR 0013 §2）、历史兼容或跨产品默认授权。目录已归类不代表功能全迁完，状态以根 MIGRATION.md 为准。运行命令从 Go module 根执行，入口为 `./cmd/...`。

## 业务域清单

Hub 工作台资料栏可以观察所选会话跨轮次与版本的 Agent 和应用已拥有的后台进程，范围及部分覆盖沿用 product 服务的实际归属。

| 名称 | 文件/子目录 | 职责 |
|---|---|---|
| 项目文件浏览器 | [projectfiles/](./projectfiles/AGENTS.md) | 目录浏览、名称筛选、固定版本的文本和原始字节分页、图片和本地媒体预览快照、原始分辨率位图差异、常见二进制与编译产物头字段解析，供独立调用和 Hub 文件栏使用 |
| 网页阅读 | [webreader/](./webreader/AGENTS.md) | 有界读取用户打开的 HTTP(S) 页面，提取供独立调用和 Hub 浏览器呈现的正文与链接 |
| 应用内部共享 | [internal/](./internal/AGENTS.md) | 浏览器与 Hub 项目引用共用有界的目录访问与元数据扫描 |
| 共享呈现 | `ui/` | 有界聊天控件、原生消息 renderer，不拥有产品执行或会话 |
| 开发者选项 | `developer/` | CLI/Hub 共用接入测试、版本化任务评估、工具诊断与多轮 Agent 任务。完整任务独立验收最终文件，可显式留存人工指导及产物。独立 HTML 工作台支持 T06 审计及 kitty 试次的离线双记录对照。可取消模型请求 owner 在 Run 前冻结所选模型配方 |
| Direct 耐久应用与界面 | `direct/` | 独立 native facts/workspace/route 与 Controller owner；desktop 子包只负责直接产品界面，不依赖 Hub/engine |
| 原生 UI diagnostics | `debug/` | 独立默认关闭、显式监听的诊断owner；认证日志/level、实际视图/语义树/本窗PNG与声明action，Stop仍交原执行owner，关闭诊断不Stop Agent |
| 模型 Gateway | `gateway/` | 独立认证 HTTP/SSE 模型 API及真实协议转换；冷生命周期快照、监听generation绑定停止和实际取消/join，不拥有会话或 Agent runtime |
| Hub 产品 | `hub/` | 多引擎会话/Team typed Worker FIFO/自动化/worktree、同Turn持久等待、耐久共享编辑器/文件/所选Skill、范围目标/伙伴/群、实际native交互、独立应用外观及普通Turn文件改动证据与共享产品服务、bootstrap、UI、HTTP、SQLite |
