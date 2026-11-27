# 应用内部共享实现
> 多个应用模块共同使用的实现细节。

## 地位
只对 apps 下的包开放。

## 逻辑
项目文件浏览器与 Hub 的附件引用共用同一套目录打开规则和元数据遍历。

## 约束
应用自行决定读取哪个工作区，管理会话与观察生命周期。

## 业务域清单
| 目录 | 职责 |
|---|---|
| [projectpath/](./projectpath/AGENTS.md) | 规范相对路径、固定明确目录、有界广度优先扫描 |
| [inspection/](./inspection/AGENTS.md) | Inspector 页分类与可见性，供直接版与 Hub 共用 |
| [steering/](./steering/AGENTS.md) | 运行中补充消息：经运行准入适配 harness PendingService |
