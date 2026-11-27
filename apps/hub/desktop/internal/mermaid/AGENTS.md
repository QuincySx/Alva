# L7 · Mermaid 原生预览
> 将有界的 Mermaid 图定义转换成原生消息流位图。

## 地位

仅用于 Hub Desktop，调用方拥有排程、有界缓存和源码回退。模型给出的源码由消息原件保存。

## 逻辑

使用固定 MIT 模块 `github.com/zkrebbekx/go-mermaid` 的纯 Go 解析和布局。配色与字体取自 Alva Kit，饼图分类颜色由消息流传入。用静态 SVG 属性调整默认节点、分支、边标、时序和饼图细节。MyGo 在后台栅格化，位图与原始 DIP 尺寸一起返回。

## 约束

不加载 WebView、脚本、进程或网络。丢弃流程图的 `click` 和 `%%{…}%%` 配置指令，SVG 仅接受固定图元与本地箭头引用。每图限制 8 KiB 源码、流程图展开边数、packet 的位范围、512 KiB SVG、4096 DIP 画布边及 2 Mi 像素，常规图以 2× 像素密度渲染。组合状态图、未识别语法或超限时返回错误，界面可查看原文。

## 业务域清单

| 文件 | 职责 |
|---|---|
| `render_desktop.go` | 输入预算与离线解析、校验静态图元、MyGo 原生位图转换 |
| `style_desktop.go` | Alva Kit 明暗主题、静态图元样式与分类颜色 |
| `flow_desktop.go` | 将已有分支连线接到菱形轮廓，给常见折弯的短标签留出位置 |
| `render_desktop_test.go` | 流程图分支与自定义样式、中文标签、时序图、饼图、明暗、离线指令与预算回归 |
| `LICENSE.go-mermaid` | 固定渲染模块的完整上游 MIT 许可 |
