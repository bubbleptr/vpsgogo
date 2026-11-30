# Changelog

## 0.1.0

The first release, for macOS.

- Add a VPS with its IP address and root password: VPSGoGo hardens it and installs gogo-agent, which watches CPU, memory, disk, units and HTTPS endpoints and alerts you even when your computer is off.
- Renewal plans with reminders by Telegram, email, webhook or ntfy, a renewal calendar and what your servers cost.
- Let the agent you already use (Claude Code, Codex, Antigravity, Cursor, …) read your servers through MCP or the `vpsgogo` command, and import the servers you already have. It never changes a server through VPSGoGo.
- Install monitoring on an imported server through your ssh-agent, without hardening it.
- Updates itself from GitHub releases, signed.
