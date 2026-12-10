#!/usr/bin/env python3
"""Documentation index completeness, offline link/anchor gate, and external link patrol.

Offline mode (blocking PR merge gate):
  - Enforces that every directory containing Markdown under governed doc trees
    (`docs/`, `engineering/`) has a `README.md` index linking every direct sibling
    `.md` file and every child subdirectory containing Markdown.
  - Validates all local links, image targets, and `#anchor` fragments offline
    across `docs/`, `engineering/`, `README.md`, and `README.zh-CN.md`.

External mode (independent scheduled patrol, never blocks PR merges):
  - Checks unique `http://` / `https://` links with bounded concurrency and
    HEAD-with-GET fallback, skipping loopback, RFC 2606 example/test hosts,
    private IPs, and template placeholders.
"""
from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass
import ipaddress
import json
from pathlib import Path, PurePosixPath
import re
import socket
import subprocess
import sys
import time
from typing import Any
from urllib import error as urlerror
from urllib import request as urlrequest
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
SCHEMA_VERSION = 1
DEFAULT_INDEX_TREES = ("docs", "engineering")
DEFAULT_EXTRA_DOCS = ("README.md", "README.zh-CN.md")
EXTERNAL_SCHEMES = frozenset({"http", "https"})
SKIPPED_OFFLINE_SCHEMES = frozenset({"http", "https", "mailto", "tel", "data", "javascript"})
SKIPPED_EXTERNAL_HOSTS = frozenset({
    "localhost",
    "127.0.0.1",
    "0.0.0.0",
    "::1",
    "example.com",
    "example.org",
    "example.net",
})
SKIPPED_EXTERNAL_SUFFIXES = (".example", ".test", ".invalid", ".localhost", ".local")
GET_FALLBACK_STATUSES = frozenset({400, 403, 405, 501})
USER_AGENT = "GraftDocsLinkPatrol/1.0 (+https://github.com/GeWuYou/Graft)"

FENCE_START_RE = re.compile(r"^[ ]{0,3}(`{3,}|~{3,})")
INLINE_CODE_RE = re.compile(r"(`+)(?!`)(.+?)(?<!`)\1(?!`)")
HTML_LINK_RE = re.compile(r"""<(?:a\b[^>]*?\bhref|img\b[^>]*?\bsrc)\s*=\s*(?:"([^"]+)"|'([^']+)')""", re.IGNORECASE)
HTML_ID_RE = re.compile(r"""<[A-Za-z][^>]*?\b(?:id|name)\s*=\s*(?:"([^"]+)"|'([^']+)')""", re.IGNORECASE)
REF_DEF_RE = re.compile(r"^[ ]{0,3}\[[^\]]+\]:[ \t]*(?P<dest><[^>\n]+>|[^\s]+)")
HEADING_RE = re.compile(r"^[ ]{0,3}(#{1,6})[ \t]+(.+?)[ \t]*#*[ \t]*$")


@dataclass(frozen=True)
class Finding:
    path: str
    kind: str
    message: str
    line: int | None = None

    def to_dict(self) -> dict[str, Any]:
        payload: dict[str, Any] = {"path": self.path, "kind": self.kind, "message": self.message}
        if self.line is not None:
            payload["line"] = self.line
        return payload

    def format(self) -> str:
        loc = f"{self.path}:{self.line}" if self.line is not None else self.path
        return f"[{self.kind}] {loc}: {self.message}"


def strip_fenced_code_blocks(text: str) -> str:
    """Replace lines inside Markdown code fences with empty lines to preserve line numbers."""
    out: list[str] = []
    fence_char: str | None = None
    fence_len = 0
    for line in text.splitlines():
        if fence_char is None:
            match = FENCE_START_RE.match(line)
            if match:
                marker = match.group(1)
                fence_char = marker[0]
                fence_len = len(marker)
                out.append("")
                continue
            out.append(line)
        else:
            stripped = line.lstrip(" ")
            if len(line) - len(stripped) <= 3 and stripped.startswith(fence_char * fence_len):
                rest = stripped.lstrip(fence_char).strip()
                if not rest:
                    fence_char = None
                    fence_len = 0
            out.append("")
    return "\n".join(out)


