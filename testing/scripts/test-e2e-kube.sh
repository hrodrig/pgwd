#!/usr/bin/env bash
# E2E test: pgwd with -kube-postgres and -kube-loki against a kind cluster.
# Creates cluster, deploys Postgres and Loki, runs pgwd -dry-run and -force-notification, destroys cluster.
# Requires: kind, kubectl, docker
set -e

CLUSTER_NAME="${PGWD_E2E_CLUSTER:-pgwd-e2e}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
K8S_DIR="$REPO_ROOT/testing/k8s"

# Port-forward PIDs (set when multidb section runs; kill_pf is safe if unset).
PF1_PID=""
PF2_PID=""
PF3_PID=""

kill_pf() {
  [ -n "${PF1_PID:-}" ] && kill "$PF1_PID" 2>/dev/null || true
  [ -n "${PF2_PID:-}" ] && kill "$PF2_PID" 2>/dev/null || true
  [ -n "${PF3_PID:-}" ] && kill "$PF3_PID" 2>/dev/null || true
}

# Poll Loki until a stream matches query, or fail. Used by the flag path and YAML kube.loki path.
wait_loki_query() {
  local port="$1"
  local query="$2"
  local label="$3"
  local result=""
  local ok=0
  for wait_secs in 5 5 10 10; do
    sleep "$wait_secs"
    echo "  querying Loki (${label}, after ${wait_secs}s wait)..."
    result=$(curl -sf "http://127.0.0.1:${port}/loki/api/v1/query_range?query=${query}&limit=1" 2>/dev/null || echo "")
    if [ -n "$result" ] && echo "$result" | grep -q 'pgwd'; then
      ok=1
      echo "--- Loki query response (${label}, raw) ---"
      echo "$result"
      echo "--- end ---"
      break
    fi
  done
  if [ "$ok" -ne 1 ]; then
    echo "--- Loki query response (${label}, raw) ---"
    echo "$result"
    echo "--- end ---"
    echo "ERROR: Could not verify ${label} in Loki after multiple attempts."
    return 1
  fi
}

cleanup_kind() {
  echo "Cleaning up: kind delete cluster --name $CLUSTER_NAME"
  kind delete cluster --name "$CLUSTER_NAME" 2>/dev/null || true
}

# Always tear down the kind cluster on exit, and stop port-forwards if they were started.
full_cleanup() {
  kill_pf
  cleanup_kind
}
trap full_cleanup EXIT

# Remove stale cluster from a previous interrupted or successful run (trap used to be cleared mid-script).
echo "Ensuring no stale kind cluster: $CLUSTER_NAME"
cleanup_kind

echo "Creating kind cluster: $CLUSTER_NAME"
kind create cluster --name "$CLUSTER_NAME" --wait 60s

echo "Deploying Postgres..."
kubectl apply -f "$K8S_DIR/postgres.yaml"

echo "Deploying Loki..."
kubectl apply -f "$K8S_DIR/loki.yaml"

echo "Waiting for Postgres pods to be ready..."
kubectl wait --for=condition=ready pod -l app=postgres -n pgwd-e2e --timeout=120s
kubectl wait --for=condition=ready pod -l app=postgres2 -n pgwd-e2e --timeout=120s
kubectl wait --for=condition=ready pod -l app=postgres3 -n pgwd-e2e --timeout=120s

echo "Waiting for Loki pod to be ready..."
kubectl wait --for=condition=ready pod -l app=loki -n pgwd-e2e --timeout=120s

echo "Building pgwd..."
cd "$REPO_ROOT"
make build

echo "Running pgwd -validate-k8s-access..."
./pgwd -validate-k8s-access

echo "Running pgwd -kube-postgres with -dry-run (inline password)..."
./pgwd -client pgwd-e2e-test \
  -kube-postgres pgwd-e2e/svc/postgres \
  -kube-local-port 15432 \
  -db-url 'postgres://pgwd:pgwd@localhost:15432/pgwd?sslmode=disable' \
  -dry-run

echo "Running pgwd -kube-postgres with kube.password_from_secret..."
SECRET_CONF=$(mktemp)
cat > "$SECRET_CONF" << 'SECRETCONF'
client: pgwd-e2e-secret
interval: 0
dry_run: true
kube:
  postgres: pgwd-e2e/svc/postgres
  local_port: 15432
  password_from_secret:
    namespace: pgwd-e2e
    name: postgres-credentials
    key: password
