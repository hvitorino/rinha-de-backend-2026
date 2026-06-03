# Spec: Local docker-compose Validation (fraud-detection API)

The Coder executes this end-to-end, captures results, and writes
`.pipeline/test-results.md`. All paths absolute. Repo root:
`/Users/hamonvitorino/workspace/rinha-de-backend-2026`.

---

## OPEN QUESTIONS (read before executing)

1. **Image availability.** `docker-compose.yml` pins
   `image: docker.io/hvitorino/rinha-fraud:latest`. It is unknown whether this
   tag exists locally or in the registry. DEFAULT DECISION for this spec:
   build it locally and tag it with the exact name compose expects
   (Build Strategy Option A below). This keeps `docker-compose.yml` UNMODIFIED
   and is the most faithful to the real submission. Do NOT edit
   `docker-compose.yml` unless Option A fails.

2. **Latency target number.** The task asks to "record p99 as a scoring
   reference" but gives no hard threshold. There is NO documented p99 pass/fail
   bound. This spec treats latency as REPORT-ONLY (record p50/p95/p99), not a
   pass/fail gate. Confirm if a hard p99 ceiling should be enforced.

3. **Load tool availability.** The latency phase assumes `curl` (always
   present) and optionally GNU `date`/`python3` for percentile math. macOS
   `date` lacks `%N` nanoseconds. This spec uses `python3` for timing +
   percentiles (present on the host) to avoid that gap. If `python3` is
   unavailable, fall back to the `curl -w "%{time_total}"` method noted in
   Phase 4.

---

## Verified facts (from source — do not re-derive)

- API binary listens on `:8080` (`cmd/api/main.go` line 64-65).
- Routes (`cmd/api/main.go` lines 60-61):
  - `GET /ready` -> 200, body `{"status":"ok"}` (lines 76-80).
  - `POST /fraud-score` -> 200, body `{"approved":<bool>,"fraud_score":<number>}`
    (struct `fraudResponse`, lines 33-36, 115-124).
- Safe-default behavior (NO 5xx by design):
  - Non-POST method -> 200 + `{"approved":true,"fraud_score":0.0}` (lines 91-95, 127-131).
  - Malformed/undecodable JSON body -> 200 + same default (lines 101-106).
  - Panic in handler -> recovered -> 200 + same default (lines 84-89).
  - Server `ReadTimeout`/`WriteTimeout` = 2s (lines 66-67).
- `approved = fraud_score < 0.6` (line 114). `fraud_score` is a float32.
- LB: nginx on port 9999, upstream round-robins `api-1:8080` + `api-2:8080`,
  keepalive 64 (`nginx.conf`). Host-exposed port = **9999** only
  (`docker-compose.yml` line 6). api-1/api-2 ports are NOT host-published;
  reach them only via the `lb` at `http://localhost:9999`.
- Container resource limits (`docker-compose.yml`):
  - `lb`: cpus 0.15, mem 16MB.
  - `api-1`: cpus 0.425, mem 165MB.
  - `api-2`: cpus 0.425, mem 165MB.
  - Total ceiling: cpus 1.0, mem 346MB (<= 350MB target).
- Build needs `resources/references.json.gz` (present) -> preprocessed to
  `/data/refs.bin` in image stage `prep` (`Dockerfile` lines 1-7, 19).
- Each API reads refs from `REFS_PATH=/data/refs.bin` (compose env;
  `cmd/api/main.go` lines 46-49).
- `resources/example-payloads.json` is a JSON array of 51 objects. Each object
  is itself a full fraud-score request payload (has `id`, `transaction`,
  `customer`, `merchant`, `terminal`, `last_transaction`). POST each object
  AS-IS to `/fraud-score`.

NOTE on `deploy.resources.limits`: these are Compose-spec (Swarm) keys. With
plain `docker compose up` (non-Swarm) they are honored by Compose v2 on Docker
Desktop as container limits, but verify enforcement in Phase 5 via `docker
stats` (the real check) rather than trusting the config alone.