def strip_inline_code(line: str) -> str:
    return INLINE_CODE_RE.sub(lambda m: " " * len(m.group(0)), line)


def _split_markdown_destination(raw: str) -> str:
    """Extract the URL/path portion from a Markdown link destination, stripping `<...>` and optional title."""
    dest = raw.strip()
    if not dest:
        return ""
    if dest.startswith("<"):
        end = dest.find(">")
        if end != -1:
            return dest[1:end].strip()
    # Strip optional title separated by whitespace (`url "title"`, `url 'title'`, `url (title)`).
    parts = re.split(r"\s+", dest, maxsplit=1)
    return parts[0].strip()


def _extract_inline_markdown_links(line: str, line_no: int) -> list[tuple[int, str]]:
    """Extract inline Markdown link/image destinations, including nested images inside link labels."""
    found: list[tuple[int, str]] = []
    i = 0
    n = len(line)
    while i < n:
        if line[i] == "\\" and i + 1 < n:
            i += 2
            continue
        if line[i] != "[":
            i += 1
            continue
        depth = 1
        j = i + 1
        while j < n and depth > 0:
            if line[j] == "\\" and j + 1 < n:
                j += 2
                continue
            if line[j] == "[":
                depth += 1
            elif line[j] == "]":
                depth -= 1
            j += 1
        if depth != 0 or j >= n or line[j] != "(":
            i += 1
            continue

        label_inner = line[i + 1 : j - 1]
        if "[" in label_inner and "](" in label_inner:
            found.extend(_extract_inline_markdown_links(label_inner, line_no))

        k = j + 1
        while k < n and line[k] in " \t":
            k += 1
        if k < n and line[k] == "<":
            end_angle = line.find(">", k + 1)
            if end_angle == -1:
                i = j + 1
                continue
            close_paren = line.find(")", end_angle + 1)
            if close_paren == -1:
                i = j + 1
                continue
            dest = line[k + 1 : end_angle].strip()
            if dest:
                found.append((line_no, dest))
            i = close_paren + 1
            continue

        paren_depth = 1
        k = j + 1
        while k < n and paren_depth > 0:
            if line[k] == "\\" and k + 1 < n:
                k += 2
                continue
            if line[k] == "(":
                paren_depth += 1
            elif line[k] == ")":
                paren_depth -= 1
            k += 1
        if paren_depth == 0:
            inner = line[j + 1 : k - 1]
            dest = _split_markdown_destination(inner)
            if dest:
                found.append((line_no, dest))
            i = k
        else:
            i = j + 1
    return found


def extract_links(text: str) -> list[tuple[int, str]]:
    """Extract `(line_no, raw_target)` from Markdown links, images, reference defs, and HTML href/src."""
    cleaned = strip_fenced_code_blocks(text)
    results: list[tuple[int, str]] = []

    for line_no, raw_line in enumerate(cleaned.splitlines(), start=1):
        line = strip_inline_code(raw_line)

        ref_match = REF_DEF_RE.match(line)
        if ref_match:
            dest = _split_markdown_destination(ref_match.group("dest"))
            if dest:
                results.append((line_no, dest))

        for html_match in HTML_LINK_RE.finditer(line):
            dest = (html_match.group(1) or html_match.group(2) or "").strip()
            if dest:
                results.append((line_no, dest))

        results.extend(_extract_inline_markdown_links(line, line_no))

    return results


