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
- 15 (live run on a185b377b, harness): agent-recovery-resume passed for the first time (task
  success, same container and StartedAt, attempt 2). agent-recovery-budget-exhausted stayed
  unverified: the claim-admission scenario leaves the rejected agent fail-closed until a process
  restart (one-time bootstrap token), so readiness stayed agent_unavailable; and its healthcheck
  timed out before the replay, making the container unhealthy and the replayed up fail at once.
  The scenario now restarts the agent and waits for readiness; the healthcheck timeout exceeds
  its sleep so the replay waits in flight. A diagnostic run of the corrected probe on the
  retained fixture passed both: readiness returned to execution_ready, and the second
  interruption converged to auto_recovery_budget_exhausted (attempt 2 of 2, same container, 200s).
- Evidence: go test modules/task -race, httpx, agents, validate backend, page test, lint:i18n,
  openapi-check/breaking pass; harness unit tests; live agent-mode probe on a185b377b plus the
  retained-fixture diagnostic run.

## 2026-12-05 Acceptance on the merged revision (PR #396, merged e770b2516)

- Fresh agent-mode probe on e770b2516 with the three conformance images rebuilt at that revision:
  27 scenarios reached their expected verdict (26 passed, agent-offline observed by design), exit 0.
- Both recovery scenarios passed in the same probe: agent-recovery-resume (task success, same
  container and StartedAt, attempt 2), agent-claim-admission-rejected (restored_ready true,
  execution_ready) and agent-recovery-budget-exhausted (needs_attention,
  auto_recovery_budget_exhausted, class internal, attempt 2 of 2, same container).
- The topic's acceptance is complete. Open follow-up outside this topic: #393 (the renewal route
  still answers 401 for an expired lease).
