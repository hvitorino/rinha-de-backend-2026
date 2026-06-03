# Spec — Final Comprehensive Validation (Public amd64 Image)

Goal: validate the complete fraud-detection API end-to-end against the public
amd64 image `docker.io/hvitorino/rinha-fraud:latest` before creating the
submission branch. The Coder executes every phase below in order and records
results in `.pipeline/test-results.md` using the report format in section R.

---

## OPEN QUESTIONS (resolve before or during execution; record the answer used)

1. **Load intensity (phase 5).** Plan assumes **200 requests, concurrency 10**
   against `POST /fraud-score` via the LB on `:9999`. Confirm this is enough
   to be meaningful but not so heavy it skews latency on the arm64-emulated
   host. If unsure, run as specified.
2. **Latency targets.** No hard p95/p99 thresholds are mandated by the task.
   Treat latency as **informational** (record p50/p95/p99), not pass/fail —
   EXCEPT the hard gate: zero non-200 responses and zero 5xx.
3. **Host architecture.** Host is **arm64 (Apple Silicon)**; the image is
   `linux/amd64` and runs under emulation. Latency numbers are NOT comparable
   to the official amd64 grading host — label them "emulated, indicative only".
4. **Readiness probe path.** `/ready` is served by the Go API on `:8080` and
   proxied by nginx on `:9999`. Poll `http://localhost:9999/ready`. nginx
   proxies `location /` to the upstream, so `/ready` is forwarded. If `:9999`
   is not ready, fall back to per-container `:8080` only for diagnosis, not as
   the pass criterion.
5. **`approved` contract & floating point.** Response `fraud_score` is one of
   `{0.0,0.2,0.4,0.6,0.8,1.0}`. The contract is `approved == (fraud_score < 0.6)`.
   Compare after rounding: `approved == (round(fraud_score,4) < 0.6)`. `0.6`
   itself must yield `approved=false`.

---

## Reference facts (verified from source; do not re-derive)

- API listens on `:8080`; nginx LB listens on `:9999` and round-robins to
  `api-1:8080` and `api-2:8080`. External traffic uses `:9999`.
  Source: `nginx.conf`, `cmd/api/main.go`, `docker-compose.yml`.
- `docker-compose.yml` already pins `docker.io/hvitorino/rinha-fraud:latest`
  for both `api-1` and `api-2`. Do NOT edit it.
- Memory limits in compose: `api-1`=165MB, `api-2`=165MB, `lb`=16MB.
- Routes: only `/ready` and `/fraud-score` are registered on the mux. Any other
  path falls through Go's default ServeMux → **404**. Source: `cmd/api/main.go`.
- `/fraud-score` returns **200 + safe default** `{"approved":true,"fraud_score":0.0}`
  for: non-POST method, malformed JSON, empty body, and any panic (recovered).
  It never returns 5xx by design. Source: `handleFraudScore`, `writeDefault`.
- Response struct: `{"approved":bool,"fraud_score":float}` with
  `approved = score < 0.6`. Source: `fraudResponse`, `handleFraudScore`.
- `resources/example-payloads.json` contains **50 payload objects** (100 `"id":`
  occurrences = 50 top-level `id` + 50 `merchant.id`). Use all 50.
- Go unit tests live in `internal/vectorize/vectorize_test.go` (7 test funcs)
  and `internal/search/search_test.go` (6 test funcs) = **13 test functions**.

---

## Phase 1 — Go unit tests

Run from repo root:

```bash
cd /Users/hamonvitorino/workspace/rinha-de-backend-2026
go test ./... -count=1 -v
```

Test inventory (must ALL pass):
- vectorize: `TestLegitimateAnchor`, `TestFraudAnchor`, `TestClamp`,
  `TestAvgAmountZero`, `TestMCCFallback`, `TestVectorizeMalformedLastTxTimestamp`,
  `TestKnownMerchants`.
- search: `TestScanKNNMatchesBruteForce`, `TestDecisionBoundary`,
  `TestFraudScoreRange`, `TestScanKNNTieBoundaryFuzz`, `TestScanKNNExplicitTie`,
  `TestIndexFraudScoreCrossBucket`.

Pass criteria: exit code 0, `ok` for both `internal/vectorize` and
`internal/search`, 13/13 functions PASS, no `FAIL`/`panic`.
Fail action: capture full `go test` output, stop the pipeline, report which
test failed and its diff. Do NOT proceed to later phases on unit-test failure.

---

## Phase 2 — Bring up stack with the public amd64 image

```bash
cd /Users/hamonvitorino/workspace/rinha-de-backend-2026
docker compose pull            # force-pull latest from Docker Hub
docker compose up -d
```

Readiness wait (poll, do not sleep-and-hope):

