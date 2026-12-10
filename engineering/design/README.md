# Design

`engineering/design/` stores repository-wide design truth that should outlive one task, one worktree, or one
delivery batch.

Use this directory for stable architecture, governance, domain, release, and ADR documents. Use `engineering/roadmap/`
for phased implementation sequencing; do not create task-local tracking or recovery directories.

## Directory Map

- `architecture/`
  - Repository-wide baseline architecture, module model, and shell structure.
- `governance/`
  - Long-lived rules, guardrails, and authority models.
- `domains/`
  - Capability-specific design documents grouped by bounded domain.
- `release/`
  - Release-policy and upgrade-policy design.
- `decisions/`
  - ADRs that converge later governance or migration batches.
- `graft-design-system/`
  - Reusable page-template references for Graft frontend work.

## Routing Rules

- Put content here when it is repository-wide design truth.
- Put content in `engineering/roadmap/` when it mainly defines staged delivery order.
- Keep task-local scratch notes, probes, and execution logs out of `engineering/design/`; use ignored `.local/` when temporary notes are needed.

## Current State

The Phase 1 IA migration is complete. Repository-wide design authorities now route through the child directories and
the `engineering/design/` root remains a router-only entry.
