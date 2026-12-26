---
name: ailoom
description: Read, search, write, and pin project-scoped Markdown knowledge base notes (`.ailoom/notes/*.md` or `wiki/*.md` + `.ailoom/wiki.json`).
---

# AILoom Project Knowledge Base

Use `alva-ailoom` (CLI or stdio MCP) with an explicit `--root <project-dir>` to manage project knowledge:

- **Init**: `alva-ailoom init --root <dir> --json` (creates `.ailoom/notes/overview.md` if empty)
- **List**: `alva-ailoom list --root <dir> --json` (pinned-first)
- **Search**: `alva-ailoom search --root <dir> --json "<terms>"`
- **Read**: `alva-ailoom read --root <dir> --json <path>`
- **Write**: `alva-ailoom write --root <dir> --title "<title>" --content "<markdown>" <path>`
- **Pin**: `alva-ailoom pin --root <dir> [--unpin] <path>`
- **Digest**: `alva-ailoom digest --root <dir>`
- **MCP**: `alva-ailoom mcp --root <dir>` (exposes `ailoom_init`, `ailoom_list`, `ailoom_search`, `ailoom_read`, `ailoom_write`, `ailoom_pin`)

## Safety
- Stay inside the explicit project root. Only `.md` files under `.ailoom/notes/`, `wiki/`, or wiki `README.md` are valid.
- Writes use atomic temp+rename; never edit external sibling knowledge repositories unless explicitly instructed.