def _clean_heading_text(raw: str) -> str:
    """Strip Markdown formatting from a heading while preserving literal underscores and code-span contents."""
    sentinel = "\x00"
    while sentinel in raw:
        sentinel += "\x00"

    code_spans: list[str] = []

    def _stash_code(match: re.Match[str]) -> str:
        idx = len(code_spans)
        code_spans.append(match.group(1))
        return f"{sentinel}CODE{idx}{sentinel}"

    # Protect code spans with placeholders before stripping outer links/formatting so both
    # ``[`linked_code`](api.md)`` -> ``linked_code`` and `` `[label](target)` `` -> ``[label](target)`` work.
    text = re.sub(r"`([^`]+)`", _stash_code, raw)
    text = re.sub(r"!\[([^\]]*)\]\([^)]+\)", r"\1", text)
    text = re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", text)
    text = re.sub(r"<[^>]+>", "", text)
    text = re.sub(r"\*\*(.+?)\*\*", r"\1", text)
    text = re.sub(r"(?<!\w)__(.+?)__(?!\w)", r"\1", text)
    text = re.sub(r"\*(.+?)\*", r"\1", text)
    text = re.sub(r"(?<!\w)_(.+?)_(?!\w)", r"\1", text)
    text = re.sub(r"~~(.+?)~~", r"\1", text)

    token_re = re.compile(rf"{re.escape(sentinel)}CODE(\d+){re.escape(sentinel)}")
    return token_re.sub(lambda m: code_spans[int(m.group(1))], text).strip()


def extract_anchors(text: str) -> set[str]:
    """Extract GitHub-compatible heading slugs and explicit HTML `id`/`name` anchors."""
    cleaned = strip_fenced_code_blocks(text)
    anchors: set[str] = set()
    for match in HTML_ID_RE.finditer(cleaned):
        anchor_id = (match.group(1) or match.group(2) or "").strip()
        if anchor_id:
            anchors.add(anchor_id)
            anchors.add(anchor_id.lower())

    counts: dict[str, int] = {}
    for line in cleaned.splitlines():
        heading_match = HEADING_RE.match(line)
        if not heading_match:
            continue
        heading = _clean_heading_text(heading_match.group(2)).lower()
        slug = re.sub(r"[^\w\s-]", "", heading).replace(" ", "-")
        if not slug:
            continue
        count = counts.get(slug, 0)
        counts[slug] = count + 1
        anchors.add(f"{slug}-{count}" if count else slug)
    return anchors


def discover_markdown_files(root: Path, trees: tuple[str, ...]) -> list[str]:
    """List tracked and non-ignored untracked `.md` files under `trees` (falls back to filesystem walk)."""
    if (root / ".git").exists():
        tracked = subprocess.run(
            ["git", "-c", "core.quotePath=false", "ls-files", "--", *trees],
            cwd=root,
            check=False,
            capture_output=True,
            text=True,
        )
        untracked = subprocess.run(
            ["git", "-c", "core.quotePath=false", "ls-files", "--others", "--exclude-standard", "--", *trees],
            cwd=root,
            check=False,
            capture_output=True,
            text=True,
        )
        if tracked.returncode == 0 and untracked.returncode == 0:
            files = {
                line for line in tracked.stdout.splitlines() + untracked.stdout.splitlines()
                if line.endswith(".md") and (root / line).is_file()
            }
            return sorted(files)

    found: set[str] = set()
    for tree in trees:
        base = root / tree
        if not base.is_dir():
            continue
        for md in base.rglob("*.md"):
            if md.is_file():
                found.add(md.relative_to(root).as_posix())
    return sorted(found)


def _resolve_local_target(root: Path, source_file: Path, raw_target: str) -> tuple[Path | None, str, str | None]:
    """Resolve a local link target; return `(resolved_path, fragment, skip_reason)`."""
    split = urlsplit(raw_target)
    if raw_target.startswith("//") or split.scheme.lower() in SKIPPED_OFFLINE_SCHEMES:
        return None, "", "external"
    if split.scheme:
        return None, "", "external"

    rel_path = unquote(split.path)
    fragment = unquote(split.fragment)
    if not rel_path:
        target = source_file
    elif rel_path.startswith("/"):
        target = root / rel_path.lstrip("/")
    else:
        target = source_file.parent / rel_path
    return target.resolve(), fragment, None


