# Product design artifacts
> Versioned design packages and their implementation contracts.

## 地位
Product UI design lives outside SDK and runtime code. These artifacts describe target behavior, not platform acceptance.
## 逻辑
Each project owns one current DESIGN.md, editable design packages, CLI authoring inputs and revision-bound review evidence.
## 约束
Respect the chosen authoring tool. In the current SmallPen HTML package format its files are the source: `pages/` are edited as files, while in this project `tokens.css` and `components/` are generated through `source/build_next.py` from the Python authoring sources. Do not add repository maps inside a package. Read App edits before regenerating. Prototype navigation is not execution or permission authority.
## 业务域清单
| 路径 | 职责 |
|---|---|
| alva/ | Formal design package with the 01 产品界面 canvas, a [settings redesign and business review](alva/设置重设计-业务与页面.md) and its navigation prototype: shared Tokens, UI typography, pinned Lucide icons, editor menus/voice/lifecycle states and product/settings/model/companion pages; native HTML review workflow, CLI pitfalls and Go/HTML ownership plan. The old wireframe and draft canvases left the maintained package on 2026-11-11 (recoverable from git `47f6f5cc`) |
| eval-c03/ | Coding C03 v1 的独立 Go 样例、候选工作区与本地判题校准。 |
