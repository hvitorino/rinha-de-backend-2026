# Implementation Plan — Fraud Detection API Fixes (Rinha de Backend 2026)

Source: `.pipeline/review.md`. All paths absolute. Coder implements all of this in one pass.

## OPEN QUESTIONS (resolve before/while coding)

1. **info.json GitHub account (`hvini`)** — The repo participant is "Hamon Vitorino"
   (git user `hamon.vitorino`). `info.json` uses `hvini` for both `social` and
   `source-code-repo`. Confirm `hvini` is the intended GitHub username. If yes, leave
   as-is (Issue 6 is a no-op). If no, the only change is swapping the username string in
   `/Users/hamonvitorino/workspace/rinha-de-backend-2026/info.json` lines 3-4. Do NOT
   guess a new username — flag it and leave unchanged if unconfirmed.

2. **Tie-break strategy choice (Issue 2)** — This plan implements option (a):
   deterministic tie-break by ascending reference index, matching a stable sort. This is
   chosen over option (b) (empirical k6 validation) because it is self-contained, has no
   runtime infra dependency, and removes the divergence at the source. No grader access is
   assumed.

---

## Priority ranking

1. **BLOCKING** — Issue 1: OOM from `BuildIndex` heap copy. Must land first; nothing is
   scoreable until heap is bounded.
