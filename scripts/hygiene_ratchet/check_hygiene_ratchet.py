#!/usr/bin/env python3
"""File-size, duplicate-code, and dead-code ratchet gate for Graft.

Enforces budgets on handwritten server/web source files while grandfathering
existing debt in `scripts/hygiene_ratchet/baseline.json`. The baseline is
strictly monotonic: entries and limits may tighten or be removed, never grow.
"""
from __future__ import annotations

import argparse
from collections import defaultdict
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import sys
from typing import Any

ROOT = Path(__file__).resolve().parents[2]
BASELINE_REL_PATH = "scripts/hygiene_ratchet/baseline.json"
DEFAULT_MAX_LINES = 500
DEFAULT_DUPLICATE_MIN_LINES = 25
FILE_SIZE_MARKER_MAX_LINE = 15
SCHEMA_VERSION = 1

SUPPORTED_DIRECTIVES = frozenset({
    "ignore-file-size",
    "ignore-duplicate",
    "ignore-dead-code",
})

MARKER_TRIGGER_RE = re.compile(r"graft-hygiene:([^\s]*)?(.*)")
REASON_RE = re.compile(r"\breason=(.+)$")
BLOCK_COMMENT_START_RE = re.compile(r"/\*")
HTML_COMMENT_RE = re.compile(r"<!--.*?-->", re.DOTALL)
SINGLE_PUNCT_RE = re.compile(r"^[\{\}\(\)\[\];,\.\s]+$")

SERVER_EXCLUDED_SEGMENTS = frozenset({"generated", "ent", "vendor", "testdata", "dist", "node_modules"})
WEB_EXCLUDED_SEGMENTS = frozenset({"generated", "dist", "node_modules", "coverage", ".output", ".turbo"})
SERVER_EXTS = frozenset({".go"})
WEB_EXTS = frozenset({".ts", ".tsx", ".vue", ".js", ".jsx"})

GOLANGCI_DISABLED_LINTERS = (
    "govet,staticcheck,errcheck,revive,godot,gocyclo,cyclop,gocognit,"
    "gosec,maintidx,mnd,dupl,funlen,misspell,nestif,depguard"
)


def repository_files(root: Path) -> list[str]:
    """Return tracked and non-ignored untracked repository files."""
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


def is_generated_header(text: str) -> bool:
    head = "\n".join(text.splitlines()[:10])
    return "Code generated" in head and "DO NOT EDIT" in head


def classify_source_file(root: Path, rel_path: str) -> str | None:
    """Return language family ('go' or 'web') for in-scope handwritten non-test source files."""
    normalized = rel_path.replace("\\", "/").removeprefix("./")
    pure = PurePosixPath(normalized)
    name = pure.name
    suffix = pure.suffix.lower()

    if normalized.startswith("server/") and suffix in SERVER_EXTS:
        if name.endswith("_test.go") or name.startswith("zz_generated."):
            return None
        if any(part in SERVER_EXCLUDED_SEGMENTS for part in pure.parts):
            return None
        family = "go"
    elif normalized.startswith("web/src/") and suffix in WEB_EXTS:
        if ".test." in name or ".spec." in name or name.startswith("zz_generated."):
            return None
        if any(part in WEB_EXCLUDED_SEGMENTS for part in pure.parts):
            return None
        family = "web"
    else:
        return None

    full_path = root / normalized
    if not full_path.is_file() or full_path.is_symlink():
        return None
    try:
        text = full_path.read_text(encoding="utf-8", errors="ignore")
    except OSError:
        return None
    if is_generated_header(text):
        return None
    return family


