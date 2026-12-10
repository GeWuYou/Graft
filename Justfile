set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

default: help

help:
    @printf '%s\n' \
      'Graft developer entrypoints' \
      '' \
      'Common recipes:' \
      '  just setup             Install root/web dependencies and warm Go modules' \
      '  just dev               Run the server development supervisor' \
      '  just dev-air           Run the server development supervisor with Air notifications' \
      '  just reset-admin       Reset the default admin in local/test environments' \
      '  just web               Start the web development server' \
      '  just check             Run completion-state server + web checks' \
      '  just check-server      Run the authoritative backend completion check' \
      '  just check-web         Run the authoritative frontend completion check' \
      '  just check-changed     Run worktree-scoped commit-preparation checks' \
      '  just check-local-plan  Inspect scoped checks and coverage gaps' \
      '  just check-local       Execute scoped checks and explicit consumer tests' \
      '  just check-local-verify <report> [args...]  Verify a previous report still applies, then execute' \
      '  just check-suite [groups...]  Run grouped check suites with per-check logs and a deadline' \
      '  just ci-impact [args...]     Select conservative CI impact for changed paths' \
      '  just lint              Run the highest-value local lint slices' \
      '  just lint-server       Run the authoritative backend lint stage' \
      '  just buildtest-server  Run the authoritative backend build/test stage' \
      '  just lint-web          Run frontend lint and style slices without full build/test' \
      '  just test-web          Run frontend Vitest without the rest of bun run check' \
      '  just check-path <path> Run a focused local diagnostic for one file path' \
      '  just smoke             Run the backend smoke validation entrypoint' \
      '  just migrate-up        Apply pending Atlas migrations' \
      '  just migrate-validate  Validate migration assets without a DB connection' \
      '  just migration-check   Run the full migration governance gate' \
      '  just compose-check     Run offline parse-only validation across all Compose stacks' \
      '  just check-hygiene-ratchet Run file-size and duplicate-code ratchet checks' \
      '  just check-docs        Validate docs/engineering directory indexes and offline links' \
      '  just compose-up        Start repository Docker Compose services' \
      '  just compose-down      Stop repository Docker Compose services' \
      '  just ensure-openapi-bundle Ensure the generated OpenAPI bundle exists and is fresh' \
      '  just generate          Run Go generation, OpenAPI bundle, and frontend OpenAPI types' \
      '  just openapi-check     Validate OpenAPI, generated bindings, web schema, and contract projection freshness' \
      '  just openapi-breaking  Detect OpenAPI breaking changes against a base ref (optional first arg, default merge-base with origin/main)' \
      '  just browser-acceptance [args...]  Run risk-tiered browser acceptance suites (primary checkout only)' \
      '  just browser-acceptance-list       List browser acceptance suites and engines'

setup:
    bun install --frozen-lockfile
    cd server && go mod download

dev:
    cd server && go run ./cmd/graft dev

dev-air:
    cd server && go run ./cmd/graft dev air

reset-admin:
    cd server && go run ./cmd/graft dev reset-admin

web:
    cd web && bun run dev

check:
    just ensure-openapi-bundle
    just check-governance
    bun run check:code

check-server:
    just ensure-openapi-bundle
    cd server && go run ./cmd/graft validate backend

check-web:
    cd web && bun run check

# Worktree checks select paths and explicit consumers. Full checks remain explicit.
[positional-arguments]
check-local-plan *args:
    python3 -B scripts/local_validation.py --plan "$@"

[positional-arguments]
check-local *args:
    python3 -B scripts/local_validation.py --execute "$@"

[positional-arguments]
check-changed *args:
    python3 -B scripts/local_validation.py --execute "$@"

# Evidence reuse: verify a previous plan/check report still binds this worktree,
# then execute the current scoped plan. A plan-only comparison passes --compare-report
# to check-local-plan directly.
[positional-arguments]
check-local-verify *args:
    python3 -B scripts/local_validation.py --execute --compare-report "$1" "${@:2}"

# Grouped sequential runner with per-check logs, requires= dependencies and a
# process-level deadline. Groups mirror the Justfile and CI job structure.
# Example: just check-suite --groups governance,core --dry-run
[positional-arguments]
check-suite *args:
    python3 -B scripts/check_suite.py "$@"

# Conservative CI impact selection for changed paths. Example:
# just ci-impact --file server/modules/task/runtime.go --json
[positional-arguments]
ci-impact *args:
    python3 -B scripts/ci_impact.py "$@"

check-governance:
    python3 -B scripts/validate_ai_governance.py
    python3 -B scripts/validate_shared_asset_registries.py
    python3 -B scripts/hygiene_ratchet/check_hygiene_ratchet.py --mode static
    python3 -B scripts/check_docs_integrity.py --mode offline
    python3 -B -m unittest scripts/test_local_validation.py scripts/test_governance_workflow.py scripts/test_ci_runtime_artifacts.py scripts/test_build_runtime_acceptance.py scripts/test_check_suite.py scripts/test_ci_impact.py scripts/test_check_compose_parse.py scripts/hygiene_ratchet/test_check_hygiene_ratchet.py scripts/test_check_docs_integrity.py
    node --test scripts/test-turbo.mjs

