#!/usr/bin/env bash
set -euo pipefail

# SENTINEL CI — simulated network partition / degraded bandwidth test suite
# Uses Linux `tc / netem` when available; otherwise falls back to Go-level state-machine tests.
#
# Required coverage:
#   [connected]        → ingest → produce → consume end-to-end
#   [degraded (5% loss, 200ms)]  → store-and-forward engages, low-priority evicted
#   [disconnected]     → local hash chain extends without network, evidence signed locally
#   [reconnect]        → flush mode: priority-first preserves high-provenance entries
#   [stale trust snapshot within grace] → restricted operation, ingest allowed
#   [expired trust snapshot]       → local-only, no new signatures

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

echo "=== SENTINEL netem test suite ==="
echo "Platform: $(uname -s)"

run_go_fsm_tests() {
  echo "[go] running store-and-forward FSM tests..."
  go test -race -count=1 -run 'TestStateMachine|TestSignedQueue|TestHashChain' ./internal/edge/... ./internal/trust/truststate/...
}

if command -v tc >/dev/null 2>&1; then
  IFACE="${SENTINEL_TEST_IFACE:-lo}"
  echo "[netem] using interface: $IFACE"

  echo "[netem] === case: connected baseline ==="
  sudo -n tc qdisc del dev "$IFACE" root 2>/dev/null || true
  sudo -n tc qdisc add dev "$IFACE" root netem delay 5ms loss 0.01% 25%
  go test -race -count=1 -timeout=60s ./... 2>&1 | tail -5

  echo "[netem] === case: degraded (200ms, 5% loss) ==="
  sudo -n tc qdisc change dev "$IFACE" root netem delay 200ms 50ms 25% loss 5% 25% rate 1mbit
  go test -race -count=1 -timeout=90s -run 'FSM|Queue.*Degraded|Flush' ./internal/edge/... 2>&1 | tail -5

  echo "[netem] === case: disconnected (100% loss) ==="
  sudo -n tc qdisc change dev "$IFACE" root netem loss 100%
  go test -race -count=1 -timeout=60s -run 'Disconnected|LocalOnly|StoreForward' ./internal/edge/... ./internal/trust/truststate/... 2>&1 | tail -5

  echo "[netem] === case: reconnect + flush ==="
  sudo -n tc qdisc change dev "$IFACE" root netem delay 20ms
  go test -race -count=1 -timeout=90s -run 'Flush|Reconnect|TransportUp' ./internal/edge/... ./internal/comms/... 2>&1 | tail -5

  echo "[netem] restoring baseline..."
  sudo -n tc qdisc del dev "$IFACE" root 2>/dev/null || true
else
  echo "[netem] 'tc' not available on this platform; running Go-level FSM coverage only."
  run_go_fsm_tests
fi

echo "[netem] all tests passed."