def parse_ignore_markers(rel_path: str, text: str) -> tuple[list[dict[str, Any]], list[str]]:
    """Parse and validate explicit `graft-hygiene:<rule> reason=<why>` comment markers."""
    valid: list[dict[str, Any]] = []
    errors: list[str] = []
    for line_no, raw_line in enumerate(text.splitlines(), start=1):
        if "graft-hygiene:" not in raw_line:
            continue
        stripped = raw_line.strip()
        marker_idx = raw_line.find("graft-hygiene:")
        prefix = raw_line[:marker_idx]
        is_comment = (
            stripped.startswith(("//", "/*", "*", "<!--"))
            or "//" in prefix
            or "<!--" in prefix
            or "/*" in prefix
        )
        if not is_comment:
            continue
        match = MARKER_TRIGGER_RE.search(raw_line)
        if not match:
            continue
        directive = (match.group(1) or "").strip()
        remainder = (match.group(2) or "").strip()
        remainder = re.sub(r"(?:-->|\*/)\s*$", "", remainder).strip()

        if directive not in SUPPORTED_DIRECTIVES:
            errors.append(
                f"{rel_path}:{line_no}: unknown hygiene ignore directive 'graft-hygiene:{directive}' "
                f"(supported: {', '.join(sorted(SUPPORTED_DIRECTIVES))})"
            )
            continue

        reason_match = REASON_RE.search(remainder)
        if not reason_match or not reason_match.group(1).strip():
            errors.append(
                f"{rel_path}:{line_no}: directive 'graft-hygiene:{directive}' requires a non-empty 'reason=<explanation>'"
            )
            continue

        if directive == "ignore-file-size" and line_no > FILE_SIZE_MARKER_MAX_LINE:
            errors.append(
                f"{rel_path}:{line_no}: 'graft-hygiene:ignore-file-size' must appear within the first "
                f"{FILE_SIZE_MARKER_MAX_LINE} lines of the file"
            )
            continue

        valid.append({
            "path": rel_path,
            "line": line_no,
            "directive": directive,
            "reason": reason_match.group(1).strip(),
        })
    return valid, errors


JS_REGEX_PREFIX_KEYWORDS = frozenset({
    "return", "case", "throw", "in", "of", "typeof", "void", "delete",
    "new", "do", "else", "yield", "await",
})


def _can_start_js_regex(out: list[str]) -> bool:
    """Return True when a `/` in JS/TS begins a regex literal rather than division."""
    text = "".join(out).rstrip()
    if not text:
        return True
    last = text[-1]
    if last in "=(,[{!&|?:;~+-*%^<>":
        return True
    if last.isalnum() or last in "_$":
        ident_match = re.search(r"([A-Za-z_$][A-Za-z0-9_$]*)$", text)
        return ident_match is not None and ident_match.group(1) in JS_REGEX_PREFIX_KEYWORDS
    return False


def _consume_js_regex(raw: str, start: int) -> int | None:
    """Consume a single-line JS/TS regex literal starting at `raw[start] == '/'`; return end index or None."""
    n = len(raw)
    i = start + 1
    in_class = False
    while i < n:
        ch = raw[i]
        if ch == "\\" and i + 1 < n:
            i += 2
            continue
        if ch == "[":
            in_class = True
            i += 1
            continue
        if ch == "]" and in_class:
            in_class = False
            i += 1
            continue
        if ch == "/" and not in_class:
            i += 1
            while i < n and raw[i].isalpha():
                i += 1
            return i
        i += 1
    return None


def normalize_source_lines(text: str, family: str) -> list[tuple[int, str]]:
    """Return `(line_no, normalized_code)` entries stripping comments while respecting string and JS regex literals."""
    normalized: list[tuple[int, str]] = []
    in_block = False
    in_html = False
    in_backtick = False

    for line_no, raw in enumerate(text.splitlines(), start=1):
        out: list[str] = []
        in_quote: str | None = None
        i = 0
        n = len(raw)

        while i < n:
            if in_html:
                end = raw.find("-->", i)
                if end == -1:
                    i = n
                    break
                in_html = False
                i = end + 3
                continue

            if in_block:
                end = raw.find("*/", i)
                if end == -1:
                    i = n
                    break
                in_block = False
                i = end + 2
                continue

            if in_backtick:
                ch = raw[i]
                out.append(ch)
                if ch == "\\" and family == "web" and i + 1 < n:
                    out.append(raw[i + 1])
                    i += 2
                    continue
                if ch == "`":
                    in_backtick = False
                i += 1
                continue

            if in_quote is not None:
                ch = raw[i]
                out.append(ch)
                if ch == "\\" and i + 1 < n:
                    out.append(raw[i + 1])
                    i += 2
                    continue
                if ch == in_quote:
                    in_quote = None
                i += 1
                continue

            ch = raw[i]
            if family == "web" and raw.startswith("<!--", i):
                in_html = True
                i += 4
                continue
            if raw.startswith("/*", i):
                in_block = True
                i += 2
                continue
            if raw.startswith("//", i):
                break
            if family == "web" and ch == "/" and _can_start_js_regex(out):
                regex_end = _consume_js_regex(raw, i)
                if regex_end is not None:
                    out.append(raw[i:regex_end])
                    i = regex_end
                    continue
            if ch in ('"', "'"):
                in_quote = ch
                out.append(ch)
                i += 1
                continue
            if ch == "`":
                in_backtick = True
                out.append(ch)
                i += 1
                continue
            out.append(ch)
            i += 1

        compact = re.sub(r"\s+", " ", "".join(out)).strip()
        if not compact or SINGLE_PUNCT_RE.match(compact):
            continue
        normalized.append((line_no, compact))
    return normalized


