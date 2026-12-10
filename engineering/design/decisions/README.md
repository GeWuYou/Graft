# Decisions

This directory stores ADRs that lock design or governance decisions before wider retrofits.

## Use This Directory For

- one explicit decision per ADR
- decisions that later batches or validators must converge on

Current architecture decisions also include `ADR-004-task-runtime-state-machine.md`, which fixes the platform Task Runtime boundary before consumer implementation.
`ADR-005-mcp-runtime-contract-and-transport-boundary.md` fixes the product MCP runtime boundary before its adapter
and compiler batches begin.
`ADR-027-hybrid-dag-multi-agent-dispatch.md` fixes topology-aware batch dispatch, ready-frontier scheduling, and
outer-controller authority before the related skill and validator contracts converge.
`ADR-020-configuration-governance-schema.md` fixes the versioned deployment-configuration Schema authority before
runtime, Compose, template, and CI consumers converge.
`ADR-025-provider-oriented-project-layout.md` fixes the Provider-oriented project layout and legacy-frozen migration
boundary before new external capability implementations are added.
`ADR-026-docker-runtime-agent-execution-boundary.md` fixes the single Docker Runtime Agent, Task-owned external
execution lease, server no-socket and independent Update Controller boundary before Docker capability migration.

## Rules

- Keep ADRs as bounded decision records, not general design-doc catch-alls.
- Use the repository ADR naming pattern `ADR-XXX-short-title.md`.
- Put repository-wide baseline prose in sibling `design/` directories rather than duplicating it inside ADRs.

- [ADR-028: Risk-Based Agent Guidance](ADR-028-risk-based-agent-guidance.md)

[ADR-029](ADR-029-local-application-operations.md) defines local application operations and phased engineering governance.

## ADR Index

- [ADR-001](ADR-001-ai-plan-authority-and-metadata-model.md)
- [ADR-002](ADR-002-ai-plan-lifecycle-and-archive-model.md)
- [ADR-003](ADR-003-work-intake-and-bootstrap-model.md)
- [ADR-004](ADR-004-task-runtime-state-machine.md)
- [ADR-005](ADR-005-mcp-runtime-contract-and-transport-boundary.md)
- [ADR-006](ADR-006-platform-self-update-compose-runner.md)
- [ADR-007](ADR-007-compose-update-policy-reset.md)
- [ADR-008](ADR-008-deployment-runtime-context.md)
- [ADR-009](ADR-009-self-update-controller-state-authority.md)
- [ADR-020](ADR-020-configuration-governance-schema.md)
- [ADR-021](ADR-021-network-connectivity-diagnostics.md)
- [ADR-022](ADR-022-task-submission-materialization.md)
- [ADR-023](ADR-023-runtime-target-agent-trust-model.md)
- [ADR-024](ADR-024-runtime-target-agent-delivery-grant-binding.md)
- [ADR-025](ADR-025-provider-oriented-project-layout.md)
- [ADR-026](ADR-026-docker-runtime-agent-execution-boundary.md)
- [ADR-027](ADR-027-hybrid-dag-multi-agent-dispatch.md)
- [ADR-028](ADR-028-risk-based-agent-guidance.md)
- [ADR-029](ADR-029-local-application-operations.md)