def validate_index_completeness(
    root: Path,
    trees: tuple[str, ...] = DEFAULT_INDEX_TREES,
) -> list[Finding]:
    """Verify every Markdown-bearing directory under `trees` has a `README.md` covering siblings and child dirs."""
    findings: list[Finding] = []
    root_resolved = root.resolve()
    md_files = discover_markdown_files(root, trees)

    dirs_with_md: set[PurePosixPath] = set()
    direct_files_by_dir: dict[PurePosixPath, set[str]] = {}
    child_dirs_by_dir: dict[PurePosixPath, set[str]] = {}

    for rel in md_files:
        pure = PurePosixPath(rel)
        parent = pure.parent
        tree_root = PurePosixPath(pure.parts[0])
        direct_files_by_dir.setdefault(parent, set()).add(pure.name)

        cur = parent
        while True:
            dirs_with_md.add(cur)
            if cur == tree_root:
                break
            child_dirs_by_dir.setdefault(cur.parent, set()).add(cur.name)
            cur = cur.parent

    for directory in sorted(dirs_with_md):
        dir_path = root / directory.as_posix()
        readme = dir_path / "README.md"
        if not readme.is_file():
            findings.append(
                Finding(
                    path=f"{directory.as_posix()}/README.md",
                    kind="missing-index",
                    message=f"directory '{directory.as_posix()}/' contains Markdown files but has no README.md index",
                )
            )
            continue

        text = readme.read_text(encoding="utf-8")
        linked_targets: set[Path] = set()
        for _, raw_target in extract_links(text):
            resolved, _, skip = _resolve_local_target(root, readme, raw_target)
            if skip or resolved is None:
                continue
            if resolved.is_relative_to(root_resolved):
                linked_targets.add(resolved)

        for filename in sorted(direct_files_by_dir.get(directory, set())):
            if filename == "README.md":
                continue
            expected = (dir_path / filename).resolve()
            if expected not in linked_targets:
                findings.append(
                    Finding(
                        path=f"{directory.as_posix()}/README.md",
                        kind="unindexed-file",
                        message=f"missing index link to '{filename}'",
                    )
                )

        for subdir in sorted(child_dirs_by_dir.get(directory, set())):
            subdir_resolved = (dir_path / subdir).resolve()
            subdir_readme = (dir_path / subdir / "README.md").resolve()
            if subdir_resolved not in linked_targets and subdir_readme not in linked_targets:
                findings.append(
                    Finding(
                        path=f"{directory.as_posix()}/README.md",
                        kind="unindexed-subdir",
                        message=f"missing index link to subdirectory '{subdir}/' or '{subdir}/README.md'",
                    )
                )

    return findings


def validate_offline_links(
    root: Path,
    trees: tuple[str, ...] = DEFAULT_INDEX_TREES,
    extra_docs: tuple[str, ...] = DEFAULT_EXTRA_DOCS,
) -> tuple[list[Finding], int]:
    """Validate all local links and `#anchor` fragments offline across governed Markdown files."""
    findings: list[Finding] = []
    root_resolved = root.resolve()
    anchor_cache: dict[Path, set[str]] = {}

    files = list(discover_markdown_files(root, trees))
    for extra in extra_docs:
        if (root / extra).is_file() and extra not in files:
            files.append(extra)
    files.sort()

    for rel in files:
        source_file = root / rel
        text = source_file.read_text(encoding="utf-8")
        for line_no, raw_target in extract_links(text):
            resolved, fragment, skip = _resolve_local_target(root, source_file, raw_target)
            if skip or resolved is None:
                continue
            if not resolved.is_relative_to(root_resolved):
                findings.append(
                    Finding(
                        path=rel,
                        kind="link-escape",
                        line=line_no,
                        message=f"local reference escapes repository root: {raw_target!r}",
                    )
                )
                continue
            if not resolved.exists():
                findings.append(
                    Finding(
                        path=rel,
                        kind="broken-link",
                        line=line_no,
                        message=f"local reference target does not exist: {raw_target!r}",
                    )
                )
                continue
            if not fragment:
                continue
            anchor_target = resolved / "README.md" if resolved.is_dir() else resolved
            if anchor_target.is_file() and anchor_target.suffix.lower() == ".md":
                if anchor_target not in anchor_cache:
                    anchor_cache[anchor_target] = extract_anchors(anchor_target.read_text(encoding="utf-8"))
                anchors = anchor_cache[anchor_target]
                if fragment not in anchors and fragment.lower() not in anchors:
                    findings.append(
                        Finding(
                            path=rel,
                            kind="broken-anchor",
                            line=line_no,
                            message=f"local reference anchor '#{fragment}' not found in {raw_target!r}",
                        )
                    )

    return findings, len(files)