def scan_static_metrics(
    root: Path,
    files: list[str],
    *,
    default_max_lines: int = DEFAULT_MAX_LINES,
    duplicate_min_lines: int = DEFAULT_DUPLICATE_MIN_LINES,
) -> dict[str, Any]:
    """Scan handwritten files for line-count budgets, normalized code clones, and ignore markers."""
    file_sizes: dict[str, int] = {}
    all_markers: list[dict[str, Any]] = []
    marker_errors: list[str] = []
    file_dup_exempt_all: set[str] = set()
    file_dup_exempt_lines: dict[str, set[int]] = defaultdict(set)
    file_size_exempt: set[str] = set()
    by_family_windows: dict[str, dict[str, list[tuple[str, int, int]]]] = {
        "go": defaultdict(list),
        "web": defaultdict(list),
    }

    for rel_path in files:
        family = classify_source_file(root, rel_path)
        if family is None:
            continue
        text = (root / rel_path).read_text(encoding="utf-8", errors="ignore")
        markers, errs = parse_ignore_markers(rel_path, text)
        all_markers.extend(markers)
        marker_errors.extend(errs)
        for marker in markers:
            if marker["directive"] == "ignore-file-size":
                file_size_exempt.add(rel_path)
            elif marker["directive"] == "ignore-duplicate":
                if marker["line"] <= FILE_SIZE_MARKER_MAX_LINE:
                    file_dup_exempt_all.add(rel_path)
                else:
                    file_dup_exempt_lines[rel_path].add(marker["line"])
                    file_dup_exempt_lines[rel_path].add(marker["line"] + 1)

        line_count = len(text.splitlines())
        if rel_path not in file_size_exempt and line_count > default_max_lines:
            file_sizes[rel_path] = line_count

        if rel_path in file_dup_exempt_all:
            continue
        norm = normalize_source_lines(text, family)
        if len(norm) < duplicate_min_lines:
            continue
        exempt_lines = file_dup_exempt_lines.get(rel_path, set())
        for idx in range(0, len(norm) - duplicate_min_lines + 1):
            window = norm[idx : idx + duplicate_min_lines]
            start_line = window[0][0]
            end_line = window[-1][0]
            if exempt_lines and any(start_line <= ln <= end_line for ln in exempt_lines):
                continue
            payload = "\n".join(code for _, code in window)
            digest = hashlib.sha256(payload.encode("utf-8")).hexdigest()[:16]
            by_family_windows[family][digest].append((rel_path, idx, idx + duplicate_min_lines - 1))

    # Count distinct normalized line indices covered by any duplicate window so
    # removing or editing code inside a cloned block can only reduce or preserve the metric.
    duplicated_indices_by_file: dict[str, set[int]] = defaultdict(set)
    for windows_by_hash in by_family_windows.values():
        for occurrences in windows_by_hash.values():
            if len(occurrences) < 2:
                continue
            distinct_files = {item[0] for item in occurrences}
            if len(distinct_files) == 1:
                sorted_occ = sorted(occurrences, key=lambda item: item[1])
                non_overlapping = [sorted_occ[0]]
                for candidate in sorted_occ[1:]:
                    if candidate[1] > non_overlapping[-1][2]:
                        non_overlapping.append(candidate)
                if len(non_overlapping) < 2:
                    continue
                occurrences = non_overlapping
            for path, start_idx, end_idx in occurrences:
                duplicated_indices_by_file[path].update(range(start_idx, end_idx + 1))

    duplicate_line_counts: dict[str, int] = {
        path: len(indices)
        for path, indices in sorted(duplicated_indices_by_file.items())
        if indices
    }

    return {
        "file_size_over_budget": dict(sorted(file_sizes.items())),
        "duplicate_lines": duplicate_line_counts,
        "duplicate_total_lines": sum(duplicate_line_counts.values()),
        "ignored_markers": all_markers,
        "marker_errors": marker_errors,
    }


