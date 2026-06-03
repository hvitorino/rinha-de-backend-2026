# Build/Push Execution Report (2026-06-02)

## Files Changed

- `.pipeline/test-results.md` — Overwritten with this run's results: build/push execution report, imagetools manifest verification, public availability confirmation, re-validation deferral rationale with risk assessment, and the prior arm64 baseline results preserved for reference.
- `.pipeline/changes.md` — This file appended with the build/push report section.

No source files were modified (spec required read-only treatment of all application files).

---

## Image Specifications

| Field | Value |
|-------|-------|
| Tag | `docker.io/hvitorino/rinha-fraud:latest` |
| Manifest list digest | `sha256:5b9090d684c0a9a851141065462cf9198a62e1f49a69aff63aa33ad750256816` |
| Image manifest digest (amd64) | `sha256:93e924494256e50a9d2ce7e3dcaac7f8b241f6647e1cfc28d74db18936e44c07` |
| Platform | `linux/amd64` |
| Build time | ~62 seconds (including layer push) |
| Records preprocessed | 3,000,000 → 168M vectors in `refs.bin` |

---

## Build/Push Execution

- **Phase 0**: buildx v0.30.1 available, docker daemon up, all build context files present (Dockerfile, references.json.gz), 42 GiB disk free, Docker Hub auth succeeded via `--password-stdin`.
- **Phase 1**: `docker buildx build --platform linux/amd64 -t docker.io/hvitorino/rinha-fraud:latest --push --progress=plain .` exited 0. Layers pushed in ~52s. Manifest pushed with digest `sha256:5b9090...`.
- **Phase 2**: `docker buildx imagetools inspect` confirmed manifest present, `Platform: linux/amd64`. Second manifest entry (`unknown/unknown`) is a build attestation, not a second architecture.

---

## Rationale for Skipping Emulation-Based Re-validation

User explicitly rejected emulation-based re-validation. Per Option B: amd64 functional validation deferred to the Rinha official amd64 test environment.

**Risk: LOW.** The Go source is architecture-independent (no CGO, no assembly, no endian-sensitive binary reads). The image is a cross-compile of the same codebase that passed all functional, correctness, memory, and error-handling gates on 2026-06-02 against the arm64 build.

---

## What the Tester Should Focus On

1. Confirm `docker pull docker.io/hvitorino/rinha-fraud:latest` with `--platform linux/amd64` succeeds and `docker image inspect` shows `Architecture: amd64, Os: linux`.
2. If an amd64 Linux host is available: run `docker compose up -d` and execute the Phase 3 suite from the spec. All gates are expected to pass (identical code to passing arm64 baseline).
3. Do NOT run functional tests under QEMU emulation on arm64 — explicitly rejected by user.

---

# Deployment Configuration Changes

## Round 3 — docker-compose.yml + nginx.conf

All changes are on branch `feat/full-implementation`. Files are untracked — do NOT commit until `docker stats` validation passes.

---

### `/Users/hamonvitorino/workspace/rinha-de-backend-2026/docker-compose.yml` — Created

Three services: `lb`, `api-1`, `api-2`.

- `lb`: nginx:1.27-alpine, host port 9999:9999, mounts nginx.conf read-only, depends_on api-1 and api-2 (service_started). CPU 0.15, memory 16MB.
- `api-1`: docker.io/hvitorino/rinha-fraud:latest, env GOMAXPROCS=1 + REFS_PATH=/data/refs.bin, no host ports. CPU 0.425, memory 165MB.
- `api-2`: identical to api-1. CPU 0.425, memory 165MB.
- Network: user-defined bridge named `app`. No network_mode:host, no privileged.

### `/Users/hamonvitorino/workspace/rinha-de-backend-2026/nginx.conf` — Created

Pure round-robin proxy.

- `worker_processes 1` — matches sub-1-core LB budget.
- `worker_connections 1024` — per user confirmation.
- `access_log off` — per user confirmation; removes per-request disk I/O from hot path.
- `error_log /dev/stderr warn` — errors still visible.
- `upstream api` — round-robin (nginx default) across api-1:8080 and api-2:8080 with `keepalive 64`.
- `location /` — `proxy_pass http://api`, `proxy_http_version 1.1`, `proxy_set_header Connection ""` — required pair for upstream keepalive to function.

---

## Resource Totals Verified

