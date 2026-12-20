# pgwd plan 1.3.x — remaining audit hardening and anti-yank gates

**Roadmap index:** [ROADMAP.md](../ROADMAP.md) · **Band:** 1.3.x · **Previous:** short 1.2.3 patch on [plan-1.2.x.md](./plan-1.2.x.md)

**Goal:** Keep every leftover from the Dec 2026 audit and the anti-yank review on the public plan so a 1.2.3 version bump cannot drop them. Land the work that needs a behavior contract, platform change, supply-chain pin, or a cycle oracle that 1.2.3 did not prove.

**Baseline:** `develop` after the 1.2.3 reliability patch (`confirm_alert` persist, secret-safe `-h`, `kube.loki` with `databases:`, KnownFields). `VERSION` stays on the last shipped tag until a dedicated `chore/release-*` PR.

**1.3.0 honest minimum (this cut):** ship the operator contract already on `develop` (#78–#91), toolchain/security bumps, [UPGRADE-1.2-to-1.3.md](./UPGRADE-1.2-to-1.3.md), and the current `make release-check`. **1.3.1:** leftover Track A oracles and the anti-yank gates below.

This band has two tracks. Track A is unfinished proof of 1.2.3. Track B is the remaining issues and release gates. Do not mix either track into a version-cut PR.

---

## Quick path

1. After 1.2.3 is tagged, leave Track A issues open until each oracle below passes on `develop`.
2. Implement Track B issues as topic PRs into `develop`, one concern per PR when the change is operator-visible.
3. Expand `make release-check` (race, secret oracles, kube YAML e2e, install verify) before tagging `v1.3.0`.
4. Update SPEC / CHANGELOG / SECURITY.md when a contract changes. Tag only from `main`.

---

## Global constraints

- English only in code, comments, commits, docs.
- Topic PRs into `develop`. Never commit features to `main`. The version bump is a dedicated `chore/release-X.Y.Z` PR.
- Show the proposed commit message and wait for explicit approval before `git commit`.
- Cyclomatic complexity ≤ 14; `gofmt -s`; `go vet ./...`.
- Library coverage gate ≥ 80% (`make cover-check`).
- Operator-visible parse, auth, or exit-code changes need CHANGELOG **Changed** and a short upgrade note.
- A P0 oracle must fail on the last broken tag and pass on `develop`. A test that seeds the final store state does not count as cycle proof.
- `make test-platforms` stays a manual pre-release gate (VMs). It is not CI.

---

## Track A — 1.2.3 code on `develop`, proof still pending

Code for issues #63–#77 (and part of #91) is on `develop`. GitHub issues stay open until the oracles in this table pass. Closing those issues is a tracker step, not a 1.3 code change.

| Issue | Landed on `develop` | Oracle still required |
|-------|---------------------|------------------------|
| #63 | Observed state persist; first confirmed tick can send | Cycle with a **real sqlite** store: tick 1 does not send, tick 2 sends, store row is the observed severity. `TestMakeRunFunc_confirmAlertSqliteCycle` fails on `v1.2.2` and passes on `develop`. |
| #64 | `-h` restores unvisited secrets | Keep `TestMain_HelpDoesNotLeakConfigSecrets`. Add a CI oracle that usage output has no DSN password or webhook path (S10). |
| #65 | `setupKubeLoki` runs even when `databases:` is set | e2e: YAML **one** `databases:` entry + `kube.loki`, **no** `kube.postgres`. Loki stream for client `pgwd-e2e-yaml-loki`. The kind script covers this YAML after the flag path. |
| #66 | Per-DB long_query defaults and stale validation | Keep existing unit tests. Optional: load `contrib/pgwd.conf.example` in a test. |
| #67 | `-config=` and CLI over `PGWD_CONFIG` | Add a black-box test: explicit missing path fails startup. |
| #68 | Notify/persist use a fresh timeout | Keep the helper test. Add a check that expires, then notify + persist still run. |
| #69 | LastStates error fail-open | Keep `TestApplyHysteresisFilter_LastStatesErrorFailsOpen`. |
| #70 | prerm disables only on remove/deconfigure/`0` | Platform **upgrade** (deb and rpm): service stays enabled. Install/uninstall VMs do not cover upgrade. |
| #71 | Generic `/metrics` 500 body | Keep `TestServer_HandleMetrics_storeErrorNoLeak`. |
| #72 | `WriteTimeout` and `MaxHeaderBytes` | Test asserts both values on the constructed `http.Server`. |
| #73 | CI lint runs `make check-x-net-pin` | Keep the lint job. |
| #74 | Update check strips a `v` prefix | Capture the log line; assert a newer release is reported for `Version: "v…"`. |
| #75 | Resolve uses `:connect` after `connect_failure` | Cycle: firing `connect_failure` / `too_many_clients`, then resolution, PagerDuty `dedup_key` stays `:connect`. Dedicated test for `pagerDutyResolveClass`. |
| #76 | KnownFields; SPEC examples use `databases:` | Keep `TestFromFile_UnknownKey`. Load the rewritten SPEC examples in a test if they stay copy-paste. |
| #77 | Dependabot groups `k8s.io/*` | Config only; no runtime test. |
| #91 (partial) | Some README/SPEC kube+`databases:` wording | Remaining drift listed in Track B #91. |

Platform full-cycle (install snapshot, dry-run, Loki/Slack mock, timer, uninstall) is a smoke of the binary. It does not replace the oracles above.

---

## Track B — remaining issues

| Issue | Topic | Contract to lock | Oracle |
|-------|--------|------------------|--------|
| #78 | Silent `PGWD_*` int/bool parse (`abc` → one-shot; `on` treated as false) | Fail startup **or** keep the previous/default and log. Pick one. If startup becomes strict, write an upgrade note. | `PGWD_INTERVAL=abc` must not become interval `0`. `PGWD_DRY_RUN=on` must not stay false in silence. |
| #79 | Webhook URL parse errors; HTTP redirect replay of headers / HMAC | Errors show `scheme://host` only. Redirects must not forward Authorization or HMAC to another host. | Canary token in the URL/header is absent from the error and from the redirected request. |
| #80 | OpenBSD `pledge` before SQLite/HTTP setup; missing `wpath cpath flock` | Pledge after files/sockets that need those promises are opened, or add the missing promises. | OpenBSD package starts with sqlite + `/metrics` without `pledge` kill. |
| #81 | kube port-forward `errOut` race on timeout | Synchronize the buffer. Timeout must be forced in the test. | `go test -race` on the timeout path; zero reports. |
| #82 | `install.sh` checksum / Cosign; `curl -f`; unpublished `arm` / missing `riscv64` | Script fails closed if checksums or signature do not match. Only published arches. | Dry-run against a fixture release or `file://` checksums. Mismatch exits non-zero. |
| #83 | Pin GitHub Actions and GoReleaser; checksum kind/kubectl | Actions by commit SHA in the signing job at minimum. GoReleaser exact version, not `latest`. kind/kubectl downloads checked. | Workflow files show SHAs and a pinned GoReleaser version. e2e job verifies checksums. |
| #84 | SQLite WAL, busy timeout, deterministic `LastStates` order | WAL + busy timeout on open. `LastStates` order is stable. | Concurrent `/metrics` scrape + Insert: no `SQLITE_BUSY` 500; hysteresis A1 stays deterministic. |
| #85 | `-strict` must not `os.Exit(4)` the daemon on one notifier failure | Daemon keeps running. One-shot may still exit 4. Document the split. | Daemon + one 500 from a mock notifier: process stays up; `-strict` still logs/fails the tick as specified. |
| #86 | Multi-DB one-shot must not exit 0 when every target fails | Exit non-zero when every target fails. Partial success stays documented. | One-shot, all targets down, notifiers optional: exit code ≠ 0. |
| #87 | Threshold CLI flags must override per-database YAML | CLI/env override `databases[].threshold` the same way they override top-level today, or the help text must say they do not. Prefer override. | Flag set, YAML per-DB value different: runtime uses the flag. |
| #88 | Reject invalid `threshold.levels` at startup | Invalid list is a config error, not a later connect_failure. | `threshold.levels: banana` fails validation before the first check. |
| #89 | Optional `/metrics` TLS; fail-closed auth off loopback | Today anonymous bind off loopback only warns. 1.3: fail-closed or require auth. Breaking operator change. | Listen on non-loopback without token/basic: process refuses to serve. Loopback without token stays as SPEC says. |
| #90 | Notifier 429 retry, response drain cap, Slack/Loki escaping | Shared retry honors 429. Drain is bounded. Slack/Loki JSON strings escaped. | Table: 429 then 200 retries. Huge body does not unbounded-read. Names with `"` / `\` stay valid JSON. |
| #91 | Remaining docs drift | SPEC runtime is distroless, not Alpine. Tree listing does not describe live `pods/exec` discovery. README kube+`databases:` matches “single entry + kube is supported; multiple entries + `kube.postgres` is not”. README history includes 1.2.1 and links 1.2.2 to the 1.2.2 changelog. | Grep: no “cannot combine `databases:` with `-kube-postgres`” as a blanket ban. SPEC Docker row matches distroless. |

---

## Anti-yank gates (must be true before `v1.3.0`)

Green CI is not a ship gate. These gates close the class of failure that yanked another project’s tag while scanners stayed green: silent alerts, secret leaks, fail-open auth, unverified install, and release checks that run after the tag exists.

| ID | Gate | Oracle |
|----|------|--------|
| G1 | `make test` and `make release-check` use `go test -race ./...` | Same race flag as the CI unit job. OpenBSD: document that `-race` is unavailable; functional + soak instead. |
| G2 | `cover-check`, integration, and kube e2e run with `-race` where the OS supports it | Zero race reports. |
| G3 | Secret oracles S1–S10 | stdout/stderr/logs never contain the canary DSN, webhook path, routing key, HMAC, or Loki bearer. Includes `-h`, `/metrics` 500, `/healthz`, CSV, collector, redirect. |
| G4 | Fuzz seed corpus in `go test` | FromFile YAML, ConfigPath, DSN, threshold levels, webhook URL/headers/template, CSV sanitize, Prometheus labels: no panic; secrets stay out of errors. Nightly `-fuzz` is optional. |
| G5 | Integration hysteresis A1 on real sqlite; SQL store smoke (Postgres; MySQL if the image is already in compose) | Insert / LastStates / cooldown. |
| G6 | e2e kube K1–K4 | Existing flag e2e stays green. Add YAML `databases:` + `kube.loki` (K3). Multi-entry `databases:` + `kube.postgres` still rejected. |
| G7 | `install.sh` verify job | Checksum mismatch fails. See #82. |
| G8 | Tag == `VERSION` on `main` | Release workflow aborts before publish if they differ. |
| G9 | `release-check` on the develop → `main` PR, not only after the tag | A red check blocks the merge. The post-tag job remains a second fence. |
| G10 | Post-tag smoke | Download the published artifact, `pgwd -version`, `-h` without secrets, dry-run against a throwaway Postgres. |
| G11 | `SECURITY.md` | Threat model, supported version = latest release, yank procedure (“do not install X”; mark prerelease; do not retag the same `vX.Y.Z`). Remove the `0.2.x` example. |
| G12 | Package upgrade | deb/rpm upgrade leaves the unit enabled (#70 / Track A). |

Manual before the tag: `make test-platforms` on the VMs that the change touches; soak daemon 15–30 min with `/metrics` + CSV.

---

## Out of scope

- Per-database `kube.postgres` inside `databases:`
- New notifier channels, `slog` migration, `nokube` build tag
- Mutating Postgres, built-in GUI, multi-cluster in one process
- Marketing sites and pgwd-selfhosted image pin (follow the good tag, after it exists)
- Operator cluster pentest; correctness of `pg_stat_activity` beyond the current queries

---

## File map

| Area | Files |
|------|--------|
| Env parse | `internal/config/config.go`, validator, README/SPEC, upgrade note if startup becomes strict |
| Webhook URL / redirects | `internal/notify/` HTTP client, redact helpers, tests |
| OpenBSD pledge | OpenBSD pledge call site in `cmd/pgwd` / `internal/cli` |
| kube race | `internal/kube/` port-forward wait + tests |
| install.sh | `scripts/install.sh`, README install one-liner |
| Pins | `.github/workflows/*.yml`, `testing/scripts/test-e2e-kube.sh` |
| SQLite | `internal/store/` sqlite open + LastStates query |
| `-strict` / multi-DB exit | `internal/cli/`, `cmd/pgwd` black-box tests |
| Threshold override / levels | `internal/config`, `internal/validator` |
| `/metrics` auth/TLS | `internal/httpsrv`, SPEC, CHANGELOG |
| Notifier 429 / escape | `internal/notify` |
| Docs #91 | `README.md`, `SPECIFICATIONS.md`, `docs/README.md` |
| Gates | `GNUmakefile`, `.github/workflows/ci.yml`, `release.yml`, `SECURITY.md` |
| Track A oracles | `internal/run/*_test.go`, `cmd/pgwd/main_test.go`, `testing/scripts/test-e2e-kube.sh`, `testing/platforms/` upgrade role |

---

## Tasks

Checkboxes are the 1.3 implementation list. Track A oracles may land before `v1.2.3` if they fit a docs-or-test PR; they stay listed here until they pass so the version bump cannot hide them.

### Task 0: Tracker matches `develop`

- [ ] Close #63–#77 only after each Track A oracle for that issue passes (or record the remaining oracle here and keep the issue open)
- [ ] Leave #78–#91 open until Track B ships
- [ ] After 1.2.3 ships, ROADMAP **Current release** moves; this file stays the 1.3 checklist

### Task 1: Track A oracles

- [x] A1 sqlite cycle for #63
- [ ] S10 CI usage/help secret scan for #64
- [x] K3 YAML `databases:` + `kube.loki` e2e for #65
- [ ] Explicit missing `-config` path for #67
- [ ] Expired-check notify/persist cycle for #68
- [ ] Assert `WriteTimeout` / `MaxHeaderBytes` for #72
- [ ] Stronger update-check assertion for #74
- [ ] PagerDuty connect→resolve cycle for #75
- [ ] deb/rpm upgrade keeps the unit enabled for #70

### Task 2: Config honesty and validation (#78, #87, #88)

- [x] Failing tests for bad env ints/bools, CLI vs per-DB YAML, invalid `threshold.levels`
- [x] Implement the locked parse/override/reject contract (#78, #88 shipped earlier; #87 CLI→`databases[]`)
- [x] SPEC + CHANGELOG (#87)

### Task 3: Notifier and webhook hygiene (#79, #90)

- [x] Failing tests: URL parse error redaction, redirect header drop, 429 retry, drain cap, Slack/Loki escape
- [x] Implement
- [x] SPEC notify section if behavior is operator-visible

### Task 4: OpenBSD pledge (#80)

- [x] Reorder `ApplyPledge` after store/HTTP; promises `wpath cpath flock` (drop `proc exec`)
- [x] Unit test for `PledgePromises` contents
- [x] Documented manual VM check in `contrib/openbsd/README.md`

### Task 5: kube timeout race (#81)

- [x] Test that forces ForwardPorts write vs timeout
- [x] Synchronize `errOut`
- [x] `go test -race` on that package

### Task 6: Store concurrency (#84)

- [x] WAL + busy timeout
- [x] Deterministic LastStates order
- [x] Concurrent scrape + insert test

### Task 7: Daemon exit contract (#85, #86)

- [x] `-strict` daemon does not exit 4 on one notifier failure
- [x] Multi-DB one-shot non-zero when every target fails
- [x] SPEC exit-code table
### Task 8: `/metrics` fail-closed off loopback (#89)

- [x] Lock the contract: refuse serve (startup validation) when anonymous off loopback
- [x] Tests for loopback vs non-loopback
- [x] Optional TLS deferred (upgrade note); auth/bind contract ships first
- [x] CHANGELOG **Changed** + `docs/UPGRADE-1.2-to-1.3.md`

### Task 9: Supply chain (#82, #83, G7–G9)

- [x] `install.sh`: `curl -f`, checksums, Cosign when present, published arches only
- [x] Pin Actions (SHA) and GoReleaser version; checksum kind/kubectl (1.2.4)
- [ ] Tag == `VERSION` check; release-check on develop → `main` (**1.3.1**)

### Task 10: Anti-yank makefile and SECURITY.md (G1–G4, G10–G11) — **1.3.1**

- [ ] `make test` / `release-check` with `-race`
- [ ] Secret oracle suite in CI
- [ ] Fuzz seed corpus
- [x] `SECURITY.md` supported-version table uses the latest published release (yank procedure stays **1.3.1**)
- [ ] Post-tag smoke documented in the release steps

### Task 11: Remaining docs (#91)

- [x] README kube+`databases:` sentence, history row 1.2.1, 1.2.2 changelog anchor
- [x] SPEC distroless image and current kube password path (no live `pods/exec`)
- [x] `docs/README.md` band table already points here after this plan lands

### Task 12: Release 1.3.0

- [ ] Dedicated `chore/release-1.3.0` PR: `VERSION`, CHANGELOG, badge, VHS, man `.TH`, BSD port sync
- [ ] Current `make release-check` and `make test-platforms` (expanded anti-yank gates stay **1.3.1**)
- [ ] PR `develop` → `main`; annotated tag `v1.3.0` on `main`

---

## Success criteria (1.3.0 honest minimum)

- [ ] Operator upgrade note covers #78 / #88 / #89 and the 1.3 behavior changes
- [ ] README / SPEC / `docs/README.md` match the shipped contract
- [ ] Current `make release-check` green; platform cycle green on affected OS
- [ ] Tag `v1.3.0` from `main`

## Success criteria (1.3.1)

- [ ] Every Track A oracle in the carry-forward table passes on `develop`
- [ ] Anti-yank gates G1–G12 are true
- [ ] Tag `v1.3.1` from `main`

---

## Next step

Land the 1.3.0 honesty docs, run current release-check and platform tests, then the dedicated `chore/release-1.3.0` PR. Keep leftover oracles and anti-yank gates on this plan for **1.3.1**.