def parse_golangci_unused_json(
    raw_json: str,
    root: Path,
) -> tuple[dict[str, int], list[dict[str, Any]], list[str]]:
    """Parse `golangci-lint` JSON output for `unused` issues while honoring `ignore-dead-code` markers."""
    stripped = raw_json.lstrip()
    if not stripped:
        payload: dict[str, Any] = {}
    else:
        payload, _ = json.JSONDecoder().raw_decode(stripped)
        if not isinstance(payload, dict):
            raise RuntimeError("unexpected non-object JSON payload from golangci-lint")
    issues = payload.get("Issues") or []
    counts: dict[str, int] = defaultdict(int)
    markers_used: list[dict[str, Any]] = []
    marker_errors: list[str] = []
    parsed_cache: dict[str, tuple[list[dict[str, Any]], list[str]]] = {}

    for item in issues:
        if item.get("FromLinter") != "unused":
            continue
        pos = item.get("Pos") or {}
        filename = str(pos.get("Filename") or "").replace("\\", "/")
        if not filename:
            continue
        rel_path = filename if filename.startswith("server/") else f"server/{filename}"
        line_no = int(pos.get("Line") or 0)

        if rel_path not in parsed_cache:
            full_path = root / rel_path
            if full_path.is_file():
                parsed_cache[rel_path] = parse_ignore_markers(
                    rel_path, full_path.read_text(encoding="utf-8", errors="ignore")
                )
            else:
                parsed_cache[rel_path] = ([], [])
        file_markers, errs = parsed_cache[rel_path]
        if errs:
            marker_errors.extend(errs)
            parsed_cache[rel_path] = (file_markers, [])

        exempt = next(
            (
                m for m in file_markers
                if m["directive"] == "ignore-dead-code"
                and m["line"] in (line_no, line_no - 1)
            ),
            None,
        )
        if exempt is not None:
            markers_used.append(exempt)
            continue
        counts[rel_path] += 1

    return dict(sorted(counts.items())), markers_used, marker_errors


def scan_server_deadcode(root: Path, golangci_bin: str | None = None) -> tuple[dict[str, int], list[dict[str, Any]], list[str]]:
    """Run `golangci-lint` (`unused` only) in `server/` and return per-file counts."""
    executable = golangci_bin or shutil.which("golangci-lint")
    if not executable:
        raise RuntimeError("golangci-lint executable was not found on PATH")
    completed = subprocess.run(
        [
            executable,
            "run",
            "--config",
            ".golangci.yml",
            f"--disable={GOLANGCI_DISABLED_LINTERS}",
            "--show-stats=false",
            "--output.json.path=stdout",
            "./...",
        ],
        cwd=root / "server",
        capture_output=True,
        text=True,
        check=False,
    )
    if completed.returncode not in (0, 1):
        detail = (completed.stderr or completed.stdout or f"exit code {completed.returncode}").strip()
        raise RuntimeError(f"golangci-lint unused scan failed (exit {completed.returncode}): {detail}")
    return parse_golangci_unused_json(completed.stdout, root)


