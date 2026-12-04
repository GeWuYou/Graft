# Runtime Diagnostics Recovery Trace

## 2026-11-20 Diagnostics Projection (PR #376, merged 9abe8cc1c)

- Additive-only contract (claim admission schema, frozen diagnostic_code enum); settlement diagnostics,
  agent claim admission telemetry, provider redaction, readiness projection, web presentation.

## 2026-11-21 Bounded Auto-Recovery (PR #380; corrections 1-12 across #382/#383/#387)

- Lease-expired retry_if_idempotent stages and unclaimable pending stages auto-resume within budget;
  budget exhaustion converges with stable diagnostics; manual_reconcile stays manual.
- Correction 12: execution admission no longer latches on one ownership ping failure; five consecutive
  failures degrade with execution_admission_degraded and self-heal; only a genuine ownership conflict
  latches lost. Corrections 1-12: archive/corrections-history.md.

## 2026-12-05 Corrections 13-14 (PR #388)

- 13 (review): the monitor keeps retrying after a failed re-acquisition under a per-attempt deadline;
  re-acquisition is deferred while local stages are in flight, with the in-flight predicate evaluated
  outside the ownership lock (the opposite lock order against ExecutionAdmission could deadlock the
  runtime); claim admission refusals answer 503 with the canonical code; degraded locale added.
- 14 (live defect, closes the run-3 open question): the receipt route required a live lease and
  answered 401 for an expired one. The agent reads 401 as identity failure, keeps its interrupted
  journal and never claims again after any outage longer than the lease TTL. Receipts for closed
  leases now pass the same ownership and capability checks as live leases through a
  liveness-independent lease read, then settle under the fence token (running/unknown stages,
  idempotent replay) or answer 409/404 instead of 401.
- Evidence: go test modules/task -race, httpx, agents, validate backend, page test, lint:i18n,
  openapi-check/breaking pass. Live agent-mode probe pending after merge.
