# L7 · Hub Desktop 内部呈现
> 只供 Hub Desktop 使用的窗口内能力。

## 地位

此目录内的 Go 包由 Hub Desktop 装配。

## 逻辑

图表静态渲染交给 `mermaid`，窗口继续拥有消息内容块的呈现和状态。

## 约束

内部包不读取或修改会话事实，不进入 SDK 公开面。

## 业务域清单

| 子目录 | 职责 |
|---|---|
| `mermaid/` | 离线解析、布局并以 Alva 明暗主题转换 Mermaid 为 MyGo 原生位图 |
