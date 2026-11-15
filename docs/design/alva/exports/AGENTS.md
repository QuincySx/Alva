# exports 目录卫生

- 当前审阅直接使用SmallPen Web里的现行包；本轮伙伴视觉提案不新增HTML导出或前台PNG。下述39425049来源是历史导出；工作台消息布局也已调整，不能冒充当前普通会话或伙伴稿。
- 根目录只保留三张前台 PNG、`README.md`、`AGENTS.md` 与 `archive/`；不新增脚本、日志或 JSON。
- 当前前台 PNG 来自 HTML 正式包 revision `39425049970e085639298a982cd8cb5fa77dfdceb583396e532c7e439a061ec7`。
- 22 desktop 浅色／深色为 1440×960；22 tablet + viewport/narrow 深色为 960×960。
- 使用 `export --format png --evidence`，图、spec、wireframe、evidence 必须来自同次布局；每张分别保留主题和 layout hash。
- 本轮临时证据位于 `/tmp/alva-companion-aligned-20261114-evidence/`；后续使用前核对包 revision，过期则重新导出。
- 当前正式页面及浏览器入口见 README.md。旧线稿和视觉草稿已退出设计包，旧 archive 材料仅代表历史，不能冒充当前血缘。
- 页面维护与浏览器 Review 不等于运行端功能验收；实际状态仍见根 MIGRATION。
