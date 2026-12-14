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
import time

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


APT_PACKAGES = frozenset(p for p in (COMMON_TOOLS | RUNTIME_TOOLS | QUALITY_TOOLS).values() if p) | frozenset(CYPRESS_LIBRARIES.values())
UBUNTU_KEYRING = "/usr/share/keyrings/ubuntu-archive-keyring.gpg"
UBUNTU_URIS = {scheme + "://" + host + "/ubuntu" for scheme in ("http", "https")
               for host in ("archive.ubuntu.com", "security.ubuntu.com", "azure.archive.ubuntu.com",
                            "us-east-2.ec2.archive.ubuntu.com")}


def ubuntu_sources(text):
    """Validate the hosted Noble DEB822 contract, emit only canonical HTTPS sources.

    runner-images also uses mirror+file:/etc/apt/apt-mirrors.txt. We recognize that
    contract but never follow its indirection or copy unchecked mirror contents.
    No third-party source/options or trust overrides enter the generated file.
    """
    paragraphs, current, previous = [], {}, None
    for line in text.splitlines() + [""]:
        if line.lstrip().startswith("#"):
            continue
        if not line.strip():
            if current:
                paragraphs.append(current)
            current, previous = {}, None
        elif line[0].isspace() and previous:
            current[previous] += " " + line.strip()
        elif ":" in line:
            key, value = line.split(":", 1)
            key = key.lower()
            if key in current:
                raise ValueError("duplicate_ubuntu_source_field")
            current[key], previous = value.strip(), key
        else:
            raise ValueError("invalid_ubuntu_deb822")
    suites = set()
    components = set()
    for stanza in paragraphs:
        if set(stanza) - {"types", "uris", "suites", "components", "signed-by", "architectures", "enabled"}:
            raise ValueError("unsupported_ubuntu_source_field")
        if (stanza.get("types") != "deb" or stanza.get("signed-by") != UBUNTU_KEYRING
                or stanza.get("enabled", "yes") != "yes"
                or stanza.get("architectures", "amd64") != "amd64"):
            raise ValueError("unsafe_ubuntu_source_options")
        uris = stanza.get("uris", "").split()
        if not uris or any(uri.rstrip("/") not in UBUNTU_URIS
                           and uri != "mirror+file:/etc/apt/apt-mirrors.txt" for uri in uris):
            raise ValueError("unapproved_ubuntu_source_uri")
        selected = set(stanza.get("suites", "").split())
        parts = set(stanza.get("components", "").split())
        if not selected or selected - {"noble", "noble-updates", "noble-security", "noble-backports"}:
            raise ValueError("unsupported_ubuntu_suite")
        if not parts or parts - {"main", "restricted", "universe", "multiverse"}:
            raise ValueError("unsupported_ubuntu_components")
        # All mandatory packages come from main/universe; fail rather than add sources.
        if not {"main", "universe"} <= parts:
            raise ValueError("incomplete_ubuntu_components")
        suites |= selected
        components |= parts
    if not {"noble", "noble-updates", "noble-security"} <= suites:
        raise ValueError("incomplete_ubuntu_suites")
    return "\n\n".join(
        "Types: deb\nURIs: https://" + ("security" if suite == "noble-security" else "archive")
        + ".ubuntu.com/ubuntu/\nSuites: " + suite
        + "\nComponents: " + " ".join(sorted(components))
        + "\nArchitectures: amd64\nSigned-By: " + UBUNTU_KEYRING
        for suite in sorted(suites)) + "\n"


