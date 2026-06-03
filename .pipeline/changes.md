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
