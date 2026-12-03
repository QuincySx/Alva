# SmallPen CLI 使用指南（新格式）

## 原生对齐进行中 · 2026-11-15

当前保存稿revision `073e4f7a107d333decf30d97e6480942bfa36bc3a0a6c541e16bb5d28a1d00fb`；31增加聊天字号、阅读间距与本窗预览，复用SettingRow，不增加Token／组件／配置轴。共享Switch的可操作Off轮廓沿已有secondary语义强化，Go Kit同步。普通聊天的四层过程与左对齐阅读列、Worktree可选会话层正在接入原生，业务正本见requirements；自动化与伙伴／群组本轮延期。 可操作单选／复选框的浅色轮廓沿既有controlBorder由#929AA9调整为#818B9C（白底3.44:1，subtle底3.18:1），深色值、Token数、组件轴不变；Go Palette从同一源导出。SmallPen数据／PNG、Go无窗口、真实系统窗口和Codex账户联调分别记录，不能互相替代；最终交付回执以MIGRATION为准。

> 对象：已安装的稳定版 `@smallpen/cli 0.2.0`（`smallpen version` 核对），读写 `alva.smallpen`。更早的 JSON 格式包（`alva-foundation.smallpen` 和第一版 `alva.smallpen`）已被 SmallPen 废弃，并于 2026-11-09 从仓库删除，可在 git 提交 690c4525 找到；旧版 alpha.18~21 的命令（`page draw`、`project show` 等）已不存在。

## 当前审阅方式 · 2026-11-14

用户明确要求在当前设计文稿中查看：聊天过程四层对照保存为交互／44 聊天过程，普通会话默认页仍是22。交付时直接告诉页号；不以单独图片、包外draft或静态网站代替文稿内审阅。

用户在SmallPen Web实时查看现行alva.smallpen，默认直接修改该包，让Web端同步；不主动导出静态HTML审阅网站或新开服务。需要试版时使用隔离副本，原生PNG／spec只作内部QA；通过后再次changes核对源包，再把已核对的页面差异写回。只有用户明确需要导出交付时才另做HTML审阅包。当前伙伴27–30为新视觉提案，APP尚未实施，见 [companions SPEC](./requirements/companions.md)。

页面27／28当前名为“智能体会话／智能体配置”，名册分组为智能体／群聊；请使用当前页面文件路径及companions SPEC，不把历史的“伙伴私聊”名称重新加回。

## 组件修改未联动时先查这里 · 2026-11-15

聊天页21／22（含窄窗）／27／29／40与44共同消费当前组件。通用外观改design_system.py／composer_states.py；页面只改内容、状态、可见性和必要的组合尺寸。Editor、Prompt、Send不再重复通用paint／字号，摘要绑定现有control-row，正文与外层间距规则在home-composer维护，不新增一套页面Token。

发现修改未生效时，依次查页面是否有同名部件覆盖、作者定义是否被末尾recipe覆写、生成HTML是否真的输出目标属性，再查实际渲染。既有生成器曾在副本基底和变体丢掉fill／stroke／radius／shadow；COPY_KEYS已修复，不能再靠页面class绕过。副本paint与副本内部布局不同，后者仍服从组件定义及CLI支持的尺寸约束。运行build_next.py --check、smallpen check及真实页面渲染，不将生成器自洽等同于已验证paint继承。

## 先加载 Skill，再看帮助

```sh
smallpen help skills --json          # 返回 smallpen-ui-design/SKILL.md 的路径，读它
smallpen help rules start --json     # 规则索引；按需读 format、classes、tokens、components、themes
smallpen schema command view --json  # 单个命令的参数
```

Skill 管流程，本项目的风格、组件和业务取舍仍以 `DESIGN.md`、`COMPONENTS.md` 为准。命令参数以当前 `help`/`schema` 为准，不凭记忆。

## 包长什么样