def apt_call(args, run=subprocess.run, sleep=time.sleep):
    """Only identified transient acquisition failures get at most two retries."""
    for attempt in range(3):
        try:
            result = run(args, check=False, capture_output=True, text=True, timeout=180,
                         env={**os.environ, "LC_ALL": "C", "DEBIAN_FRONTEND": "noninteractive"})
        except (OSError, subprocess.SubprocessError):
            raise SystemExit("APT invocation failed or exceeded its time budget") from None
        if result.returncode == 0:
            return
        detail = (result.stdout or "") + (result.stderr or "")
        permanent = any(marker in detail for marker in (
            "401", "403", "404", "NO_PUBKEY", "not signed", "Hash Sum mismatch", "Certificate verification failed"))
        transient = any(marker in detail for marker in (
            "Temporary failure resolving", "Connection timed out", "503 Service Unavailable",
            "502 Bad Gateway", "504 Gateway Time-out"))
        if permanent or not transient or attempt == 2:
            raise SystemExit("APT official Ubuntu package provisioning failed; no error was ignored")
        print("APT retry: identified temporary acquisition failure; attempt=" + str(attempt + 2), flush=True)
        sleep(2 ** (attempt + 1))


def repair(problems, run=subprocess.run, guard=None,
           sources=Path("/etc/apt/sources.list.d/ubuntu.sources"),
           keyring=Path(UBUNTU_KEYRING), sleep=time.sleep):
    packages = sorted({package for _, package in problems if package})
    if not packages:
        return
    (guard or require_hosted_runner)()  # Defense in depth, including direct callers.
    if not set(packages) <= APT_PACKAGES:
        raise SystemExit("Package outside the mandatory preflight allowlist")
    try:
        selected = ubuntu_sources(sources.read_text())
        if not keyring.is_file():
            raise ValueError("missing_ubuntu_archive_keyring")
    except (OSError, ValueError):
        raise SystemExit("Hosted Ubuntu DEB822 source/signing-key contract is invalid") from None
    # Separate lists prevent previously cached third-party packages entering install.
    directory = Path(tempfile.mkdtemp(prefix="pixeldesk-apt-"))
    directory.chmod(0o755)  # _apt must traverse it; no confidential files are stored here.
    try:
        source = directory / "ubuntu.sources"
        source.write_text(selected)
        source.chmod(0o644)
        for suffix in ("lists/partial", "cache/archives/partial", "sources.list.d"):
            (directory / suffix).mkdir(parents=True, mode=0o755)
        options = ["-o", "Dir::Etc::sourcelist=" + str(source), "-o", "Dir::Etc::sourceparts=" + str(directory / "sources.list.d"),
                   "-o", "Dir::State::lists=" + str(directory / "lists"),
                   "-o", "Dir::Cache=" + str(directory / "cache"),
                   "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=",
                   "-o", "APT::Update::Error-Mode=any", "-o", "Acquire::Retries=0",
                   "-o", "Acquire::http::Timeout=20", "-o", "Acquire::https::Timeout=20",
                   "-o", "Acquire::AllowInsecureRepositories=false",
                   "-o", "APT::Get::AllowUnauthenticated=false"]
        base = ["sudo", "-n", "apt-get", *options]
        apt_call([*base, "update"], run, sleep)
        apt_call([*base, "install", "-y", "--no-install-recommends", *packages], run, sleep)
    finally:
        # APT owns some generated lists as root/_apt. Only this generated directory
        # is removed, on a guarded disposable hosted runner; never modify /etc/apt.
        try:
            run(["sudo", "-n", "rm", "-rf", "--", str(directory)], check=True, timeout=15,
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        finally:
            shutil.rmtree(directory, ignore_errors=True)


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
    parser.add_argument("--verify-apt", action="store_true", help="Smoke only: also verify idempotent provisioning of required libnotify4")
    parser.add_argument("--cypress-binary", type=Path)
    args = parser.parse_args()
    require_hosted_runner()
    problems = collect(args.profile)
    report(problems)
    if args.verify_apt and (not args.install_missing or args.profile != "runtime"):
        parser.error("--verify-apt requires runtime --install-missing")
    if args.install_missing and (problems or args.verify_apt):
        repair(problems + ([("APT smoke contract", "libnotify4")] if args.verify_apt else []))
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
