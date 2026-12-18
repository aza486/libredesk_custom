#!/usr/bin/env python3
"""Three fixed scanner contracts. Raw reports never leave temporary runner storage."""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import urllib.request


class ReportError(ValueError):
    pass


def require(condition):
    if not condition:
        raise ReportError("invalid or incomplete scanner contract")


def objects(text):
    result, decoder = [], json.JSONDecoder()
    while text.strip():
        value, offset = decoder.raw_decode(text.lstrip())
        require(isinstance(value, dict))
        result.append(value)
        text = text.lstrip()[offset:]
    return result


def exceptions(policy, today=None):
    today = today or dt.date.today()
    require(policy.get("version") == 1 and isinstance(policy.get("exceptions"), list))
    seen = set()
    for item in policy["exceptions"]:
        require(set(item) == {"scanner", "id", "path", "line_sha256", "reason", "expires"})
        require(item["scanner"] == "gitleaks" and item["reason"].strip())
        require(re.fullmatch(r"[a-z0-9-]+", item["id"]) is not None)
        require(re.fullmatch(r"[a-f0-9]{64}", item["line_sha256"]) is not None)
        require(not Path(item["path"]).is_absolute() and ".." not in Path(item["path"]).parts)
        require(today < dt.date.fromisoformat(item["expires"]) <= today + dt.timedelta(days=90))
        key = (item["id"], item["path"], item["line_sha256"])
        require(key not in seen)
        seen.add(key)
    return seen


def check_gitleaks(report, code, allowed, read_line):
    require(code in (0, 10) and isinstance(report, list))
    require(bool(report) == (code == 10))
    findings = 0
    for item in report:
        require(isinstance(item, dict) and isinstance(item.get("StartLine"), int) and item["StartLine"] > 0)
        path, rule = item.get("File"), item.get("RuleID")
        require(isinstance(path, str) and isinstance(rule, str))
        require(not Path(path).is_absolute() and ".." not in Path(path).parts)
        end = item.get("EndLine")
        require(type(end) is int and end >= item["StartLine"])
        line = read_line(item.get("Commit", ""), path, item["StartLine"], end)
        key = (rule, path, hashlib.sha256(line).hexdigest())
        if key not in allowed:
            findings += 1
    return {"blocking": findings, "reviewed_synthetic": len(report) - findings}


def check_go(messages, code, version, go_version="go1.27.5"):
    require(code in (0, 3) and messages and isinstance(messages[0].get("config"), dict))
    config = messages[0]["config"]
    require(config.get("protocol_version") == "v1.0.0" and config.get("scanner_name") == "govulncheck")
    require(config.get("scanner_version") == version and config.get("scan_level") == "symbol" and config.get("scan_mode") == "source")
    require(config.get("go_version") == go_version)
    osv, findings, roots = set(), [], []
    for message in messages:
        require(len(message) == 1)
        kind, data = next(iter(message.items()))
        require(kind in {"config", "progress", "SBOM", "osv", "finding"} and isinstance(data, dict))
        if kind == "SBOM":
            require(isinstance(data.get("roots"), list) and isinstance(data.get("modules"), list) and data["modules"])
            roots += data["roots"]
        if kind == "osv":
            require(re.fullmatch(r"GO-\d{4}-\d+", data.get("id", "")) is not None)
            osv.add(data["id"])
        if kind == "finding":
            require(isinstance(data.get("trace"), list) and data["trace"] and isinstance(data["trace"][0], dict))
            findings.append(data)
    require("github.com/abhinavxd/libredesk/cmd" in roots)
    require(all(f.get("osv") in osv for f in findings))
    reachable = {f["osv"] for f in findings if f["trace"][0].get("function")}
    affected = {f["osv"] for f in findings}
    require(code != 3 or bool(reachable))
    return {"blocking": len(reachable), "affected_not_proven_reachable": len(affected - reachable)}