```
alva.smallpen/
  index.html       包名、包 ID、主题默认值（<html data-appearance="light" data-viewport="desktop">）
  tokens.css       Token、主题、@font-face
  components/*.html  每个文件一个 <sp-component>：共享元素 + <sp-variant when="Kind: A; State: B">
  pages/<模块>/<页面>[.mobile|.tablet].html   页面：23 张 / 24 个文件，是包自己的正本，直接编辑（22 号的 .tablet 是 960 窄窗，不是平板设备）
  assets/fonts/    TTF 字体（Alva UI Sans SC、JetBrains Mono、Alva Interface Icons）
```

规则要点：只写 Tailwind v4 类，没有 `style`、`<style>`、`<script>`；元素用 `data-name` 命名，同级不重名；Token 是 `tokens.css` 里的 CSS 变量，前缀定类型（`--color-`、`--size-`、`--spacing-`、`--radius-`、`--border-`、`--shadow-`、`--text-`、`--font-`、`--font-weight-`、`--type-`、`--flag-`、`--string-`、`--opacity-`），类名是去掉前缀的名字（`--color-accent` → `bg-accent`、`text-accent`、`border-accent`）。没有 number 类型：`line.*`、`motion.*` 用 `--string-*` 携带。包与包不共享组件。

## 作者入口：不要手改组件 HTML

`alva.smallpen` 的 Token 与 56 个组件由 `source/build_next.py` 从 `design_system.py` 的 Python 定义生成（并叠加 `shell_deltas()` 里的原生外壳结构）。改设计 = 改 Python 源，再运行：

```sh
python3 -I docs/design/alva/source/build_next.py     # 更新有变化的组件、Token 和字体，并记录生成哈希
python3 -I docs/design/alva/source/build_next.py --check   # 只比对：包与生成器不一致就失败（Go 测试在 CI 上也跑它）
smallpen check docs/design/alva/alva.smallpen --render
```

页面不由生成器产生，直接编辑 `pages/` 下的 HTML，改完按范围复核：`smallpen check PKG --render --page "工作台/21 新任务" --theme appearance/dark` 这类点名组合最省时间。`--platform` 选的是页面版本（结构，例如 `desktop` 或 `tablet`），`--theme` 只换 Token 取值（appearance/viewport 组）；两者不要混用。22 号的正常组合是 `desktop` 页面版本配 `viewport/desktop`，或 `tablet` 页面版本配 `viewport/narrow`。

## 历史伙伴模块对齐 · 2026-11-14

正式包revision `39425049970e085639298a982cd8cb5fa77dfdceb583396e532c7e439a061ec7`；原43128入口中的27–30对应私聊、资料、群聊、群设置，详见 [exports](./exports/README.md) 与 [companions SPEC](./requirements/companions.md)。只同步现有伙伴主区；全局Sidebar仍保留前轮批准的提案，产品Go不变。

空的实例`<p data-name="Value"></p>`会保留组件的原示例文字，不能用它清空继承内容。无文字的固定TextArea可隐藏Value；Input.Select必须保留Value的fill槽，使用零宽占位清空可见文案，不能直接hidden导致尾部箭头跑到左侧。零宽字符只是静态绘图占位，不是运行端字段值。截图后同时核对spec的实际内容、尾部图标位置与同帧bounds；不要仅因数据检查通过就宣称对齐。

## 当前Worktree可选会话层 · 2026-11-13

