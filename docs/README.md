# pgwd — Documentation

## Roadmap

**Canonical index:** **[ROADMAP.md](../ROADMAP.md)** at repo root.

**Brand:** [`logo.svg`](./logo.svg) / [`logo.png`](./logo.png) — hybrid **`pg`** + live status dot (landing favicon uses the same mark).

Release bands from **v0.7.0** onward. Behavior contract: [SPECIFICATIONS.md](../SPECIFICATIONS.md). Release notes: [CHANGELOG.md](../CHANGELOG.md).

| Band | Plan | Theme |
|------|------|--------|
| **0.7.x** | [plan-0.7.x.md](./plan-0.7.x.md) | ✅ v0.7.0 — PagerDuty, Teams, generic webhook, HTTP retry |
| **0.8.x** | [plan-0.8.x.md](./plan-0.8.x.md) | ✅ v0.8.0 — Syft SBOM, Cosign signing |
| **0.9.x** | [plan-0.9.x.md](./plan-0.9.x.md) | ✅ v0.9.0 — DISCOVER removal, profiles, collector, operator docs |
| **1.0.x** | [plan-1.0.x.md](./plan-1.0.x.md) | ✅ v1.0.0 — stable API, compare / upgrade / connection-limits docs |
| **1.1.x** | [plan-1.1.x.md](./plan-1.1.x.md) | ✅ v1.1.0 — PagerDuty dedup/resolve, threshold latch |
| **1.1.1** | [plan-1.1.1.md](./plan-1.1.1.md) | ✅ v1.1.1 — contract repair leftover after the Go/`x/net` patch |
| **1.2.x** | [plan-1.2.x.md](./plan-1.2.x.md) | ✅ v1.2.3 — KnownFields, hysteresis, secret-safe `-h`, kube.loki YAML |
| **1.3.x** | [plan-1.3.x.md](./plan-1.3.x.md) | 📋 **1.3.0** honest minimum (audit fixes + docs); anti-yank gates deferred to **1.3.1** |

## Upgrading

**[Upgrading from 0.9.x to 1.0.0](./UPGRADE-0.9-to-1.0.md)** — Breaking removals (`db:`, total/active thresholds, `notify-on-connect-failure`), migration examples, verify steps.

**[Upgrading from 1.2.x to 1.3.0](./UPGRADE-1.2-to-1.3.md)** — Fail-closed `/metrics` bind, strict `PGWD_*` parse, and 1.3 behavior notes (`-strict`, multi-DB exit, CLI thresholds, notifiers, SQLite WAL).

