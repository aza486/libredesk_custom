#!/usr/bin/env python3
"""Collect mandatory CI prerequisites; repair known packages only on hosted Ubuntu.

Usage in GitHub CI: python3 .../frontend-runner-preflight.py quality|runtime --install-missing
No application/browser/container is started. No optional branding renderer is needed.
"""
import argparse
import ctypes
import ctypes.util
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import tempfile

# Only system commands actually used by this workflow and its helpers.
COMMON_TOOLS = {
    "bash": "bash", "git": "git", "python3": "python3", "curl": "curl",
    "node": None, "pnpm": None,
}
RUNTIME_TOOLS = {
    "go": None, "docker": None, "make": "make", "awk": "mawk", "grep": "grep",
    "cp": "coreutils", "mkdir": "coreutils", "rm": "coreutils",
    "mktemp": "coreutils", "sleep": "coreutils", "timeout": "coreutils",
    "date": "coreutils", "head": "coreutils",
    "Xvfb": "xvfb", "xauth": "xauth", "ldd": "libc-bin",
}
QUALITY_TOOLS = {"tar": "tar", "gzip": "gzip", "sha256sum": "coreutils",
                 "mktemp": "coreutils", "rm": "coreutils", "shellcheck": "shellcheck"}
# Runtime equivalents of Cypress's documented Ubuntu >=24.04 prerequisites.
# Loading GTK/NSS also checks their mandatory transitive libraries (ATK/Pango/etc.).
CYPRESS_LIBRARIES = {
    "gtk-3": "libgtk-3-0t64", "gbm": "libgbm1", "notify": "libnotify4",
    "nss3": "libnss3", "Xss": "libxss1", "asound": "libasound2t64", "Xtst": "libxtst6",
}


def collect(profile, which=shutil.which, find=ctypes.util.find_library, load=ctypes.CDLL):
    """Return every missing prerequisite with its narrowly scoped repair package."""
    tools = COMMON_TOOLS | (RUNTIME_TOOLS if profile == "runtime" else QUALITY_TOOLS)
    problems = [("tool: " + name, package) for name, package in tools.items() if not which(name)]
    if profile == "runtime":
        for name, package in CYPRESS_LIBRARIES.items():
            try:
                location = find(name)
                if not location:
                    raise OSError()
                load(location)
            except OSError:
                problems.append(("library: " + name + " (missing or unloadable)", package))
    return problems


def require_hosted_runner(environ=os.environ, system=platform.system, machine=platform.machine,
                          os_release=Path("/etc/os-release")):
    # Check before reading runner OS metadata, invoking sudo or any Docker command.
    expected = {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted",
                "RUNNER_OS": "Linux", "RUNNER_ARCH": "X64"}
    if any(environ.get(key) != value for key, value in expected.items()):
        raise SystemExit("Preflight requires a temporary GitHub-hosted Linux AMD64 runner")
    if system() != "Linux" or machine() not in {"x86_64", "amd64"}:
        raise SystemExit("Unsupported runner platform")
    metadata = dict(line.split("=", 1) for line in os_release.read_text().splitlines() if "=" in line)
    if metadata.get("ID", "").strip('"') != "ubuntu" or metadata.get("VERSION_ID", "").strip('"') != "24.04":
        raise SystemExit("Package repair is restricted to Ubuntu 24.04")


def report(problems):
    for category, _ in problems:
        print("Missing prerequisite: " + category, flush=True)


def repair(problems, run=subprocess.run):
    packages = sorted({package for _, package in problems if package})
    if packages:
        # Never pass unchecked input or configuration values to the package manager.
        run(["sudo", "-n", "apt-get", "update"], check=True, timeout=180)
        run(["sudo", "-n", "apt-get", "install", "-y", "--no-install-recommends", *packages],
            check=True, timeout=180)


def check_runtime_paths(environ=os.environ):
    problems = []
    temp = Path(environ["RUNNER_TEMP"]).resolve()
    for name, suffix in {"GOBIN": "pixeldesk-tools", "CYPRESS_CACHE_FOLDER": "cypress-cache"}.items():
        target = Path(environ.get(name, "")).resolve()
        if target != temp / suffix:
            problems.append(("temporary path contract: " + name, None))
            continue
        try:
            target.mkdir(exist_ok=True)
            with tempfile.TemporaryFile(dir=target):
                pass
        except OSError:
            problems.append(("unwritable temporary path: " + name, None))
    for directory in ["/etc/ssl/certs", "/usr/share/zoneinfo"]:
        if not Path(directory).is_dir():
            problems.append(("runtime mount source: " + directory, None))
    try:
        subprocess.run(["docker", "info", "--format", "{{.ServerVersion}}"],
                       check=True, timeout=15, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    except (OSError, subprocess.SubprocessError):
        problems.append(("Docker daemon unavailable", None))
    return problems


def binary_problems(binary, run=subprocess.run):
    try:
        result = run(["ldd", str(binary)], capture_output=True, text=True, timeout=15)
    except (OSError, subprocess.SubprocessError):
        return [("Cypress native linkage check failed", None)]
    missing = re.findall(r"^\s*([\w.+-]+)\s+=>\s+not found\s*$", result.stdout, re.MULTILINE)
    problems = [("Cypress shared library: " + name, None) for name in sorted(set(missing))]
    if result.returncode or ("not found" in result.stdout and not missing):
        problems.append(("Cypress native linkage check failed", None))
    return problems


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", choices=["quality", "runtime"])
    parser.add_argument("--install-missing", action="store_true")
    parser.add_argument("--cypress-binary", type=Path)
    args = parser.parse_args()
    require_hosted_runner()
    problems = collect(args.profile)
    report(problems)
    if problems and args.install_missing:
        repair(problems)
        problems = collect(args.profile)
    if args.profile == "runtime":
        problems += check_runtime_paths()
    if args.cypress_binary:
        binary = args.cypress_binary.resolve()
        cache = Path(os.environ["CYPRESS_CACHE_FOLDER"]).resolve()
        if args.profile != "runtime" or not binary.is_relative_to(cache) or not os.access(binary, os.X_OK):
            problems.append(("Cypress binary missing or outside temporary cache", None))
        else:
            problems += binary_problems(binary)
    if problems:
        report(problems)
        raise SystemExit("Required runner prerequisites are incomplete; no tests/build started")
    print("All mandatory " + args.profile + " runner prerequisites are available.")


if __name__ == "__main__":
    main()
