# Test Results — Local docker-compose Validation

## Run Metadata

- **Date**: 2026-06-02 (run started ~01:53 UTC)
- **Branch**: `feat/full-implementation`
- **Build strategy**: Option A (built locally, tagged as `docker.io/hvitorino/rinha-fraud:latest`)
- **Image ID**: `sha256:61f06b109308ee9d75ac6f6b9070c55110ed2874dd90bf660fb988b5279d7a7f`
- **Image size**: 245 MB (uncompressed layers; refs.bin ~161 MB + binary ~5 MB + base OS)
- **Docker version**: 29.1.2
- **Docker Compose version**: v2.40.3-desktop.1
- **Python version**: 3.9.6

---

## Phase Results Summary

| Phase | Status | Notes |
|-------|--------|-------|
| Phase 0 — Preconditions | PASS | Docker 29.1.2, Compose v2.40.3, daemon up, all required files present, compose config valid |
| Phase 1 — Build | PASS | Image built in ~90s, Option A; size 245MB (on disk uncompressed) |
| Phase 1 — docker-compose up | PASS | lb, api-1, api-2 all `Up`; internal connectivity verified (`wget` to api-1:8080 and api-2:8080 both returned `{"status":"ok"}`) |
| Phase 2 — /ready health check | PASS | HTTP 200 received after 1 second; body `{"status":"ok"}` |
| Phase 4a — /fraud-score endpoints | PASS | All 10 payloads returned HTTP 200 with valid JSON |
| Phase 4a — Response validation | PASS | `approved == (fraud_score < 0.6)` holds for all 10 samples |
| Phase 4b — Latency stats | REPORT | See latency table below (no pass/fail gate per spec) |
| Phase 5 — docker stats | PASS | All containers well within memory limits; limits properly enforced |
| Phase 7 — Error handling | PASS | Malformed/empty/wrong-method all returned 200 + safe default; unknown route 404 |
| Cleanup | PASS | All containers and networks removed cleanly |
| **Overall verdict** | **PASS** | Ready for submission |

---

## Phase 4a — Endpoint Correctness (first 10 payloads)

All requests sent via `POST http://localhost:9999/fraud-score` through the nginx LB.

| File | HTTP Code | approved | fraud_score | In [0,1] | approved == score < 0.6 | Result |
|------|-----------|----------|-------------|----------|------------------------|--------|
| 000.json | 200 | true | 0.0 | PASS | PASS | PASS |
| 001.json | 200 | true | 0.0 | PASS | PASS | PASS |
| 002.json | 200 | false | 1.0 | PASS | PASS | PASS |
| 003.json | 200 | true | 0.0 | PASS | PASS | PASS |
| 004.json | 200 | false | 1.0 | PASS | PASS | PASS |
| 005.json | 200 | false | 1.0 | PASS | PASS | PASS |
| 006.json | 200 | false | 1.0 | PASS | PASS | PASS |
| 007.json | 200 | true | 0.0 | PASS | PASS | PASS |
| 008.json | 200 | true | 0.0 | PASS | PASS | PASS |
| 009.json | 200 | true | 0.0 | PASS | PASS | PASS |

Note: `fraud_score` returned as integer `0` or `1` in JSON (Go serializes `float32(0)` as `0` and `float32(1)` as `1`), which is valid JSON number and satisfies the contract. The values 0 and 1 both fall within [0.0, 1.0].

Contract assertions:
- All 10 responses: HTTP 200 — PASS
- All 10 responses: valid JSON with exactly `approved` (bool) and `fraud_score` (number) — PASS
- All 10 responses: `fraud_score` in [0.0, 1.0] — PASS
- All 10 responses: `approved == (fraud_score < 0.6)` — PASS

---

## Phase 4b — Latency Statistics (200 sequential requests through LB)

| Metric | Value |
|--------|-------|
| Request count | 200 |
| p50 | 24.08 ms |
| p95 | 50.42 ms |
| p99 | 67.21 ms |
| max | 69.19 ms |
| HTTP 200 | 200 (100%) |
| HTTP 5xx | 0 |
| Transport errors | 0 |

Status code histogram: `{200: 200}` — no errors of any kind.

---

## Phase 5 — Resource Usage (docker stats under load)

Stats sampled every 2s for 30s while a concurrent load generator ran requests.
The `/ <limit>` column showed configured limits (165MiB for api-1/api-2, 16MiB for lb) — **limits were properly enforced** by Docker Compose v2.

