# VPSGoGo

Open-source desktop app for people who just bought a VPS. Paste the IP and root password once; VPSGoGo hardens the server, monitors it, reminds you before it expires, and lets your own AI agent install services, with every change approved by you in the app.

Status: early development; most of what follows is the design, not yet built. See [docs/SPEC.md](docs/SPEC.md).

## How it works

- **Desktop app** ([mygo](https://github.com/egoist/mygo), native UI in Go) talks to your servers over SSH. Keys and tokens stay in your system keychain.
- **gogo-agent** runs on each VPS. It opens no ports; it collects metrics and sends alerts and renewal reminders (Telegram, email, webhook, ntfy) even when your computer is off.
- **MCP server, `vpsgogo` command and Agent Skill** let the agent you already use (Claude Code, Codex, Antigravity, …) read your servers: status, metrics, what runs on them, renewals and costs. An agent can also register servers you already have. VPSGoGo never runs commands on a server for an agent, and every call is logged.

## No built-in AI

VPSGoGo has no AI of its own and never asks for an API key. Your agent brings its own model and key; VPSGoGo only exposes tools to it. Output is redacted before it reaches your agent (docs/SPEC.md §5.1). Why: [ADR 0001](docs/adr/0001-mcp-instead-of-built-in-agent.md), [ADR 0002](docs/adr/0002-read-only-mcp.md).

## Development

Requires Go 1.27.3+ and macOS for now. The UI is native, written in Go with mygo's `ui` package; there is no JavaScript toolchain.

```bash
cd apps/desktop
go tool mygo dev     # the app, with live reload
go test ./...        # views run headless through ui.Tester
go tool mygo build   # package the app
```

Check a milestone: `scripts/verify.sh M0`.

## License

[MIT](LICENSE)

Icons by [Pikaicons](https://pikaicons.com), from its free set under the [MIT License](apps/desktop/shared/icons/LICENSE).
