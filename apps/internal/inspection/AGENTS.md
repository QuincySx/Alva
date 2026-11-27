# Inspector 分类
> 只读 native metadata 的页分类，供直接版与 Hub 的 Inspector 共用。

## 地位
应用内部实现。外部共享呈现层只接收已分类的结果，不直接依赖存储记录类型。

## 逻辑
Group 按内核审计词汇归入 LLM、Tools、Middleware 或 Other；Visible 对空值与 All 显示全部。

## 约束
分类只影响当前页的可见性，不改变查询游标、模型历史或原始 native facts。

## 业务域清单
| 文件 | 职责 |
|---|---|
| inspection.go | 记录元数据到 Inspector 页的分类与可见性判断 |
