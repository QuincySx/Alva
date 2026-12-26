---
name: smallpen
description: Inspect *.smallpen design packages (pages, components, light/dark tokens) and manage non-destructive companion review annotations via alva-smallpen CLI or MCP.
---

# SmallPen Design Package Skill

Use `alva-smallpen` (CLI or stdio MCP server) whenever working with `*.smallpen` UI design packages in a repository.

## Core Invariants

1. **Read-only on design sources**: Never mutate `index.html`, `tokens.css`, `components/*.html`, or `pages/**/*.html` when recording review feedback. Companion annotations live exclusively in `<pkg>/.alva-reviews.json`.
2. **Explicit workspace root**: Always pass `--root <workspace>` (defaults to `.`). Never scan outside the workspace.
3. **Structured inspection first**: Discover packages, inspect tokens/components/pages, and read targeted items before writing UI code.

## CLI Quick Reference

```bash
alva-smallpen discover --root . --json
alva-smallpen inspect --root . --pkg <path.smallpen> --json
alva-smallpen tokens --root . --pkg <path.smallpen> --appearance light --json
alva-smallpen components --root . --pkg <path.smallpen> --json
alva-smallpen pages --root . --pkg <path.smallpen> --json
alva-smallpen review-list --root . --pkg <path.smallpen> --json
alva-smallpen review-add --root . --pkg <path.smallpen> --target-kind page --target "<name>" --body "<feedback>"
alva-smallpen review-resolve --root . --pkg <path.smallpen> --id <rev_id>
alva-smallpen init --root . --name design
alva-smallpen digest --root .
```

## MCP Server (`alva-smallpen mcp --root .`)

Tools exposed over JSON-RPC 2.0 stdio:
- `smallpen_discover`
- `smallpen_inspect`
- `smallpen_tokens`
- `smallpen_list_pages`
- `smallpen_list_components`
- `smallpen_read_item`
- `smallpen_review_add`
- `smallpen_review_list`
- `smallpen_review_resolve`
