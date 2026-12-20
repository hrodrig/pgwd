# Upgrading from 1.2.x to 1.3.0

This guide helps operators move from **pgwd 1.2.x** to **1.3.0**. It does not replace the full [CHANGELOG](../CHANGELOG.md); it lists **breaking** and **behavior** changes plus a short verify checklist.

**Baseline:** install **v1.3.0** (or later **1.3.x**) from [Releases](https://github.com/hrodrig/pgwd/releases). Behavior contract: [SPECIFICATIONS.md](../SPECIFICATIONS.md).

If you still run **0.9.x**, migrate to **1.0** first: [UPGRADE-0.9-to-1.0.md](./UPGRADE-0.9-to-1.0.md).

---

## Breaking changes (summary)

| Area | 1.2.x | 1.3.0 |
|------|-------|-------|
| Anonymous `/metrics` on non-loopback | Warning, still serves | **Startup error** (#89) |
| Unparseable `PGWD_*` ints/bools/durations | Often silent zero/false | **Startup error** (#78) |
| Invalid `threshold.levels` (e.g. `banana`) | Deferred / odd runtime | **Startup validation error** (#88) |

Everything else below is **behavior** (same config keys) or **awareness** — no forced rewrite unless you hit the cases called out.

---

## 1. `/metrics` anonymous bind is fail-closed (#89)

**Before:** `http.listen: ":8080"` with empty `http.metrics_token` only logged a warning and still served anonymous `/metrics`.

**After:** the same config is a **startup error**. Anonymous `/metrics` is allowed only when the listen address is **loopback** (`127.0.0.1`, `::1`, `localhost`).

| Bind | Auth | Result |
|------|------|--------|
| `127.0.0.1:8080` | none | OK (anonymous) |
| `:8080` / `0.0.0.0:8080` | none | **Refused** |
| `:8080` | `metrics_token` or basic | OK |

### Migrate

**VM / host scrape (preferred):**

```yaml
http:
  listen: "127.0.0.1:8080"
```

**Wide bind (VM or in-cluster `:8080`):**

```yaml
http:
  listen: ":8080"
  metrics_token: "YOUR_LONG_RANDOM_TOKEN"
```

Configure Prometheus / Alloy / ServiceMonitor with the same Bearer credential:

```yaml
authorization:
  credentials: "YOUR_LONG_RANDOM_TOKEN"
```

Profile [contrib/profiles/daemon-loki.yml](../contrib/profiles/daemon-loki.yml) includes a placeholder `metrics_token`. See also [contrib/k8s/README.md](../contrib/k8s/README.md#http-metrics-privacy).

Optional TLS for `/metrics` is **not** in 1.3.0; terminate HTTPS on a reverse proxy or mesh if needed.

---

## 2. Stricter env and levels parsing (#78, #88)

- **`PGWD_INTERVAL=abc`**, **`PGWD_DRY_RUN=maybe`**, and other set-but-unparseable `PGWD_*` values **fail startup** instead of becoming `0` / `false`. Booleans accept `on` / `off` (and the usual `true`/`false`/`1`/`0`/`yes`/`no`).
- Non-empty malformed **`threshold.levels`** (root or `databases[]`) fails **validation** before the first check.

### Migrate

Audit unit drop-ins, cron env files, and Compose/`--env-file` for typos. Fix or remove bad vars. Run a dry-run after upgrade:

```bash
pgwd -config /etc/pgwd/pgwd.conf -dry-run
```

---

## 3. Behavior changes (same keys, different semantics)

### `-strict` and daemon mode (#85)

`-strict` still exits **4** on notifier delivery failure in **one-shot**. In **daemon** mode (`interval` > 0) a failed delivery is **logged** and the process **keeps running** (a transient Slack/Loki outage must not kill the watcher).

### Multi-DB one-shot exit (#86)

If every `databases:` target fails to connect in one-shot mode, pgwd exits **2** (cron no longer sees success on total outage). Partial success remains documented in the SPEC exit table.

### CLI thresholds vs `databases:` YAML (#87)

Visited CLI flags (`-db-threshold-levels`, `-db-threshold-idle`, `-db-threshold-stale`, `-db-stale-age`, `-db-default-threshold-percent`) **override** the matching fields on **every** `databases:` entry. If you relied on per-DB YAML while also passing a global flag, drop the flag or accept the CLI value for all targets.

### Notifiers (#79, #90)

- HTTP clients **do not follow redirects** (Authorization / HMAC are not replayed to another host).
- URL parse / create-request errors are **redacted** (no full path/query with secrets).
- Shared retry honors **429**; response body drains are capped; Slack/Loki payloads escape `"` / `\`.

No config migration; expect fewer silent redirect leaks and better 429 handling.

### SQLite store (#84)

Metrics SQLite opens with **WAL** and a **busy_timeout**. Ensure the directory for `sqlite.path` is writable (WAL sidecar files). OpenBSD: pledge runs **after** store/HTTP setup with promises that allow WAL (#80).

### Install script (#82 follow-up)

`scripts/install.sh` no longer uses `sha256sum --ignore-missing`. If the downloaded archive is missing from `checksums.txt`, install **fails** instead of installing unverified. Cosign remains optional when `cosign` is not on `PATH` (checksum still required).

The script installs only published archives: **amd64** and **arm64** on Linux, Darwin, FreeBSD, OpenBSD, NetBSD, and Windows; **amd64** on DragonFly and Solaris; plus **riscv64** on Linux and OpenBSD. **arm** / `armv7` is not a published archive. FreeBSD and NetBSD **riscv64** are not Go ports and are not released.

---

## 4. Awareness only (no operator action)

| Topic | Note |
|-------|------|
| kube port-forward (#81) | Race-free `errOut` on ready timeout; no config change. |
| Docs (#91) | SPEC runtime is distroless; `pods/exec` discovery remains removed (0.9+). |
| CI patch coverage | Developer/CI gate only; not an operator concern. |
| Go 1.27.5 / `x/net` v0.65.0 | Toolchain and module floor for this release; no config change. |

---

## 5. Verify

```bash
pgwd -version    # expect 1.3.0 (or your installed tag)
pgwd -config /etc/pgwd/pgwd.conf -dry-run

# If you use /metrics on a VM:
curl -fsS http://127.0.0.1:8080/api/pgwd/v1/healthz
# With token on a wide bind:
curl -fsS -H "Authorization: Bearer YOUR_TOKEN" http://HOST:8080/api/pgwd/v1/metrics | head
```

Checklist for multi-platform rollouts (Debian / Ubuntu / Alpine / OpenBSD / …):

1. Unit or cron starts without config errors (especially `#89` / `#78` / `#88`).
2. One-shot cron: intentional total DB outage yields exit **≠ 0** (#86).
3. Daemon + `-strict`: kill a mock notifier briefly — process stays up (#85).
4. OpenBSD: sqlite + `/metrics` loopback or token — no `Abort trap` / pledge kill (#80, #84).
5. Reinstall via `install.sh` against a real release — checksum mismatch fails closed.

After upgrade, skim **[1.3.0]** in [CHANGELOG.md](../CHANGELOG.md).

---

## Related

- [SPECIFICATIONS.md](../SPECIFICATIONS.md) — HTTP `/metrics` operator security
- [contrib/pgwd.conf.example](../contrib/pgwd.conf.example)
- [contrib/profiles/](../contrib/profiles/)
- Operator image pin: [pgwd-selfhosted](https://github.com/hrodrig/pgwd-selfhosted) (`PGWD_VERSION`) after the GHCR tag exists