当前说明见 [DESIGN](./DESIGN.md#当前worktree可选会话层--2026-11-13)。正式稿默认收起，Worktree行尾箭头按需展开同一顶部Tab集合；父级视图控制独立展开状态，复用TreeRow的子节点可见性惯例，不为多行开关增加全局Sidebar配置轴。NavItem.Depth用Root/Child/Grandchild三层、既有8/16/24标尺与State变体。组件56、变体495、Token76；正式检查0错误、5提醒。临时可点击比较只在隔离副本添加两页，通过命名部件覆盖和原生prototype跳转导出，不保存额外正式页面、不模拟真实业务。两个包的revision、选择及证据分别见 [exports/README](./exports/README.md)；勿把副本图当正式包原生导出。下方旧revision保留各自日期的含义。

## 短消息hug与长文检查 · 2026-11-14

当前CLI不允许在hug轴上叠加max-w；w-fit气泡加w-fit文字能收拢短文，却不会自动按父宽换行。已用960宽长文本draft复核：会得到content_overflow／outside_root；把子文字改w-full而父仍w-fit会被layout_not_in_app拒绝。不要把短句通过当成长内容自适应已完成，也不要按每条字符串计算固定像素宽来掩盖。

现行五个会话稿展示短文hug（气泡和文字都w-fit）；包外长文draft明确用w-full／max-w-[560px]和w-full文字，在实际窄宽检查换行。二者是同一个内容自适应规则的代表，不新增全局尺寸轴。生产实现须由原生布局／文本测量在可用宽度内实现内容适宽并封顶，不能照抄静态短文的无界hug。其自动切换与更多窗口宽度仍需真实实现验收；业务视觉规则以home-composer为准。

## 编辑后必须 `check`

```sh
smallpen check PKG                      # 通过的文件成为“已接受版本”，有错的文件被拒绝并列出
smallpen check PKG --render             # 另查文字放得下、越界、重叠、对比度；--page/--component 缩小范围
smallpen check PKG --revert [--file F]  # 把被拒绝的文件退回已接受版本
```

`check` 会写入“已接受版本”状态，只对要接受的新包运行，不要在别人正在 App 里打开的包上乱跑。`--all-themes` 耗时很长（超过 2 分钟），需要时放在能等待完成的地方。

警告与渲染问题分开阅读：`check --render` 的发现不会让检查失败，但要逐条判断。2026-11-11 清理后 revision `0ad84409` 的数据检查为 0 错误、4 条重复原始值提醒；当前审阅入口见 [DESIGN](./DESIGN.md#当前正式稿与清理复核--2026-11-11)。以下是在清理前 revision `420a6c06a` 的历史渲染范围，不能套用到任意当前目标：

- 不带 `--theme` 的默认作用域（`appearance/light + viewport/desktop`，554 个目标）：78 条 `low_ui_contrast`，没有越界或断词；另有 60 条 `repeated_raw_value` 提醒：41 条在 `00 工作台线稿`、19 条在 `旧视觉草稿（暂不评审）`，按值是 33 个颜色、11 个字体、10 个间距、6 个圆角的重复字面量。保留的线稿与旧视觉草稿本来就带这些原始值，本轮不扩 Token、不改设计；它们不是错误。（此条目标数按 2026-11-11 清理前的 72 页包统计，属清理前历史记录；清理后这两个 canvas 已移出包。）
- 加 `--all-themes` 后是 216 条 `low_ui_contrast`（78+78+30+30，明暗 × 宽窄）加上 10 条排版发现：8 条 `content_overflow` 与 2 条 `text_word_split`，全部只发生在 `工作台 / 22 对话与面板` 的 **desktop 页面版本被强行套上 `viewport/narrow`** 时。22 号真正的窄窗版本是 `22 对话与面板.tablet.html`（body 写死 960），所以不要把 `--all-themes` 的结果说成“所有组合都干净”。
- 上述历史整包作用域跳过 `text-contrast` 1889 处（需要不透明纯色文字且祖先背景无混排）；具体数量随目标而变，跳过属于覆盖缺口而不是通过。

对比度那部分（只靠描边的控件低于 3:1）已由用户决定接受，见 `AGENTS.md` 与 DESIGN.md 的对比度取舍；不要为此改 Token 或组件描边。

## 看设计：spec、wireframe、PNG

```sh
smallpen view PKG --components --as text --limit 100 --stdout     # 组件目录：名称、轴、变体数
smallpen view PKG --component Button --variant "Kind: Primary; State: Default; Content: Text" --as spec --stdout
smallpen export PKG --component Button --format png --output DIR/Button   # 全部变体一张图，透明底
smallpen export PKG --component Button --format png --evidence --output DIR/Button  # spec + wireframe + PNG，同一次布局
```

- spec 给实现用：约束（`h-fit`、固定值）、Token 来源、覆盖项；按约束实现，不照抄解析出的像素高度。
- PNG 看外观；wireframe 看结构。三者用 `layout.hash` 对齐。
- 结果超过 8 KiB 会落到临时 `resultFile`，30 分钟后清理；要保留就用 `--output`，或加 `--stdout`。
- `export` 只写你指定的 `--output`，不会改包。

## 不保存样例页面的预览（drafts）

想试一个组合又不往包里存页面时，把完整页面文件写在包旁边的 `drafts/` 目录（或用 `--draft -` 从标准输入喂文本），包本身不会保存草稿：

```sh
smallpen check  PKG --draft drafts/Trial.html --render   # 用包的 Token/组件绘制并检查，不成为页面
smallpen view   PKG --draft drafts/Trial.html --as png   # 需要时用 --theme / --scale 选择预览
smallpen export PKG --draft drafts/Trial.html --format html --output DIR
```

方向确定后再把文件移到 `pages/` 下并 `check`，它才成为页面。证据留存用 `export --format png --evidence`（同一次布局给出 PNG/spec/wireframe 与 JSON evidence，`--output` 是不带扩展名的前缀）；Review 记录 revision、页面版本/变体、显式主题与 `layout.hash`。

## 文字对齐与原始值

- 对齐先约定对象再测量：需要居中的行或图标槽在组件里写 flex 的 `items-center justify-center`；要让文字盒内部居中用 `text-center`。不能指望 hug 样本刚好没有剩余空间；flex 子级默认 shrink，多个 `w-full` 文本在同排不会自动平分剩余宽度，要按语义给可伸缩的那个 `min-w-0 w-full`。上下留白用相等的 `pt`/`pb`（或对称 `py`），不加视觉补偿偏移。
- 同一区块的 padding／gap 用 `design_system.py` 的 `block()` 复用标尺，不再为每个区块建 Token；重复出现的原始值会被 `check` 报 `repeated_raw_value`，是同一个设计决定就命名 Token，用一次可以留字面量。
- 生成器会把 hug 父级上非法的 `w-full` 子级改成 `w-fit`，包内不要手改这条结果。

## 页面、原型与需求

- **canvas**：页面 `<body data-canvas="01 产品界面">` 分组；当前包只有一个 canvas `01 产品界面`（23 页 / 24 个文件）。旧的 `00 工作台线稿`（15）与 `旧视觉草稿（暂不评审）`（34）已于 2026-11-11 移出维护包，可从 git `47f6f5cc` 找回。
- **原型**：起点是 `<body data-flow="名称">`（每个 canvas 一个，当前即 `工作台 / 21 新任务`），跳转是元素上的 `data-click="模块/页面"`，返回是 `data-click="back"`。连线只在同一个 canvas 内有效，当前 144 条 `data-click` 都落在存在的 `01 产品界面` 页面上（清理前为 3 起点 / 601 连线，属历史记录）。组件实例内部的部件要链接时，写在 `<sp-use>` 里对应的覆盖元素上。守这条的是 `TestDesignPagesAreStructurallySound`（`apps/ui/kit/theme/design_sync_test.go`）：它只保证结构（每个页面有 canvas、每个 canvas 恰好一个 `data-flow` 起点、连线落在同 canvas 的页面、需求文件里的 `pages/...` 存在），数量只记录不断言。
- **窄窗**：`--theme viewport/narrow` 只换 Token 值（宽 1024）；整页布局不同的才另写文件。22 号的 960 窄窗是 `22 对话与面板.tablet.html`，body 写死 960。
- **需求与标注**：新格式没有这两个对象。7 份需求在 `docs/design/alva/requirements/*.md`（正本），每条列出绑定的页面文件和 `data-name` 链；绑定过的页面顶部有一行 `<!-- 需求与标注见 … -->`，App 保存时可能丢掉这行，不影响正本。
- **来历**：这些页面由旧 JSON 包一次性转换而来（转换脚本已随旧包删除），现在页面就是包里的正本，直接编辑。

## 给应用代码导出 Token

```sh
smallpen token list PKG --limit 100 --stdout          # 类型、值、每个主题选项的值（values）
smallpen token export PKG --format json --by appearance --output DIR   # 每个选项一份完整文件
```

Alva Kit 的管线是 `source/export_tokens.py`：调用 `token list`，用 `source/token_names.json` 把 CSS 名映射回 Kit 名（`color-on-accent` → `color.onAccent`）。Token 和组件清单都通过校验、两次 CLI 回执的 revision 一致后，一次替换 `apps/ui/kit/design.json`。重复导出相同内容会保留文件修改时间。包里出现表外的 Token、类型不符或缺 Token 都直接失败，不静默跳过。派生 Token（`type-*` 字体组合、`opacity-*`）不进 Kit。

页面实例继承组件自己的尺寸，例如 `IconButton` 的 `control.icon` 和 `Tab` 的 `control.row`。页面拥有的布局引用同角色的 Token，例如 `h-header` 和 `w-panel`。有意改变共享约束的实例在对应需求或页面注释里写明原因。Hub 从 `theme.Apply`、`theme.Of`、`theme.RegisterFonts` 和生成的尺寸常量读取这套值，窗口偏好在应用主题后叠加。

新增或退役 Token 时，在设计源里记录语义和消费者。先查已有组件、标尺和派生组合。值相同的角色按用途决定是否合并，例如 28px 图标动作与 28px 导航行有各自的尺寸约束。

| Token | 消费者或保留依据 |
|---|---|
| `font-icons`、`font-mono`、`text-*`、`line-*` | SmallPen 的 `type-*` 组合读取基础字体和排版标尺。Kit 与 Hub 使用生成的正文、代码和控件排版值。 |
| `size-panel`、`size-header` | 22/59 系列布局与 Hub 右栏默认宽度、工作台页头。SmallPen 右栏支持 432px 与 320px 两种主题宽度。 |
| `color-sidebar`、`color-scrim`、`motion-normal`、`motion-spinner` | Kit 侧栏、Kit 与 Hub 遮罩，以及原生过渡和加载动画。SmallPen 的未使用报告按稿内直接引用统计。 |
| `type-subtitle-strong-lh1` | 设计生成器保留的紧凑小标题排版组合，当前页面无直接引用。 |
| `flag-motion-reduced` | 导出表中的预留项，当前没有运行时消费者。原生减少动效来自应用偏好和系统偏好。 |

## 设计稿对照

```sh
python3 -I docs/design/alva/source/export_design.py DIR [组件名 ...]   # DIR/<组件>.png，全部或指定
ALVA_KIT_DESIGN_DIR=DIR go run -tags desktop ./cmd/alva-kit-gallery        # 每页“设计稿 | 实现”两列
```

PNG 只留在本地，不提交。

## 接手清单

1. `smallpen help skills --json`，读 Skill；读 `DESIGN.md` 对应章节。
2. 改 Python 源 → `build_next.py` → `check --render` → 需要时 `export_design.py` 看 PNG。
3. 改了 Token 或组件目录：`python3 -I docs/design/alva/source/export_tokens.py` → `go generate ./apps/ui/kit/theme ./apps/ui/kit/icon` → `go test ./apps/ui/kit/...`，JSON 与生成文件同一次提交。
4. App 里保存过的改动是设计事实：先 `smallpen changes PKG --since REVISION`（每次读取都会报告 revision）再改，不要用生成器覆盖。生成器用 `source/generated-files.json` 检查上次生成的内容。遇到组件冲突时，先将要保留的 App 改动同步到 Python 源，再运行生成器。提交生成物时一并提交哈希文件。

## 设计原则（沿用）

极简、克制、有少量细节；辅助文案只留影响选择的信息（来源、作用域、生效时机、权限边界、错误与禁用原因）。内容默认随内容定高（`h-fit`），高度 Token 只给有意的共享约束（控件 32、图标动作 28）。内容变化用实例覆盖，不为文案或记录增加变体；Token 组合表达数值差异，只有局部结构差异才用组件变体。包内 `w-full` 不能用在 hug 的父级上，生成器会自动把这种子级改为 `w-fit`。
