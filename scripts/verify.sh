#!/usr/bin/env bash
# Runs the automatic checks of one milestone (docs/SPEC.md §8), printing each
# command and its output. Usage: scripts/verify.sh M<n>
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD

step() {
  echo
  echo "==> $*"
  "$@"
}

m0() {
  step go build ./...
  step go vet ./...
  step go test ./...                           # includes the views, through ui.Tester
  step scripts/build-agent.sh
  cd "$root/apps/desktop"
  step go tool mygo doctor
  step go tool mygo build -platform darwin/arm64 -skip-dmg -skip-notarize
  cd "$root"
}

m1() {
  step go vet -tags integration ./...
  step go test -race -count=1 ./packages/...
  step go test -tags integration -count=1 -v ./test/e2e/...   # Docker sshd: Debian 12, Ubuntu 24.04
}

m2() {
  step go vet -tags vm ./...
  step go test -race -count=1 ./packages/core/provisioning/...
  # Recreates the lima VM test/e2e/lima/fresh-vps.yaml (Debian 12); local only.
  step go test -tags vm -count=1 -v -timeout 40m ./test/e2e/...
}

m3() {
  step go vet -tags vm ./...
  step env GOOS=linux go vet ./apps/agent/... ./packages/core/monitoring/...   # the agent's Linux-only code
  step go test -race -count=1 ./packages/core/monitoring/... ./packages/core/notify/... ./packages/core/provisioning/... ./packages/core/sshx/... ./apps/agent/...
  step scripts/build-agent.sh
  # Recreates the lima VM, provisions it with the agent, and checks the agent
  # serves samples to gogo, listens on no port, and alerts a webhook; local only.
  step go test -tags vm -count=1 -v -timeout 40m ./test/e2e/...
}

m4() {
  step go vet -tags vm ./...
  step env GOOS=linux go vet ./apps/agent/...
  # Plans: the day it expires, expired, leap years, month ends, renewing.
  step go test -race -count=1 -v ./packages/core/renewal/... ./apps/agent/cmd/gogo-agent/...
  step go test -race -count=1 ./packages/core/renewal/... ./packages/core/provisioning/... ./apps/agent/...
  step scripts/build-agent.sh
  # Recreates the lima VM, provisions it, syncs a plan that expires tomorrow
  # and checks the agent's reminder reaches a webhook; local only.
  step go test -tags vm -count=1 -v -timeout 40m ./test/e2e/...
}

m5a() {
  step go vet ./apps/desktop/... ./packages/core/renewal/...
  # ui.Tester walks the add-server wizard and every page over a fake backend.
  step go test -race -count=1 -v ./apps/desktop/...
  step go test -race -count=1 ./packages/core/renewal/...
}

m5b() {
  step go vet ./apps/desktop/... ./packages/core/monitoring/...
  # The status-color contrast test (shared/theme), the glass button's Reduce
  # Transparency fallback (shared/kit), and the M5a walk and page tests,
  # unchanged, over the native views.
  step go test -race -count=1 -v ./apps/desktop/...
  step go test -race -count=1 ./packages/core/monitoring/...
  # Every page in light and dark at 2x, and at 720x480, for review.
  step env SCREENS="$root/build/screens" go test -count=1 -v -run TestScreens ./apps/desktop/app/
  echo "screens: $root/build/screens"
}

m6() {
  step go vet -tags vm ./...
  step go mod verify
  # Facts parsed from the VM's real output and run as one fixed script;
  # redaction; the audit log; the dashboard's alert rules as a list.
  step go test -race -count=1 -v ./packages/core/ops/... ./packages/core/audit/... ./packages/core/monitoring/... ./packages/skills/...
  # The MCP tools over an in-process client: no commands or paths taken,
  # redacted and bounded results, every call audited, the socket host and
  # the stdio bridge; the setting that turns it on; and the app binary's
  # `mcp` subcommand failing fast when the app is not running.
  step go test -race -count=1 -v ./apps/desktop/services/... ./apps/desktop/cli/... ./apps/desktop/
  step go test -race -count=1 ./apps/desktop/...
  step scripts/build-agent.sh
  # Recreates the lima VM, provisions it, and calls server_facts,
  # list_servers and audit_log through the stdio bridge, and facts through
  # the command line; local only.
  step go test -tags vm -count=1 -v -timeout 40m ./test/e2e/...
}

m6b() {
  step go vet -tags vm ./...
  # Registering: no secrets, no duplicates or names lookups would confuse,
  # an imported server never hardened; the monitoring-only install logs in
  # through the ssh-agent, touches no hardening command and switches to
  # gogo only once the agent answers; add_server and `vpsgogo add`.
  step go test -race -count=1 -v ./packages/core/fleet/... ./packages/core/sshx/... ./packages/core/provisioning/...
  step go test -race -count=1 -v ./apps/desktop/services/... ./apps/desktop/cli/... ./apps/desktop/pages/... ./apps/desktop/app/
  step env SCREENS="$root/build/screens" go test -count=1 -run TestScreens ./apps/desktop/app/
  echo "screens: $root/build/screens"
  step scripts/build-agent.sh
  # Recreates the lima VM: imports it as a sudo user's server and installs
  # monitoring through a test ssh-agent, then checks sshd, ufw, fail2ban
  # and updates are as before; and the M2–M6 runs on a fresh one. Local only.
  step go test -tags vm -count=1 -v -timeout 40m ./test/e2e/...
}

case "${1:-}" in
  M0) m0 ;;
  M1) m1 ;;
  M2) m2 ;;
  M3) m3 ;;
  M4) m4 ;;
  M5a) m5a ;;
  M5b) m5b ;;
  M6) m6 ;;
  M6b) m6b ;;
  *) echo "usage: $0 M0|M1|M2|M3|M4|M5a|M5b|M6|M6b   (later milestones are added as they are built)" >&2; exit 2 ;;
esac

echo
echo "verify $1: OK"
