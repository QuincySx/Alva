# L7 · Headless Hub entry
> 通过共享 bootstrap.Application 提供认证 loopback HTTP/SSE。

## 地位
与 Hub desktop 并列的进程资源所有者，不是 SDK 或第二套产品逻辑。

## 逻辑

`--help` 输出启动参数并以状态码 0 退出。

显式 data-dir/listen/模型/外部执行授权；stdin 只接 token/api_key JSON。
外部引擎参数由 cmd/internal/hubcli 注册；三个厂商的 --*-config-dir 要求对应命令和 host 批准。Claude 固定 stream-json，Codex 默认 app-server，支持 --codex-sandbox、--codex-approval-policy；显式 exec 不接受这些策略。Pi 默认 rpc，也可显式选 exec。--default-engine 指定冷启动的新会话路由；--turn-changes 启用有界工作区保存点。
共享secretinput在open pipe收到取消时真实结束读取；不支持不可取消交互终端。
实际 listener authority 通过安全校验后装配，冷启动不请求模型/启动 MCP。
退出先关闭 transport 观察者、drain HTTP，再取消等待应用拥有的执行并关闭 stores。

## 约束
不读环境凭据、不打印/保存 secret、不接受公网/wildcard/DNS bind，无 React/HTML 兼容壳。
`--new-token` 单独生成 256-bit token，不创建目录/会话或监听。
所有真实功能与 desktop 消费同一个 product/native 配方。
受管Worker工作树需显式--git-executable与--git-host-approved；HTTP只传已拥有Worker和evidence/revision，隔离/采纳各自独立确认，不接客户端任意host path。

程序入口负责选择实际存储组件：direct显式打开后传Config.Storage；Hub明确传LocalStores/LocalMemory/LocalBindings配方。下层消费者只看共享插口，错误不触发默认后端fallback。

## 业务域清单
| 文件 | 职责 |
|---|---|
| main.go | 显式配置、loopback listener、stdin secrets、安全资源关闭 |
| main_test.go | token 单独生成、坏输入和非法引擎参数不创建DB、真实server三种CLI配置来源、默认路由、保存点/退出锁释放与无泄密 |
