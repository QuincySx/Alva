# Alva 历史导出与审阅记录

当前设计请直接在SmallPen Web打开 `../alva.smallpen`；聊天过程四层对照看「交互／44 聊天过程」，普通会话默认稿看22。当前设计包revision为 `073e4f7a107d333decf30d97e6480942bfa36bc3a0a6c541e16bb5d28a1d00fb`。本轮不生成静态HTML网站或新的导出交付；下面保留的39425049截图与43128审阅包是前一阶段的历史材料，不能当作当前伙伴新稿。三张工作台PNG也属于已过期的消息布局，保留各自原revision与hash；当前普通消息头像和阅读留白以SmallPen Web正本为准。现行说明见 [DESIGN](../DESIGN.md) 与 [companions SPEC](../requirements/companions.md)。

[全部正式页面](http://127.0.0.1:43128/) · [伙伴私聊](http://127.0.0.1:43128/#page-3) · [伙伴资料](http://127.0.0.1:43128/#page-4) · [群聊](http://127.0.0.1:43128/#page-5) · [群设置](http://127.0.0.1:43128/#page-6) · [开发工作台](http://127.0.0.1:43128/#page-8) · [960窄窗](http://127.0.0.1:43128/#page-9)

- [开发工作台·浅色](./01-工作台-浅色.png)
- [开发工作台·深色](./02-工作台-深色.png)
- [普通聊天·深色窄窗](./03-工作台-窄窗口.png)

以下历史审阅包revision `39425049970e085639298a982cd8cb5fa77dfdceb583396e532c7e439a061ec7`，23页／24版本、56组件／495变体、76 Tokens、167跳转；原生HTML166／167热点解析，唯一未解析仍是隐藏AddProvider。伙伴四页在该阶段按实际名册、详情和内联表单对齐；全局Sidebar保留已批准提案，APP尚未实施它。没有新客户端、业务执行或存储迁移。

以下三张前台PNG及伙伴亮暗图均由SmallPen `export png --evidence`同次产生PNG／spec／wireframe／evidence、layout resolved。来源为隔离候选包 `/tmp/alva-companions-final-candidate-20261114/alva.smallpen`；候选包先完成渲染审查，再由外部执行器将精确差异落入正式包，两包逐文件相同且revision一致。原生证据在 `/tmp/alva-companion-aligned-20261114-evidence/`；临时目录不能作为永久附件，后续修改须重新导出，不得冒用旧hash。

| 前台选择 | layout hash |
|---|---|
| 22 desktop light | `763471411b6b3322910fe7ae33ec434bedfe98c370139b0cf06c18695af05184` |
| 22 desktop dark | `2ddd5f766bea6c27151ddca4da44f3883293f6f08139cdf608c9a8fccb666d76` |
| 22 tablet dark + narrow | `de69fdf8c5e1e4ca4a34684bcba8af0332be48e16eb0198d55a9a469bd30312e` |

| 伙伴选择 | layout hash |
|---|---|
| 27-light | `b51a17c1a67341459a185fbc5e616affa22cb1c3462b0833487065ae1ce2547f` |
| 27-dark | `0c16e0ef4236ee7212822755e00122f9186ceaab84ee1ceb0741695414ea201d` |
| 28-light | `9eea18fb9c70efdcaed2f55374d78cbcdad376c4d00809802cf4f9889fcfc5d6` |
| 28-dark | `85a11cca157cd38fc056be01c8683346af544b784b864aa684bdb00cd34970d9` |
| 29-light | `4976140b72ac8c38360acdb98446d1da5f6d1e0e7735df34e1f5cd9855da8c63` |
| 29-dark | `5b3074397dc2504ff2fb76322b4ead494765e4c298b2eb810d8fe11100522fbb` |
| 30-light | `20286a2375713c5276c463aed080a4594fae9015bb4482437824d9e04e924af2` |
| 30-dark | `614a3e856bef73753cd7539633756d76183c9121967e025a97b6e127d9416e30` |

私聊为已打开／空记录／路由已确认／空输入，群为未选成员／未确认路由／空消息；28为首次私聊前编辑已有伙伴，30为编辑已有群，文件名仅保持稳定路由。姓名、工作区、路由均为示例。新建和保存不伪跳到已填好的静态对象；全部业务正本见 [companions SPEC](../requirements/companions.md)。实际控件基线与坐标在 `/tmp/alva-companion-native-alignment-20261113/`（MyGo Tester、隔离Demo、本地临时SQLite、local-fixture/no-billing、无Send／外部模型）。这不是实窗截图；标题无window的透明度、约2px的hug按钮宽差及约0.5px／行的文字度量差异已记录，不宣称逐像素一致。CUA native pipe无法启动，真实系统窗口／IME／滚动操作尚未验收。

四页＋TextArea六State的亮暗×宽窄共40组合完成，0失败／未完成、无布局发现；22条描边／禁用态对比度提醒为已接受范围，128处文字对比度跳过，不能当作全覆盖。结构0错误、5提醒；Kit／主题／画廊、architecture与伙伴本地UI测试通过。生产Go逻辑未改，真实产品状态见根 [MIGRATION](../../../../MIGRATION.md)。

复用43128服务，当前目录 `/tmp/alva-formal-review-20261111-cleaned/`；替换前内容移到 `/tmp/alva-formal-review-before-companions-20261114/`。仍保留 [Worktree展开／收起比较](http://127.0.0.1:43128/worktree-tabs/)：来源隔离revision `463194b274c641da471c365e0ddc6418d9e5f1a613af168139a131844364b236`，2页／2版本，2条箭头跳转，仅演示显隐；这是未改变范围的历史比较，不是本轮包的新导出。底部头像仍沿用已有user-round；旧archive仅代表历史。
