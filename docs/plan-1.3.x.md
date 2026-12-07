# pgwd plan 1.3.x — remaining audit hardening

**Roadmap index:** [ROADMAP.md](../ROADMAP.md) · **Band:** 1.3.x · **Previous:** short 1.2.3 patch on [plan-1.2.x.md](./plan-1.2.x.md)

**Goal:** Land the audit items that need a behavior contract, platform work, or supply-chain pins. Do **not** mix these into the 1.2.3 patch unless a change is XS and already covered.

## Deferred from 1.2.x / 1.2.3

| Issue | Topic |
|-------|--------|
| #78 | Silent `PGWD_*` int/bool parse (`abc` → one-shot; `on` treated as false). Lock fail-or-keep-default and document in UPGRADE if startup becomes strict. |
| #79 | Webhook URL parse errors and HTTP redirect replay of operator headers / HMAC. |
| #80 | OpenBSD `pledge` before SQLite/HTTP setup; missing `wpath cpath flock`. |
| #81 | kube port-forward `errOut` race on timeout. |
| #82 | `install.sh` checksum / Cosign verification; `curl -f`; unpublished `arm` / missing `riscv64`. |
| #83 | Pin GitHub Actions and GoReleaser; checksum kind/kubectl downloads. |
| #84 | SQLite WAL, busy timeout, deterministic `LastStates` order. |
| #85 | `-strict` must not `os.Exit(4)` the daemon on one notifier failure. |
| #86 | Multi-DB one-shot must not exit 0 when every target fails. |
| #87 | Threshold CLI flags must override per-database YAML. |
| #88 | Reject invalid `threshold.levels` at startup. |
| #89 | Optional `/metrics` TLS; fail-closed auth off loopback (behavior change). |
| #90 | Notifier 429 retry, response drain cap, Slack/Loki escaping. |
| #91 | Remaining docs drift (SPEC Alpine / pods/exec leftovers, README history). |

## Constraints

- Topic PRs into `develop`. Version bump remains a dedicated `chore/release-*` PR.
- English artifacts. Complexity ≤ 14. Library coverage ≥ 80%.
- Breaking operator-visible parse/auth changes need CHANGELOG **Changed** and a short upgrade note.
