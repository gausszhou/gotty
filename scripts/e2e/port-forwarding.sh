#!/usr/bin/env bash
# Port-forwarding e2e (docs/feat/0009).
#
# Drives a real `gotty serve` and exercises the deployment-level TCP mappings
# through the public API, without needing sshd: the target is gotty's own
# HTTP port, so a successful request through the mapped port proves bytes
# flowed in both directions.
#
#   1. a fresh server has no mappings;
#   2. PUT starts a listener immediately and the response says active;
#   3. an HTTP request through the mapped port reaches the web server;
#   4. the list is persisted and survives a restart;
#   5. the connectivity test endpoint dials live targets and reports closed ones;
#   6. clearing the list closes the listener;
#   7. a browser cross-site PUT is rejected (403);
#   8. a corrupt forwards file aborts startup with the path in the error.
#
# Usage: bash scripts/e2e/port-forwarding.sh [path-to-gotty]
# Requires: jq, curl, go, and a built gotty binary (default ./build/gotty).
set -euo pipefail

GOTTY_BIN="${1:-./build/gotty}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../.." && pwd)"
tmp="$(mktemp -d)"
web_port=19050
fwd_port=19051
fwd_port2=19052
server="http://127.0.0.1:$web_port"
forwards_file="$tmp/forwards.json"
server_pid=""

cd "$root"
if [[ "$GOTTY_BIN" != /* ]]; then
  GOTTY_BIN="$root/$GOTTY_BIN"
fi
if [[ ! -x "$GOTTY_BIN" ]]; then
  echo "gotty binary not executable: $GOTTY_BIN" >&2
  echo "build it with: go build -o build/gotty ." >&2
  exit 1
fi
for tool in jq curl; do
  command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 1; }
done

fail() {
  echo "FAIL: $*" >&2
  echo "---- server log ----" >&2
  tail -n 40 "$tmp/server.log" >&2 2>/dev/null || true
  exit 1
}

cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT

start_server() {
  "$GOTTY_BIN" serve \
    --address 127.0.0.1 \
    --port "$web_port" \
    --forwards-file "$forwards_file" \
    --session-file "" \
    --title-file "" \
    --log-file "" \
    >>"$tmp/server.log" 2>&1 &
  server_pid=$!
  local i
  for i in $(seq 1 100); do
    if curl -fsS "$server/api/title" >/dev/null 2>&1; then
      return 0
    fi
    if ! kill -0 "$server_pid" 2>/dev/null; then
      fail "server exited during startup"
    fi
    sleep 0.1
  done
  fail "server did not become ready"
}

stop_server() {
  kill "$server_pid"
  wait "$server_pid" 2>/dev/null || true
  server_pid=""
}

# ---- 1. empty list --------------------------------------------------------
start_server
curl -fsS "$server/api/forwards" | jq -e '.forwards | length == 0' >/dev/null \
  || fail "fresh server should have no mappings"

# ---- 2. PUT applies immediately ------------------------------------------
body="{\"forwards\":[{\"name\":\"web\",\"listen_port\":$fwd_port,\"target_port\":$web_port}]}"
curl -fsS -X PUT -H 'Content-Type: application/json' -d "$body" "$server/api/forwards" \
  | jq -e --argjson p "$fwd_port" '.forwards[0].listen_port == $p and .forwards[0].active == true and .forwards[0].name == "web"' >/dev/null \
  || fail "PUT did not report an active, named mapping"

# ---- 3. traffic through the mapped port ----------------------------------
curl -fsS --max-time 5 "http://127.0.0.1:$fwd_port/api/title" \
  | jq -e 'has("title")' >/dev/null \
  || fail "HTTP request through the mapped port failed"

# ---- 4. persistence across restart ---------------------------------------
jq -e --argjson p "$fwd_port" '.forwards[0].listen_port == $p and .forwards[0].name == "web"' "$forwards_file" >/dev/null \
  || fail "mapping (with its name) was not persisted"
stop_server
start_server
curl -fsS "$server/api/forwards" \
  | jq -e --argjson p "$fwd_port" '.forwards[0].listen_port == $p and .forwards[0].active == true and .forwards[0].name == "web"' >/dev/null \
  || fail "mapping did not survive restart"
curl -fsS --max-time 5 "http://127.0.0.1:$fwd_port/api/title" >/dev/null \
  || fail "restored mapping does not forward"

# ---- 5. connectivity test endpoint ---------------------------------------
# A live target answers ok:true with a latency.
curl -fsS -X POST -H 'Content-Type: application/json' \
  -d "{\"listen_port\":$fwd_port}" "$server/api/forwards/test" \
  | jq -e '.ok == true and .target != null and (.latency_ms >= 0)' >/dev/null \
  || fail "test endpoint did not confirm the live target"

# A closed target is ok:false (200), not an API error.
body="{\"forwards\":[{\"name\":\"web\",\"listen_port\":$fwd_port,\"target_port\":$web_port},{\"name\":\"dead\",\"listen_port\":$fwd_port2,\"target_port\":1}]}"
curl -fsS -X PUT -H 'Content-Type: application/json' -d "$body" "$server/api/forwards" >/dev/null \
  || fail "PUT with a closed-target mapping failed"
curl -fsS -X POST -H 'Content-Type: application/json' \
  -d "{\"listen_port\":$fwd_port2}" "$server/api/forwards/test" \
  | jq -e '.ok == false and (.error | length > 0)' >/dev/null \
  || fail "test endpoint did not report the closed target"

# A port that is not in the list is a 404.
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST \
  -H 'Content-Type: application/json' -d '{"listen_port":19999}' "$server/api/forwards/test")
[[ "$code" == "404" ]] || fail "test on unknown mapping returned $code, want 404"

# ---- 6. clearing closes the listener -------------------------------------
curl -fsS -X PUT -H 'Content-Type: application/json' -d '{"forwards":[]}' "$server/api/forwards" \
  | jq -e '.forwards | length == 0' >/dev/null \
  || fail "PUT [] did not clear the list"
if curl -fsS --max-time 2 "http://127.0.0.1:$fwd_port/api/title" >/dev/null 2>&1; then
  fail "mapped port still answers after clearing the list"
fi

# ---- 7. cross-site browser write is rejected ------------------------------
code=$(curl -s -o /dev/null -w '%{http_code}' -X PUT \
  -H 'Content-Type: application/json' \
  -H 'Origin: http://evil.example' \
  -H 'Sec-Fetch-Site: cross-site' \
  -d '{"forwards":[]}' "$server/api/forwards")
[[ "$code" == "403" ]] || fail "cross-site PUT returned $code, want 403"

# ---- 8. corrupt file is a startup error -----------------------------------
stop_server
printf '{not json' >"$forwards_file"
if "$GOTTY_BIN" serve \
  --address 127.0.0.1 --port "$web_port" \
  --forwards-file "$forwards_file" \
  --session-file "" --title-file "" --log-file "" \
  >>"$tmp/server.log" 2>&1; then
  fail "server started with a corrupt forwards file"
fi
grep -q 'port forwards' "$tmp/server.log" \
  || fail "startup error does not mention port forwards"
grep -q "$forwards_file" "$tmp/server.log" \
  || fail "startup error does not include the file path"

echo "OK: port forwarding e2e"
