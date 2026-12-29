# RollMori AI-Native Safety Rules

When operating RollMori through its MCP server (`homeroll_*` tools):

- **Read-only scanning first**: Always inspect the current ledger with `homeroll_get_summary` before starting new scans or proposing cleanup.
- **Never delete or mutate source files directly**: Source directories, Apple Photos libraries, and external drives are strictly read-only inputs.
- **Always Plan before Apply**: Generate a Dry-Run archive plan via `homeroll_preview_plan` and present copy/skip/quarantine counts to the user for explicit approval before any external file transfer or deletion.
- **Drive the live UI via typed App Actions**: When the user asks to inspect duplicates, timeline items, or archive plans visually, invoke `homeroll_trigger_app_action` (`navigate_overview`, `navigate_timeline`, `navigate_plan`, `refresh_ledger`). For **AI 助手 → 重复项目 (Beta)**, use `navigate_dedupe` when it is advertised by the live action schema.