def pnpm_exceptions(policy, today=None):
    """One maintainer-approved, exact Zod finding; never a severity-wide waiver."""
    today = today or dt.datetime.now(dt.timezone.utc).date()
    require(set(policy) == {"version", "exceptions"} and policy["version"] == 1)
    items = policy["exceptions"]
    require(isinstance(items, list) and len(items) <= 1)
    allowed = []
    for item in items:
        require(isinstance(item, dict) and set(item) == {"scanner", "id", "package", "version", "severity", "paths", "owner", "reason", "approved", "expires", "remediation"})
        require((item["scanner"], item["id"], item["package"], item["version"], item["severity"]) ==
                ("pnpm", "GHSA-mrhx-c7xc-m3w5", "zod", "3.25.76", "high"))
        require(isinstance(item["paths"], list) and len(item["paths"]) == 2 and
                set(item["paths"]) == {".>zod", ".>@vee-validate/zod>zod"})
        require(all(isinstance(item[key], str) and item[key].strip() for key in ("owner", "reason", "remediation")))
        approved, expires = (dt.date.fromisoformat(item[key]) for key in ("approved", "expires"))
        require(approved <= today < expires <= approved + dt.timedelta(days=90))
        allowed.append(item)
    return allowed


def pnpm_exception_matches(advisory, item):
    if (advisory.get("github_advisory_id"), advisory.get("module_name"), advisory.get("severity")) != (item["id"], item["package"], item["severity"]):
        return False
    paths = set()
    for finding in advisory["findings"]:
        if not isinstance(finding, dict) or finding.get("version") != item["version"]:
            return False
        found_paths = finding.get("paths")
        if not isinstance(found_paths, list) or not found_paths or not all(isinstance(path, str) for path in found_paths):
            return False
        paths.update(found_paths)
    return paths == set(item["paths"])


def check_pnpm(report, code, allowed=None):
    require(code in (0, 1) and isinstance(report, dict) and not report.get("error"))
    metadata = report.get("metadata", {}).get("vulnerabilities")
    require(isinstance(metadata, dict) and all(type(metadata.get(s)) is int and metadata[s] >= 0 for s in ("info", "low", "moderate", "high", "critical")))
    advisories = report.get("advisories")
    require(isinstance(advisories, dict))
    counts = dict.fromkeys(("info", "low", "moderate", "high", "critical"), 0)
    reviewed_risk = 0
    for advisory in advisories.values():
        require(isinstance(advisory, dict) and advisory.get("severity") in counts)
        require(isinstance(advisory.get("findings"), list) and advisory["findings"])
        counts[advisory["severity"]] += 1
        if advisory["severity"] == "high" and any(pnpm_exception_matches(advisory, item) for item in (allowed or [])):
            require(reviewed_risk == 0)
            reviewed_risk += 1
    # Metadata counts dependency paths in some pnpm releases, not unique advisories.
    require(all((metadata[s] > 0) == (counts[s] > 0) for s in counts))
    require((code == 1) == bool(sum(counts.values())))
    return {"blocking": counts["high"] + counts["critical"] - reviewed_risk, "reviewed_risk": reviewed_risk, "moderate": counts["moderate"], "low_info": counts["low"] + counts["info"]}


def check_audit_coverage(report, package, lockfile):
    # This is the pinned pnpm 12 two-document contract, not another YAML parser.
    # pnpm parses YAML; reject missing docs or a report covering only tool setup.
    require(lockfile.startswith("---\n") and lockfile.splitlines().count("---") == 2)
    metadata = report.get("metadata", {})
    declared = set()
    for key in ("dependencies", "devDependencies", "optionalDependencies"):
        requirements = package.get(key, {})
        require(isinstance(requirements, dict))
        require(type(metadata.get(key)) is int and metadata[key] >= len(requirements))
        declared.update(requirements)
    require(type(metadata.get("totalDependencies")) is int and metadata["totalDependencies"] >= len(declared) > 0)


def command(args, cwd=None, timeout=900, env=None):
    return subprocess.run(args, cwd=cwd, env=env, text=True, capture_output=True, timeout=timeout, check=False)


def git(root, *args):
    result = command(["git", "-C", str(root), *args])
    require(result.returncode == 0)
    return result.stdout.strip()


