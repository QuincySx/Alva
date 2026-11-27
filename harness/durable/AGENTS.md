# L5 · Optional durable waits
> 可插拔存储的挂起、外部结果交付与明确继续，不给内核添加业务状态机。

## 地位
可选 harness Controller/Plugin；复用普通 Tool、typed middleware 与 SDK Agent。direct CLI 可由 `--durable` 显式接入，默认仍不启用；
Hub的Alva配方由共享bootstrap接入，UI/HTTP通过产品Service保存结果/继续同一个Turn。只 `MemoryBackend` 的运行不具备重启耐久性。

## 逻辑
Backend 四个端口：实际 Log、独占 Claim、Load、原子 CAS Commit（状态与结果消息同事务）。
`Start` 从 idle 开始；提交外部请求或遇到耐久审批/问题后，等实际 Agent hooks/Flush 退出才提交 waiting，
返回 `Outcome.Suspended`，不发成功/失败终态。`Resolve` 核对当前会话请求 ID、完整 payload binding、期限和类型。
`Resume` 原子记录一次结果投递及 running，再以真实 SDK 继续；提交后崩溃保持 running/interrupted，拒绝自动重放。
`Abandon` 是检查事实后的明确宿主操作，不证明外部工作已取消或副作用已回滚。

审批由正常 `security.ApprovalHandler` 消费，同会话/工具/效果与参数严格匹配，在实际执行前持久消费一次。装配可对明确的、按解析 JSON 值执行的工具实例安装 `JSONApprovalMiddleware`。原参数 SHA256 保持为审阅证据；同一批受信实例的后续调用可以按完整 JSON 对象的规范化 SHA256 匹配。变化的字段、字符串、数组顺序或数字词法仍要求新审批，重复字段、大小写折叠冲突与非对象只使用原始字节绑定。
恢复不直接重跑旧工具，交付说明指导模型需要时以相同参数值明确发起新调用并核对执行回执。问题实现普通 `interaction.Handler`，
选项/自由文本在 Resolve 时验证，和权限审批完全分开。`await_external` 只提交请求数据，不启动外部任务或授予能力。
已知依赖构造注入；Bus 的 `*Controller` 只证明 Agent 实际注册的是同一个 Controller，缺失时在 IO 前拒绝。

## 约束
快照 schema/version 1；最多16个待办和16个一次性决定、256KiB状态、32KiB请求、16KiB结果，期限最多24小时。
未知版本、绑定损坏、过期、陈旧 revision、不同答案或不完整收尾显式失败。存储错误不自动重试。
等待可正常退出进程，不持有 goroutine；外部任务的启动、幂等和物理取消由显式宿主 owner 负责。
有状态字段/结果采用自有 namespace 的 extension facts，不改变 L1 的 outcome enum 或默认循环。
传入的 Agent 必须使用 Backend 的实际 log 和本 Plugin；产品入口必须消费 `Outcome` 才能展示挂起。

## 业务域清单
| 文件/子目录 | 职责 |
|---|---|
| state.go | 窄 Backend、版本化状态/请求/结果、规范化绑定与暂停信号分类 |
| controller.go | 独占 Start/Resume、实际运行绑定、>4 KiB 交付结果参考投影、Resolve/Abandon；Config.References 可选或从 Backend.References() 发现 |
| adapters.go | 有效期/选项校验、一次性精确审批与问题恢复 |
| approval_json.go / approval_json_test.go | 注册实例与实际 session/run/call 的规范化参数绑定，原参数保留及歧义输入回归 |
| tool.go | 无外部副作用的 await_external 数据提交工具 |
| memory.go | 明确 volatile 的同日志原子内存 reference backend |
| controller_test.go | 真 SDK 等待/继续、审批边界、问题、过期与未知版本验收 |
| journal/ | 共享事实插口之上的耐久适配与真实多进程崩溃验收；不选择数据库 |
