# Shared chat presentation
> UI 线程内的聊天状态与 MyGo 控件，不拥有运行、会话或订阅。

## 地位
由 direct 与 Hub 页面共同使用；框架文件受 desktop build tag 保护。Inspector 分类只读 native metadata，不创建存储 owner。
## 逻辑
Model 按实际准入、观察与终态更新；默认保留 64 行，direct 耐久页面显式选择 128 行。AttachRun 只重绑已存在运行的观察高水位，不生成消息或清空草稿。NativeView.Build 包含共享状态与错误；BuildChat 提供原生输入区，BuildMessages 提供全宽滚动，默认居中 760 阅读布局。可选 MessageMaxWidth/AlignMessagesStart 只改变产品阅读列，值在注册虚拟回调前捕获。两者共用同一个有界列表、Markdown 和阅读锚点。上滚离开尾部时在视口底部居中浮出 Kit JumpToLatest；胶囊点击后恢复列表跟随，周围仍可操作消息。BuildMessages 可选 RenderMessage 只替换产品行的呈现，返回 false 继续共享 Markdown；MessageGap 仅允许产品覆盖其行距，零值保留 16，BuildChat 用 8。VisibleRows 只读转发上一帧可见首末行，供产品在接近顶部时分页加载；ScrollToRow 只请求把某一行完整滚入视口（产品跳到某张卡片）；Key 保证上方插入时可见行不动。
## 约束
不依赖 direct/Hub/harness/host/engine，不读取凭据或自动调用模型。Stop 只调用所属产品提供的回调；显示停止需等待真实终态。列表虚拟化并保留阅读锚点，字段与事件只在 UI 线程访问。产品诊断字段留在产品 wrapper，不导出可变内部 ListState 或序号。
## 业务域清单
| 文件 | 职责 |
|---|---|
| model.go / model_test.go | 草稿、稳定消息、有界保留、观察重绑与迟到结果拒绝 |
| view_desktop.go / view_desktop_test.go | MyGo 输入/IME、带可访问名称的 Send/Stop 图标、共享虚拟列表/阅读锚点与Markdown；视口底部的浮动跳转恢复跟随；独立BuildMessages默认居中760、支持产品最大宽度与起始对齐、随主题及系统缩放的正文与可选产品行renderer，VisibleRows只读可见行、ScrollToRow跳到某一行 |
| inspection.go | 当前 metadata 页的 LLM/Tools/Middleware/Other 分类，不改变查询或事实 |
