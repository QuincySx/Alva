# L4 · Go Extensions
> 通过 Tool、Plugin、Middleware 接入可选能力，不向 SDK 塞产品政策。

## 地位

普通能力与可选原生适配；Tool 可以直接安装，Plugin 只负责组合贡献，由 harness/产品显式注册。

## 逻辑

安全插件调用独立 sdk/agent/security 能力，工具通过真实宿主边界执行。planning、interaction、utility 的根包提供无原生依赖的普通工具，native/ 子包保留会话、Guard、审计、引用和持久化政策并复用同一实现；单点能力不被迫装配 Plugin。纯 strictjson helper 不拥有 OS/存储资源。

## 约束

无历史数据兼容桥；第三方项目规范仅通过明确启用的 compatibility Plugin 转换。未知工具不因为自报只读就获取宿主权力，配置和授权必须显式。

## 业务域清单

| 名称 | 文件/子目录 | 职责 |
|---|---|---|
| Files | `files/` | 严格文件参数、实际会话绑定、引用读取与备份写入；宿主根句柄位于 platform/host/workspace |
| Security | `security/` | 安全 wrapper、实际 Tool 值身份验证与 effect/HITL 闸 |
| Telemetry | `telemetry/` | 可选诊断编码/持久化与显式失败报告；不控制执行事实 |
| Model retry | `modelretry/` | 显式有界次数/字节/数量/总期限的同模型重试，失败流私有，完整成功流才发布 |
| Tool validation | `toolvalidation/` | 可替换默认schema校验，准备阶段拒绝与冻结执行前复核，不把依赖引入SDK |
| Skills | `skill/` | 元数据提示与按需Skill Tool，替换仓库同样执行参数/实际调用/输出/取消边界，完整正文按会话引用读取 |
| Convention compatibility | `compatibility/` | 默认关闭的 Agent Skills / 项目规则 / Claude 基础 Agent 模板转换，显式范围/来源/冻结指纹，不导入厂商授权或 runtime |
| Managed MCP | `mcp/` | 按需单 gateway、实际Tool/native authority、审批至进程收尾的owned stdio 与同会话完整脱敏 journal |
| Plugin loader | `loader/` | 安全bundle、JS/Python原生与独立WASIp1运行、同一AEP七钩子/gateway/审批/引用/取消join、有界最近消息state读取，Hub下一Turn装配 |
| Memory | `memory/` | 显式 service 替换、实际调用/严格参数与引用工具、受控 MEMORY.md 扫描与结构化笔记提取 |
| SubAgent | `subagent/` | SDK scope驱动的真实独立native子会话、直接父实际值授权与有限递归；可执行贡献/Attach返回值在child IO前校验，部分setup返回owner也收尾；运行中直接子Agent的内存快照（含尚未提交的有界回复草稿）与只停一个子Agent并等待其收尾的StopChild |
| Hooks | `hooks/` | 显式授权外部Hook与严格控制JSON、pre-intent改参、Notify取消/join、terminal Close/physical cleanup和真实输入/输出引用 |
| Diagnostics | `diagnostics/` | 显式诊断命令/可替换 Manager、严格调用与同 native 证据核对、真实 exit，不搬空 LSP stub |
| Media | `media/` | 显式原件派生、完整清单/哈希与单请求选中图/真实receipt及Tool/model完整取消/join；不自动送原件 |
| Browser | `browser/` | 七实际Tool、显式owned私有profile/启动risk/HITL，join实际Tool/事实与进程收尾，全量大结果仅引用 |
| Shell | `shell/` | 明确shell/clean env、同一真实global lease持至reap，run-owned后台stdin/output/kill、审批/管理调用取消与join、脱敏完整引用及pending_jobs快照式中断恢复 |
| Web | `web/` | 明确network opt-in、无ambient proxy/凭据、审批/risk取消、逐跳安全URL/DNS与有界原文/HTML文本引用，搜索不冒充完整SERP |
| Planning | `planning/` | 独立计划/六任务工具只消费写入函数或 TaskService，可选详情 writer；native/ 包装默认 typed 任务/DAG/CAS 与执行/引用 authority |
| Interaction | `interaction/` | Handler驱动的普通问答工具，可选引用后端；native/ 保留会话/审批分离、期限和完整 journal |
| Utility | `utility/` | 独立偏好/实时目录与 timer，可选 Schema writer；native/ 保留偏好 CAS、Guard、schema 脱敏 refs 与下一 request 消费 |
| Notebook | `notebook/` | 受管JSON cell编辑、pinned祖先与明确hash/mode冲突检查，严格参数/保护字段，不执行notebook或冒充OS hash-CAS |