def should_skip_external_url(url: str) -> bool:
    """Return True for loopback, RFC 2606 example/test, private IP, or template URLs."""
    if any(token in url for token in ("<", ">", "${", "{", "}")):
        return True
    parsed = urlsplit(url)
    if parsed.scheme.lower() not in EXTERNAL_SCHEMES or not parsed.hostname:
        return True
    host = parsed.hostname.lower()
    if host in SKIPPED_EXTERNAL_HOSTS or any(host.endswith(suffix) for suffix in SKIPPED_EXTERNAL_SUFFIXES):
        return True
    try:
        addr = ipaddress.ip_address(host)
        if addr.is_private or addr.is_loopback or addr.is_reserved or addr.is_link_local:
            return True
    except ValueError:
        pass
    return False


def collect_external_urls(
    root: Path,
    trees: tuple[str, ...] = DEFAULT_INDEX_TREES,
    extra_docs: tuple[str, ...] = DEFAULT_EXTRA_DOCS,
) -> dict[str, list[str]]:
    """Return mapping `url -> sorted list of referencing file:line` for external HTTP(S) URLs."""
    urls: dict[str, set[str]] = {}
    files = list(discover_markdown_files(root, trees))
    for extra in extra_docs:
        if (root / extra).is_file() and extra not in files:
            files.append(extra)
    for rel in sorted(files):
        text = (root / rel).read_text(encoding="utf-8")
        for line_no, raw_target in extract_links(text):
            parsed = urlsplit(raw_target)
            if parsed.scheme.lower() not in EXTERNAL_SCHEMES:
                continue
            if should_skip_external_url(raw_target):
                continue
            urls.setdefault(raw_target, set()).add(f"{rel}:{line_no}")
    return {url: sorted(refs) for url, refs in sorted(urls.items())}


def _is_non_public_ip(host: str) -> bool:
    try:
        addr = ipaddress.ip_address(host)
    except ValueError:
        return False
    return (
        addr.is_private
        or addr.is_loopback
        or addr.is_reserved
        or addr.is_link_local
        or addr.is_multicast
        or addr.is_unspecified
    )


def _validate_public_url(url: str) -> None:
    """Reject non-public hostnames, private/loopback/link-local IPs, and DNS resolutions to private addresses."""
    if should_skip_external_url(url):
        raise ValueError(f"blocked non-public external URL: {url}")
    parsed = urlsplit(url)
    host = (parsed.hostname or "").lower()
    port = parsed.port or (443 if parsed.scheme.lower() == "https" else 80)
    try:
        infos = socket.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    except OSError as exc:
        raise ValueError(f"DNS resolution failed for {host}: {exc}") from exc
    if not infos:
        raise ValueError(f"DNS resolution returned no addresses for {host}")
    for info in infos:
        ip_str = info[4][0].split("%", 1)[0]
        if _is_non_public_ip(ip_str):
            raise ValueError(f"blocked non-public resolved address {ip_str} for {host}")