2. **ACCURACY** — Issue 2: k-NN tie-break divergence. Affects `detection_score`.
3. **TEST GAP** — Issue 3: boundary-tie / cross-bucket / malformed-timestamp tests. These
   tests must be written to PASS against the post-fix code (they encode the fixes' contracts).
4. **NON-BLOCKING** — Issue 4 (malformed timestamp idx6), Issue 5 (`strconv.Atoi`),
   Issue 6 (info.json).

Implementation order: 1 → 2 → 4 → 5 → 3 (tests last, asserting the new behavior) → 6.

---

## Issue 1 — BLOCKING: OOM from BuildIndex heap copy

**Root cause.** `cmd/api/main.go:58` calls `search.BuildIndex`, which (search.go:49-85)
allocates two new heap slices totaling the full dataset copy: `3M*14*4` bytes of float32
(~168MB) + `3M` bytes of labels (~3MB) ≈ 171MB of anonymous, non-reclaimable heap. That
alone exceeds the 165MB cgroup limit before Go runtime overhead → near-certain OOM. The
mmap'd refs already live as reclaimable file-backed pages; copying them to heap doubles
residency in the worst way.

**Files / lines to change.**
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/cmd/api/main.go`
  - line 23: remove `searchIndex *search.Index` global.
  - lines 56-61: remove the `BuildIndex` call and its log lines.
  - line 115: change `searchIndex.FraudScore(q)` to a package-level call over the mmap.
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/search/search.go`
  - Keep the package-level `FraudScore(refs, labels, q, count)` (lines 108-114) as the
    request-path entry point. The `Index` type, `BuildIndex`, `NoHistCount`,
    `HasHistCount`, and `(*Index).FraudScore` become dead code for the request path.

**Specific fix.**
- Replace the global `searchIndex *search.Index` with a global holding the mmap'd refs so
  the handler can reach `r.Vecs`, `r.Labels`, `r.Count`. Concretely, add a package global
  `var refData *refs.Refs` (or three globals `refVecs []float32`, `refLabels []uint8`,
  `refCount int`). Keep `r` alive for the process lifetime — do NOT call `r.Close()`.
  Recommended (minimal):
  ```go
  var refData *refs.Refs   // replaces searchIndex
  ```
- In `main()` after `r, err := refs.Load(refsPath)` and the count log, set `refData = r`
  and delete the `BuildIndex` block (lines 56-61).
- In `handleFraudScore`, replace line 115:
  ```go
  score := search.FraudScore(refData.Vecs, refData.Labels, q, refData.Count)
  ```
- Remove now-unused references. `search.Index`, `BuildIndex`, `NoHistCount`,
  `HasHistCount`, and `(*Index).FraudScore` are no longer used by main. Decision: **keep
  them in search.go** (they are exercised by the cross-bucket test in Issue 3 and document
  the IVF design), but they must not be on the request path. This keeps Go's unused-import
  rules satisfied because `search` is still imported for `FraudScore`.

**Test strategy.**
- Build must compile with zero unused symbols in `main` (Go enforces unused locals/imports).
- The cross-bucket `Index.FraudScore` test (Issue 3) keeps `BuildIndex`/`Index` referenced
  from the test package, so they remain legitimately covered, not dead.
- Memory: see Acceptance criteria. Heap residency from the search path is now ~0 (only the
  fixed-size `[14]neighbor`/top-k stack arrays + pooled `[14]float32`). The 171MB lives in
  reclaimable file-backed mmap pages.

**Expected outcome.** App heap from refs ≈ 0 (mmap only). Process RSS dominated by
reclaimable file pages; under cgroup pressure these are evictable, so no OOM. Cost: scan is
now over all 3M rows instead of ~1.5M per bucket — a ~2x latency increase on the search;
acceptable per review ("correctness/OOM trumps it").

---

## Issue 2 — ACCURACY: k-NN tie-break divergence

**Root cause.** `scanKNN` (search.go:117-183) uses early-exit (`d >= worst` ⇒ skip) and,
when full, replaces "the worst entry" by max distance. On exact ties (equal distances —
common because fraud refs are 4-decimal quantized with many exact 0/1/-1 values), which of
the equidistant rows ends up in the top-5 depends on scan/replacement order, not on a
stable rule. A stable brute force (and likely the grader's exact k-NN) breaks ties by
ascending reference index. Independent fuzzing found 34/2000 mismatches (~1.7%). This can
flip `frauds` and therefore the score bucket near boundaries.

**Files / lines to change.**
- `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/search/search.go`,
  `scanKNN` (lines 117-183), and the `neighbor` struct (lines 120-123).

**Specific fix — deterministic tie-break by ascending reference index.**
Make the top-k set behave exactly like: stable-sort all rows by `(dist asc, index asc)`,
take first 5. Three coordinated changes:

1. Add the row index to each retained neighbor:
   ```go
   type neighbor struct {
       dist  float32
       idx   int     // reference row index, for deterministic tie-break
       label uint8
   }
   ```
2. **Acceptance rule must use `<=`, not `<`, with an index check** so a later row can never
   displace an equal-distance earlier row, and an earlier-pending row is preferred. The
   cleanest correct rule: a candidate row `i` with distance `d` replaces the current worst
   slot only when it would sort strictly before that worst neighbor under `(dist asc,
   idx asc)`. Because the scan visits indices in ascending order, any equal-distance later
   row must NOT evict an equal-distance earlier row. So:
   - Keep the early-exit comparison as `d > worst` ⇒ skip (NOT `>=`). Changing `>=` to `>`
     lets equal-distance candidates through to the comparison stage so they are considered;
     they will then be rejected against an equal-distance incumbent by the index rule below,
     preserving the lowest indices. (Equivalently: a candidate must beat the worst on
     `(dist, idx)`.)
   - When the set is full, find the worst slot by `(dist desc, idx desc)` — i.e. the slot
     with the largest dist, and among equal dist the largest idx. Replace it only if the
     incoming `(d, i)` is strictly less than that worst under `(dist asc, idx asc)`:
     ```go
     // worstIdx = slot maximizing (dist, then idx)
     worstIdx := 0
     for x := 1; x < k; x++ {
         if top[x].dist > top[worstIdx].dist ||
             (top[x].dist == top[worstIdx].dist && top[x].idx > top[worstIdx].idx) {
             worstIdx = x
         }
     }
     // replace only if (d, i) sorts before the worst
     w := top[worstIdx]
     if d < w.dist || (d == w.dist && i < w.idx) {
         top[worstIdx] = neighbor{d, i, labels[i]}
     }
     ```
   - Recompute `worst` as the max `dist` among the k slots (used only as the early-exit
     fast bound). Keep `worst` as the max distance value; the index nuance only matters in
     the full comparison above, so the early-exit `d > worst ⇒ skip` is a safe superset
     filter (it never skips a row that could legitimately enter). Verify: if `d == worst`,
     the row is NOT skipped (because we use `>`), so it reaches the index-aware comparison.

3. The fill phase (`size < k`, lines 143-154) must record `i` into `neighbor{d, i,
   labels[i]}` and, when computing the initial `worst` after the set fills, take the max
   dist as before.

**Important correctness note for the coder.** The simplest provably-correct implementation
is to replace the whole top-k maintenance with: "insert candidate, then if size>k drop the
single neighbor that is largest under `(dist, idx)`." Distance early-exit uses `d > worst`
(strict). Mirror the brute-force ordering exactly: `less(a,b) = a.dist<b.dist ||
(a.dist==b.dist && a.idx<b.idx)`. The test in Issue 3 is the oracle — make `scanKNN` agree
with a stable brute force keyed on `(dist, idx)` for ALL fuzz inputs.

**Also update the brute-force oracle** in `search_test.go` (lines 10-32) so its tie-break
is explicit and index-stable:
```go
sort.SliceStable(dists, func(a, b int) bool {
    if dists[a].d != dists[b].d { return dists[a].d < dists[b].d }
    return a < b // ascending original index — but note SliceStable already does this
})
```
Note: `sort.Slice` is NOT stable; the existing oracle (line 24) is therefore itself
non-deterministic on ties. Switch it to `sort.SliceStable` with the `(d, idx)` comparator
so the oracle deterministically picks ascending index. This makes the oracle a valid target
for the new `scanKNN`.

**Test strategy.** Issue 3's fuzz test runs `scanKNN`/`FraudScore` against the
index-stable brute force over many quantized datasets with deliberate ties. Pass = 0
mismatches across all seeds/iterations.

**Expected outcome.** `scanKNN` selects the same 5 neighbors as an exact `(dist, idx)`
stable k-NN on every input. Divergence drops from ~1.7% to 0% on the fuzz suite.

---

## Issue 4 — NON-BLOCKING: malformed last_transaction.timestamp

**Root cause.** `vectorize.go:96-105`: when `LastTransaction != nil` but `Timestamp` fails
to parse, `out[5]` is set to `-1` (sentinel) while `out[6]` is still set from
`KmFromCurrent/MaxKm` (line 104, outside the error branch). This produces a mixed vector
(idx5 = sentinel -1, idx6 = real value) that does not occur in the reference set and is
inconsistent with the `LastTransaction == nil` case where both are `-1`.

**Files / lines.** `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/vectorize/vectorize.go`,
lines 96-105.

**Specific fix.** On parse failure, set BOTH `out[5] = -1` and `out[6] = -1`, mirroring the
nil branch. Only set `out[6]` from `KmFromCurrent` when the timestamp parsed successfully:
```go
} else {
    lastTime, lastErr := time.Parse(time.RFC3339, p.LastTransaction.Timestamp)
    if lastErr != nil {
        out[5] = -1
        out[6] = -1
    } else {
        minutes := float32(reqTime.Sub(lastTime).Minutes())
        out[5] = clamp(minutes / float32(config.MaxMinutes))
        out[6] = clamp(float32(p.LastTransaction.KmFromCurrent / config.MaxKm))
    }
}
```
Update the doc comment (line 54) to state malformed timestamp ⇒ idx5=idx6=-1.

**Test strategy.** Add a vectorize unit test (Issue 3 list) asserting a payload with a
non-nil `last_transaction` and a malformed `timestamp` yields `out[5]==-1 && out[6]==-1`.

**Expected outcome.** Malformed-timestamp vectors land in bucket 0 (no-history) exactly
like nil, removing OOD mixed vectors.

---

## Issue 5 — NON-BLOCKING: replace hand-rolled parseInt with strconv.Atoi

**Root cause.** `cmd/api/main.go:137-151` hand-rolls `parseInt` (and a `parseError` type)
to parse `GOMAXPROCS`. `strconv.Atoi` is clearer and handles sign/whitespace edge cases.

**Files / lines.** `/Users/hamonvitorino/workspace/rinha-de-backend-2026/cmd/api/main.go`,
lines 37-42 (call site), 136-151 (delete `parseInt` and `parseError`).

**Specific fix.**
- Add `"strconv"` to imports (lines 8-20).
- Replace the GOMAXPROCS block:
  ```go
  if gmp := os.Getenv("GOMAXPROCS"); gmp != "" {
      if n, err := strconv.Atoi(gmp); err == nil && n > 0 {
          runtime.GOMAXPROCS(n)
      }
  }
  ```
- Delete `parseInt` (136-147) and `parseError` (149-151).

**Test strategy.** Compile + existing tests. No behavioral test needed (covered by Go std).

**Expected outcome.** Same behavior, less code, no custom error type.

---

## Issue 6 — NON-BLOCKING: info.json verification

See OPEN QUESTION 1. Action depends on confirmation. If `hvini` is correct: no change. If
not: update lines 3-4 of `/Users/hamonvitorino/workspace/rinha-de-backend-2026/info.json`
only. Do not invent a username.

---

## Issue 3 — TEST GAP: comprehensive search & edge-case tests

These tests encode the contracts established by Issues 1, 2, 4. Write them to PASS against
the fixed code.

**File:** `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/search/search_test.go`

1. **Fix the existing oracle (`bruteForce`, lines 10-32).** Change `sort.Slice` →
   `sort.SliceStable` with comparator `dists[a].d < dists[b].d` (stable sort breaks
   remaining ties by ascending original index automatically). This is the canonical oracle
   for all search tests.

2. **`TestScanKNNTieBoundaryFuzz`** — the key new test.
   - Loop over multiple seeds (e.g. 200 iterations, `math/rand` with fixed seed for
     reproducibility).
   - Each iteration: `count` between ~8 and ~40 rows; fill each dim by picking uniformly
     from the quantized set `{-1, 0, 0.25, 0.5, 1}`. This guarantees frequent exact ties,
     including >5 equidistant rows at the k=5 boundary.
   - Random labels (0/1) per row.
   - Random query `q` also drawn from the quantized set.
   - Assert `FraudScore(refs, labels, &q, count) == bruteForce(refs, labels, &q, count)`
     for every iteration. Report the seed/iteration on mismatch.
   - This is the oracle for Issue 2. It MUST be 0 mismatches.

3. **`TestScanKNNExplicitTie`** — a hand-built case with exactly 6 rows at distance 0 from
   `q` (identical to `q`), 3 labeled fraud at indices 0-2 and 3 labeled legit at indices
   3-5, plus filler rows far away. A `(dist, idx)` stable k-NN takes indices 0-4 ⇒ frauds
   among first 5 = 3 (idx 0,1,2 fraud; 3,4 legit) ⇒ score 0.6. Assert `FraudScore == 0.6`.
   This pins the ascending-index tie-break direction explicitly (not just "matches oracle").

4. **`TestIndexFraudScoreCrossBucket`** — covers `BuildIndex` + `(*Index).FraudScore`
   bucket selection (keeps these symbols live after Issue 1).
   - Build a dataset: some rows with idx5 = -1 (no-history bucket), some with idx5 >= 0.
     Make the no-history rows all-fraud and the has-history rows all-legit (or vice versa),
     well separated in idx5/idx6.
   - `BuildIndex(refs, labels, count)`; assert `NoHistCount` + `HasHistCount` == count and
     match the partition.
   - Query with `q[5] = -1` ⇒ assert score reflects ONLY bucket-0 labels (e.g. 1.0 if
     bucket 0 is all fraud), proving cross-bucket rows are excluded.
   - Query with `q[5] = 0.5` ⇒ assert score reflects ONLY bucket-1 labels.

5. **Keep** `TestScanKNNMatchesBruteForce`, `TestDecisionBoundary`, `TestFraudScoreRange`
   (they still pass; the clustered one is fine as a smoke test).

**File:** `/Users/hamonvitorino/workspace/rinha-de-backend-2026/internal/vectorize/vectorize_test.go`

6. **`TestVectorizeMalformedLastTxTimestamp`** — payload with non-nil `last_transaction`,
   `Timestamp = "not-a-date"`, `KmFromCurrent = 500`. Assert `out[5] == -1 && out[6] ==
   -1` (Issue 4 contract). Add a sibling assertion that nil `last_transaction` also yields
   both -1 (regression guard) if not already present.

**Test strategy / expected outcome.** `go test ./...` green. The fuzz test (200 iters,
quantized) yields 0 mismatches, proving Issue 2 fixed. Cross-bucket test proves IVF
partition correctness and keeps `Index`/`BuildIndex` referenced. Vectorize test proves
Issue 4.

---

## Rough order of implementation

1. Issue 1 (main.go + search.go request path) — unblock OOM.
2. Issue 2 (scanKNN tie-break + neighbor struct) in search.go.
3. Issue 4 (vectorize.go idx6) — trivial, related to data correctness.
4. Issue 5 (strconv.Atoi) in main.go.
5. Issue 3 tests (search_test.go oracle fix + 4 new tests; vectorize_test.go 1 new test).
   Write/adjust the oracle BEFORE the fuzz test so the oracle is index-stable.
6. Issue 6 (info.json) only if OPEN QUESTION 1 is answered "change it".
7. Run `go build ./...` and `go test ./...`.

---

## Acceptance criteria

- `go build ./...` succeeds; no unused imports/symbols in `cmd/api/main.go`.
- `go test ./...` all green, including:
  - `TestScanKNNTieBoundaryFuzz` — 0 mismatches across all iterations.
  - `TestScanKNNExplicitTie` — score == 0.6 (ascending-index tie-break verified).
  - `TestIndexFraudScoreCrossBucket` — bucket isolation verified.
  - `TestVectorizeMalformedLastTxTimestamp` — idx5 == idx6 == -1.
- Request path no longer calls `BuildIndex`; `handleFraudScore` calls
  `search.FraudScore(refData.Vecs, refData.Labels, q, refData.Count)` over the mmap.
- Memory: under the 165MB cgroup limit. App heap attributable to refs ≈ 0; the 171MB lives
  only in reclaimable file-backed mmap pages. (Validate via container run if infra
  available; otherwise this is guaranteed structurally since no full-dataset heap copy
  remains.)
- Search divergence vs index-stable exact k-NN: 0% on the fuzz suite (down from ~1.7%).
- No behavioral change to vectorization except the malformed-timestamp idx6 consistency fix;
  both golden anchors still pass.
- info.json: `hvini` confirmed or corrected per OPEN QUESTION 1.
