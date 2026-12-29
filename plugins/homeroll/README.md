# RollMori Plugin (Antigravity / Claude Code / Codex)

This plugin turns RollMori into an **AI-Native desktop application** driven by DeskLoop MCP App Actions and a local-first SQLite family photo ledger.

## Included Components

- **MCP Server (`homeroll`)**: Runs `homeroll-core mcp`, bridging transparently to the live desktop daemon (`~/.homeroll/mcp/bridge.sock`) or falling back to headless SQLite access.
- **Skill (`homeroll`)**: Guided workflow for multi-source scanning, cross-source deduplication, non-family media classification, Dry-Run archive planning, and live UI navigation.
- **Rules (`rules/AGENTS.md`)**: Safety guardrails ensuring read-only source scanning and Plan-before-Apply execution.

## Install Locally

```bash
./install-plugin.sh
```
