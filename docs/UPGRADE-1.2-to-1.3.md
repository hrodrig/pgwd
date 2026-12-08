# Upgrading from 1.2.x toward 1.3.0

This note covers **breaking** operator behavior landing on `develop` before the `v1.3.0` tag. Full contract: [SPECIFICATIONS.md](../SPECIFICATIONS.md). Changelog: [CHANGELOG.md](../CHANGELOG.md).

## `/metrics` anonymous bind is fail-closed (#89)

**Before (1.2.x):** `http.listen: ":8080"` with empty `http.metrics_token` only logged a **warning** and still served anonymous `/metrics`.

**After:** the same config is a **startup error**. Anonymous `/metrics` is allowed only when the listen address is **loopback** (`127.0.0.1`, `::1`, `localhost`).

| Bind | Auth | Result |
|------|------|--------|
| `127.0.0.1:8080` | none | OK (anonymous) |
| `:8080` / `0.0.0.0:8080` | none | **Refused** |
| `:8080` | `metrics_token` or basic | OK |

### Migrate

1. **VM / host scrape:** prefer `http.listen: "127.0.0.1:8080"` (or keep a wide bind and set a token).
2. **In-cluster Prometheus/Alloy:** set `http.metrics_token` (Bearer) or basic auth when `listen` is not loopback; configure the scraper with the same credential.
3. Profile `contrib/profiles/daemon-loki.yml` now includes a placeholder `metrics_token`.

Optional TLS for `/metrics` is **not** in this change; use a reverse proxy or mesh if you need HTTPS termination.
