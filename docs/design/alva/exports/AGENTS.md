# exports 目录卫生

- 根目录只保留三张前台 PNG、`README.md`、`AGENTS.md` 与 `archive/`；不新增脚本、日志或 JSON。
- 当前前台 PNG 来自 HTML 正式包 revision `0ad8440916fe300737c670f9394efc6b286391b58f709d91b217e58a5f446848`。
- 22 desktop 浅色／深色为 1440×960；22 tablet + viewport/narrow 深色为 960×960。
- 使用 `export --format png --evidence`，图、spec、wireframe、evidence 必须来自同次布局；每张分别保留主题和 layout hash。
- 本轮临时证据位于 `/tmp/alva-formal-review-20261111-evidence/`；后续使用前核对包 revision，过期则重新导出。
- 当前正式页面及浏览器入口见 README.md。旧线稿和视觉草稿已退出设计包，旧 archive 材料仅代表历史，不能冒充当前血缘。
- 页面维护与浏览器 Review 不等于运行端功能验收；实际状态仍见根 MIGRATION。
