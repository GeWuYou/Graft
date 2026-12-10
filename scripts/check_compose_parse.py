#!/usr/bin/env python3
"""Parse-only offline validation gate for repository Docker Compose stacks.

Validates development, test, and production Compose files with placeholder
image digests and `/dev/null` as the interpolation env file so syntax and
interpolation regressions fail before deployment without contacting a Docker
daemon, registry, or host `.env`.
"""
from __future__ import annotations

import argparse
from dataclasses import dataclass
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
REPORT_SCHEMA_VERSION = 1
NULL_ENV_FILE = "/dev/null"
DISABLED_DOCKER_HOST = "unix:///nonexistent-graft-compose-parse-only.sock"
PLACEHOLDER_DIGEST = "sha256:" + ("0" * 64)
PLACEHOLDER_TAG_WITH_DIGEST = f"v0.0.0-parsecheck@{PLACEHOLDER_DIGEST}"

COMPOSE_FILENAME_RE = re.compile(r"^(?:docker-)?compose(?:[.-][^/]+)?\.ya?ml$")
IGNORED_DISCOVERY_PREFIXES = ("server/",)


@dataclass(frozen=True)
class ComposeTarget:
    name: str
    category: str
    files: tuple[str, ...]
    env: tuple[tuple[str, str], ...]
    profiles: tuple[str, ...] = ("*",)


TARGETS: tuple[ComposeTarget, ...] = (
    ComposeTarget(
        name="prod-default",
        category="production",
        files=("compose.yml",),
        env=(("GRAFT_IMAGE_TAG", PLACEHOLDER_TAG_WITH_DIGEST),),
    ),
    ComposeTarget(
        name="prod-named-volume",
        category="production",
        files=("compose.yml", "compose.named-volume.yml"),
        env=(("GRAFT_IMAGE_TAG", PLACEHOLDER_TAG_WITH_DIGEST),),
    ),
    ComposeTarget(
        name="prod-smoke",
        category="production",
        files=("compose.yml", "compose.smoke.yml"),
        env=(
            ("GRAFT_IMAGE_TAG", PLACEHOLDER_TAG_WITH_DIGEST),
            ("GRAFT_RELEASE_SERVER_IMAGE", "ghcr.io/gewuyou/graft-server"),
            ("GRAFT_RELEASE_WEB_IMAGE", "ghcr.io/gewuyou/graft-web"),
            ("GRAFT_RELEASE_IMAGE_TAG", PLACEHOLDER_TAG_WITH_DIGEST),
        ),
    ),
    ComposeTarget(
        name="dev-docker-runtime-agent",
        category="development",
        files=("deployments/docker-runtime-agent-dev/compose.yml",),
        env=(
            ("GRAFT_DOCKER_RUNTIME_DEV_ROOT", "/tmp/graft-compose-parse"),
            ("GRAFT_DOCKER_RUNTIME_DEV_UID", "1000"),
            ("GRAFT_DOCKER_RUNTIME_DEV_GID", "1000"),
        ),
    ),
    ComposeTarget(
        name="test-browser",
        category="test",
        files=("tests/browser/compose/docker-compose.browser.yml",),
        env=(
            ("GRAFT_BROWSER_PG_HOST_PORT", "15432"),
            ("GRAFT_BROWSER_REDIS_HOST_PORT", "16379"),
        ),
    ),
    ComposeTarget(
        name="test-conformance-agent",
        category="test",
        files=("tests/conformance/docker-runtime-agent/compose.yml",),
        env=(
            ("GRAFT_CONFORMANCE_POSTGRES_PASSWORD", "parsecheck-placeholder"),
            ("VAULT_DEV_ROOT_TOKEN", "parsecheck-placeholder"),
            ("GRAFT_BACKEND_IMAGE", f"ghcr.io/gewuyou/graft-server@{PLACEHOLDER_DIGEST}"),
            ("GRAFT_CONFORMANCE_DRIVER_IMAGE", f"ghcr.io/gewuyou/graft-driver@{PLACEHOLDER_DIGEST}"),
            ("GRAFT_AGENT_IMAGE", f"ghcr.io/gewuyou/graft-docker-runtime-agent@{PLACEHOLDER_DIGEST}"),
        ),
    ),
    ComposeTarget(
        name="test-conformance-isolated",
        category="test",
        files=(
            "tests/conformance/docker-runtime-agent/compose.yml",
            "tests/conformance/docker-runtime-agent/compose.isolated.yml",
        ),
        env=(
            ("GRAFT_CONFORMANCE_POSTGRES_PASSWORD", "parsecheck-placeholder"),
            ("VAULT_DEV_ROOT_TOKEN", "parsecheck-placeholder"),
            ("GRAFT_BACKEND_IMAGE", f"ghcr.io/gewuyou/graft-server@{PLACEHOLDER_DIGEST}"),
            ("GRAFT_CONFORMANCE_DRIVER_IMAGE", f"ghcr.io/gewuyou/graft-driver@{PLACEHOLDER_DIGEST}"),
            ("GRAFT_AGENT_IMAGE", f"ghcr.io/gewuyou/graft-docker-runtime-agent@{PLACEHOLDER_DIGEST}"),
        ),
    ),
    ComposeTarget(
        name="test-conformance-local",
        category="test",
        files=("tests/conformance/docker-runtime-agent/compose.local.yml",),
        env=(
            ("GRAFT_CONFORMANCE_POSTGRES_PASSWORD", "parsecheck-placeholder"),
            ("GRAFT_BACKEND_IMAGE", f"ghcr.io/gewuyou/graft-server@{PLACEHOLDER_DIGEST}"),
        ),
    ),
)


