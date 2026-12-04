# 只读项目文件浏览器
> 可从任意 Go 程序显式打开一个项目目录，独立获取目录、搜索结果和预览数据。

## 地位
共享应用模块。Hub 是其消费者，从已选会话与分支取得工作区。独立调用方只需提供规范的绝对目录。

## 逻辑
用 `Open(directory)` 打开浏览器，用 `List(ctx, ".")` 列根目录，继续传入子目录可逐层展开。`Index(ctx)` 一次读取有界的名称索引，调用方可缓存它，用 `Match(index, query)` 按文件名优先筛选。预览时先 `Pin(ctx, path)` 观察文件版本，再 `Read(ctx, file, 0)` 获取首段；有后续数据且未达上限时，传入上一页的 `NextOffset`。`IsMarkdown` 按文件名或媒体类型识别文档。原始字节通过 `ReadBytes` 显式读取，分页保留完整字节范围。`InspectBinary` 从文件首段识别 PNG、GIF、JPEG、WAV、ZIP、GZIP、PDF 与 SQLite，并返回已读字段的字节范围。用毕由调用方等待在途操作结束并 `Close()`。

宿主可提供已取得的改动与删除路径，将状态叠加到列表和索引。Hub 负责 Git 授权与查询、会话身份、标签持久化、点击/双击、渲染和跳转。浏览器可在没有任何这些服务的情况下工作。

`ReadImage` 用实际文件签名解码 PNG、JPEG、GIF 首帧、静态 WebP、BMP、TIFF 首图，输出保留透明和宽高比。SVG 继续使用源码预览。`ReadMedia` 输出通过容器头验证的完整本地播放快照，支持 GIF、WAV、AVI、MP4/MOV/M4A、WebM、Ogg、FLAC、MP3 和 ADTS AAC。MP4/MOV/M4A 要包含样本数据，拒绝 QuickTime 引用及外部数据引用。具体编解码支持由播放器提供。

## 约束
目录每层最多列 5000 项，搜索扫描上限为 4096 个节点，预览每次最多 64 KiB、累计至 1 MiB。二进制头解析最多检查首段 64 KiB，只读取已取得的字节。保留受保护路径约束、跳过范围、取消和文件变动检测。绑定文件记录的是观察到的元数据，所读内容仍须按当前目录和版本复核。

图片预览限制为 20 MiB 编码输入、8192 像素单边、1600 万像素，并缩至最长边 1024 像素。图片解码同时只执行一项，检查读取和操作边界的取消。媒体快照上限为 128 MiB，GIF 上限为 20 MiB。图片和媒体复用同一个已验证的文件句柄获取快照，完成后复核文件和项目目录身份。

## 业务域清单
| 文件 | 职责 |
|---|---|
| browser.go | 打开显式项目、固定根目录、释放句柄 |
| list.go / index.go / match.go / browser_test.go | 单层枚举与排序、索引预算、路径和文件名匹配、根目录变动与取消 |
| read.go / read_test.go | 文件版本、按需分段读取、文本与二进制分类及预览上限 |
| binary.go / binary_test.go | 从有界字节前缀识别格式并报告头字段与偏移，覆盖截断与无效输入 |
| image_diff.go / image_diff_test.go | 比较原始分辨率的像素与存在区域，生成修改前后及变化区域；缩小显示仍标记单个变化的像素。 |
| image.go / image_test.go | 光栅格式识别、安全解码预算、静态画面缩放与真实图像验证 |
| media.go / media_movie.go / media_test.go | 本地媒体容器检查、视频和音频附件快照的播放验证、共用大小限额与外部电影引用拒绝 |
| snapshot.go | WithPinnedFile 向同步文档预览借出已复核的只读描述符。 图片与媒体共用的受保护单句柄读取、取消与版本复核 |
| compiled.go / compiled_test.go | 按名称或魔数选择编译产物阅读，解释 ELF、Mach-O、PE、Java 类、WebAssembly 和 ISO 等已验证的头字段 |
| changes.go / changes_test.go | 叠加外部改动路径、还原删除项的目录层级、按改动范围筛选 |

| image.go | DetectFileMediaType 供草稿捕获与项目预览共享文件头识别；DecodeImagePreview 可有界解码调用方已验证的产物快照 |