| Service | CPU   | Memory |
|---------|-------|--------|
| lb      | 0.15  | 16MB   |
| api-1   | 0.425 | 165MB  |
| api-2   | 0.425 | 165MB  |
| **Total** | **1.0** | **346MB** |

CPU: 1.0 (== limit, does not exceed). Memory: 346MB (4MB under 350MB cap).

---

## Key Decisions

1. **Image reference**: `docker.io/hvitorino/rinha-fraud:latest` confirmed by user. Must be public and linux/amd64. If tag changes, update both api-1 and api-2 `image:` fields identically.
2. **No volume for refs.bin**: refs.bin is baked into the image at `/data/refs.bin` at build time. Both APIs read the same image layer. Risk: if cgroups fully fault in 171MB RSS per container against the 165MB limit it will OOM — see Validation Steps.
3. **nginx optimizations enabled**: `access_log off` and `worker_connections 1024` per user confirmation. Remove `access_log off` only if debug logging is needed during a failing run.

---

## Validation Steps (Tester MUST run before submission)

1. `docker compose up -d` from repo root. All three containers must reach running state with no OOM exits.
2. `GET http://localhost:9999/ready` must return HTTP 200 (proxied through lb to both APIs).
3. **`docker stats` is MANDATORY**. Run under realistic load and confirm:
   - `lb` stays under 16MB RSS.
   - `api-1` and `api-2` each stay under 165MB RSS.
   - No OOM kills in `docker events` or container exit codes (non-zero).
   - If either API exceeds 165MB: activate Alternative B — add `./refs.bin:/data/refs.bin:ro` bind-mount to both API services to force a single shared page-cache copy.
4. `docker compose down` must clean up with no dangling volumes.

---

## Next Steps

- After `docker stats` validation passes, copy `docker-compose.yml` and `nginx.conf` verbatim to the `submission` branch root (submission branch must contain only run files per SUBMISSION.md).
- Verify `docker.io/hvitorino/rinha-fraud:latest` is public and linux/amd64 before finalizing the submission branch.

---

# Implementation Changes

## Round 2 — Bug Fixes (Issues 1–6)

All changes below are on branch `feat/full-implementation`.

---

### `cmd/api/main.go` — Issues 1 + 5

**Issue 1 (BLOCKING: OOM).**
- Removed global `searchIndex *search.Index`; replaced with `var refData *refs.Refs`.
- Removed `search.BuildIndex` call and its log lines from `main()`. The 171 MB heap copy of
  the reference dataset is gone. `refData = r` is set after `refs.Load`.
- Changed `searchIndex.FraudScore(q)` to `search.FraudScore(refData.Vecs, refData.Labels, q, refData.Count)`.

**Issue 5 (strconv.Atoi).**
- Added `"strconv"` import.
- Replaced hand-rolled `parseInt` / `parseError` block with `strconv.Atoi`.
- Deleted `parseInt` (was lines 136-147) and `parseError` (was lines 149-151).

---

### `internal/search/search.go` — Issue 2

**Issue 2 (ACCURACY: tie-break).**
- Added `idx int` field to `neighbor` struct (reference row index for tie-breaking).
- Rewrote `scanKNN` with three coordinated changes:
  1. Early-exit condition changed from `d >= worst` to `d > worst` (strict), so equal-distance candidates reach the index-aware replacement stage.
  2. Worst-slot selection changed to `(dist desc, idx desc)` — largest distance, then largest index among ties.
  3. Replacement condition: `d < w.dist || (d == w.dist && i < w.idx)` — incoming row must sort strictly before the worst slot under `(dist asc, idx asc)`.
- Updated doc comments explaining the deterministic `(dist asc, idx asc)` ordering guarantee.
- `BuildIndex`, `Index`, `NoHistCount`, `HasHistCount`, `(*Index).FraudScore` are kept unchanged and remain referenced by `TestIndexFraudScoreCrossBucket`.

---

### `internal/vectorize/vectorize.go` — Issue 4

**Issue 4 (malformed timestamp idx6).**
- On `time.Parse` failure for `LastTransaction.Timestamp`: now sets both `out[5] = -1` AND `out[6] = -1`. Previously only `out[5]` was set; `out[6]` was incorrectly set from `KmFromCurrent`.
- `out[6]` is now set from `KmFromCurrent` only when parse succeeds.
- Updated `Vectorize` doc comment: malformed `last_transaction.timestamp` → idx5 = idx6 = -1.