def is_tracked_compose_file(relative_path: str) -> bool:
    normalized = relative_path.replace("\\", "/").removeprefix("./")
    if any(normalized.startswith(prefix) for prefix in IGNORED_DISCOVERY_PREFIXES):
        return False
    name = Path(normalized).name
    return COMPOSE_FILENAME_RE.match(name) is not None


def repository_files(root: Path) -> list[str]:
    """Return tracked and non-ignored untracked repository files so new Compose files cannot bypass discovery."""
    tracked = subprocess.run(
        ["git", "-c", "core.quotePath=false", "ls-files"],
        cwd=root,
        check=True,
        capture_output=True,
        text=True,
    )
    untracked = subprocess.run(
        ["git", "-c", "core.quotePath=false", "ls-files", "--others", "--exclude-standard"],
        cwd=root,
        check=True,
        capture_output=True,
        text=True,
    )
    return sorted({line for line in tracked.stdout.splitlines() + untracked.stdout.splitlines() if line})


def discover_unregistered_compose_files(
    root: Path,
    targets: tuple[ComposeTarget, ...] = TARGETS,
    files: list[str] | None = None,
) -> list[str]:
    registered = {item for target in targets for item in target.files}
    candidates = files if files is not None else repository_files(root)
    return sorted(
        path for path in candidates
        if is_tracked_compose_file(path) and path not in registered
    )


def build_offline_env(target: ComposeTarget, docker_config_dir: Path, base_path: str | None = None) -> dict[str, str]:
    """Construct a sanitized environment isolated from host daemon, registry auth, and `.env`."""
    env: dict[str, str] = {
        "PATH": base_path if base_path is not None else os.environ.get("PATH", ""),
        "DOCKER_HOST": DISABLED_DOCKER_HOST,
        "DOCKER_CONFIG": str(docker_config_dir),
    }
    for key, value in target.env:
        env[key] = value
    return env


def build_compose_command(root: Path, target: ComposeTarget, docker_bin: str = "docker") -> list[str]:
    argv = [
        docker_bin,
        "compose",
        "--env-file",
        NULL_ENV_FILE,
        "--project-name",
        f"graft-parsecheck-{target.name}",
    ]
    for profile in target.profiles:
        argv.extend(["--profile", profile])
    for rel in target.files:
        argv.extend(["-f", str((root / rel).resolve())])
    argv.extend(["config", "--no-env-resolution", "--quiet"])
    return argv