PROTECTED = (".github/security", ".github/workflows", ".github/scripts",
             ".github/ci", ".github/CODEOWNERS", "SECURITY.md")


def verify_base(control, base):
    require(base and re.fullmatch(r"[a-f0-9]{40}", base))
    require(git(control, "rev-parse", "HEAD") == base)


def policy_changes(root, base):
    # Include both sides of renames. Never interpolate filenames into shell commands.
    result = command(["git", "-C", str(root), "diff", "--no-renames", "--name-only",
                      "-z", base, "HEAD", "--", *PROTECTED])
    require(result.returncode == 0)
    return [path for path in result.stdout.split("\0") if path]


def review_summary(root, base):
    paths = policy_changes(root, base)
    lines = ["## Security policy review", f"Base `{base}` · Candidate `{git(root, 'rev-parse', 'HEAD')}`", ""]
    if not paths:
        lines.append("No protected files changed.")
    else:
        lines.append("**Manual maintainer review required before merge. PR exceptions are not applied.**")
        for title, prefix in (("Workflows", ".github/workflows/"),
                              ("Security configuration", ".github/security/"),
                              ("Other protected files", "")):
            selected = [path for path in paths if path.startswith(prefix)]
            if selected:
                lines += ["", f"### {title}", ""]
                for path in selected:
                    # Escape control characters, HTML and Markdown delimiters.
                    safe = json.dumps(path, ensure_ascii=True)[1:-1]
                    safe = safe.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("`", "&#96;")
                    lines.append(f"- `{safe}`")
                paths = [path for path in paths if not path.startswith(prefix)]
    return "\n".join(lines) + "\n"


