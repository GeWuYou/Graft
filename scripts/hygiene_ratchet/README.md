# Code Hygiene Ratchet Gate

`scripts/hygiene_ratchet/check_hygiene_ratchet.py` enforces three anti-regression budgets across handwritten non-test source files (`server/**/*.go`, `web/src/**/*.{ts,tsx,vue,js,jsx}`):

1. **File size (`file_size`)**: Default ceiling is 500 lines. Existing files over budget are grandfathered in `baseline.json` at their recorded line count and cannot grow.
2. **Duplicate code (`duplicate_code`)**: Normalized sliding-window clone detection (`min_lines: 25`, stripping comments while preserving string literals) tracks distinct duplicated normalized lines per file and in total (complementing `web` `bun run dupcode:check` / `jscpd` and `server` `golangci-lint` `dupl`).
3. **Dead code (`dead_code`)**:
   - Web enforces zero issues via `knip` (`bun run deadcode:check`), anchored as `web_knip_issues: 0` in `baseline.json`.
   - Server enforces a per-file and total ratchet over `golangci-lint` `unused` findings via `--mode server-deadcode`.

## Monotonic Ratchet Rule

`baseline.json` may only tighten (lower ceilings or remove resolved entries). `--check-monotonicity` compares `baseline.json` against the base branch and rejects any increased limit or newly grandfathered entry.

Use `--tighten` to shrink `baseline.json` strictly downward after refactoring:

```bash
python3 scripts/hygiene_ratchet/check_hygiene_ratchet.py --mode all --tighten
```

## Explicit Ignore Markers

All ignore markers must be inside a comment and include a non-empty `reason=<explanation>`. Unknown directives or missing reasons fail the gate.

- `// graft-hygiene:ignore-file-size reason=<explanation>` (or `<!-- ... -->` in Vue; must appear in the first 15 lines)
- `// graft-hygiene:ignore-duplicate reason=<explanation>` (lines 1–15 exempts the file; inline exempts overlapping cloned windows)
- `// graft-hygiene:ignore-dead-code reason=<explanation>` (on the flagged line or immediately preceding line)