```bash
for i in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' http://localhost:9999/ready)
  if [ "$code" = "200" ]; then echo "ready after ${i}s"; break; fi
  sleep 1
done
```

Verify all three containers are `running`:

```bash
docker compose ps
```

Pass criteria:
- `docker compose pull` succeeds and reports the amd64 image (record the
  resolved digest; it should match the one in test-results.md history,
  `sha256:5b9090...` unless rebuilt).
- `/ready` returns `200` with body `{"status":"ok"}` within 60s.
- `docker compose ps` shows `lb`, `api-1`, `api-2` all up.
Fail action: dump `docker compose logs api-1 api-2 lb`, stop, report.

---

## Phase 3 — Endpoint contract validation (single requests)

3a. `/ready`:
```bash
curl -s -w '\n%{http_code}\n' http://localhost:9999/ready
```
Expect body `{"status":"ok"}` and status `200`.

3b. `/fraud-score` valid payload (smoke payload):
```bash
curl -s -w '\n%{http_code}\n' -X POST http://localhost:9999/fraud-score \
  -H 'Content-Type: application/json' \
  -d '{"id":"tx-smoke","transaction":{"amount":384.88,"installments":3,"requested_at":"2026-03-11T20:23:35Z"},"customer":{"avg_amount":769.76,"tx_count_24h":3,"known_merchants":["MERC-009","MERC-001"]},"merchant":{"id":"MERC-001","mcc":"5912","avg_amount":298.95},"terminal":{"is_online":false,"card_present":true,"km_from_home":13.71},"last_transaction":{"timestamp":"2026-03-11T14:58:35Z","km_from_current":18.86}}'
```
Expect: status `200`; JSON with keys `approved` (bool) and `fraud_score`
(number in `{0.0,0.2,0.4,0.6,0.8,1.0}`); and `approved == (fraud_score < 0.6)`.

Pass criteria: both sub-checks pass, contract holds.

---

## Phase 4 — All 50 example payloads

Iterate every object in `resources/example-payloads.json`, POST each to
`http://localhost:9999/fraud-score`, and assert per-response:
- HTTP status `200`
- body parses as JSON
- `approved` is a boolean, `fraud_score` is a number in the valid set
- contract: `approved == (round(fraud_score,4) < 0.6)`

Driver — scratch file `.pipeline/scratch/validate_payloads.py`:

```python
import json, urllib.request, sys
VALID = {0.0,0.2,0.4,0.6,0.8,1.0}
payloads = json.load(open("resources/example-payloads.json"))
assert len(payloads) == 50, f"expected 50 payloads, got {len(payloads)}"
fails = []
for i, p in enumerate(payloads):
    body = json.dumps(p).encode()
    req = urllib.request.Request(
        "http://localhost:9999/fraud-score", data=body,
        headers={"Content-Type": "application/json"}, method="POST")
    try:
        r = urllib.request.urlopen(req, timeout=10)
        code, data = r.status, json.loads(r.read())
    except Exception as e:
        fails.append((i, "exception", str(e))); continue
    score = round(float(data["fraud_score"]), 4)
    if code != 200: fails.append((i, "status", code))
    elif not isinstance(data["approved"], bool): fails.append((i, "approved-type", data))
    elif score not in VALID: fails.append((i, "score-set", score))
    elif data["approved"] != (score < 0.6): fails.append((i, "contract", data))
print(f"{len(payloads)-len(fails)}/{len(payloads)} OK")
for f in fails: print("FAIL", f)
sys.exit(1 if fails else 0)
```

Pass criteria: 50/50 OK, exit 0.

---

## Phase 5 — Latency sampling under load

Send **200 requests at concurrency 10** to `POST /fraud-score` (cycle through
the 50 example payloads). Capture per-request wall-clock latency and compute
p50/p95/p99 and max. Count any non-200.

Driver — scratch file `.pipeline/scratch/load_latency.py`, stdlib only,
`ThreadPoolExecutor(max_workers=10)`, 200 total requests, record
`time.perf_counter` deltas in ms; print count, errors (non-200), p50, p95,
p99, max.

Pass criteria (HARD): **0 non-200 responses, 0 5xx**.
Latency: informational only (record values). Flag p99 > 1000ms as a NOTE given
emulation, not a failure.

---

## Phase 6 — Resource monitoring (memory / CPU)

Methodology: run `docker stats` sampling **concurrently with phase 5 load**.
Use a non-blocking snapshot loop so it can run alongside the load driver:

```bash
# Run this in the background WHILE phase 5 load is in flight; sample ~10 times.
for i in $(seq 1 10); do
  docker stats --no-stream --format \
    '{{.Name}} {{.MemUsage}} {{.MemPerc}} {{.CPUPerc}}' \
    api-1 api-2 lb
  echo '---'
  sleep 1
done | tee .pipeline/scratch/docker-stats.log
```

