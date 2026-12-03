# Design authoring
> Python model of the design system, the generator of alva.smallpen and the Kit review helpers.

## 地位
Offline design tooling for docs/design/alva/alva.smallpen; not Go code, not a runtime dependency. The JSON-format authoring scripts of the earlier packages were deleted on 2026-11-09 (git history, commit 690c4525).
## 逻辑
design_system.py is the Python model of the shared Tokens and 57 components the Kit follows. build_next.py resolves every component combination, writes the first combination as the shared element and each distinct difference as an `<sp-variant>` (axes that do not matter are dropped from `when`), restates a copy when its props or overrides change, and writes Token CSS names derived from the Kit names. `shell_deltas()` applies the native-shell structure (Icon.PanelLeft, PageHeader.Navigation and system reserve, SettingsNav title row, resource tab bar without a shared More action); the model was also corrected to the values the saved design and the Kit agree on (control padding 8, Tab height 28, MenuItem padding, TextArea padding, transparent CompanionRow, bordered ResourceRow, Sidebar fill and gap). Number Tokens (line.*, motion.*) travel as string Tokens because SmallPen has no number type; typography composites (`type-*`) and opacity Tokens are derived and not part of the Kit table.
Sidebar owns its complete toolbar and surface layout directly in design_system.py; the generic navigation recipe does not override it. NavItem uses Depth Root/Child/Grandchild for the 8px/16px/24px leading inset; Worktree parents own local child visibility like TreeRow, rather than adding a global Sidebar expansion axis. The generator keeps the shared14px/600/1 typography composite available independently of current page usage; ordinary conversation pages no longer consume it for message avatars.
TextArea uses space.3 (12px) on all four sides, matching the existing native Kit and workspace textarea; do not restore the old horizontal8 override. Companion pages27–30 are direct page compositions, not generated Dialog or avatar-card samples.
MessageHeader uses the existing Author axis: Assistant/User hide Avatar, Partner shows it. Page-owned ordinary/single-agent message identity rows may be omitted without retaining an avatar gutter; sender/routing facts remain outside this visual policy.
JumpToLatest reuses the pinned ArrowUp glyph with a vertical flip on its own text node. The 22b page owns its position above the composer. See [visibility and interaction](../requirements/home-composer.md#req_alva_conversation_jump_to_latest--跳到最新消息).
TreeRow.Layout selects the standard row or the 28 dp file browser row. The file browser pages own indentation and hierarchy guides. See [file reader specifications](../requirements/resources.md#工作台文件阅读层级--2026-11-25).
ToolActivity and CodeBlock now follow the compact process-density rule in ../requirements/home-composer.md; change their authoring definitions, never hand-edit generated HTML. Preserve font roles and symmetric padding; native Kit/APP density synchronization remains pending.
Composer owns shared editor paint, font, initial reserve and circular Send paint derived from its existing state map; chat pages retain content/state/visibility instead of freezing style. Question/Approval call block(interaction) explicitly and are not overwritten by a later generic card recipe. build_next COPY_KEYS preserves supported copy paint in both base and variant emission; parent composition/layout is still page-owned. See the single density/ownership rule in home-composer and CLI-GUIDE.
2026-11-18 工作台复核：NavItem选中使用accentSoft/accent；Sidebar复合行背景覆盖正文与右侧独立按钮，子控件不重复铺底；Tab非选中使用secondary；Composer.Complete不重复RunStatus，Focus复用2px焦点描边。规则与文件身份层级见 ../requirements/home-composer.md 和 resources.md；56组件、495组合和Token表不增加新轴。
## 约束
build_next.py updates changed components, tokens.css, fonts and token_names.json and creates index.html when missing. It records generated hashes in source/generated-files.json. Keep this record with the generated outputs in Git. Pages are edited directly. After every run: `smallpen check docs/design/alva/alva.smallpen --render`. Export PNGs are local review files, never committed. fonttools is an authoring-only dependency of the font/icon tools.
## 业务域清单
| 文件 | 职责 |
|---|---|
| design_system.py / composer_states.py | Python model of the tokens and the 57 components (composer_states.py holds the editor, voice, run-status and menu components) |
| build_next.py | Updates changed outputs under the SmallPen package lock. Reports local edits before replacing or removing generated components. `--check` only reads files. |
| generated-files.json | Hashes from the last successful generation. Used to detect edits before writing. |
| token_names.json | Kit token name, CSS variable and type table plus the exact list of derived Tokens (type-*, opacity-*); read by export_tokens.py and by the theme tests |
| export_tokens.py | Exports Kit tokens and components from matching SmallPen CLI revisions to `apps/ui/kit/design.json` in a single file replacement. |
| test_export_tokens.py | Checks export failures and repeat exports in a temporary Kit directory. Runs from the Go theme tests with Python alone. |
| export_design.py | `smallpen export --component X --format png` for all or named components into a directory (ALVA_KIT_DESIGN_DIR) |
| icons.py / fonts.py / extend_fonts.py | Offline font and icon asset preparation (pinned Lucide subset, OFL text fonts) with provenance; independent of the package |