def scan(scanner, root, control, temporary, base=None):
    tools = json.loads((control / ".github/security/tools.json").read_text())
    if os.environ.get("GITHUB_EVENT_NAME") == "pull_request":
        verify_base(control, base)
    if scanner == "gitleaks":
        policy = json.loads((control / ".github/security/exceptions.json").read_text())
        allowed = exceptions(policy)
        info = tools[scanner]
        archive = temporary / "gitleaks.tar.gz"
        urllib.request.urlretrieve(info["url"], archive)
        require(hashlib.sha256(archive.read_bytes()).hexdigest() == info["sha256"])
        with tarfile.open(archive) as source:
            member = source.getmember("gitleaks")
            require(member.isfile())
            with source.extractfile(member) as stream:
                (temporary / "gitleaks").write_bytes(stream.read())
        binary = temporary / "gitleaks"
        binary.chmod(0o700)
        require(command([str(binary), "version"]).stdout.strip() == info["version"])
        tree = temporary / "tree"
        tree.mkdir()
        for path in git(root, "ls-files", "--cached", "--others", "--exclude-standard").splitlines():
            src = root / path
            require(src.is_file() and src.resolve().is_relative_to(root.resolve()))
            dest = tree / path
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(src, dest)
        def line(commit, path, number, end):
            require(not commit or re.fullmatch(r"[a-f0-9]{40}", commit))
            text = command(["git", "-C", str(root), "show", f"{commit}:{path}"]).stdout if commit else (tree / path).read_text()
            lines = text.splitlines()
            require(end <= len(lines))
            return "\n".join(lines[number - 1:end]).encode()
        totals = {"blocking": 0, "reviewed_synthetic": 0}
        floor = base or tools["history_floor"]
        require(re.fullmatch(r"[a-f0-9]{40}", floor) is not None)
        git(root, "merge-base", "--is-ancestor", floor, "HEAD")
        for mode, source in (("dir", tree), ("git", root)):
            report = temporary / (mode + ".json")
            args = [str(binary), mode, str(source), "--config", str(control / ".github/security/gitleaks.toml"), "--gitleaks-ignore-path", str(temporary / "empty-ignore"), "--ignore-gitleaks-allow", "--redact=100", "--no-banner", "--exit-code=10", "--report-format=json", "--report-path", str(report)]
            if mode == "git":
                args += ["--log-opts", f"{floor}..HEAD"]
            result = command(args)
            require(report.is_file())
            records = json.loads(report.read_text())
            require(isinstance(records, list))
            if mode == "dir":
                for record in records:
                    file = Path(record["File"])
                    require(file.is_absolute() and file.is_relative_to(tree))
                    record["File"] = file.relative_to(tree).as_posix()
            checked = check_gitleaks(records, result.returncode, allowed, line)
            for key in totals:
                totals[key] += checked[key]
        return totals
    if scanner == "govulncheck":
        info = tools[scanner]
        downloaded = command(["go", "mod", "download", "-json", "golang.org/x/vuln@" + info["version"]], cwd=temporary)
        require(downloaded.returncode == 0 and json.loads(downloaded.stdout).get("Sum") == info["module_sum"])
        env = os.environ.copy()
        env["GOBIN"] = str(temporary)
        installed = command(["go", "install", "golang.org/x/vuln/cmd/govulncheck@" + info["version"]], cwd=temporary, env=env)
        require(installed.returncode == 0)
        result = command([str(temporary / "govulncheck"), "-json", "./..."], cwd=root)
        project_go = re.search(r"(?m)^go (\d+\.\d+\.\d+)$", (root / "go.mod").read_text())
        require(project_go is not None)
        return check_go(objects(result.stdout), result.returncode, info["version"], "go" + project_go[1])
    require(scanner == "pnpm")
    require(command(["pnpm", "--version"]).stdout.strip() == tools["pnpm"])
    # Audit isolated copies: target .npmrc/.pnpmfile/workspace ignore policies
    # cannot suppress results or run hooks. The pinned pnpm reads both YAML docs.
    package = json.loads((root / "frontend/package.json").read_text())
    (temporary / "package.json").write_text(json.dumps({key: package[key] for key in ("name", "version", "private", "dependencies", "devDependencies", "optionalDependencies") if key in package}))
    shutil.copyfile(root / "frontend/pnpm-lock.yaml", temporary / "pnpm-lock.yaml")
    env = os.environ.copy()
    env.update(NPM_CONFIG_USERCONFIG="/dev/null", NPM_CONFIG_GLOBALCONFIG="/dev/null")
    result = command(["pnpm", "--config.manage-package-manager-versions=false", "--config.registry=https://registry.npmjs.org", "audit", "--json", "--audit-level=low"], cwd=temporary, env=env)
    report = json.loads(result.stdout)
    require(isinstance(report, dict))
    check_audit_coverage(report, package, (temporary / "pnpm-lock.yaml").read_text())
    allowed = pnpm_exceptions(json.loads((control / ".github/security/pnpm-exceptions.json").read_text()))
    return check_pnpm(report, result.returncode, allowed)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("scanner", choices=("gitleaks", "govulncheck", "pnpm", "review"))
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--control", type=Path, required=True)
    parser.add_argument("--base")
    args = parser.parse_args()
    try:
        if os.environ.get("GITHUB_ACTIONS") == "true":
            require(os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted" and os.environ.get("RUNNER_OS") == "Linux" and os.environ.get("RUNNER_ARCH") == "X64")
        if args.scanner == "review":
            verify_base(args.control, args.base)
            summary = review_summary(args.source, args.base)
            with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as stream:
                stream.write(summary)
            return 0
        with tempfile.TemporaryDirectory(prefix="pixeldesk-security-") as temporary:
            result = scan(args.scanner, args.source.resolve(), args.control.resolve(), Path(temporary), args.base)
        print(json.dumps({"scanner": args.scanner, "status": "findings" if result["blocking"] else "complete", **result}))
        if result["blocking"]:
            return 1
        if "GITHUB_OUTPUT" in os.environ:
            with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as stream:
                print(f"{args.scanner}=complete", file=stream)
        return 0
    except (ReportError, ValueError, OSError, KeyError, TypeError, subprocess.SubprocessError):
        print(json.dumps({"scanner": args.scanner, "status": "scanner_or_report_error"}))
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