def compare_against_baseline(
    baseline: dict[str, Any],
    *,
    static_metrics: dict[str, Any] | None = None,
    server_unused: dict[str, int] | None = None,
) -> list[str]:
    """Return failure messages when measured metrics exceed budgets or baseline ceilings."""
    failures: list[str] = []
    if static_metrics is not None:
        failures.extend(static_metrics["marker_errors"])
        fs_cfg = baseline["file_size"]
        max_lines = int(fs_cfg["default_max_lines"])
        fs_baseline: dict[str, int] = fs_cfg["files"]
        for path, actual in sorted(static_metrics["file_size_over_budget"].items()):
            if path not in fs_baseline:
                failures.append(
                    f"file_size: {path} has {actual} lines (> default budget {max_lines}) and is not grandfathered"
                )
            elif actual > int(fs_baseline[path]):
                failures.append(
                    f"file_size: {path} grew to {actual} lines (baseline ceiling {fs_baseline[path]})"
                )

        dup_cfg = baseline["duplicate_code"]
        dup_baseline: dict[str, int] = dup_cfg["files"]
        for path, actual in sorted(static_metrics["duplicate_lines"].items()):
            if path not in dup_baseline:
                failures.append(
                    f"duplicate_code: {path} introduced {actual} duplicated line(s) (not in baseline)"
                )
            elif actual > int(dup_baseline[path]):
                failures.append(
                    f"duplicate_code: {path} grew to {actual} duplicated line(s) (baseline ceiling {dup_baseline[path]})"
                )
        if static_metrics["duplicate_total_lines"] > int(dup_cfg["total_lines"]):
            failures.append(
                f"duplicate_code: total duplicated lines grew to {static_metrics['duplicate_total_lines']} "
                f"(baseline ceiling {dup_cfg['total_lines']})"
            )

    if server_unused is not None:
        dead_cfg = baseline["dead_code"]["server_unused"]
        dead_baseline: dict[str, int] = dead_cfg["files"]
        for path, actual in sorted(server_unused.items()):
            if path not in dead_baseline:
                failures.append(
                    f"dead_code: {path} introduced {actual} unused symbol(s) (not in baseline)"
                )
            elif actual > int(dead_baseline[path]):
                failures.append(
                    f"dead_code: {path} grew to {actual} unused symbol(s) (baseline ceiling {dead_baseline[path]})"
                )
        total_unused = sum(server_unused.values())
        if total_unused > int(dead_cfg["total"]):
            failures.append(
                f"dead_code: total server unused symbols grew to {total_unused} "
                f"(baseline ceiling {dead_cfg['total']})"
            )

    return failures


def compare_baseline_monotonicity(base: dict[str, Any], current: dict[str, Any]) -> list[str]:
    """Ensure baseline ceilings only tighten (decrease or disappear) and never relax."""
    failures: list[str] = []

    def check_scalar(label: str, base_val: int, curr_val: int) -> None:
        if curr_val > base_val:
            failures.append(f"monotonicity: {label} relaxed from {base_val} to {curr_val}")

    def check_map(label: str, base_map: dict[str, int], curr_map: dict[str, int]) -> None:
        for key, curr_val in sorted(curr_map.items()):
            if key not in base_map:
                failures.append(f"monotonicity: {label} added new grandfathered entry {key!r} ({curr_val})")
            elif int(curr_val) > int(base_map[key]):
                failures.append(
                    f"monotonicity: {label}[{key}] relaxed from {base_map[key]} to {curr_val}"
                )

    check_scalar("file_size.default_max_lines", int(base["file_size"]["default_max_lines"]), int(current["file_size"]["default_max_lines"]))
    check_map("file_size.files", base["file_size"]["files"], current["file_size"]["files"])

    # Smaller duplicate_code.min_lines catches smaller clones (stricter), while
    # increasing it skips clones (relaxation), so curr_val > base_val rejects relaxations
    # and allows tightening decreases (e.g. 25 -> 20).
    check_scalar("duplicate_code.min_lines", int(base["duplicate_code"]["min_lines"]), int(current["duplicate_code"]["min_lines"]))
    check_scalar("duplicate_code.total_lines", int(base["duplicate_code"]["total_lines"]), int(current["duplicate_code"]["total_lines"]))
    check_map("duplicate_code.files", base["duplicate_code"]["files"], current["duplicate_code"]["files"])

    check_scalar("dead_code.web_knip_issues", int(base["dead_code"]["web_knip_issues"]), int(current["dead_code"]["web_knip_issues"]))
    check_scalar(
        "dead_code.server_unused.total",
        int(base["dead_code"]["server_unused"]["total"]),
        int(current["dead_code"]["server_unused"]["total"]),
    )
    check_map(
        "dead_code.server_unused.files",
        base["dead_code"]["server_unused"]["files"],
        current["dead_code"]["server_unused"]["files"],
    )
    return failures