class _SafeRedirectHandler(urlrequest.HTTPRedirectHandler):
    """Verify every HTTP redirect destination resolves only to public addresses before connecting."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        _validate_public_url(newurl)
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def _probe_single_url(url: str, timeout: float = 15.0, retries: int = 1) -> dict[str, Any]:
    headers = {"User-Agent": USER_AGENT, "Accept": "*/*"}
    opener = urlrequest.build_opener(_SafeRedirectHandler)

    def attempt(method: str) -> tuple[int | None, str | None]:
        try:
            _validate_public_url(url)
        except ValueError as exc:
            return None, str(exc)
        req = urlrequest.Request(url, headers=headers, method=method)
        try:
            with opener.open(req, timeout=timeout) as resp:
                return int(resp.status), None
        except urlerror.HTTPError as exc:
            return int(exc.code), str(exc.reason)
        except (urlerror.URLError, OSError, ValueError) as exc:
            return None, str(exc)

    last_status: int | None = None
    last_error: str | None = None
    for try_idx in range(retries + 1):
        status, err = attempt("HEAD")
        if status in GET_FALLBACK_STATUSES:
            status, err = attempt("GET")
        last_status, last_error = status, err
        if status is not None and 200 <= status < 400:
            return {"url": url, "status": status, "ok": True, "error": None}
        if status is None and last_error and last_error.startswith("blocked non-public"):
            break
        if status is not None and status < 500 and status != 429:
            break
        if try_idx < retries:
            time.sleep(1.0)
    return {"url": url, "status": last_status, "ok": False, "error": last_error}


def run_external_patrol(
    root: Path,
    *,
    trees: tuple[str, ...] = DEFAULT_INDEX_TREES,
    extra_docs: tuple[str, ...] = DEFAULT_EXTRA_DOCS,
    timeout: float = 15.0,
    max_workers: int = 8,
    probe_fn=_probe_single_url,
) -> tuple[int, dict[str, Any]]:
    """Run independent external URL patrol (for scheduled workflows only)."""
    url_map = collect_external_urls(root, trees=trees, extra_docs=extra_docs)
    results: list[dict[str, Any]] = []
    with ThreadPoolExecutor(max_workers=max(1, min(max_workers, len(url_map) or 1))) as pool:
        future_map = {pool.submit(probe_fn, url, timeout): url for url in url_map}
        for future in as_completed(future_map):
            item = future.result()
            item["sources"] = url_map[item["url"]]
            results.append(item)
    results.sort(key=lambda item: item["url"])
    broken = [item for item in results if not item["ok"]]
    report = {
        "schema_version": SCHEMA_VERSION,
        "mode": "external",
        "verdict": "pass" if not broken else "fail",
        "summary": {
            "checked": len(results),
            "ok": len(results) - len(broken),
            "broken": len(broken),
        },
        "broken": broken,
        "results": results,
    }
    return (0 if not broken else 1), report


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("offline", "external"), default="offline")
    parser.add_argument("--index-tree", action="append", default=[], help="Override governed index trees (repeatable).")
    parser.add_argument("--timeout", type=float, default=15.0, help="HTTP timeout in seconds (external mode).")
    parser.add_argument("--output-json", default=None, help="Optional path to write JSON report.")
    parser.add_argument("--json", action="store_true", help="Print JSON report to stdout.")
    args = parser.parse_args(argv)

    trees = tuple(args.index_tree) if args.index_tree else DEFAULT_INDEX_TREES

    if args.mode == "external":
        code, report = run_external_patrol(ROOT, trees=trees, timeout=args.timeout)
        if args.output_json:
            Path(args.output_json).write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
        if args.json:
            print(json.dumps(report, indent=2))
        else:
            for item in report["broken"]:
                print(f"[BROKEN] {item['url']} (status={item['status']}, error={item['error']}) <- {', '.join(item['sources'])}")
            summary = report["summary"]
            print(
                f"External docs link patrol {report['verdict'].upper()}: "
                f"{summary['ok']}/{summary['checked']} ok, {summary['broken']} broken"
            )
        return code

    index_findings = validate_index_completeness(ROOT, trees=trees)
    link_findings, checked_files = validate_offline_links(ROOT, trees=trees)
    findings = index_findings + link_findings
    verdict = "pass" if not findings else "fail"
    report = {
        "schema_version": SCHEMA_VERSION,
        "mode": "offline",
        "verdict": verdict,
        "trees": list(trees),
        "summary": {
            "checked_files": checked_files,
            "index_findings": len(index_findings),
            "link_findings": len(link_findings),
            "total_findings": len(findings),
        },
        "findings": [item.to_dict() for item in findings],
    }
    if args.output_json:
        Path(args.output_json).write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        for item in findings:
            print(item.format())
        print(
            f"Docs integrity offline gate {verdict.upper()}: "
            f"checked={checked_files} index_findings={len(index_findings)} link_findings={len(link_findings)}"
        )
    return 0 if verdict == "pass" else 1


if __name__ == "__main__":
    raise SystemExit(main())
