#!/usr/bin/env python3
"""Unit and offline integration tests for parse-only Compose validation."""
from __future__ import annotations

import contextlib
import io
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from scripts.check_compose_parse import (
    ComposeTarget,
    DISABLED_DOCKER_HOST,
    NULL_ENV_FILE,
    PLACEHOLDER_DIGEST,
    TARGETS,
    build_compose_command,
    build_offline_env,
    discover_unregistered_compose_files,
    main,
    run_validation,
    select_targets,
    validate_target,
)


class ComposeParseGateTests(unittest.TestCase):
    def test_offline_env_isolates_daemon_and_host_vars(self) -> None:
        target = ComposeTarget("demo", "test", ("compose.yml",), (("GRAFT_IMAGE_TAG", "v0"),))
        env = build_offline_env(target, Path("/tmp/isolated-docker-cfg"), base_path="/usr/bin")
        self.assertEqual(env["DOCKER_HOST"], DISABLED_DOCKER_HOST)
        self.assertEqual(env["DOCKER_CONFIG"], "/tmp/isolated-docker-cfg")
        self.assertEqual(env["GRAFT_IMAGE_TAG"], "v0")
        self.assertEqual(set(env), {"PATH", "DOCKER_HOST", "DOCKER_CONFIG", "GRAFT_IMAGE_TAG"})

    def test_command_uses_dev_null_env_and_no_env_resolution(self) -> None:
        root = Path("/tmp/repo")
        target = ComposeTarget("demo", "production", ("compose.yml", "compose.smoke.yml"), ())
        argv = build_compose_command(root, target, docker_bin="docker")
        self.assertEqual(argv[:4], ["docker", "compose", "--env-file", NULL_ENV_FILE])
        self.assertIn("--no-env-resolution", argv)
        self.assertIn("--quiet", argv)
        self.assertIn("--profile", argv)
        self.assertIn(str((root / "compose.yml").resolve()), argv)
        self.assertIn(str((root / "compose.smoke.yml").resolve()), argv)

    def test_discovery_flags_unregistered_compose_and_ignores_server_testdata(self) -> None:
        tracked = [
            "compose.yml",
            "compose.extra.yml",
            "deployments/new-env/docker-compose.dev.yaml",
            "server/modules/update/testdata/compose-runner/compose.yml",
            "docs/official-compose-migration.md",
        ]
        registry = (ComposeTarget("base", "production", ("compose.yml",), ()),)
        unregistered = discover_unregistered_compose_files(Path("."), targets=registry, files=tracked)
        self.assertEqual(unregistered, ["compose.extra.yml", "deployments/new-env/docker-compose.dev.yaml"])

    def test_discovery_includes_untracked_compose_files_in_git_repo(self) -> None:
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            subprocess.run(["git", "init", "-q", "-b", "main"], cwd=root, check=True)
            (root / "compose.yml").write_text("services: {}\n", encoding="utf-8")
            subprocess.run(["git", "add", "compose.yml"], cwd=root, check=True)
            (root / "compose.extra.yml").write_text("services: {}\n", encoding="utf-8")
            registry = (ComposeTarget("base", "production", ("compose.yml",), ()),)
            unregistered = discover_unregistered_compose_files(root, targets=registry)
        self.assertEqual(unregistered, ["compose.extra.yml"])

    def test_select_targets_rejects_unknown_name(self) -> None:
        with self.assertRaises(ValueError):
            select_targets(["does-not-exist"])

    def test_failed_target_sets_fail_verdict(self) -> None:
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            (root / "compose.yml").write_text("services: {}\n", encoding="utf-8")
            target = ComposeTarget("broken", "test", ("compose.yml",), ())
            with patch(
                "scripts.check_compose_parse.subprocess.run",
                return_value=subprocess.CompletedProcess([], 1, "", "invalid compose syntax"),
            ):
                code, report = run_validation(root, [target], skip_discovery=True)
        self.assertEqual(code, 1)
        self.assertEqual(report["verdict"], "fail")
        self.assertEqual(report["summary"]["failed"], 1)
        self.assertIn("invalid compose syntax", report["targets"][0]["error"])

    def test_list_targets_and_json_output_contract(self) -> None:
        stdout = io.StringIO()
        with contextlib.redirect_stdout(stdout):
            self.assertEqual(main(["--list-targets"]), 0)
        for target in TARGETS:
            self.assertIn(target.name, stdout.getvalue())

        canned = {
            "schema_version": 1,
            "mode": "compose-parse-only",
            "offline": True,
            "daemon_disabled": True,
            "env_file": NULL_ENV_FILE,
            "placeholder_digest": PLACEHOLDER_DIGEST,
            "targets": [],
            "unregistered_files": [],
            "summary": {"passed": 0, "failed": 0, "unregistered": 0, "total": 0},
            "verdict": "pass",
        }
        stdout = io.StringIO()
        with patch("scripts.check_compose_parse.shutil.which", return_value="/usr/bin/docker"), patch(
            "scripts.check_compose_parse.run_validation", return_value=(0, canned)
        ), contextlib.redirect_stdout(stdout):
            code = main(["--json", "--skip-discovery"])
        self.assertEqual(code, 0)
        parsed = json.loads(stdout.getvalue())
        self.assertEqual(parsed["verdict"], "pass")
        self.assertTrue(parsed["offline"])
        self.assertEqual(parsed["env_file"], NULL_ENV_FILE)

    @unittest.skipUnless(shutil.which("docker"), "docker CLI not available")
    def test_offline_parse_accepts_valid_and_rejects_malformed_compose(self) -> None:
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            (root / "compose.valid.yml").write_text(
                "services:\n"
                "  app:\n"
                "    image: ${APP_IMAGE:?APP_IMAGE is required}\n"
                "    env_file:\n"
                "      - .env\n",
                encoding="utf-8",
            )
            (root / "compose.bad.yml").write_text(
                "services:\n"
                "  app:\n"
                "    ports: [not-a-valid-port-spec: [1, 2]]\n",
                encoding="utf-8",
            )
            valid = ComposeTarget(
                "valid",
                "test",
                ("compose.valid.yml",),
                (("APP_IMAGE", f"ghcr.io/gewuyou/demo@{PLACEHOLDER_DIGEST}"),),
            )
            bad = ComposeTarget("bad", "test", ("compose.bad.yml",), ())

            valid_result = validate_target(root, valid, docker_bin=shutil.which("docker"))
            bad_result = validate_target(root, bad, docker_bin=shutil.which("docker"))

        self.assertEqual(valid_result["status"], "passed", msg=valid_result)
        self.assertEqual(bad_result["status"], "failed", msg=bad_result)


if __name__ == "__main__":
    unittest.main()