def tighten_baseline(
    baseline: dict[str, Any],
    *,
    static_metrics: dict[str, Any] | None = None,
    server_unused: dict[str, int] | None = None,
) -> dict[str, Any]:
    """Return a copy of baseline tightened downward only (never adding keys or raising limits)."""
    updated = json.loads(json.dumps(baseline))
    if static_metrics is not None:
        new_fs: dict[str, int] = {}
        over = static_metrics["file_size_over_budget"]
        for path, limit in sorted(updated["file_size"]["files"].items()):
            if path in over:
                new_fs[path] = min(int(limit), int(over[path]))
        updated["file_size"]["files"] = new_fs

        new_dup: dict[str, int] = {}
        dups = static_metrics["duplicate_lines"]
        for path, limit in sorted(updated["duplicate_code"]["files"].items()):
            if path in dups and dups[path] > 0:
                new_dup[path] = min(int(limit), int(dups[path]))
        updated["duplicate_code"]["files"] = new_dup
        updated["duplicate_code"]["total_lines"] = min(
            int(updated["duplicate_code"]["total_lines"]),
            sum(new_dup.values()),
        )

    if server_unused is not None:
        new_dead: dict[str, int] = {}
        for path, limit in sorted(updated["dead_code"]["server_unused"]["files"].items()):
            if path in server_unused and server_unused[path] > 0:
                new_dead[path] = min(int(limit), int(server_unused[path]))
        updated["dead_code"]["server_unused"]["files"] = new_dead
        updated["dead_code"]["server_unused"]["total"] = min(
            int(updated["dead_code"]["server_unused"]["total"]),
            sum(new_dead.values()),
        )
    return updated


def load_baseline_from_git(root: Path, base_ref: str, rel_path: str = BASELINE_REL_PATH) -> dict[str, Any] | None:
    """Load baseline JSON from a base git revision; return None if the file did not yet exist there."""
    verify = subprocess.run(
        ["git", "rev-parse", "--verify", base_ref],
        cwd=root,
        capture_output=True,
        text=True,
        check=False,
    )
    if verify.returncode != 0:
        raise RuntimeError(f"cannot resolve base ref {base_ref!r}: {verify.stderr.strip()}")
    exists = subprocess.run(
        ["git", "cat-file", "-e", f"{base_ref}:{rel_path}"],
        cwd=root,
        capture_output=True,
        text=True,
        check=False,
    )
    if exists.returncode != 0:
        return None
    shown = subprocess.run(
        ["git", "show", f"{base_ref}:{rel_path}"],
        cwd=root,
        capture_output=True,
        text=True,
        check=True,
    )
    return json.loads(shown.stdout)


def resolve_default_base_ref(root: Path) -> str:
    merged = subprocess.run(
        ["git", "merge-base", "origin/main", "HEAD"],
        cwd=root,
        capture_output=True,
        text=True,
        check=False,
    )
    if merged.returncode == 0 and merged.stdout.strip():
        return merged.stdout.strip()
    return "HEAD"


