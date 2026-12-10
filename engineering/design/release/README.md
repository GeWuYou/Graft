# Release

This directory stores release-policy design for build identity, configuration, migration, upgrade, support, and
versioning boundaries.

## Use This Directory For

- release-policy rules that apply across the repository
- versioning, support-boundary, and migration-policy design

## Boundaries

- Keep runtime implementation or delivery tracking out of this directory.
- Use `engineering/roadmap/` for staged execution planning; do not commit task-local execution logs or recovery diaries.

## Document Index

- [build-identity-contract.md](build-identity-contract.md)
- [config-policy.md](config-policy.md)
- [migration-policy.md](migration-policy.md)
- [platform-self-update.md](platform-self-update.md)
- [support-boundary.md](support-boundary.md)
- [upgrade-policy.md](upgrade-policy.md)
- [versioning-policy.md](versioning-policy.md)
