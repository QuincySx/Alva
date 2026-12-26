# Unified 3-Layer Plugin Contract (AILoom · SmallPen · Artideck)

> Pure Go + MyGo · Zero `sdk/*` changes · ADR 0013 compliant · UI copy ban compliant

This contract defines how **AILoom** (project knowledge base), **SmallPen** (`*.smallpen` design packages), and **Artideck** (`.alva-deck/` interactive artifacts, inspired by `Innei/artideck`, MIT) integrate into Alva across all three layers:

1. **Layer 1 — Standalone Go Core & CLI** (`apps/<pkg>/`, `cmd/alva-<name>/`)
2. **Layer 2 — Cross-Agent Skill & Plugin Bundle** (`plugins/<name>/`)
3. **Layer 3 — Alva Page-Level Right Panel Plugin** (`apps/hub/desktop/workspace_<name>_panel_desktop.go`)

---

## 1. Layer 1: Standalone Packages & CLIs

Every core package uses **Go standard library only** (zero imports from `sdk/`, `integration/`, `platform/`, `harness/`, `apps/hub`, `apps/ui`, or MyGo). External sibling repositories are **never modified**.

| Plugin | Core Package | CLI Binary | Project Directory Convention |
|---|---|---|---|
| AILoom | `apps/ailoom` | `cmd/alva-ailoom` (`alva-ailoom`) | `.ailoom/` + optional `wiki/*.md` (compatible with both repo-local `.ailoom/notes/*.md` and real AILoom `wiki/*.md` + `.ailoom/wiki.json`) |
| SmallPen | `apps/smallpen` | `cmd/alva-smallpen` (`alva-smallpen`) | Any `*.smallpen/` directory (real format: `index.html`, `tokens.css`, `components/*.html`, `pages/<group>/*.html`, `assets/`); review annotations stored separately in `<pkg>/.alva-reviews.json` |
| Artideck | `apps/artideck` | `cmd/alva-deck` (`alva-deck`) | `.alva-deck/` (`*.json` / `*.deck.json` artifacts of kind `artboard`, `decision`, `whiteboard`, `report`; feedback stored in `.alva-deck/feedback/<id>.json`) |

### Security & Safety Rules
- Explicit `--root <dir>` (default `.`); zero implicit discovery of parent directories, user configs, credentials, or external shared caches.
- Atomic writes via temp file + rename inside the plugin's own owned directory.
- Bounded directory depth, file count, and file size reads so large workspaces never stall.
- SmallPen **never mutates** `index.html`, `tokens.css`, `components/*.html`, or `pages/**/*.html` when adding/resolving review comments.

### Stdio MCP Server (`<cli> mcp --root <dir>`)
- Standard newline-delimited JSON-RPC 2.0 over stdin/stdout (no logging on stdout; errors/diagnostics on stderr).
- Handles `initialize` (protocolVersion `2024-11-05`), `notifications/initialized`, `ping`, `tools/list`, and `tools/call`.
- Every tool validates arguments strictly and returns structured JSON text content (`isError: true` on failure).

---

## 2. Layer 2: Cross-Agent Plugin & Skill Bundles

Each directory under `plugins/<name>/` is self-contained and thin:

- `SKILL.md` — reusable Agent instructions referencing the standalone CLI/MCP contract.
- `.claude-plugin/plugin.json` & `.claude-plugin/.mcp.json` — Claude Code plugin & MCP shim.
- `.codex-plugin/plugin.json` & `.codex-plugin/.mcp.json` — Codex plugin & MCP shim.
- `.dsh/plugin.json` — DeepSeek Harness plugin shim.
- `.pi/plugin.json` — Pi plugin shim.
- `alva-plugin.json` — Alva native skill + MCP descriptor (for optional explicit attachment; never auto-enabled on generic coding benchmarks).

---

## 3. Layer 3: Alva Right-Panel Plugins

All three plugins register through Alva's existing `RightPanelPlugin` API in `apps/hub/desktop/workspace_panels_desktop.go` (`RegisterRightPanelPlugin`), which automatically exposes them in:
- the right-hand **`+`** feature launcher menu, and
- **Settings → 界面插件** (with persistent enable/disable switches).

| Plugin ID | View Kind | Launcher Title | Icon |
|---|---|---|---|
| `right.ailoom` | `plugin:ailoom` | `知识库` | `icon.Book` |
| `right.smallpen` | `plugin:smallpen` | `设计稿` | `icon.Image` |
| `right.artideck` | `plugin:artideck` | `协作工件` | `icon.Sparkles` |

### Right-Panel UX & Invariants
1. **Always discoverable**: `Available` is `nil` so users can open and test each panel in any workspace; empty workspaces offer a concise 1-click starter action (`初始化知识库` / `新建示例设计稿` / `创建示例工件`).
2. **Smart non-resizing auto-open**:
   - Uses `workspacePluginAutoOpenTracker` (background poll, never blocks `Build()`).
   - Records a baseline digest on first observation of a workspace — opening an existing repo does **not** yank open the right pane.
   - When a **new** digest arrives after baseline (e.g., Agent/CLI writes a note, review, or artifact), calls `openWorkspaceResourceTab(tab, true)` **without** changing `view.Width` (Wave 7.2 invariant strictly preserved).
   - Closing a tab marks the current digest as dismissed so the panel stays closed until a newer revision arrives.
   - Disabling the plugin in **Settings → 界面插件** calls `Stop()` and stops both rendering and auto-open polling.
3. **Human-in-the-loop Composer feedback**:
   - Every actionable feedback button (`引用到对话`, `发回给 Agent`, `提交选择`) stages concise structured text into the active session's Composer draft via `workspacePluginStageDraft` (`mergeWorkspaceDraftText`) — never auto-sends without explicit user submission.
4. **Pure MyGo & ADR 0013 compliance**:
   - All panels are native MyGo widgets; no WebView RPC bridge, no React, no npm.
5. **UI copy ban**:
   - No persistent tutorial paragraphs, mechanism explanations, or disclaimers. Concise labels, real data, badges, errors, and hover tooltips only.
6. **Shared helper signatures** (`apps/hub/desktop/workspace_plugin_common_desktop.go`):
   - `func (p *NativePage) workspacePluginRoot() string`
   - `func (p *NativePage) workspacePluginStageDraft(text string) bool`
   - `type workspacePluginAutoOpenTracker struct { ... }` with `observe`, `forget`, `reset`, `stop`
   - `func workspacePluginChip(c *ui.Context, key, label string, bg, fg ui.Color) ui.Element`