def validate_target(root: Path, target: ComposeTarget, docker_bin: str = "docker") -> dict:
    missing = [rel for rel in target.files if not (root / rel).is_file()]
    if missing:
        return {
            "name": target.name,
            "category": target.category,
            "files": list(target.files),
            "status": "failed",
            "error": "missing compose file(s): " + ", ".join(missing),
        }
    argv = build_compose_command(root, target, docker_bin=docker_bin)
    with tempfile.TemporaryDirectory(prefix="graft-compose-parse-") as temp_dir:
        env = build_offline_env(target, Path(temp_dir))
        completed = subprocess.run(
            argv,
            cwd=root,
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
    if completed.returncode != 0:
        detail = (completed.stderr or completed.stdout or f"exit code {completed.returncode}").strip()
        return {
            "name": target.name,
            "category": target.category,
            "files": list(target.files),
            "status": "failed",
            "exit_code": completed.returncode,
            "error": detail,
        }
    return {
        "name": target.name,
        "category": target.category,
        "files": list(target.files),
        "status": "passed",
        "exit_code": 0,
    }


def select_targets(names: list[str], targets: tuple[ComposeTarget, ...] = TARGETS) -> list[ComposeTarget]:
    if not names:
        return list(targets)
    by_name = {target.name: target for target in targets}
    unknown = [name for name in names if name not in by_name]
    if unknown:
        raise ValueError(
            f"unknown compose target(s): {', '.join(unknown)} "
            f"(available: {', '.join(sorted(by_name))})"
        )
    return [by_name[name] for name in names]


def run_validation(
    root: Path,
    selected: list[ComposeTarget],
    *,
    skip_discovery: bool = False,
    docker_bin: str = "docker",
    targets_registry: tuple[ComposeTarget, ...] = TARGETS,
) -> tuple[int, dict]:
    unregistered = [] if skip_discovery else discover_unregistered_compose_files(root, targets=targets_registry)
    results = [validate_target(root, target, docker_bin=docker_bin) for target in selected]
    failed = [item for item in results if item["status"] != "passed"]
    verdict = "pass" if not failed and not unregistered else "fail"
    report = {
        "schema_version": REPORT_SCHEMA_VERSION,
        "mode": "compose-parse-only",
        "offline": True,
        "daemon_disabled": True,
        "env_file": NULL_ENV_FILE,
        "placeholder_digest": PLACEHOLDER_DIGEST,
        "targets": results,
        "unregistered_files": unregistered,
        "summary": {
            "passed": sum(1 for item in results if item["status"] == "passed"),
            "failed": len(failed),
            "unregistered": len(unregistered),
            "total": len(results),
        },
        "verdict": verdict,
    }
    return (0 if verdict == "pass" else 1), report


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", action="append", default=[], help="Validate only the named target (repeatable).")
    parser.add_argument("--list-targets", action="store_true", help="List registered Compose targets and exit.")
    parser.add_argument("--json", action="store_true", help="Emit JSON report to stdout.")
    parser.add_argument("--skip-discovery", action="store_true", help="Skip unregistered tracked Compose file check.")
    args = parser.parse_args(argv)

    if args.list_targets:
        for target in TARGETS:
            print(f"{target.name} ({target.category}): {', '.join(target.files)}")
        return 0

    try:
        selected = select_targets(args.target)
    except ValueError as exc:
        print(f"check_compose_parse.py: {exc}", file=sys.stderr)
        return 2

    docker_bin = shutil.which("docker")
    if not docker_bin:
        print("check_compose_parse.py: docker executable not found on PATH", file=sys.stderr)
        return 2

    code, report = run_validation(
        ROOT,
        selected,
        skip_discovery=args.skip_discovery,
        docker_bin=docker_bin,
    )
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        for item in report["targets"]:
            marker = "PASS" if item["status"] == "passed" else "FAIL"
            print(f"[{marker}] {item['name']} ({item['category']}): {', '.join(item['files'])}")
            if item.get("error"):
                print(f"  {item['error']}")
        for path in report["unregistered_files"]:
            print(f"[FAIL] unregistered compose file: {path}")
        summary = report["summary"]
        print(
            f"Compose parse-only gate {report['verdict'].upper()}: "
            f"{summary['passed']}/{summary['total']} passed, {summary['unregistered']} unregistered"
        )
    return code


if __name__ == "__main__":
    raise SystemExit(main())
