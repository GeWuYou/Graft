#!/usr/bin/env python3
"""Unit tests for documentation index completeness, offline link/anchor checks, and external patrol."""
from __future__ import annotations

from pathlib import Path
import socket
import tempfile
import unittest
from unittest.mock import MagicMock, patch
from urllib import error as urlerror
from urllib import request as urlrequest

from scripts.check_docs_integrity import (
    _SafeRedirectHandler,
    _probe_single_url,
    _validate_public_url,
    collect_external_urls,
    extract_anchors,
    extract_links,
    run_external_patrol,
    should_skip_external_url,
    validate_index_completeness,
    validate_offline_links,
)


class DocsIntegrityTests(unittest.TestCase):
    def setUp(self) -> None:
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def write(self, rel: str, content: str) -> None:
        path = self.root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def test_complete_index_tree_passes_and_unindexed_or_moved_files_fail(self) -> None:
        self.write("docs/README.md", "# Docs\n\n- [Guide](guide.md)\n- [Dev](dev/README.md)\n")
        self.write("docs/guide.md", "# Guide\n")
        self.write("docs/dev/README.md", "# Dev\n\n- [Setup](setup.md)\n")
        self.write("docs/dev/setup.md", "# Setup\n")

        self.assertEqual(validate_index_completeness(self.root, trees=("docs",)), [])

        # Adding a new markdown file without updating its directory README must fail.
        self.write("docs/dev/new-doc.md", "# New\n")
        findings = validate_index_completeness(self.root, trees=("docs",))
        self.assertTrue(any(f.kind == "unindexed-file" and "new-doc.md" in f.message for f in findings), msg=findings)

        # Missing directory README in a newly added subdirectory must fail both parent & child.
        self.write("docs/ops/runbook.md", "# Runbook\n")
        findings = validate_index_completeness(self.root, trees=("docs",))
        self.assertTrue(any(f.kind == "missing-index" and "docs/ops/README.md" == f.path for f in findings), msg=findings)
        self.assertTrue(any(f.kind == "unindexed-subdir" and "ops/" in f.message for f in findings), msg=findings)

    def test_fenced_and_inline_code_links_are_ignored(self) -> None:
        content = (
            "# Docs\n\n"
            "Inline example `[fake](missing.md)` should be ignored.\n\n"
            "```markdown\n"
            "[also-fake](does-not-exist.md)\n"
            "# Not A Real Heading\n"
            "```\n\n"
            "~~~\n"
            "[tilde-fake](nope.md)\n"
            "~~~\n\n"
            "- [Real](real.md)\n"
        )
        self.write("docs/README.md", content)
        self.write("docs/real.md", "# Real\n")
        self.write("docs/unindexed.md", "# Unindexed\n")

        # Code-block link cannot falsely satisfy index or trigger broken link error.
        links = extract_links(content)
        self.assertEqual(links, [(14, "real.md")])
        self.assertNotIn("not-a-real-heading", extract_anchors(content))
        link_findings, _ = validate_offline_links(self.root, trees=("docs",), extra_docs=())
        self.assertEqual(link_findings, [])
        index_findings = validate_index_completeness(self.root, trees=("docs",))
        self.assertTrue(any(f.kind == "unindexed-file" and "unindexed.md" in f.message for f in index_findings))

    def test_offline_links_and_anchors_cover_valid_broken_cjk_spaces_and_symlink_escapes(self) -> None:
        self.write(
            "docs/README.md",
            "# Docs\n\n"
            "- [Audit](<Queue Audit.md#中文标题>)\n"
            "- [Dup](<Queue Audit.md#section-1>)\n"
            "- [Explicit](<Queue Audit.md#custom-id>)\n"
            "- [External](https://example.invalid/unreachable-offline)\n",
        )
        self.write(
            "docs/Queue Audit.md",
            "# Queue Audit\n\n"
            "## 中文标题\n\n"
            "## Section\n\n"
            "## Section\n\n"
            '<a id="custom-id"></a>\n',
        )
        self.assertEqual(validate_index_completeness(self.root, trees=("docs",)), [])
        findings, checked = validate_offline_links(self.root, trees=("docs",), extra_docs=())
        self.assertEqual(findings, [])
        self.assertEqual(checked, 2)

        # Broken target and broken anchor must fail offline.
        self.write(
            "docs/Queue Audit.md",
            "# Queue Audit\n\n"
            "[Missing](missing.md)\n"
            "[BadAnchor](README.md#nonexistent)\n"
            "[Escape](../../etc/passwd)\n",
        )
        findings, _ = validate_offline_links(self.root, trees=("docs",), extra_docs=())
        kinds = {item.kind for item in findings}
        self.assertEqual(kinds, {"broken-link", "broken-anchor", "link-escape"})

    def test_underscore_headings_and_nested_linked_images(self) -> None:
        self.write(
            "docs/README.md",
            "# Docs\n\n"
            "- [Fields](fields.md#target_type)\n"
            "- [CodeField](fields.md#foo_bar)\n"
            "- [Formatted](fields.md#italic-and-bold)\n"
            "[![Preview](missing.png)](fields.md)\n",
        )
        self.write(
            "docs/fields.md",
            "# Fields\n\n"
            "### target_type\n\n"
            "### `foo_bar`\n\n"
            "### [`linked_code`](README.md)\n\n"
            "### `[label](target)`\n\n"
            "### _italic_ and **bold**\n",
        )
        anchors = extract_anchors((self.root / "docs/fields.md").read_text(encoding="utf-8"))
        self.assertIn("target_type", anchors)
        self.assertIn("foo_bar", anchors)
        self.assertIn("linked_code", anchors)
        self.assertIn("labeltarget", anchors)
        self.assertIn("italic-and-bold", anchors)
        self.assertNotIn("targettype", anchors)
        self.assertNotIn("linked_codereadmemd", anchors)
        self.assertNotIn("label", anchors)

        findings, _ = validate_offline_links(self.root, trees=("docs",), extra_docs=())
        self.assertEqual(len(findings), 1, msg=findings)
        self.assertEqual(findings[0].kind, "broken-link")
        self.assertIn("missing.png", findings[0].message)

    def test_symlink_escape_is_rejected(self) -> None:
        with tempfile.TemporaryDirectory() as outside_dir:
            outside = Path(outside_dir)
            (outside / "secret.md").write_text("# Outside\n", encoding="utf-8")
            self.write("docs/README.md", "# Docs\n\n- [Esc](escape.md)\n")
            (self.root / "docs/escape.md").symlink_to(outside / "secret.md")
            findings, _ = validate_offline_links(self.root, trees=("docs",), extra_docs=())
            self.assertTrue(any(f.kind == "link-escape" for f in findings), msg=findings)

    def test_external_patrol_skips_local_and_reports_broken_urls(self) -> None:
        self.assertTrue(should_skip_external_url("http://localhost:3000"))
        self.assertTrue(should_skip_external_url("http://127.0.0.1:8080/healthz"))
        self.assertTrue(should_skip_external_url("https://example.com/demo"))
        self.assertTrue(should_skip_external_url("https://host.example/path"))
        self.assertTrue(should_skip_external_url("https://docs.example.org/${VERSION}"))
        self.assertFalse(should_skip_external_url("https://github.com/GeWuYou/Graft"))

        self.write(
            "docs/README.md",
            "# Docs\n\n"
            "[OK](https://github.com/GeWuYou/Graft)\n"
            "[Broken](https://github.com/GeWuYou/Graft/404-test)\n"
            "[Local](http://127.0.0.1:3000)\n",
        )
        collected = collect_external_urls(self.root, trees=("docs",), extra_docs=())
        self.assertEqual(
            sorted(collected),
            ["https://github.com/GeWuYou/Graft", "https://github.com/GeWuYou/Graft/404-test"],
        )

        def fake_probe(url: str, _timeout: float) -> dict:
            if url.endswith("404-test"):
                return {"url": url, "status": 404, "ok": False, "error": "Not Found"}
            return {"url": url, "status": 200, "ok": True, "error": None}

        code, report = run_external_patrol(self.root, trees=("docs",), extra_docs=(), probe_fn=fake_probe)
        self.assertEqual(code, 1)
        self.assertEqual(report["summary"], {"checked": 2, "ok": 1, "broken": 1})
        self.assertEqual(report["broken"][0]["url"], "https://github.com/GeWuYou/Graft/404-test")

    def test_probe_single_url_falls_back_from_head_405_to_get(self) -> None:
        methods: list[str] = []

        class FakeOpener:
            def open(self, req, timeout=15.0):
                methods.append(req.get_method())
                if req.get_method() == "HEAD":
                    raise urlerror.HTTPError(req.full_url, 405, "Method Not Allowed", {}, None)
                resp = MagicMock()
                resp.status = 200
                resp.__enter__.return_value = resp
                resp.__exit__.return_value = False
                return resp

        public_addr = [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("93.184.216.34", 443))]
        with patch("scripts.check_docs_integrity.socket.getaddrinfo", return_value=public_addr), patch(
            "scripts.check_docs_integrity.urlrequest.build_opener", return_value=FakeOpener()
        ):
            result = _probe_single_url("https://github.com/GeWuYou/Graft", timeout=5.0, retries=0)
        self.assertTrue(result["ok"])
        self.assertEqual(result["status"], 200)
        self.assertEqual(methods, ["HEAD", "GET"])

    def test_external_patrol_blocks_private_dns_and_private_redirects(self) -> None:
        private_addr = [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("10.0.0.5", 443))]
        with patch("scripts.check_docs_integrity.socket.getaddrinfo", return_value=private_addr):
            with self.assertRaisesRegex(ValueError, "blocked non-public resolved address"):
                _validate_public_url("https://internal.public-looking.org/docs")
            result = _probe_single_url("https://internal.public-looking.org/docs", timeout=5.0, retries=0)
        self.assertFalse(result["ok"])
        self.assertIn("blocked non-public", result["error"])

        handler = _SafeRedirectHandler()
        req = urlrequest.Request("https://github.com/GeWuYou/Graft", method="HEAD")
        with self.assertRaisesRegex(ValueError, "blocked non-public"):
            handler.redirect_request(req, None, 302, "Found", {}, "http://127.0.0.1:8080/internal")
        with patch(
            "scripts.check_docs_integrity.socket.getaddrinfo",
            return_value=[(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("169.254.169.254", 80))],
        ):
            with self.assertRaisesRegex(ValueError, "blocked non-public resolved address"):
                handler.redirect_request(req, None, 302, "Found", {}, "http://metadata.redirect.org/latest")


if __name__ == "__main__":
    unittest.main()
