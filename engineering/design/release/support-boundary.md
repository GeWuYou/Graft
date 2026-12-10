# Support Boundary

本文件固定 `v0.1.0` release governance 的 support boundary authority。它用于防止 operator 或开发者把未来能力误读成当前承诺。

## Supported In `v0.1.0`

- one active repository release line at a time
- one official `server` artifact and one official `web` artifact from the same release tag
- explicit operator-run migration through `graft migrate up` or `graft dev`
- documentation-first release safety, identity, versioning, config, and upgrade governance
- a GitHub-hosted temporary pre-release smoke gate that runs the release-grade `server` artifact against disposable
  PostgreSQL and Redis, applies explicit migration through `graft migrate up --allow-dirty`, and then probes
  `/healthz` before the GitHub Release step continues
- release image publication only after the release artifact and Compose smoke gates pass; a failed run before GitHub
  Release creation automatically removes its triggering tag when the tag still points to that run's commit
- release-binary authority where the `server` artifact itself carries canonical `BuildInfo`, the default embedded
  migration chain, and the runtime embedded OpenAPI asset
- release-package authority where `LICENSE`, `SBOM`, license compliance report, checksum bundle, and `web` dist may be
  published as external release assets instead of binary-embedded payload
- release-package SBOM and license compliance scope limited to the official same-tag release assets rather than the
  full repository source tree or local-only development toolchain
- release-package SBOM and license compliance automation is dispatched explicitly from the publish workflow with
  `PAT_TOKEN` after the GitHub Release is created; the repository does not rely on `release.published` fan-out from a
  `github.token`-authored release step
- the release `PAT_TOKEN` must cover both repository write access for release publication and workflow-dispatch access
  for the post-release `license-compliance.yml` automation
- the manual `Release` workflow may publish a Beta tag directly from the current `main` snapshot; stable tag creation
  remains protected by the `release` environment approval path
- `release-manifest.json` is an official same-tag GitHub Release attachment that binds the release catalog entry,
  checksummed binary/web artifacts, and immutable GHCR server/web image digests
- operator-confirmed self-update is supported only for an installation profile detected as official Compose; it creates
  backup, migration, health, and receipt evidence through the bounded runner described in
  `platform-self-update.md`
- binary installation profiles are supported for release discovery, checksum verification, and manual guidance only

## Not Yet Promised In `v0.1.0`

- Kubernetes, hosted, multi-node, and non-official Compose deployment execution
- automatic rollback of published runtime images, database schema, or an already-created GitHub Release
- unattended automatic installation or host/systemd binary replacement
- implicit startup migration or startup-time schema repair
- independent `server` / `web` official release trains
- richer operator-facing introspection UI beyond future minimal `graft version`
- a dedicated operator-facing version API
- authoritative startup-log BuildInfo surface
- a claim that publish workflow YAML is the single source of truth for release support semantics
- a claim that `graft validate release` already proves every external release attachment exists
- a claim that the GitHub-hosted smoke gate is equivalent to operator deployment validation in any long-lived or
  external environment

## Experimental Definition

- a capability is only `experimental` when release notes or dedicated authority docs explicitly label it that way
- internal code paths, draft scripts, unpublished artifacts, or local workflows do not create an implied support
  promise

## Authority Boundary

- `engineering/design/release/**` is the authority for release support semantics
- workflow files, GitHub Release forms, or local packaging scripts are derived automation and must not silently
  redefine the support boundary
- when automation and release docs diverge, repair the release docs or align the automation in the same task instead of
  treating workflow behavior as self-authorizing truth
- when a GitHub Actions token would suppress downstream workflow fan-out, release automation must use an explicit
  dispatch step or another documented authority-safe trigger instead of assuming `release.published` will run

## `v0.1.0` Before And After Boundary

- before `v0.1.0`, the repository does not promise a stable public release-binary contract beyond best-effort internal
  iteration
- starting at `v0.1.0`, official repository releases must keep one coherent same-tag release package and the release
  binary contract defined in `build-identity-contract.md`
- after `v0.1.0`, any expansion of release validation, attachment requirements, support matrix, or operator promises
  must update the release authority docs first; publish automation may implement that policy but does not create it on
  its own

## Current Documentation Status

- operator-facing install, configuration, upgrade, and versioning doc set is deferred in the current phase
- until that doc set is intentionally created, this file and the other `engineering/design/release/**` authorities define
  the supported and unsupported release-governance boundary