def build_initial_baseline(static_metrics: dict[str, Any], server_unused: dict[str, int]) -> dict[str, Any]:
    return {
        "schema_version": SCHEMA_VERSION,
        "file_size": {
            "default_max_lines": DEFAULT_MAX_LINES,
            "files": static_metrics["file_size_over_budget"],
        },
        "duplicate_code": {
            "min_lines": DEFAULT_DUPLICATE_MIN_LINES,
            "total_lines": static_metrics["duplicate_total_lines"],
            "files": static_metrics["duplicate_lines"],
        },
        "dead_code": {
            "web_knip_issues": 0,
            "server_unused": {
                "total": sum(server_unused.values()),
                "files": server_unused,
            },
        },
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--mode",
        choices=("static", "server-deadcode", "all"),
        default="static",
        help="Check scope: static (file size + duplicates), server-deadcode (golangci-lint unused), or all.",
    )
    parser.add_argument("--baseline", default=BASELINE_REL_PATH, help="Path to ratchet baseline JSON.")
    parser.add_argument("--check-monotonicity", action="store_true", help="Verify baseline did not relax vs base ref.")
    parser.add_argument("--base-ref", default=None, help="Git ref for monotonicity check (default: merge-base origin/main HEAD).")
    parser.add_argument("--tighten", action="store_true", help="Write a strictly tightened baseline JSON downward only.")
    parser.add_argument("--init-baseline", action="store_true", help="Initialize baseline JSON from current repo metrics.")
    parser.add_argument("--json", action="store_true", help="Emit structured JSON report.")
    args = parser.parse_args(argv)

    baseline_path = Path(args.baseline)
    if not baseline_path.is_absolute():
        baseline_path = ROOT / baseline_path

    if args.init_baseline:
        files = repository_files(ROOT)
        static_metrics = scan_static_metrics(ROOT, files)
        if static_metrics["marker_errors"]:
            for err in static_metrics["marker_errors"]:
                print(err, file=sys.stderr)
            return 1
        server_unused, _, dead_errs = scan_server_deadcode(ROOT)
        if dead_errs:
            for err in dead_errs:
                print(err, file=sys.stderr)
            return 1
        baseline = build_initial_baseline(static_metrics, server_unused)
        baseline_path.parent.mkdir(parents=True, exist_ok=True)
        baseline_path.write_text(json.dumps(baseline, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        print(
            f"Initialized {baseline_path.relative_to(ROOT)}: "
            f"file_size={len(baseline['file_size']['files'])}, "
            f"duplicate_lines={baseline['duplicate_code']['total_lines']}, "
            f"server_unused={baseline['dead_code']['server_unused']['total']}"
        )
        return 0

    if not baseline_path.is_file():
        print(f"check_hygiene_ratchet.py: missing baseline file {baseline_path}", file=sys.stderr)
        return 2

    baseline = json.loads(baseline_path.read_text(encoding="utf-8"))
    failures: list[str] = []
    ignored_markers: list[dict[str, Any]] = []
    static_metrics: dict[str, Any] | None = None
    server_unused: dict[str, int] | None = None
    monotonicity_status = "skipped"

    try:
        if args.mode in ("static", "all"):
            files = repository_files(ROOT)
            static_metrics = scan_static_metrics(
                ROOT,
                files,
                default_max_lines=int(baseline["file_size"]["default_max_lines"]),
                duplicate_min_lines=int(baseline["duplicate_code"]["min_lines"]),
            )
            ignored_markers.extend(static_metrics["ignored_markers"])
        if args.mode in ("server-deadcode", "all"):
            server_unused, dead_markers, dead_marker_errs = scan_server_deadcode(ROOT)
            ignored_markers.extend(dead_markers)
            failures.extend(dead_marker_errs)
        if args.check_monotonicity:
            base_ref = args.base_ref or resolve_default_base_ref(ROOT)
            try:
                baseline_rel = baseline_path.resolve().relative_to(ROOT.resolve()).as_posix()
            except ValueError as exc:
                raise RuntimeError(f"baseline path {baseline_path} escapes repository root") from exc
            base_baseline = load_baseline_from_git(ROOT, base_ref, rel_path=baseline_rel)
            if base_baseline is None:
                monotonicity_status = "bootstrap"
            else:
                mono_failures = compare_baseline_monotonicity(base_baseline, baseline)
                failures.extend(mono_failures)
                monotonicity_status = "failed" if mono_failures else "passed"
    except RuntimeError as exc:
        print(f"check_hygiene_ratchet.py: {exc}", file=sys.stderr)
        return 2

    failures.extend(
        compare_against_baseline(
            baseline,
            static_metrics=static_metrics,
            server_unused=server_unused,
        )
    )

    if args.tighten and not failures:
        tightened = tighten_baseline(baseline, static_metrics=static_metrics, server_unused=server_unused)
        baseline_path.write_text(json.dumps(tightened, indent=2, sort_keys=True) + "\n", encoding="utf-8")

    verdict = "pass" if not failures else "fail"
    report = {
        "schema_version": SCHEMA_VERSION,
        "mode": args.mode,
        "verdict": verdict,
        "monotonicity": monotonicity_status,
        "failures": failures,
        "ignored_markers": ignored_markers,
        "summary": {
            "file_size_over_budget": len(static_metrics["file_size_over_budget"]) if static_metrics else None,
            "duplicate_total_lines": static_metrics["duplicate_total_lines"] if static_metrics else None,
            "server_unused_total": sum(server_unused.values()) if server_unused is not None else None,
            "web_knip_ceiling": int(baseline["dead_code"]["web_knip_issues"]),
            "failure_count": len(failures),
        },
    }
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        for item in failures:
            print(f"[FAIL] {item}")
        print(
            f"Code hygiene ratchet ({args.mode}) {verdict.upper()}: "
            f"failures={len(failures)} monotonicity={monotonicity_status}"
        )
    return 0 if verdict == "pass" else 1


if __name__ == "__main__":
    raise SystemExit(main())