databases:
  - url: "postgres://pgwd@localhost:15432/pgwd?sslmode=disable"
SECRETCONF
./pgwd -config "$SECRET_CONF"
rm -f "$SECRET_CONF"

echo "Running pgwd multi-database (databases: 3 Postgres via port-forward)..."
kubectl port-forward -n pgwd-e2e svc/postgres 15432:5432 &
PF1_PID=$!
kubectl port-forward -n pgwd-e2e svc/postgres2 15433:5432 &
PF2_PID=$!
kubectl port-forward -n pgwd-e2e svc/postgres3 15434:5432 &
PF3_PID=$!
sleep 3
MULTIDB_CONF=$(mktemp)
cat > "$MULTIDB_CONF" << 'MULTIDBCONF'
client: pgwd-e2e-multidb
interval: 0
dry_run: true
databases:
  - url: postgres://pgwd:pgwd@localhost:15432/pgwd?sslmode=disable
    client: pgwd-e2e-multidb-pgwd
  - url: postgres://pgwd:pgwd@localhost:15433/analytics?sslmode=disable
    client: pgwd-e2e-multidb-analytics
  - url: postgres://pgwd:pgwd@localhost:15434/replica?sslmode=disable
    client: pgwd-e2e-multidb-replica
MULTIDBCONF
./pgwd -config "$MULTIDB_CONF" -dry-run -interval 0 || { rm -f "$MULTIDB_CONF"; exit 1; }
rm -f "$MULTIDB_CONF"
kill_pf
PF1_PID=""
PF2_PID=""
PF3_PID=""

echo "Running pgwd -kube-postgres -kube-loki with -force-notification (daemon mode to keep port-forward up)..."
./pgwd -client pgwd-e2e-test \
  -kube-postgres pgwd-e2e/svc/postgres \
  -kube-local-port 15432 \
  -kube-loki pgwd-e2e/svc/loki \
  -kube-loki-local-port 13100 \
  -db-url 'postgres://pgwd:pgwd@localhost:15432/pgwd?sslmode=disable' \
  -force-notification \
  -interval 60 &
PGWD_PID=$!

echo "Waiting for pgwd to send notification and Loki to index..."
# Loki may need extra time to ingest and make the log queryable; poll with backoff.
if ! wait_loki_query 13100 '%7Bapp%3D%22pgwd%22%7D' "flag kube-loki"; then
  kill $PGWD_PID 2>/dev/null || true
  exit 1
fi

kill $PGWD_PID 2>/dev/null || true
wait $PGWD_PID 2>/dev/null || true
sleep 2

echo "Running pgwd YAML databases: + kube.loki without kube.postgres..."
kubectl port-forward -n pgwd-e2e svc/postgres 15432:5432 &
PF1_PID=$!
sleep 3
YAML_LOKI_CONF=$(mktemp)
cat > "$YAML_LOKI_CONF" << 'YAMLLOKICONF'
client: pgwd-e2e-yaml-loki
interval: 60
kube:
  loki: pgwd-e2e/svc/loki
  loki_local_port: 13100
  loki_remote_port: 3100
databases:
  - url: postgres://pgwd:pgwd@localhost:15432/pgwd?sslmode=disable
    client: pgwd-e2e-yaml-loki
YAMLLOKICONF
./pgwd -config "$YAML_LOKI_CONF" -force-notification &
PGWD_YAML_PID=$!

if ! wait_loki_query 13100 '%7Bclient%3D%22pgwd-e2e-yaml-loki%22%7D' "YAML databases + kube.loki"; then
  kill $PGWD_YAML_PID 2>/dev/null || true
  rm -f "$YAML_LOKI_CONF"
  exit 1
fi

kill $PGWD_YAML_PID 2>/dev/null || true
wait $PGWD_YAML_PID 2>/dev/null || true
rm -f "$YAML_LOKI_CONF"
kill_pf
PF1_PID=""

echo "E2E kube test passed (flag kube-loki and YAML databases + kube.loki verified in Loki)."