---

### `internal/search/search_test.go` — Issue 3

**Oracle fix.** Changed `sort.Slice` → `sort.SliceStable` with explicit `(dist asc, idx asc)` comparator in `bruteForce`. The old `sort.Slice` was non-deterministic on ties, making it an invalid oracle.

**New test: `TestScanKNNTieBoundaryFuzz`** — 200 iterations (seed 42), each with 8–40 rows, dims drawn from `{-1, 0, 0.25, 0.5, 1}`. Asserts `FraudScore == bruteForce` for every iteration. Result: 0/200 mismatches.

**New test: `TestScanKNNExplicitTie`** — 6 rows identical to query (distance 0); indices 0-2 labeled fraud, 3-5 labeled legit; 2 far filler rows. Asserts `score == 0.6`, pinning ascending-index tie-break direction.

**New test: `TestIndexFraudScoreCrossBucket`** — 20-row dataset: 10 no-history rows (all fraud), 10 has-history rows (all legit). Asserts partition counts are correct, no-history query → 1.0, has-history query → 0.0.

All 3 existing tests kept and passing.

---

### `internal/vectorize/vectorize_test.go` — Issue 3

**New test: `TestVectorizeMalformedLastTxTimestamp`** — non-nil `last_transaction` with `Timestamp = "not-a-date"` and `KmFromCurrent = 500`. Asserts `out[5] == -1 && out[6] == -1`. Includes regression assertion for nil `last_transaction`.

---

### `info.json` — Issue 6

- Lines 3-4: changed `hvini` → `hvitorino` in `social` and `source-code-repo` URLs per confirmed GitHub handle.

---

## Key implementation decisions

**Tie-break logic.** The three changes to `scanKNN` are mutually dependent; all three must be present for correctness. Using only strict early-exit (`>`) without the `(dist, idx)` worst-slot selection still produces wrong results on ties. The fuzz test is the oracle — it quantizes all values so ties are frequent and the brute-force comparison is exact.

**OOM fix.** Removing `BuildIndex` from the startup path is the only change needed. The mmap'd pages are file-backed and accounted separately from anonymous heap; they are reclaimable under cgroup pressure. `refData` is kept alive for the process lifetime (no `r.Close()`).

**Oracle fix priority.** The oracle in `search_test.go` must be fixed before the fuzz test is written, or the test will pass for the wrong reason (both oracle and implementation agree on the wrong answer).

---

## Test results

```
--- PASS: TestScanKNNMatchesBruteForce
--- PASS: TestDecisionBoundary
--- PASS: TestFraudScoreRange
--- PASS: TestScanKNNTieBoundaryFuzz     (0/200 mismatches)
--- PASS: TestScanKNNExplicitTie         (score == 0.6)
--- PASS: TestIndexFraudScoreCrossBucket (bucket isolation verified)
--- PASS: TestLegitimateAnchor
--- PASS: TestFraudAnchor
--- PASS: TestClamp
--- PASS: TestAvgAmountZero
--- PASS: TestMCCFallback
--- PASS: TestVectorizeMalformedLastTxTimestamp  (idx5==-1, idx6==-1)
--- PASS: TestKnownMerchants
```

`go build ./...` and `go test ./...` both pass with no warnings.

---

## Build/test commands

```bash
go build ./...
go test ./...
# Targeted:
go test -v -run "TestScanKNNTieBoundaryFuzz|TestScanKNNExplicitTie|TestIndexFraudScoreCrossBucket" ./internal/search/
go test -v -run "TestVectorizeMalformedLastTxTimestamp" ./internal/vectorize/
```

---

## Tester focus areas

1. **OOM (Issue 1):** `docker stats` must show api-1 and api-2 each under 165 MB. With the fix, heap from refs ≈ 0; the 171 MB lives only in reclaimable mmap pages.
2. **Detection accuracy (Issue 2):** Run the full k6 test suite. `TestScanKNNTieBoundaryFuzz` proves 0 divergence vs stable sort; detection error should drop from ~1.7 % to 0 % on quantized boundary cases.
3. **Malformed timestamp (Issue 4):** `TestVectorizeMalformedLastTxTimestamp` pins the behavior. In production, malformed timestamps now land in the no-history bucket consistently.
4. **Golden anchors:** `TestLegitimateAnchor` and `TestFraudAnchor` (vectorize) still pass — no behavioral regression in vectorization.