[positional-arguments]
check-hygiene-ratchet *args:
    python3 -B scripts/hygiene_ratchet/check_hygiene_ratchet.py "$@"

[positional-arguments]
check-docs *args:
    python3 -B scripts/check_docs_integrity.py "$@"

lint:
    just lint-server
    just lint-web

lint-server:
    cd server && go run ./cmd/graft validate backend --stage lint

buildtest-server:
    cd server && go run ./cmd/graft validate backend --stage buildtest

lint-web:
    cd web && bun run lint:i18n
    cd web && bun run lint
    cd web && bun run stylelint
    cd web && bun run contract:check:changed

test-web:
    cd web && bun run test:run

check-path path:
    target="{{path}}"; \
    case "$$target" in \
      server/*.go) \
        rel="$${target#server/}"; \
        pkg="./$$(dirname "$$rel")"; \
        echo "Focused backend package test: $$pkg"; \
        cd server && go test "$$pkg"; \
        ;; \
      web/*.test.ts|web/*.test.tsx|web/*.test.js|web/*.test.jsx) \
        rel="$${target#web/}"; \
        echo "Focused frontend test: $$rel"; \
        cd web && bunx vitest run "$$rel"; \
        ;; \
      web/*.ts|web/*.tsx|web/*.js|web/*.jsx|web/*.vue) \
        rel="$${target#web/}"; \
        echo "Focused frontend lint: $$rel"; \
        cd web && bunx eslint "$$rel"; \
        ;; \
      *) \
        echo "Unsupported path for focused check: {{path}}"; \
        echo 'Use just check-server, just check-web, or just check-changed instead.'; \
        exit 1; \
        ;; \
    esac

smoke:
    cd server && go run ./cmd/graft validate smoke

migrate-up:
    cd server && go run ./cmd/graft migrate up

migrate-validate:
    cd server && go run ./cmd/graft migrate validate

migration-check:
    cd server && go run ./cmd/graft migrate validate
    python3 scripts/check_migration_versions.py --mode all
    python3 scripts/validate_sql_migrations.py --changed --base-ref "$(git merge-base origin/main HEAD)"
    python3 scripts/check_migration_bootstrap.py

compose-check:
    python3 -B scripts/check_compose_parse.py

compose-up:
    docker compose pull
    docker compose up -d

compose-down:
    docker compose down

ensure-openapi-bundle:
    node scripts/ensure-openapi-bundle.mjs

generate:
    just ensure-openapi-bundle
    node scripts/openapi-runtime-paths.mjs
    cd server && go generate ./...
    cd web && bun run openapi:types
    cd server && go run ./internal/contract/projection/cmd/projectiongen

openapi-check:
    just ensure-openapi-bundle
    cd server && go run ./cmd/graft validate openapi
    node scripts/openapi-runtime-paths.mjs --check
    cd web && bun run openapi:types:check
    cd server && go run ./internal/contract/projection/cmd/projectiongen --check

# 基线默认取 origin/main 与 HEAD 的 merge-base；显式传入 ref 或 --mode report 可覆盖。
[positional-arguments]
openapi-breaking *args:
    node scripts/openapi-breaking.mjs "$@"

contract-projection-check:
    cd server && go run ./internal/contract/projection/cmd/projectiongen --check

# ---------------------------------------------------------------------------
# Preview instances and release candidates
#
# Owned by the preview/release consistency batch. Keep this section separate
# from the recipe sections above; arguments pass through verbatim to the
# underlying scripts. Preview instances are developer primary-checkout work:
# the recipes only wrap scripts/preview.py and never start services here.
# ---------------------------------------------------------------------------

[positional-arguments]
preview-start *args:
    python3 -B scripts/preview.py start "$@"

[positional-arguments]
preview-status *args:
    python3 -B scripts/preview.py status "$@"

[positional-arguments]
preview-logs *args:
    python3 -B scripts/preview.py logs "$@"

[positional-arguments]
preview-stop *args:
    python3 -B scripts/preview.py stop "$@"

[positional-arguments]
preview-destroy *args:
    python3 -B scripts/preview.py destroy "$@"

[positional-arguments]
preview-recovery *args:
    python3 -B scripts/preview_recovery.py "$@"

[positional-arguments]
check-deployment *args:
    python3 -B scripts/check_deployment_consistency.py "$@"

[positional-arguments]
release-candidate-dispatch *args:
    gh workflow run release-candidate.yml "$@"

# === Browser acceptance harness (developer primary checkout only) ===
# Risk-tiered real-API suites under tests/browser with per-attempt isolated
# PostgreSQL/Redis, deterministic Go fixtures and zero retries. Never runs in
# leased task worktrees; see docs/development/browser-acceptance.md.
[positional-arguments]
browser-acceptance *args:
    python3 -B scripts/browser_acceptance.py "$@"

browser-acceptance-list:
    python3 -B scripts/browser_acceptance.py --list-suites
    python3 -B scripts/browser_acceptance.py --list-engines

browser-acceptance-test:
    python3 -B -m unittest scripts.test_browser_acceptance
