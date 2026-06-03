# Final Review — Local Testing Phase (fraud-detection API)

Branch: `feat/full-implementation`
Reviewer posture: read-only, last line of defense. Green local tests verified
against the actual built artifact and source.

## Summary table

| Check | Status | Notes |
|-------|--------|-------|
| Test completeness | ✅ | All phases (build, startup, /ready, 10-payload correctness, 200-sample latency, docker stats under load, 5 error-handling cases, cleanup) executed and recorded. |
| Functional correctness | ✅ | /ready 200; all 10 payloads 200 with `{approved,fraud_score}`; `approved == (fraud_score < 0.6)` holds; matches `cmd/api/main.go` lines 91-131. Zero 5xx. |
| Performance metrics | ✅ | p50 24ms / p95 50ms / p99 67ms / max 69ms, 0 errors. Report-only, all well under 1s. |
| Resource compliance | ⚠️ | Mem results are excellent (api-1 ~11MB, api-2 ~11MB, lb ~2.9MB; limits enforced, `/165MiB` shown). BUT measured on an **arm64** image under emulation, not the amd64 image that will run in the official test. CPU sum ~66% — note CPU was NOT measured at saturation, only under a light sequential load. |
| Reliability | ✅ | Malformed/empty/wrong-method → 200 + safe default; unknown route → 404; no panics, no restarts, no 5xx across phases 2-7. |
| Deployment artifacts | ⚠️ | docker-compose.yml + nginx.conf match spec verbatim and are correct. Image dependencies (refs.bin baked at /data/refs.bin) present. BUT image-size narrative is inaccurate (see below) and the image arch is wrong. |
| Submission readiness | ❌ | Two hard blockers: wrong image architecture and image not pushed/public. |
| Known risks | ⚠️ | OOM risk validated as a non-issue (mmap is reclaimable, ~11MB RSS). Image-push correctly flagged as mandatory but is STILL UNDONE — and the only image that exists is arm64. |
| **Overall verdict** | ❌ NOT READY | Local functional/perf behavior is correct, but the validated artifact is the wrong architecture and is not published. Must fix before official submission. |

## VERDICT: NEEDS WORK

The code is correct and the local functional results are trustworthy *for what
was tested*. The blockers are about the artifact, not the application logic.

## What must be fixed (and where)

1. **BLOCKER — Image architecture is arm64, not linux/amd64.**
   - `docker image inspect docker.io/hvitorino/rinha-fraud:latest` →
     `Architecture=arm64`. The Rinha environment (ARCHITECTURE.md) requires
     linux/amd64.
   - Root cause: `Dockerfile` line 13 cross-compiles the Go binary
     (`GOARCH=amd64`), but the final stage `FROM gcr.io/distroless/static-debian12`
     (line 17) resolves to the host platform (arm64 on this Apple-Silicon host).
     The result is an arm64-manifest image — the local test validated an image
     that will NOT be the one running on the amd64 contest host.
   - Fix: build/push with an explicit platform, e.g.
     `docker buildx build --platform linux/amd64 -t docker.io/hvitorino/rinha-fraud:latest --push .`
     Then **re-run** the local validation against the amd64 image (under
     emulation) so the memory/latency numbers reflect the real artifact.
     `Dockerfile`.

2. **BLOCKER — Image is not published / not public.**
   - `docker buildx imagetools inspect docker.io/hvitorino/rinha-fraud:latest` →
     `repository does not exist or may require authorization`. The tag exists
     ONLY locally (built 4 minutes before this review). The compose file pins
     this exact tag; the official test will fail to pull it.
   - Fix: push a public linux/amd64 image to Docker Hub under that exact tag,
     then verify with `imagetools inspect` that it is pullable and amd64.
     `docker-compose.yml` (api-1/api-2 `image:`).

## What should be corrected in the report (non-blocking, accuracy)

3. **Image-size claims are inaccurate.** `.pipeline/test-results.md` says
   "245 MB ... refs.bin ~161 MB". Actual `docker history`: refs.bin layer =
   **171 MB**, api binary = 5.03 MB. `docker image inspect .Size` = 63.5 MB
   (Docker 29 content-size accounting). None of these is 245 MB. The number
   should be restated from a real source (`docker history` sum ≈ 177 MB content)
   rather than an estimate, and the "under 250 MB ceiling" gate re-derived.
   `.pipeline/test-results.md` (Run Metadata + Build success gate).

4. **Payload count mismatch.** `resources/example-payloads.json` contains **50**
   objects; spec and report headers say "51". The latency section uses
   `% len(bodies)` so the math is unaffected, but the "51 payloads" prose is
   wrong. `.pipeline/spec.md`, `.pipeline/test-results.md`.

## What is genuinely solid (do not re-litigate)

- Application logic matches source exactly; the contract and safe-default
  behavior are correct. Tests (`go test ./...`) pass: search + vectorize green.
- The OOM concern from `changes.md` (171 MB mmap vs 165 MB cgroup) is
  resolved: refs.bin is file-backed/reclaimable, measured RSS ~11 MB per API.
  Alternative B bind-mount is not needed.
- docker-compose.yml and nginx.conf are spec-faithful: ports (9999 ext only),
  round-robin upstream, keepalive 64, `proxy_http_version 1.1` +
  `Connection ""` pair, CPU 0.15+0.425+0.425=1.0, mem 16+165+165=346 MB.

## Bottom line

Green tests here are real but were run against the wrong-architecture,
never-published image. Do NOT submit until an amd64 image is pushed publicly
under `docker.io/hvitorino/rinha-fraud:latest` AND the local validation is
re-run against that amd64 image. The compose/nginx configs and the application
code are ship-ready; the artifact pipeline is not.
