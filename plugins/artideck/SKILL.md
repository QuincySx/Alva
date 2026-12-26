---
name: artideck
description: Create and read project-local interactive collaboration artifacts (artboard, decision, whiteboard, report) in .alva-deck/ via alva-deck CLI or stdio MCP.
---

# Artideck (`.alva-deck/`)

Use Artideck when you need structured user input, visual option comparisons, architecture reviews, or verification reports inside a project repository.

## Storage Convention

- Artifacts live in `<workspace>/.alva-deck/<id>.json` (or `*.deck.json`).
- User feedback is persisted separately in `<workspace>/.alva-deck/feedback/<id>.json`.
- Supported `kind` values:
  - `artboard`: `groups[]` with `options[]` (`id`, `label`, `subtitle`, `accent`, `recommended`, `preview[]`, `tags[]`)
  - `decision`: `sections[]` (`title`, `body`, `bullets[]`) + `questions[]` (`id`, `prompt`, `options[]`, `recommended`, `allow_text`)
  - `whiteboard`: `nodes[]` (`id`, `label`, `group`, `tone`, `note`) + `edges[]` (`from`, `to`, `label`)
  - `report`: `metrics[]` (`label`, `value`, `tone`) + `checks[]` (`id`, `name`, `status`: `pass|warn|fail`, `detail`, `evidence`)

## CLI Usage

```bash
alva-deck init-demo --root <dir> --json
alva-deck list --root <dir> --json
alva-deck read --root <dir> --id <id> --json
alva-deck write --root <dir> --file artifact.json --json
alva-deck feedback --root <dir> --id <id> --json
alva-deck digest --root <dir> --json
alva-deck mcp --root <dir>
```

## MCP Tools (`alva-deck mcp --root <dir>`)

- `deck_init_demo`: Create 4 starter artifacts (`artboard`, `decision`, `whiteboard`, `report`).
- `deck_list`: List artifacts and their submission status.
- `deck_read`: Read a single artifact by `id`.
- `deck_write`: Validate and atomically write an artifact object.
- `deck_get_feedback`: Read persisted feedback and formatted summary for an artifact `id`.

## Rules

- Always pass an explicit `--root <dir>` (never search parent directories or user home configs).
- Prefer concise labels and structured options; let the user review in Alva's **协作工件** right panel and confirm before acting on feedback.