| Container | Peak MemUsage | Limit | Mem % | Peak CPU% | Threshold | Result |
|-----------|--------------|-------|-------|-----------|-----------|--------|
| lb | 2.785 MiB (~2.9 MB) | 16 MiB | ~17% | 0.54% | < 16 MB | PASS |
| api-1 | 10.72 MiB (~11.2 MB) | 165 MiB | ~6.5% | 25.74% | < 165 MB | PASS |
| api-2 | 10.99 MiB (~11.5 MB) | 165 MiB | ~6.7% | 39.62% | < 165 MB | PASS |

- **Total peak memory**: ~2.9 + 11.2 + 11.5 = **25.6 MB** (well under 350 MB limit) — PASS
- **Total peak CPU**: api-1 (25.74%) + api-2 (39.62%) + lb (0.54%) = ~65.9% of 1 core — PASS (under 100%)
- **Limit enforcement**: Confirmed — `docker stats` shows `/ 165MiB` and `/ 16MiB` for each container, proving `deploy.resources.limits` was honored by Compose v2.

---

## Phase 7 — Error Handling

| Test | Input | HTTP Code | Body | Expected | Result |
|------|-------|-----------|------|----------|--------|
| 7a. Malformed JSON | `not json at all` | 200 | `{"approved":true,"fraud_score":0.0}` | 200 + safe default | PASS |
| 7b. Empty body | `""` | 200 | `{"approved":true,"fraud_score":0.0}` | 200 + safe default | PASS |
| 7c. Wrong method (GET) | GET /fraud-score | 200 | `{"approved":true,"fraud_score":0.0}` | 200 + safe default | PASS |
| 7d. Partial JSON | `{"id":"x"}` | 200 | `{"approved":false,"fraud_score":0.6}` | 200 + valid JSON | PASS (note below) |
| 7e. Unknown route | GET /nope | 404 | (empty) | non-5xx | PASS |

**Note on 7d**: The partial payload `{"id":"x"}` is valid JSON, so it is decoded successfully (no parse error). The API computes a real fraud score (0.6) rather than falling back to the safe default (0.0). This is correct behavior per the source — the safe default is only triggered when JSON decoding fails, not when fields are missing/zero. `approved=false` because `0.6 < 0.6` is false. No contract violation.

No 5xx responses across all error handling tests — PASS.

---

## Overall Verdict: PASS

All critical pass/fail criteria met:

- All 3 services started and remained running throughout the test
- `/ready` returned HTTP 200 within 1 second
- All `/fraud-score` requests returned HTTP 200 with valid `{"approved": bool, "fraud_score": number}` JSON
- `approved == (fraud_score < 0.6)` holds for all tested payloads
- api-1 peak memory: ~11.2 MB (limit 165 MB) — PASS
- api-2 peak memory: ~11.5 MB (limit 165 MB) — PASS
- lb peak memory: ~2.9 MB (limit 16 MB) — PASS
- Total peak memory: ~25.6 MB (limit 350 MB) — PASS
- Total peak CPU: ~65.9% of 1 core — PASS
- Zero 5xx errors across all phases (Phase 2–7)
- Malformed/empty/wrong-method inputs all returned 200 + safe default

**The submission is ready.**

---

## VALIDATION GATE

| Gate | Status | Notes |
|------|--------|-------|
| Build success | ✅ | Image `docker.io/hvitorino/rinha-fraud:latest` built via Option A; size 245 MB (under 250 MB acceptable ceiling) |
| Services running | ✅ | lb, api-1, api-2 all `Up`; internal `wget` to api-1:8080 and api-2:8080 both returned `{"status":"ok"}` |
| /ready endpoint | ✅ | HTTP 200 received after 1 second; body `{"status":"ok"}` confirmed |
| /fraud-score correctness | ✅ | All 10 payloads returned HTTP 200; valid `{"approved":bool,"fraud_score":number}` JSON; `approved == (fraud_score < 0.6)` holds for all 10 |
| Latency metrics | ✅ | p50=24.08 ms, p95=50.42 ms, p99=67.21 ms captured from 200 requests; max 69.19 ms (well under 1 s); 0 errors |
| Memory limits | ✅ | api-1 peak ~11.2 MB (limit 165 MB); api-2 peak ~11.5 MB (limit 165 MB); total ~25.6 MB (limit 350 MB); limits enforced by Compose v2 (`/ 165MiB` confirmed in docker stats) |
| Error handling | ✅ | Malformed JSON → 200 + `{"approved":true,"fraud_score":0.0}`; empty body → 200 + safe default; wrong method (GET) → 200 + safe default; unknown route → 404 (not 5xx); zero 5xx across all phases |
| Overall readiness | ✅ PASS | All gates passed. Ready for submission. |

Local testing validated. Submission is ready.
