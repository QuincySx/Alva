# 横向支撑 · 底层宿主原语
> 不进入可移植 SDK 的显式宿主能力。

## 地位

协议、工具与资源 owner 可显式消费；与 platform/host 的 Agent 执行/审批所有权分开，不决定产品授权或读取用户全局配置。

## 逻辑

process 提供自有进程组/真实回收，media 提供显式字节派生与播放，loopback/strictjson/secretinput 提供有界本地传输、序列化边界与输入原语。调用方继续拥有执行、审批、存储和关闭顺序。

## 约束

子进程清空继承环境，仅允许安全 PATH/locale 与显式配置；未实现的平台能力必须明确拒绝。共享原语不隐式启动模型/进程，也不把 low-level I/O 当成产品执行权威。

## 业务域清单

| 名称 | 文件/子目录 | 职责 |
|---|---|---|
| Owned process | `process/` | 明确argv、清洁环境、自有进程组/真实cleanup与有界原字节流framing |
| Native document preview | `document/` | 显式只读PDF的系统PDFKit独立worker 和 Quick Look 工作簿单元格读取；512页/2MiB文本/30s与真实ownedPID内存watchdog，取消join，不执行文档脚本/OCR |
| Explicit media | `media/` | 原字节有界真实派生和完整来源，不自动向模型投递 |
| Local dictation | `speech/` | 显式macOS设备许可、仅系统本地识别及独立Stop/Cancel真实回调收尾，不写录音或发送模型 |
| Loopback HTTP gate | `loopback/` | 共享numeric Host/Origin/256-bit Bearer，不引入Hub/协议/执行政策 |
| Strict JSON | `strictjson/` | 共用 Unicode/重复键/深度/DTO 精确字段校验，适用于 portable 工具/配置/协议，不读取 HTTP 或 OS 资源，传递依赖限标准库与 SDK |
| Secret input | `secretinput/` | 命令stdin有界读与真实管道取消，无后台secret reader |
| Windows file line input | `lineinput/` | sole-reader文件/pipe逐行可取消、无readahead，不决定REPL/审批或secret政策；console明确unsupported |
| Terminal text | `terminaltext/` | direct/Hub CLI共用的纯C0/C1显示转义，不更改模型/执行参数或原始历史 |
| Keychain | `keychain/` | 系统钥匙串小密钥（darwin Security.framework通用密码项，Exists只查属性）；其他平台ErrUnsupported，不回退明文文件 |
| Private filesystem | `privatefs/` | 独立EnsureDir/OpenFile；Unix UID/mode/link与Windows DACL/handle检查，不带SQL依赖 |
