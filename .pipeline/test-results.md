# Test Results — Round 2 Fix Validation (Issues 1–6)

| Test | Status | Notes |
|------|--------|-------|
| `go build ./...` | ✅ | Clean build, zero unused imports or symbols |
| `go test ./...` | ✅ | 13/13 tests pass across all packages |
| `TestScanKNNTieBoundaryFuzz` | ✅ | 0/200 mismatches — deterministic tie-break confirmed |
| `TestScanKNNExplicitTie` | ✅ | score == 0.6 — ascending-index tie-break direction verified |
| `TestIndexFraudScoreCrossBucket` | ✅ | NoHistCount=10, HasHistCount=10; no-hist query→1.0, has-hist query→0.0 |
| `TestVectorizeMalformedLastTxTimestamp` | ✅ | Both idx5 and idx6 == -1 on malformed timestamp |
| Issue 1 (OOM) removal | ✅ | `var refData *refs.Refs` global; `BuildIndex` call absent from `main()`; handler calls `search.FraudScore(refData.Vecs, refData.Labels, q, refData.Count)` |
| Issue 2 (tie-break) logic | ✅ | `neighbor` struct has `idx int`; early-exit uses strict `d > worst`; worst-slot selection uses `(dist desc, idx desc)`; replacement condition `d < w.dist \|\| (d == w.dist && i < w.idx)` |
| Issue 4 (malformed ts) | ✅ | Both `out[5] = -1` and `out[6] = -1` inside `lastErr != nil` branch; `out[6]` only set from `KmFromCurrent` on success path |
| Issue 5 (strconv.Atoi) | ✅ | `"strconv"` imported in main.go; `parseInt` and `parseError` deleted; GOMAXPROCS uses `strconv.Atoi` |
| Issue 6 (info.json) | ✅ | `hvitorino` in both `social` and `source-code-repo` URLs |
| Golden vector regression | ✅ | `TestLegitimateAnchor` and `TestFraudAnchor` both pass — no vectorization regression |

## Full verbose test output

```
=== RUN   TestScanKNNMatchesBruteForce
--- PASS: TestScanKNNMatchesBruteForce (0.00s)
=== RUN   TestDecisionBoundary
--- PASS: TestDecisionBoundary (0.00s)
=== RUN   TestFraudScoreRange
--- PASS: TestFraudScoreRange (0.00s)
=== RUN   TestScanKNNTieBoundaryFuzz
--- PASS: TestScanKNNTieBoundaryFuzz (0.00s)
=== RUN   TestScanKNNExplicitTie
--- PASS: TestScanKNNExplicitTie (0.00s)
=== RUN   TestIndexFraudScoreCrossBucket
--- PASS: TestIndexFraudScoreCrossBucket (0.00s)
PASS
ok      rinha-fraud/internal/search     0.145s

=== RUN   TestLegitimateAnchor
--- PASS: TestLegitimateAnchor (0.00s)
=== RUN   TestFraudAnchor
--- PASS: TestFraudAnchor (0.00s)
=== RUN   TestClamp
--- PASS: TestClamp (0.00s)
=== RUN   TestAvgAmountZero
--- PASS: TestAvgAmountZero (0.00s)
=== RUN   TestMCCFallback
--- PASS: TestMCCFallback (0.00s)
=== RUN   TestVectorizeMalformedLastTxTimestamp
--- PASS: TestVectorizeMalformedLastTxTimestamp (0.00s)
=== RUN   TestKnownMerchants
--- PASS: TestKnownMerchants (0.00s)
PASS
ok      rinha-fraud/internal/vectorize  0.139s
```

## Static verification notes

- **Issue 1**: `cmd/api/main.go` line 26: `refData *refs.Refs`; no `BuildIndex` call anywhere in `main()`; line 112: `search.FraudScore(refData.Vecs, refData.Labels, q, refData.Count)`. `BuildIndex`/`Index` remain in `search.go` but are only referenced from `TestIndexFraudScoreCrossBucket`.
- **Issue 2**: `scanKNN` inner loop uses `if d > worst { goto next }` (strict); worst-slot loop uses `top[x].dist > top[worstIdx].dist || (top[x].dist == top[worstIdx].dist && top[x].idx > top[worstIdx].idx)`; replacement uses `d < w.dist || (d == w.dist && i < w.idx)`.
- **Issue 4**: `vectorize.go` lines 99-103: parse failure sets `out[5] = -1` and `out[6] = -1`; success path at lines 104-108 sets both dims from parsed values.
- **Issue 5**: `strconv` is in the import block; no `parseInt` or `parseError` identifiers exist in the file.
- **Issue 6**: `info.json` lines 3-4 both contain `hvitorino`.

All test gates passed. Ready for review.
