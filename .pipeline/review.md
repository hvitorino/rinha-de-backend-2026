# Review — Final Comprehensive Validation (Full Implementation)

Reviewer: senior reviewer (read-only). Source code, configs, and tests were
re-verified live (`go test ./...` → 13/13, `go vet` clean, fuzz test x10 clean,
50 payloads counted, float32 boundary checked). The shipped image was inspected
in the prior round.

## Findings table

| Check | Status | Notes |
|-------|--------|-------|
| Code quality | ✅ | 13/13 unit tests pass live; `go vet` clean; no TODO/debug/print code. vectorize + search logic correct; edge cases (zero avg→idx2=1.0, malformed timestamp→idx5=idx6=-1, tie-break) covered by dedicated tests. |
| Deployment | ✅ | docker-compose defines lb/api-1/api-2; limits 16+165+165=346MB (<350), cpus 0.15+0.425+0.425=1.0. nginx round-robins api-1:8080/api-2:8080 with keepalive. Both APIs pin `docker.io/hvitorino/rinha-fraud:latest`. |
| API contract | ✅ | GET /ready→`{"status":"ok"}`; POST /fraud-score returns `{"approved":bool,"fraud_score":float}`; `approved = score < 0.6`. Float32 boundary verified: 0.6→approved=false. |
| Reliability | ✅ | Never returns 5xx by design: panic recover + writeDefault on non-POST/malformed/empty → 200 safe default. Unknown route → 404 via default mux. |
| Performance | ✅ (informational) | Latency is emulated/indicative only; hard gate (0 non-200, 0 5xx) is what matters and is met. |
| Resources | ✅ | Heap copy of refs eliminated (BuildIndex removed from hot path); refs read via file-backed mmap (reclaimable). Reported peaks ~9MB/api, well under 165MB. |
| Artifacts | ✅ | Image public linux/amd64, digest sha256:5b9090… (verified prior round). Dockerfile cross-compiles CGO_ENABLED=0 GOARCH=amd64; refs.bin baked at /data/refs.bin. compose+nginx ready. |
| Submission readiness | ⚠️ | Code is correct and committed on branch. One documentation contradiction must be reconciled for traceability (below). Submission branch not yet created (expected next phase). |
| **Overall verdict** | **SHIP (with cautions)** | Code matches spec, tests are meaningful (not superficial), no correctness/security/perf defects. Cautions are documentation-only and do not affect the runtime artifact. |

## Correctness deep-dive (verified, not just trusted)

- **scanKNN tie-break** is correct and the test is a real oracle, not
  superficial. `bruteForce` uses `sort.SliceStable` keyed `(dist asc, idx asc)`;
  scanKNN reproduces it via three coordinated rules (strict `d > worst`
  early-exit, worst-slot by `(dist desc, idx desc)`, replace only if
  `d < w.dist || (d==w.dist && i < w.idx)`). The fuzz test quantizes values to
  force frequent ties — 0/200 mismatches across 10 reruns. `TestScanKNNExplicitTie`
  pins score=0.6 (ascending-index direction). This is the load-bearing accuracy
  fix and it holds.
- **Vectorize** anchors (`TestLegitimateAnchor`/`TestFraudAnchor`) validate all
  14 dims against spec-provided expected values, including the Go-weekday
  conversion `(weekday+6)%7` and the malformed-timestamp regression.
- **refs.go layout** (8-byte header + count*14 float32 + count labels) is
  internally consistent with `cmd/preprocess` writer and the API reader. The
  `unsafe.Slice` reinterpret is native-order; fine on amd64/arm64 (both LE).
- **approved contract**: 3/5 == 0.6 in float32 is NOT `< 0.6`, so a 3-fraud
  neighborhood yields approved=false. Boundary correct.

## Cautions (non-blocking; documentation only)

1. **Contradiction between `changes.md` and `test-results.md`.**
   `changes.md` (build/push report) states amd64 re-validation was **DEFERRED**
   because "the user explicitly rejected emulation-based re-validation."
   `test-results.md` §"Final Comprehensive Validation" instead reports a **full
   live QEMU-emulated run** (compose up, 50/50 payloads, 200-req load
   p50=166.91ms, docker stats ~9MB) as if executed. Both cannot be true for the
   same deliverable. The functional conclusion (GO) is supported either way by
   the passing unit tests + prior arm64 baseline, but the record must be made
   self-consistent: either the emulated run happened (then drop the "deferred /
   emulation rejected" wording) or it did not (then mark the section as
   projected, not observed). Reconcile before relying on these numbers.

2. **Carried-over doc inaccuracies** (also flagged in prior review.md, still
   present): test-results.md claims "no unsafe pointer arithmetic / no
   endian-sensitivity" — false as written (`refs.go` uses `unsafe.Slice` +
   `syscall.Mmap`, native byte order); conclusion is still LOW-risk only because
   amd64 and arm64 are both little-endian. refs.bin size is quoted loosely
   ("168MB / 168,000,000 vectors") vs actual 171,000,008 B for 3,000,000 records.

## Why SHIP, not NEEDS WORK / BLOCK

Green tests here reflect genuinely correct behavior: the oracle-based fuzz test,
the explicit tie test, the cross-bucket isolation test, and the spec-anchored
vectorize tests each pin real logic, and I reran them. The deployment math,
API contract, and error-handling paths are correct on inspection. The only
defects are documentation wording / an unreconciled narrative, which do not
change the shipped binary, image, or its behavior on the official amd64 host.
Recommend correcting caution #1 before creating the submission branch so the
validation record is trustworthy.
