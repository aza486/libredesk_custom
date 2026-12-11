#!/usr/bin/env python3
"""Verify mandatory regressions and report test names/statuses, never raw outputs.

Consumes go test -json from an ephemeral runner file. Unexpected test skips,
missing required tests, failed packages and incomplete streams fail the job.
Existing skips are visible, narrowly named exceptions; they are not successes.
"""

import argparse
import json
import os
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/abhinavxd/libredesk"
KNOWN_SKIPS = {
    (MODULE + "/cmd", "TestValidateAgentRequestEmptyRolesSlice"):
        "Existing application defect: empty role slice validation; separate fix required.",
    (MODULE + "/internal/conversation", "TestServiceWorkflowRegistryQueryMatchesLocalExport"):
        "Optional private export comparison; required integration uses tracked SQL fixture.",
}
REGRESSION_FILES = (
    "cmd/learning_resilience_test.go",
    "internal/ai/provider_errors_test.go",
    "internal/ai/openai_security_test.go",
    "internal/ai/provider_api_security_test.go",
)
RACE_FILES = (
    "internal/learning/availability_test.go",
    "internal/learning/lifecycle_test.go",
)


def required_tests(suite):
    if suite == "general":
        paths = [ROOT / path for path in REGRESSION_FILES]
    elif suite == "learning":
        paths = sorted((ROOT / "internal/learning").glob("*_test.go"))
    else:
        paths = [ROOT / path for path in RACE_FILES]
    required = set()
    for path in paths:
        names = re.findall(r"^func (Test\w+)\(", path.read_text(), re.MULTILINE)
        if not names and suite != "learning":
            raise ValueError("Mandatory regression source contains no test functions")
        package = MODULE + "/" + path.parent.relative_to(ROOT).as_posix()
        required.update((package, name) for name in names)
    if not required:
        raise ValueError("Empty mandatory regression inventory")
    return required


def summarize(suite, path):
    required = required_tests(suite)
    results, started, package_results = {}, set(), {}
    errors = []
    with path.open() as stream:
        for line in stream:
            event = json.loads(line)
            action, package, name = event.get("Action"), event.get("Package", ""), event.get("Test")
            if not name:
                if action in ("pass", "fail", "skip"):
                    package_results[package] = action
                continue
            key = (package, name)
            if action == "run":
                started.add(key)
            elif action in ("pass", "fail", "skip"):
                results[key] = action
                if action == "skip" and (suite != "general" or key not in KNOWN_SKIPS):
                    errors.append("Unexpected skipped test")
    if not package_results or any(status == "fail" for status in package_results.values()):
        errors.append("Failed package or missing package completion")
    if started - results.keys():
        errors.append("Incomplete test stream")
    if any(status == "fail" for status in results.values()):
        errors.append("Failed test")
    if any(results.get(key) != "pass" for key in required):
        errors.append("Mandatory regression did not pass")

    # Top-level identifiers come from Go source, not dynamic subtest payloads.
    top_level = {key: status for key, status in results.items() if "/" not in key[1]}
    lines = [f"## Go tests: {suite}", "", "| Package | Test | Result |", "| --- | --- | --- |"]
    for (package, name), status in sorted(top_level.items()):
        if not re.fullmatch(r"[A-Za-z0-9_./-]+", package) or not re.fullmatch(r"Test\w+", name):
            raise ValueError("Unexpected test identifier")
        lines.append(f"| `{package}` | `{name}` | {status.upper()} |")
    lines.extend(["", f"Required regression functions: {len(required)}."])
    print(f"{suite}: {len(top_level)} top-level tests, {len(required)} required regressions.")
    for key, status in sorted(results.items()):
        if status == "skip":
            reason = KNOWN_SKIPS.get(key, "Unexpected skip; job must fail")
            # Do not echo arbitrary subtest names or external output.
            print(f"SKIP {key[0]} / {key[1].split('/')[0]}: {reason}")
            lines.append(f"Skipped: {reason}")
    for package, status in sorted(package_results.items()):
        print(f"Package {package}: {status}")
    for package, name in sorted(required):
        if results.get((package, name)) != "pass":
            print(f"Required regression missing/failed: {package} / {name}")
    if errors:
        lines.extend(["", "**FAILED:** " + "; ".join(sorted(set(errors)))])
        print("FAILED: " + "; ".join(sorted(set(errors))))
    if os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("GITHUB_STEP_SUMMARY"):
        with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
            summary.write("\n".join(lines) + "\n")
    return bool(errors)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=("general", "learning", "race"))
    parser.add_argument("results", type=Path)
    args = parser.parse_args()
    try:
        return summarize(args.suite, args.results)
    except (OSError, ValueError):
        # Input parse errors may contain arbitrary text. Only report a fixed category.
        print("FAILED: missing/invalid test stream or regression inventory")
        return True


if __name__ == "__main__":
    raise SystemExit(main())