---

## Files

- READ-ONLY (do not modify): `docker-compose.yml`, `nginx.conf`, `Dockerfile`,
  `cmd/api/main.go`, `resources/example-payloads.json`.
- CREATE: `.pipeline/test-results.md` (the report — see Phase 6).
- TEMP (delete after run, do NOT commit): `/tmp/rinha-test/` scratch dir for
  per-request bodies, timing samples, raw stats.

Do NOT commit anything in this phase. This is validation only.

---

## Build Strategy

Pick the first that applies.

- **Option A (DEFAULT): build locally, tag as compose expects.**
  ```bash
  cd /Users/hamonvitorino/workspace/rinha-de-backend-2026
  docker build -t docker.io/hvitorino/rinha-fraud:latest .
  ```
  Leaves `docker-compose.yml` untouched; `up` then uses the freshly built
  local image (Docker resolves the local tag first; it will not pull if the
  tag exists locally).

- **Option B (only if A fails to build / you must avoid building the full
  image now): temporarily switch compose to `build: .`.** Make an in-place
  COPY, do not edit the original:
  ```bash
  cp docker-compose.yml /tmp/rinha-test/docker-compose.local.yml
  # In the copy, for BOTH api-1 and api-2, replace the line
  #   image: docker.io/hvitorino/rinha-fraud:latest
  # with
  #   build: .
  # then run all compose commands with: -f /tmp/rinha-test/docker-compose.local.yml
  ```
  Keep `lb` as-is (`image: nginx:1.27-alpine`).

- **Option C: skip build.** Only if `docker image inspect
  docker.io/hvitorino/rinha-fraud:latest` already succeeds (image present
  locally). Then go straight to startup.

Decision logic at runtime:
```bash
if docker image inspect docker.io/hvitorino/rinha-fraud:latest >/dev/null 2>&1; then
  echo "image present -> Option C"
else
  echo "image missing -> Option A (build)"
fi
```

---

## Phase 0 — Preconditions (abort run if any FAILS)

```bash
cd /Users/hamonvitorino/workspace/rinha-de-backend-2026
mkdir -p /tmp/rinha-test

docker --version            # FAIL if docker not found
docker compose version      # FAIL if compose v2 not found (note: "docker compose", not "docker-compose")
docker info >/dev/null 2>&1 && echo "daemon up" || echo "FAIL: docker daemon not running"

test -f docker-compose.yml && echo "compose file ok" || echo "FAIL: no compose file"
test -f nginx.conf && echo "nginx ok" || echo "FAIL: no nginx.conf"
test -f resources/example-payloads.json && echo "payloads ok" || echo "FAIL: no payloads"
test -f resources/references.json.gz && echo "refs ok" || echo "FAIL: no references.json.gz (build will fail)"

# Config validity (parses + interpolates compose file)
docker compose config >/dev/null && echo "compose config valid" || echo "FAIL: compose config invalid"
```

If `docker compose version` fails but legacy `docker-compose version` works,
substitute `docker-compose` for `docker compose` in ALL later commands and note
it in the report. If the daemon is down, ABORT and report — nothing else can run.

---

## Phase 1 — Build (conditional) + Startup

```bash
cd /Users/hamonvitorino/workspace/rinha-de-backend-2026

# Clean any prior run first (idempotent)
docker compose down --remove-orphans 2>/dev/null

# Build per Build Strategy (Option A default)
if ! docker image inspect docker.io/hvitorino/rinha-fraud:latest >/dev/null 2>&1; then
  docker build -t docker.io/hvitorino/rinha-fraud:latest . | tail -20
fi

# Start detached
docker compose up -d

# Confirm three containers exist and are running
docker compose ps
```

