# Release

This directory stores release-policy design for build identity, configuration, migration, upgrade, support, and
versioning boundaries.

## Use This Directory For

- release-policy rules that apply across the repository
- versioning, support-boundary, and migration-policy design

## Boundaries

- Keep runtime implementation or delivery tracking out of this directory.
- Use `engineering/roadmap/` for staged execution planning; do not commit task-local execution logs or recovery diaries.