Parse the MAX MemUsage observed per container across all samples.

Pass criteria:
- `api-1` peak memory `< 165MB`
- `api-2` peak memory `< 165MB`
- `api-1 + api-2` summed peaks `< 350MB`
- CPU "reasonable": each api container `<= ~42.5%` of a single core under load
  is expected given `cpus: 0.425`; transient spikes acceptable. Record peak CPU%
  but treat CPU as informational unless a container is pinned at limit AND
  failing latency.
Fail action: if any api container peak memory `>= 165MB`, report the sample and
container; this is a hard fail (would OOM under compose limit).

---

## Phase 7 — Error handling

Run each and assert the expected behavior. Per source, the API never returns
5xx; malformed/empty/wrong-method all return 200 + safe default.

| # | Request | Expected |
|---|---------|----------|
| 7a | `POST /fraud-score` body `{not json` | `200` + `{"approved":true,"fraud_score":0.0}` |
| 7b | `POST /fraud-score` empty body | `200` + safe default |
| 7c | `GET /fraud-score` (wrong method) | `200` + safe default |
| 7d | `GET /does-not-exist` (unknown route) | `404` |
| 7e | repeat 7a–7d ×5 | zero `5xx` across all |

Commands:
```bash
curl -s -o /dev/null -w '7a %{http_code}\n' -X POST http://localhost:9999/fraud-score -H 'Content-Type: application/json' -d '{not json'
curl -s -o /dev/null -w '7b %{http_code}\n' -X POST http://localhost:9999/fraud-score -H 'Content-Type: application/json' -d ''
curl -s -o /dev/null -w '7c %{http_code}\n' http://localhost:9999/fraud-score
curl -s -o /dev/null -w '7d %{http_code}\n' http://localhost:9999/does-not-exist
```
Also verify 7a and 7b bodies equal the safe default.

Pass criteria: 7a/7b/7c = 200 (7a/7b body = safe default), 7d = 404, no 5xx
anywhere in phases 3–7.

---

## Phase 8 — Cleanup

```bash
cd /Users/hamonvitorino/workspace/rinha-de-backend-2026
docker compose down
rm -rf .pipeline/scratch
```

Pass criteria: `docker compose down` removes `lb`, `api-1`, `api-2`; no stray
containers (`docker compose ps` empty); scratch files removed. Do NOT delete
`.pipeline/test-results.md` or any tracked file.

---

## R. Report format — append to `.pipeline/test-results.md`

Add a new top-level section `## Final Comprehensive Validation` containing:

1. **Run metadata**: date/time (UTC), branch, host arch (arm64), image digest
   resolved by `docker compose pull`, docker + compose versions.
2. **Phase 1 — Unit tests**: pass/fail per package, 13/13 count, raw `ok` lines.
3. **Phase 2 — Stack up**: pull digest, time-to-ready (seconds),
   `docker compose ps` table.
4. **Phase 3 — Contract**: `/ready` body+code; `/fraud-score` sample response +
   contract check result.
5. **Phase 4 — 50 payloads**: `N/50 OK`, list any failures with index+reason.
6. **Phase 5 — Latency**: requests, concurrency, non-200 count, p50/p95/p99/max
   (ms), labeled "emulated, indicative only".
7. **Phase 6 — Resources**: per-container peak MemUsage (MB) + MemPerc + peak
   CPU%; explicit PASS/FAIL vs 165MB / 350MB gates.
8. **Phase 7 — Error handling**: table of 7a–7e with observed codes/bodies;
   "no 5xx observed" statement.
9. **Phase 8 — Cleanup**: confirmation containers/scratch removed.
10. **Overall verdict**: GO / NO-GO for submission branch, with one-line
    rationale.

---

## Hard pass/fail gates (summary)

GO requires ALL of:
- 13/13 Go unit tests pass.
- `/ready` returns 200 `{"status":"ok"}`; all 3 containers up.
- 50/50 example payloads return 200 + valid JSON + `approved` contract holds.
- 0 non-200 and 0 5xx across the 200-request load and all error-handling cases.
- api-1 and api-2 peak memory each < 165MB; combined < 350MB.
- Error handling: 7a/7b/7c = 200 (safe default), 7d = 404.
- Cleanup completed.

Latency p50/p95/p99 are informational (record, do not gate).
NO-GO if any hard gate above fails.

## Files referenced (read-only; do not modify unless a phase says so)
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/docker-compose.yml`
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/nginx.conf`
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/cmd/api/main.go`
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/vectorize/vectorize_test.go`
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/search/search_test.go`
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/resources/example-payloads.json`

## Scratch files to create (and delete in phase 8)
- `.pipeline/scratch/validate_payloads.py`
- `.pipeline/scratch/load_latency.py`
- `.pipeline/scratch/docker-stats.log`