Expected: `lb`, `api-1`, `api-2` all `running`/`Up`. If any is `exited`/
`restarting`, capture logs immediately:
```bash
docker compose logs api-1 --tail 50
docker compose logs api-2 --tail 50
docker compose logs lb --tail 50
```
A common failure is api containers exiting because refs failed to load — the
log line to look for is `refs loaded: count=<N>` (success) vs
`failed to load refs` (fail -> record as FAIL, abort remaining phases).

### Network connectivity check (services see each other)

```bash
# lb must resolve/reach api upstreams on the bridge network
docker compose exec lb wget -qO- http://api-1:8080/ready ; echo
docker compose exec lb wget -qO- http://api-2:8080/ready ; echo
```
(nginx:alpine has `wget`, not `curl`.) Expect `{"status":"ok"}` from each.
If `wget` is absent in the lb image, skip this sub-check and rely on Phase 2
(an end-to-end 200 through the LB already proves connectivity).

---

## Phase 2 — Readiness gate (poll /ready, max 30s)

```bash
ready=0
for i in $(seq 1 30); do
  code=$(curl -s -o /dev/null -w '%{http_code}' http://localhost:9999/ready)
  if [ "$code" = "200" ]; then ready=1; echo "ready after ${i}s"; break; fi
  sleep 1
done
[ "$ready" = "1" ] && echo "READY PASS" || echo "READY FAIL (timeout 30s)"
curl -s http://localhost:9999/ready ; echo   # expect {"status":"ok"}
```

PASS: HTTP 200 within 30s. FAIL: timeout -> abort Phases 3-5, still run
cleanup, report FAIL.

---

## Phase 3 — Load example payloads

Extract each array element into its own file for per-request POSTs. Use the
host (jq if present, else python3 — python3 is the reliable fallback):

```bash
python3 - <<'PY'
import json, os
src="/Users/hamonvitorino/workspace/rinha-de-backend-2026/resources/example-payloads.json"
out="/tmp/rinha-test/payloads"
os.makedirs(out, exist_ok=True)
data=json.load(open(src))
for i,obj in enumerate(data):
    json.dump(obj, open(f"{out}/{i:03d}.json","w"))
print("wrote", len(data), "payloads to", out)
PY
```

The file has 51 payloads. The task requires testing 5-10 in Phase 4's
correctness pass; use the FIRST 10 (`000.json`..`009.json`) for the
correctness/format assertions, and ALL 51 cycled for the latency load
(Phase 4). Both are derived from the same set.

---

## Phase 4 — Correctness + latency

### 4a. Correctness (first 10 payloads through the LB)

For each of `000.json`..`009.json`:
```bash
for f in /tmp/rinha-test/payloads/00*.json; do
  resp=$(curl -s -w '\n%{http_code}' -X POST \
    -H 'Content-Type: application/json' \
    --data-binary @"$f" http://localhost:9999/fraud-score)
  body=$(printf '%s' "$resp" | sed '$d')
  code=$(printf '%s' "$resp" | tail -1)
  echo "$f -> $code $body"
done
```
ASSERT per response:
- HTTP code == 200.
- Body parses as JSON with EXACTLY keys `approved` (bool) and `fraud_score`
  (number).
- `fraud_score` in `[0.0, 1.0]` (search returns a normalized score; out of
  this range = anomaly to flag in report).
- `approved == (fraud_score < 0.6)` — cross-check the documented rule.
Record any mismatch as a correctness failure (not a 5xx, but a contract break).

### 4b. Latency (>= 100 sequential requests, measured at the LB)

Use python3 for monotonic timing + percentiles (avoids macOS `date %N` gap):

