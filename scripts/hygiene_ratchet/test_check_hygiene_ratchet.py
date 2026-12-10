#!/usr/bin/env python3
"""Unit tests for file-size, duplicate-code, dead-code, and monotonic ratchet checks."""
from __future__ import annotations

import json
from pathlib import Path
import tempfile
import unittest

from scripts.hygiene_ratchet.check_hygiene_ratchet import (
    build_initial_baseline,
    compare_against_baseline,
    compare_baseline_monotonicity,
    parse_golangci_unused_json,
    parse_ignore_markers,
    scan_static_metrics,
    tighten_baseline,
)


def make_code_lines(prefix: str, count: int) -> str:
    return "\n".join(f"const {prefix}_{i} = computeValue({i}, \"{prefix}\");" for i in range(count)) + "\n"


class HygieneRatchetTests(unittest.TestCase):
    def setUp(self) -> None:
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def write(self, rel: str, content: str) -> None:
        path = self.root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def test_file_size_budget_and_grandfathered_ceiling(self) -> None:
        self.write("server/modules/demo/small.go", "package demo\n" + make_code_lines("a", 5))
        self.write("server/modules/demo/large.go", "package demo\n" + make_code_lines("b", 12))
        self.write("server/modules/demo/large_test.go", "package demo\n" + make_code_lines("t", 30))
        self.write("server/modules/demo/zz_generated.go", "package demo\n" + make_code_lines("g", 30))

        files = [
            "server/modules/demo/small.go",
            "server/modules/demo/large.go",
            "server/modules/demo/large_test.go",
            "server/modules/demo/zz_generated.go",
        ]
        metrics = scan_static_metrics(self.root, files, default_max_lines=10, duplicate_min_lines=25)
        self.assertEqual(metrics["file_size_over_budget"], {"server/modules/demo/large.go": 13})

        baseline = build_initial_baseline(metrics, {})
        baseline["file_size"]["default_max_lines"] = 10
        self.assertEqual(compare_against_baseline(baseline, static_metrics=metrics), [])

        # Growing grandfathered file by 1 line must fail.
        self.write("server/modules/demo/large.go", "package demo\n" + make_code_lines("b", 13))
        grown = scan_static_metrics(self.root, files, default_max_lines=10, duplicate_min_lines=25)
        failures = compare_against_baseline(baseline, static_metrics=grown)
        self.assertTrue(any("grew to 14 lines" in item for item in failures), msg=failures)

        # New ungrandfathered file over budget must fail.
        self.write("web/src/modules/demo/new.ts", make_code_lines("n", 15))
        with_new = scan_static_metrics(self.root, files + ["web/src/modules/demo/new.ts"], default_max_lines=10, duplicate_min_lines=25)
        failures = compare_against_baseline(baseline, static_metrics=with_new)
        self.assertTrue(any("web/src/modules/demo/new.ts" in item and "not grandfathered" in item for item in failures))

    def test_duplicate_code_detection_and_ignore_markers(self) -> None:
        shared_block = make_code_lines("dup", 8)
        self.write("web/src/modules/a/first.ts", shared_block)
        self.write("web/src/modules/b/second.ts", shared_block)
        files = ["web/src/modules/a/first.ts", "web/src/modules/b/second.ts"]

        metrics = scan_static_metrics(self.root, files, default_max_lines=500, duplicate_min_lines=6)
        self.assertEqual(metrics["duplicate_total_lines"], 16)
        self.assertEqual(metrics["duplicate_lines"], {"web/src/modules/a/first.ts": 8, "web/src/modules/b/second.ts": 8})

        empty_baseline = {
            "schema_version": 1,
            "file_size": {"default_max_lines": 500, "files": {}},
            "duplicate_code": {"min_lines": 6, "total_lines": 0, "files": {}},
            "dead_code": {"web_knip_issues": 0, "server_unused": {"total": 0, "files": {}}},
        }
        failures = compare_against_baseline(empty_baseline, static_metrics=metrics)
        self.assertGreaterEqual(len(failures), 2)

        # Valid semantic ignore marker exempts the annotated file.
        self.write(
            "web/src/modules/b/second.ts",
            "// graft-hygiene:ignore-duplicate reason=intentional protocol fixture mirror\n" + shared_block,
        )
        exempt_metrics = scan_static_metrics(self.root, files, default_max_lines=500, duplicate_min_lines=6)
        self.assertEqual(exempt_metrics["duplicate_total_lines"], 0)
        self.assertEqual(len(exempt_metrics["ignored_markers"]), 1)
        self.assertEqual(compare_against_baseline(empty_baseline, static_metrics=exempt_metrics), [])

    def test_quoted_comment_characters_and_globs_do_not_hide_code(self) -> None:
        shared_go = (
            'package demo\n'
            'const globPattern = "locales/*.yaml"\n'
            'const urlValue = "https://example.com//path/*not-a-comment*/"\n'
            + "".join(f'var item{i} = compute({i}, "/*literal*/")\n' for i in range(6))
        )
        self.write("server/modules/a/one.go", shared_go)
        self.write("server/modules/b/two.go", shared_go)
        files = ["server/modules/a/one.go", "server/modules/b/two.go"]
        metrics = scan_static_metrics(self.root, files, default_max_lines=500, duplicate_min_lines=6)
        self.assertEqual(metrics["duplicate_lines"], {"server/modules/a/one.go": 9, "server/modules/b/two.go": 9})

    def test_js_regex_backtick_does_not_treat_following_comments_as_code(self) -> None:
        repeated_comments = "".join(f"// shared license or explanation line {i}\n" for i in range(10))
        self.write("web/src/modules/a/one.ts", "const a = input.replace(/`/g, '');\n" + repeated_comments)
        self.write("web/src/modules/b/two.ts", "const b = input.replace(/`/g, '-');\n" + repeated_comments)
        files = ["web/src/modules/a/one.ts", "web/src/modules/b/two.ts"]
        metrics = scan_static_metrics(self.root, files, default_max_lines=500, duplicate_min_lines=5)
        self.assertEqual(metrics["duplicate_lines"], {})
        self.assertEqual(metrics["duplicate_total_lines"], 0)

    def test_splitting_duplicate_block_reduces_count_and_passes_baseline(self) -> None:
        block = [f"const line_{i} = computeValue({i});" for i in range(15)]
        self.write("web/src/modules/a/first.ts", "\n".join(block) + "\n")
        self.write("web/src/modules/b/second.ts", "\n".join(block) + "\n")
        files = ["web/src/modules/a/first.ts", "web/src/modules/b/second.ts"]

        before = scan_static_metrics(self.root, files, default_max_lines=500, duplicate_min_lines=5)
        self.assertEqual(before["duplicate_lines"], {"web/src/modules/a/first.ts": 15, "web/src/modules/b/second.ts": 15})
        baseline = build_initial_baseline(before, {})
        baseline["duplicate_code"]["min_lines"] = 5

        # Edit middle line (index 7), leaving two 7-line clones: duplicated lines must shrink, never grow.
        edited = list(block)
        edited[7] = "const uniqueMiddle = computeReplacement(7);"
        self.write("web/src/modules/b/second.ts", "\n".join(edited) + "\n")
        after = scan_static_metrics(self.root, files, default_max_lines=500, duplicate_min_lines=5)
        self.assertEqual(after["duplicate_lines"], {"web/src/modules/a/first.ts": 14, "web/src/modules/b/second.ts": 14})
        self.assertEqual(after["duplicate_total_lines"], 28)
        self.assertEqual(compare_against_baseline(baseline, static_metrics=after), [])

    def test_ignore_marker_semantics_validation(self) -> None:
        valid, errors = parse_ignore_markers(
            "web/src/App.vue",
            "<!-- graft-hygiene:ignore-file-size reason=legacy workbench split pending -->\n<template />\n",
        )
        self.assertEqual(errors, [])
        self.assertEqual(valid[0]["directive"], "ignore-file-size")
        self.assertEqual(valid[0]["reason"], "legacy workbench split pending")

        _, missing_reason = parse_ignore_markers("server/a.go", "// graft-hygiene:ignore-file-size\npackage a\n")
        self.assertTrue(any("requires a non-empty 'reason=" in msg for msg in missing_reason))

        _, empty_reason = parse_ignore_markers("server/a.go", "// graft-hygiene:ignore-duplicate reason=   \npackage a\n")
        self.assertTrue(any("requires a non-empty 'reason=" in msg for msg in empty_reason))

        _, unknown_rule = parse_ignore_markers("server/a.go", "// graft-hygiene:ignore-everything reason=nope\npackage a\n")
        self.assertTrue(any("unknown hygiene ignore directive" in msg for msg in unknown_rule))

        late_lines = "\n" * 16 + "// graft-hygiene:ignore-file-size reason=too late\n"
        _, late_err = parse_ignore_markers("server/a.go", late_lines)
        self.assertTrue(any("first 15 lines" in msg for msg in late_err))

    def test_server_deadcode_parsing_and_ignore_marker(self) -> None:
        self.write(
            "server/modules/demo/a.go",
            "package demo\n"
            "// graft-hygiene:ignore-dead-code reason=retained for upcoming migration hook\n"
            "func keptUnused() {}\n"
            "func realUnused() {}\n",
        )
        payload = json.dumps({
            "Issues": [
                {"FromLinter": "errcheck", "Pos": {"Filename": "modules/demo/a.go", "Line": 1}},
                {"FromLinter": "unused", "Pos": {"Filename": "modules/demo/a.go", "Line": 3}},
                {"FromLinter": "unused", "Pos": {"Filename": "modules/demo/a.go", "Line": 4}},
            ]
        }) + "\n2 issues:\n* unused: 2\n"
        counts, markers, errors = parse_golangci_unused_json(payload, self.root)
        self.assertEqual(errors, [])
        self.assertEqual(counts, {"server/modules/demo/a.go": 1})
        self.assertEqual(len(markers), 1)

        baseline = {
            "schema_version": 1,
            "file_size": {"default_max_lines": 500, "files": {}},
            "duplicate_code": {"min_lines": 25, "total_lines": 0, "files": {}},
            "dead_code": {"web_knip_issues": 0, "server_unused": {"total": 1, "files": {"server/modules/demo/a.go": 1}}},
        }
        self.assertEqual(compare_against_baseline(baseline, server_unused=counts), [])
        failures = compare_against_baseline(baseline, server_unused={"server/modules/demo/a.go": 2})
        self.assertTrue(any("grew to 2 unused" in item for item in failures))

    def test_monotonicity_allows_tightening_and_rejects_relaxation(self) -> None:
        base = {
            "schema_version": 1,
            "file_size": {"default_max_lines": 500, "files": {"server/a.go": 650, "server/b.go": 600}},
            "duplicate_code": {"min_lines": 25, "total_lines": 60, "files": {"web/src/a.ts": 30, "web/src/b.ts": 30}},
            "dead_code": {"web_knip_issues": 0, "server_unused": {"total": 10, "files": {"server/a.go": 10}}},
        }
        tightened = {
            "schema_version": 1,
            "file_size": {"default_max_lines": 500, "files": {"server/a.go": 620}},
            "duplicate_code": {"min_lines": 20, "total_lines": 30, "files": {"web/src/a.ts": 30}},
            "dead_code": {"web_knip_issues": 0, "server_unused": {"total": 6, "files": {"server/a.go": 6}}},
        }
        self.assertEqual(compare_baseline_monotonicity(base, tightened), [])

        relaxed = json.loads(json.dumps(base))
        relaxed["file_size"]["files"]["server/a.go"] = 651
        relaxed["file_size"]["files"]["server/c.go"] = 510
        relaxed["duplicate_code"]["min_lines"] = 30
        relaxed["duplicate_code"]["total_lines"] = 61
        relaxed["dead_code"]["web_knip_issues"] = 1
        failures = compare_baseline_monotonicity(base, relaxed)
        self.assertEqual(len(failures), 5, msg=failures)

    def test_tighten_helper_only_lowers_and_removes_entries(self) -> None:
        baseline = {
            "schema_version": 1,
            "file_size": {"default_max_lines": 500, "files": {"server/a.go": 650, "server/b.go": 600}},
            "duplicate_code": {"min_lines": 25, "total_lines": 40, "files": {"web/src/a.ts": 40}},
            "dead_code": {"web_knip_issues": 0, "server_unused": {"total": 5, "files": {"server/a.go": 5}}},
        }
        tightened = tighten_baseline(
            baseline,
            static_metrics={
                "file_size_over_budget": {"server/a.go": 610, "server/new.go": 700},
                "duplicate_lines": {"web/src/a.ts": 25, "web/src/new.ts": 30},
                "duplicate_total_lines": 55,
                "ignored_markers": [],
                "marker_errors": [],
            },
            server_unused={"server/a.go": 2, "server/new.go": 3},
        )
        self.assertEqual(tightened["file_size"]["files"], {"server/a.go": 610})
        self.assertEqual(tightened["duplicate_code"]["files"], {"web/src/a.ts": 25})
        self.assertEqual(tightened["duplicate_code"]["total_lines"], 25)
        self.assertEqual(tightened["dead_code"]["server_unused"], {"total": 2, "files": {"server/a.go": 2}})
        self.assertEqual(compare_baseline_monotonicity(baseline, tightened), [])


if __name__ == "__main__":
    unittest.main()