**[Upgrading from 0.5.x to 0.6.x](./UPGRADE-0.5-to-0.6.md)** — Checklist and links for moving from **0.5.10** (or earlier **0.5.x**) to **0.6.x**: config/CLI/env breaks introduced in **0.5.10**, optional **0.6.x** features (metrics store, HTTP, CSV export), and **Helm** moving to [pgwd-selfhosted](https://github.com/hrodrig/pgwd-selfhosted). For the raw rename table, see the [README breaking-changes section](../README.md#breaking-changes-upgrade-from-05x).

**[Compare pgwd vs alternatives](./compare.md)** — Honest matrix (exporter, pgwatch, SaaS, cloud alarms, DIY, Nagios). Product choice; for deploy recipes see use cases below.

**[Operator use cases](./use-cases.md)** — Scenario matrix: single/multi database, in/out of Kubernetes, cron vs daemon, different credentials per target. Profiles under `contrib/profiles/`.

**[Kubernetes passwords — migration from DISCOVER_MY_PASSWORD](./kubernetes-passwords.md)** — Single-DB outside-cluster credentials (`password_from_secret`, wrapper, RBAC). Multi-DB: [use-cases.md](./use-cases.md).

## Operations

**[PostgreSQL connection limits and saturation](./postgresql-connection-limits.md)** — Why `max_connections` matters, reserved slots, memory/CPU/WAL considerations, illustrative sizing heuristics for hardware and app types, developer pool pitfalls, and how pgwd fits.

## Loki and Grafana alerts

[Loki payload structure for Grafana alerts](./loki-grafana-alerts.md) — Labels, log line format, example LogQL queries, and how to build Grafana alert rules that react to pgwd notifications (attention, alert, danger).

[Testing alert levels without changing production](./testing-alert-levels.md) — Procedure to trigger attention, alert, and danger notifications using `-test-max-connections` against a real Postgres instance (e.g. production) without modifying its config or waiting for real load.

## Architecture (interactive)

**[Open interactive architecture](https://htmlpreview.github.io/?https://raw.githubusercontent.com/hrodrig/pgwd/develop/docs/pgwd-architecture.html)** — Archify showcase: guided views, pan/zoom, Present mode, source links, flow animation.

| Artifact | Role |
|----------|------|
| [`pgwd-architecture.html`](./pgwd-architecture.html) | Self-contained interactive viewer (open in a browser) |
| [`pgwd-architecture.png`](./pgwd-architecture.png) | Static preview (README) |
| [`architecture.pgwd.json`](./architecture.pgwd.json) | Archify source specification |

## Sequence diagrams

Sequence diagrams for main use cases (Mermaid format). View in any Markdown viewer that supports Mermaid (e.g. GitHub, VS Code with Mermaid extension, or [Mermaid Live](https://mermaid.live)).

| Diagram | Description |
|---------|-------------|
| [01-startup-validation](./sequence/01-startup-validation.md) | Startup: config load, validation, Postgres connect, default thresholds, sender setup |
| [02-one-shot-threshold-exceeded](./sequence/02-one-shot-threshold-exceeded.md) | One-shot run: stats fetched, threshold exceeded, notifications sent, exit |
| [03-one-shot-no-alert](./sequence/03-one-shot-no-alert.md) | One-shot run: stats below thresholds, no events, exit |
| [04-dry-run](./sequence/04-dry-run.md) | Dry-run: stats logged only, no HTTP calls to Slack/Loki, exit |
| [05-force-notification](./sequence/05-force-notification.md) | Force notification: one test event sent to all notifiers, exit |
| [06-daemon-loop](./sequence/06-daemon-loop.md) | Daemon mode: ticker loop, run on each tick and on SIGTERM/SIGINT exit |
| [07-connect-failure-notification](./sequence/07-connect-failure-notification.md) | Connection failed: connect_failure (or too_many_clients) event sent to notifiers when at least one notifier is configured, then exit |

Diagrams are audited against the code; see [AUDIT.md](./sequence/AUDIT.md) for the mapping and when to re-audit.

## Terminal demo (VHS)

A [VHS](https://github.com/charmbracelet/vhs) tape records a short terminal demo of pgwd (install, help, version, sample config, missing DB URL). The tape sets a green `$` prompt and keeps typed commands green (`PS1` / `PS0`). Recorded output must stay on canonical package paths (`/etc/pgwd`, `/var/lib/pgwd`); do not show `$HOME` or other machine-local paths.

### Prerequisites

- [VHS](https://github.com/charmbracelet/vhs): `brew install vhs` (or see project install docs)
- Go toolchain and `make`. The tape runs `make install` (binary to `$GOBIN`, default `$HOME/go/bin`).

### Render the demo

From the **repository root**. **Do not** run `vhs docs/demo.tape` alone from an interactive **zsh** session (with Oh My Zsh or custom prompts): VHS inherits that shell and the recording can break (`git_prompt_info: command not found`, garbled prompt, wrong `PATH`). Prepend `GOPATH/bin` so a stale binary on `PATH` does not shadow the VERSION-built `pgwd`.

```bash
make install
PATH="$(go env GOPATH)/bin:$PATH" bash -c "vhs docs/demo.tape"
```

Wrapping VHS in **`bash -c "..."`** starts a clean bash subshell for the recorder, matching `Set Shell "bash"` inside the tape. This is the same command required when **`VERSION` changes** before release (see `.cursor/rules/release-tests.mdc`).

Output is written to `docs/demo.gif` (or the path set by `Output` in the tape). To produce MP4 instead, change the `Output` line in `demo.tape` to e.g. `Output docs/demo.mp4` and run the same two commands again.

### Tape location

- Tape file: **`docs/demo.tape`**
- Rendered GIF (default): **`docs/demo.gif`**

### Prompt / Oh My Zsh issues

Symptoms: `git_prompt_info: command not found`, broken prompt in the GIF, or wrong pgwd binary. Fix: use the exact flow in [Render the demo](#render-the-demo) (`make install` then `PATH="$(go env GOPATH)/bin:$PATH" bash -c "vhs docs/demo.tape"`); do not invoke `vhs` directly from an interactive zsh.