```bash
python3 - <<'PY'
import json, os, time, urllib.request, glob
url="http://localhost:9999/fraud-score"
files=sorted(glob.glob("/tmp/rinha-test/payloads/*.json"))
bodies=[open(f,'rb').read() for f in files]
N=200  # >=100; cycles through the 51 payloads
lat=[]; errors=0; codes={}
for i in range(N):
    data=bodies[i % len(bodies)]
    req=urllib.request.Request(url, data=data,
        headers={'Content-Type':'application/json'}, method='POST')
    t0=time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=5) as r:
            code=r.getcode(); r.read()
    except urllib.error.HTTPError as e:
        code=e.code
    except Exception:
        code=0; errors+=1
    dt=(time.perf_counter()-t0)*1000.0
    lat.append(dt); codes[code]=codes.get(code,0)+1
lat.sort()
def pct(p): 
    import math; k=max(0,min(len(lat)-1,int(round((p/100)*len(lat))-1))); return lat[k]
fivexx=sum(v for c,v in codes.items() if 500<=c<600)
res={"count":N,"p50_ms":round(pct(50),2),"p95_ms":round(pct(95),2),
     "p99_ms":round(pct(99),2),"max_ms":round(lat[-1],2),
     "status_codes":codes,"transport_errors":errors,"http_5xx":fivexx}
json.dump(res, open("/tmp/rinha-test/latency.json","w"), indent=2)
print(json.dumps(res, indent=2))
PY
```

Fallback if python3 unavailable — loop curl, sum `%{time_total}`, compute
percentiles with `sort -n` + `awk`:
```bash
for i in $(seq 1 100); do
  f=/tmp/rinha-test/payloads/$(printf '%03d' $((i % 51))).json
  curl -s -o /dev/null -w '%{time_total} %{http_code}\n' -X POST \
    -H 'Content-Type: application/json' --data-binary @"$f" \
    http://localhost:9999/fraud-score
done | tee /tmp/rinha-test/raw-latency.txt
```

RECORD p50/p95/p99 (report-only per OPEN QUESTION 2). COUNT any 5xx.

---

## Phase 5 — Resource usage (under load)

Capture `docker stats` WHILE a load is running so numbers are realistic.
Two-terminal pattern, run sequentially from one shell:

```bash
# Background a 30s load generator
( end=$((SECONDS+30)); while [ $SECONDS -lt $end ]; do
    for f in /tmp/rinha-test/payloads/00*.json; do
      curl -s -o /dev/null -X POST -H 'Content-Type: application/json' \
        --data-binary @"$f" http://localhost:9999/fraud-score
    done
  done ) &
LOADPID=$!

# Sample stats ~ every 2s for 30s
for i in $(seq 1 15); do
  docker stats --no-stream --format \
    '{{.Name}} {{.MemUsage}} {{.CPUPerc}}' lb api-1 api-2 \
    | tee -a /tmp/rinha-test/stats.txt
  echo "---" >> /tmp/rinha-test/stats.txt
  sleep 2
done
wait $LOADPID 2>/dev/null
```

From `/tmp/rinha-test/stats.txt`, extract the PEAK MemUsage (first number,
before `/`) and PEAK CPUPerc per container. `MemUsage` format is
`<used> / <limit>`; parse the used side. Convert MiB/MB consistently
(docker reports MiB; 165MB limit ~= 157.4MiB — note units in the report and
compare against the configured limit shown in the `/ <limit>` field too).

THRESHOLDS (the real gate):
- api-1 peak mem < 165MB.
- api-2 peak mem < 165MB.
- lb peak mem < 16MB.
- Sum(api-1, api-2, lb) peak mem <= 350MB.
- Total CPU (sum of CPUPerc / 100) <= 1.0 cores at peak.

Also confirm the `/ <limit>` column shows the configured limits (proves
limits were applied at all). If the limit column shows the HOST total memory
instead of 165MB, then `deploy.resources.limits` was NOT enforced — record
this as a config WARNING (common with non-Swarm compose) and report the raw
usage anyway.

---

## Phase 6 — Report

Write `.pipeline/test-results.md` containing, in this order:
1. Run metadata: date, branch, build strategy used (A/B/C), image id
   (`docker image inspect -f '{{.Id}}'`), `docker compose version`.
