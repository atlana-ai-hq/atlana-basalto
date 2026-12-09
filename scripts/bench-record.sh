#!/usr/bin/env bash
# Hook latency benchmark: times `basalto record` cold starts (a new process
# each run, as a hook is) against a temp DB, with a distinct prompt per run
# so every run inserts. Exits 1 when p95 exceeds the 50 ms budget.
# Usage: scripts/bench-record.sh [runs]          (default 200)
#        BENCH_SPIKE=1 scripts/bench-record.sh   (time the 1.1 spike binary instead)
set -euo pipefail
RUNS=${1:-200}
cd "$(dirname "$0")/.."
TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
if [ -n "${BENCH_SPIKE:-}" ]; then
  go build -o "$TMP/bin" ./spike/coldrecord; MODE=spike
else
  go build -o "$TMP/bin" ./cmd/basalto; MODE=record
fi
python3 - "$RUNS" "$TMP/bin" "$TMP/db/basalto.db" testdata/claude/user_prompt_submit.json "$MODE" <<'PY'
import json, os, platform, subprocess, sys, time
runs, binary, db, fixture, mode = int(sys.argv[1]), sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5]
base = json.load(open(fixture))
env = dict(os.environ, BASALTO_DB=db)
cmd = [binary, "record"] if mode == "record" else [binary, db]
os.makedirs(os.path.dirname(db), exist_ok=True)
def once(i):
    base["prompt"], base["prompt_id"] = f"benchmark prompt {i} com decisão", f"bench-{i}"
    p = json.dumps(base).encode()
    t = time.perf_counter(); subprocess.run(cmd, input=p, env=env, check=True)
    return (time.perf_counter() - t) * 1000
once(-1)  # warm-up: creates the DB and schema
ts = sorted(once(i) for i in range(runs))
p50, p95 = ts[len(ts)//2], ts[int(len(ts)*0.95) - 1]
print(f"{mode} on {platform.system().lower()}/{platform.machine()}: runs={runs} p50={p50:.1f}ms p95={p95:.1f}ms max={ts[-1]:.1f}ms")
ok = p95 <= 50
print("GO" if ok else "NO-GO", "(target p95 <= 50 ms)")
sys.exit(0 if ok else 1)
PY
