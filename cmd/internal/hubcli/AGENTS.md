# Hub 命令行外部引擎参数
> 三个 Hub 入口共同使用的启动参数与快照映射。

## 地位
cmd 私有的 Hub 装配辅助，消费 bootstrap.ExternalEngine。

## 逻辑
按宿主选择的 EnginePlugin 注册命令、配置目录、传输及批准参数（内置 Codex、Claude、Pi、Antigravity ACP/CLI）；校验显式 flag 组合后生成冷快照。bootstrap 负责校验配置目录和创建 adapter。

## 约束
只由 alva-hub、alva-hub-desktop、alva-hub-server 使用。解析参数不读取目录、凭据或启动命令。

## 业务域清单
| 文件 | 职责 |
|---|---|
| external.go | 注册参数、校验对应命令与协议策略、构造已获准的外部引擎快照 |
| external_test.go | 自定义引擎参数、冷快照及无部分注册的失败路径 |