2. Phase results table: Phase 0-5, each PASS/FAIL/WARN with one-line evidence.
3. Endpoint correctness: the 10-payload table (`file -> code, approved,
   fraud_score`), plus the contract assertions outcome.
4. Latency: p50/p95/p99/max ms, request count, status-code histogram, 5xx
   count (from `/tmp/rinha-test/latency.json`).
5. Resource usage: peak mem + peak CPU per container, total mem, total CPU,
   each vs its threshold (PASS/FAIL), and the limit-enforcement note.
6. Error handling results (Phase 7 below).
7. Overall verdict: PASS or FAIL with the deciding criteria listed.

---

## Phase 7 — Error handling (no 5xx, graceful defaults)

Run these AFTER the main phases (server still up), record code + body:

```bash
# 7a. Malformed JSON body -> expect 200 + {"approved":true,"fraud_score":0.0}
curl -s -w '\n%{http_code}\n' -X POST -H 'Content-Type: application/json' \
  --data-binary 'not json at all' http://localhost:9999/fraud-score

# 7b. Empty body -> expect 200 + default
curl -s -w '\n%{http_code}\n' -X POST -H 'Content-Type: application/json' \
  --data-binary '' http://localhost:9999/fraud-score

# 7c. Wrong method (GET on /fraud-score) -> expect 200 + default
curl -s -w '\n%{http_code}\n' http://localhost:9999/fraud-score

# 7d. Partial/incomplete JSON (valid JSON, missing fields) -> expect 200, valid response
curl -s -w '\n%{http_code}\n' -X POST -H 'Content-Type: application/json' \
  --data-binary '{"id":"x"}' http://localhost:9999/fraud-score

# 7e. Unknown route -> nginx/api 404 is acceptable (NOT a 5xx)
curl -s -o /dev/null -w '%{http_code}\n' http://localhost:9999/nope
```

ASSERT for 7a-7d: HTTP code is 200 (never 5xx); body is valid JSON. 7a/7b/7c
must return the safe default `{"approved":true,"fraud_score":0.0}` (per source
lines 127-131). For 7e a 404 is fine; a 5xx is a FAIL. Any 5xx anywhere across
Phases 2-7 = overall FAIL.

---

## Cleanup (always run, even on failure)

```bash
cd /Users/hamonvitorino/workspace/rinha-de-backend-2026
docker compose down --remove-orphans
rm -rf /tmp/rinha-test
# Do NOT remove the built image unless asked; leave it for reuse.
```

---

## Pass / Fail criteria (overall verdict)

PASS requires ALL of:
- Phase 0 preconditions ok; Phase 1 all three services running; refs loaded.
- Phase 2 `/ready` -> 200 within 30s.
- Phase 4a: all 10 payloads -> 200 with valid `{"approved":bool,
  "fraud_score":number}`; `approved == fraud_score < 0.6` holds.
- Phase 5: api-1 mem < 165MB, api-2 mem < 165MB, total mem <= 350MB,
  total CPU <= 1.0.
- No 5xx across Phases 2-7.
- Phase 7: malformed/empty/wrong-method -> 200 + safe default.

FAIL if ANY of:
- Docker daemon down, or any service fails to start / keeps restarting.
- `/ready` not 200 within 30s.
- Any `/fraud-score` 5xx, or any 5xx in error-handling tests.
- Memory exceeds a per-container or total limit.
- Total CPU exceeds 1.0 cores at peak.
- Response body breaks the `{approved, fraud_score}` contract.

WARN (record, does NOT fail the run by itself):
- p50/p95/p99 latency (report-only — see OPEN QUESTION 2).
- `deploy.resources.limits` not enforced by non-Swarm compose (note it).

---

## Pattern references

- Endpoint contract + safe-default behavior: `cmd/api/main.go`
  (handlers lines 76-131).
- Topology / ports / limits to honor: `docker-compose.yml` + `nginx.conf`.
- Report file format/location precedent: existing `.pipeline/test-results.md`
  (match its heading style; overwrite it with this run's results).
