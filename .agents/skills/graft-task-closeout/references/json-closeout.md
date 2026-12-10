# Machine-readable Closeout

Read only when the caller explicitly requests machine-readable closeout. Root governance remains authoritative.

### JSON Closeout Contract

When a caller requests machine-readable closeout, use these rules:

- keep the human-readable closeout first
- if a future turn is required, include exactly one line beginning with `Next-session startup prompt:`
- append exactly one fenced ` ```json ` block as the last structured artifact
- `continue=true` requires a non-empty `next_prompt`
- `continue=false` requires `next_prompt=null` unless the closeout is a terminal or recoverable handoff to a future
  turn
- `validation.status` should be one of `passed`, `failed`, or `not_run`
- `risk_level` should be one of `low`, `medium`, or `high`
- `consumed_budget` must describe only the current slice or delegated round
- `remaining_budget` must reflect the budget left after the current slice or delegated round

Recommended JSON shape:

```json
{
  "closeout_status": "completed_no_handoff | committed_and_handed_off | handoff_only | recovery_handoff | blocked | cancelled | unsafe",
  "continue": true,
  "loop_mode": "topic-completion-loop | checkpoint-loop | null",
  "current_batch": "string or null",
  "completed_batches": ["..."],
  "pending_batches": ["..."],
  "next_batch": "string or null",
  "next_batch_prompt": "string or null",
  "next_prompt": "string or null",
  "stop_reason": "string or null",
  "validation": {
    "status": "passed | failed | not_run",
    "commands": ["..."],
    "note": "string or null"
  },
  "verification": {
    "classification": "agent-only | human-acceptance-required | browser-automation-required | mixed",
    "browser_status": "not-needed | authorized-local | ci-contract",
    "human_acceptance": "not-required | required | awaiting_human_acceptance"
  },
  "commit": {
    "created": true,
    "sha": "string or null",
    "title": "string or null"
  },
  "consumed_budget": {
    "rounds": 1,
    "files_changed": 3,
    "commits": 0,
    "runtime_minutes": 10
  },
  "remaining_budget": {
    "rounds": 4,
    "files_changed": 27,
    "commits": 2,
    "runtime_minutes": 80
  },
  "scope_expanded": false,
  "risk_level": "low",
  "recovery": {
    "status": "none | required | context_restored | complete",
    "resume_target": "RESUME_CURRENT_BATCH | null",
    "current_batch_preserved": true,
    "pending_batches_preserved": true,
    "failed_batch_settled": false,
    "retry_exhausted": false,
    "repair_authority": "string or null",
    "repair_eligible": false,
    "required_context": {
      "failed_round": "object",
      "evidence": "object"
    }
  }
}
```

When a caller consumes this closeout, the `recovery` object is evidence input and the outer coordinator owns any next-step decision.
