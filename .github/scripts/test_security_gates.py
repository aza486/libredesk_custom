"""Deterministic scanner contracts: no network, scanners or application processes."""
import datetime as dt
from contextlib import redirect_stdout
import hashlib
import io
import json
import os
import textwrap
import shutil
import subprocess
import tarfile
import importlib.util
import tempfile
from pathlib import Path
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("security", Path(__file__).with_name("security-gates.py"))
gate = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(gate)


def go_report(function=False):
    return [
        {"config": {"protocol_version": "v1.0.0", "scanner_name": "govulncheck", "scanner_version": "v1.11.0", "scan_level": "symbol", "scan_mode": "source", "go_version": "go1.27.5"}},
        {"SBOM": {"roots": ["github.com/abhinavxd/libredesk/cmd"], "modules": [{"path": "synthetic"}]}},
        {"osv": {"id": "GO-2026-0001"}},
        {"finding": {"osv": "GO-2026-0001", "trace": [{"module": "synthetic", **({"function": "Synthetic"} if function else {})}]}}
    ]


def pnpm_report(severity="high"):
    counts = dict.fromkeys(("info", "low", "moderate", "high", "critical"), 0)
    counts[severity] = 1
    return {"advisories": {"synthetic": {"severity": severity, "findings": [{}]}}, "metadata": {"vulnerabilities": counts}}


def zod_report(severity="high", version="3.25.76", paths=None, advisory_id="GHSA-mrhx-c7xc-m3w5", package="zod"):
    report = pnpm_report(severity)
    report["advisories"]["synthetic"].update(github_advisory_id=advisory_id, module_name=package,
        findings=[{"version": version, "paths": paths if paths is not None else [".>zod", ".>@vee-validate/zod>zod"]}])
    return report


def zod_policy():
    return json.loads((Path(__file__).parents[1] / "security/pnpm-exceptions.json").read_text())


class SecurityContracts(unittest.TestCase):
    def test_go_reachable_blocks_even_success_exit(self):
        self.assertEqual(gate.check_go(go_report(True), 0, "v1.11.0")["blocking"], 1)

    def test_go_affected_without_reachability_visible(self):
        self.assertEqual(gate.check_go(go_report(), 0, "v1.11.0")["affected_not_proven_reachable"], 1)

    def test_go_incomplete_unknown_or_failed_scanner_rejected(self):
        for report, code in (([], 0), (go_report()[1:], 0), (go_report()[:1], 0), (go_report(), 2), (go_report() + [{"error": {"body": "SYNTHETIC_SECRET"}}], 0)):
            with self.subTest(code=code), self.assertRaises(gate.ReportError):
                gate.check_go(report, code, "v1.11.0")

    def test_go_wrong_toolchain_or_version_rejected(self):
        for key in ("scanner_name", "scanner_version", "go_version", "scan_level", "scan_mode", "protocol_version"):
            report = go_report()
            report[0]["config"][key] = "SYNTHETIC_WRONG"
            with self.subTest(key=key), self.assertRaises(gate.ReportError):
                gate.check_go(report, 0, "v1.11.0")

    def test_pnpm_high_and_critical_block_dev_and_optional_equally(self):
        for severity in ("high", "critical"):
            self.assertEqual(gate.check_pnpm(pnpm_report(severity), 1)["blocking"], 1)
        self.assertEqual(gate.check_pnpm(pnpm_report("moderate"), 1)["blocking"], 0)

    def test_pnpm_errors_invalid_counts_and_hidden_advisories_fail(self):
        for report, code in (({}, 0), (pnpm_report(), 0), (pnpm_report(), 2), ({"error": {"code": "SYNTHETIC_NETWORK"}}, 1)):
            with self.subTest(code=code), self.assertRaises(gate.ReportError):
                gate.check_pnpm(report, code)
        report = pnpm_report()
        report["advisories"] = {}
        with self.assertRaises(gate.ReportError):
            gate.check_pnpm(report, 1)

    def test_exact_zod_exception_is_visible_and_other_highs_and_criticals_block(self):
        allowed = gate.pnpm_exceptions(zod_policy(), dt.date(2026, 12, 16))
        result = gate.check_pnpm(zod_report(), 1, allowed)
        self.assertEqual((result["blocking"], result["reviewed_risk"]), (0, 1))
        self.assertEqual(gate.check_pnpm(zod_report(), 1)["blocking"], 1)
        for severity in ("high", "critical"):
            with self.subTest(severity=severity):
                report = zod_report()
                other = zod_report(severity, advisory_id="GHSA-synthetic-other")
                report["advisories"]["other"] = other["advisories"]["synthetic"]
                report["metadata"]["vulnerabilities"][severity] += 1
                result = gate.check_pnpm(report, 1, allowed)
                self.assertEqual((result["blocking"], result["reviewed_risk"]), (1, 1))

    def test_zod_version_package_severity_id_and_path_changes_never_match(self):
        allowed = gate.pnpm_exceptions(zod_policy(), dt.date(2026, 12, 16))
        for changes in ({"version":"3.25.77"}, {"package":"synthetic-other"},
                        {"severity":"critical"}, {"advisory_id":"GHSA-synthetic-other"},
                        {"paths":[".>zod"]}, {"paths":[".>zod", ".>@vee-validate/zod>zod", ".>new>zod"]}):
            with self.subTest(changes=changes):
                result = gate.check_pnpm(zod_report(**changes), 1, allowed)
                self.assertEqual((result["blocking"], result["reviewed_risk"]), (1, 0))
        duplicate = zod_report()
        duplicate["advisories"]["duplicate"] = duplicate["advisories"]["synthetic"]
        duplicate["metadata"]["vulnerabilities"]["high"] = 2
        with self.assertRaises(gate.ReportError):
            gate.check_pnpm(duplicate, 1, allowed)
        report = zod_report()
        report["advisories"]["synthetic"]["findings"].append({"version":"4.5.0", "paths":[".>other>zod"]})
        self.assertEqual(gate.check_pnpm(report, 1, allowed)["blocking"], 1)

    def test_zod_expiry_invalid_scope_duplicate_and_unbounded_policy_fail_closed(self):
        today = dt.date(2026, 12, 16)
        for changes in ({"expires":"2026-12-16"}, {"expires":"2027-06-01"},
                        {"approved":"2026-12-17"}, {"package":"*"}, {"version":"3.*"},
                        {"severity":"critical"}, {"id":"*"}, {"paths":["*"]},
                        {"owner":""}, {"reason":""}, {"remediation":""}):
            policy = zod_policy()
            policy["exceptions"][0].update(changes)
            with self.subTest(changes=changes), self.assertRaises((gate.ReportError, ValueError)):
                gate.pnpm_exceptions(policy, today)
        with self.assertRaises(gate.ReportError):
            gate.pnpm_exceptions(zod_policy(), dt.date(2027, 3, 1))
        policy = zod_policy()
        policy["exceptions"] *= 2
        with self.assertRaises(gate.ReportError):
            gate.pnpm_exceptions(policy, today)
        self.assertEqual(gate.pnpm_exceptions({"version":1,"exceptions":[]}, today), [])

    def test_zod_exception_never_hides_broken_reports_or_scanner_failures(self):
        allowed = gate.pnpm_exceptions(zod_policy(), dt.date(2026, 12, 16))
        for report, code in (({}, 0), (zod_report(), 0), (zod_report(), 2), ({"error":"SYNTHETIC_FAILURE"}, 1)):
            with self.subTest(code=code), self.assertRaises(gate.ReportError):
                gate.check_pnpm(report, code, allowed)
        result = gate.check_pnpm(pnpm_report("moderate"), 1, allowed)
        self.assertEqual((result["blocking"], result["moderate"], result["reviewed_risk"]), (0, 1, 0))

    def test_trusted_pnpm_scan_loads_exception_without_changing_raw_audit(self):
        with tempfile.TemporaryDirectory(prefix="pixeldesk-zod-contract-") as temporary:
            base = Path(temporary)
            root, control, work = (base / name for name in ("source", "control", "work"))
            (root / "frontend").mkdir(parents=True)
            (control / ".github/security").mkdir(parents=True)
            work.mkdir()
            (control / ".github/security/tools.json").write_text('{"pnpm":"12.18.0"}')
            (control / ".github/security/pnpm-exceptions.json").write_text(json.dumps(zod_policy()))
            (root / "frontend/package.json").write_text('{"dependencies":{"zod":"3.25.76"}}')
            (root / "frontend/pnpm-lock.yaml").write_text("---\nlockfileVersion: '9.0'\n---\nlockfileVersion: '9.0'\n")
            report = zod_report()
            report["metadata"].update(dependencies=1, devDependencies=0, optionalDependencies=0, totalDependencies=1)
            commands = []
            def run(args, **kwargs):
                commands.append(args)
                return subprocess.CompletedProcess(args, 0 if "--version" in args else 1,
                    "12.18.0\n" if "--version" in args else json.dumps(report), "")
            validate = gate.pnpm_exceptions
            with patch.object(gate, "command", side_effect=run), patch.object(gate, "pnpm_exceptions", side_effect=lambda policy: validate(policy, dt.date(2026, 12, 16))), patch.dict(gate.os.environ, {"GITHUB_EVENT_NAME":"push"}):
                result = gate.scan("pnpm", root, control, work)
                self.assertEqual((result["blocking"], result["reviewed_risk"]), (0, 1))
            # Even a new waiver in the candidate must not authorize its own finding.
            (root / ".github/security").mkdir(parents=True)
            (root / ".github/security/pnpm-exceptions.json").write_text(json.dumps(zod_policy()))
            (control / ".github/security/pnpm-exceptions.json").write_text('{"version":1,"exceptions":[]}')
            with patch.object(gate, "command", side_effect=run), patch.object(gate, "git", return_value="a"*40) as git, patch.dict(gate.os.environ, {"GITHUB_EVENT_NAME": "pull_request"}):
                result = gate.scan("pnpm", root, control, work, "a"*40)
                git.assert_called_once_with(control, "rev-parse", "HEAD")
                self.assertEqual((result["blocking"], result["reviewed_risk"]), (1, 0))
            self.assertTrue(any("--audit-level=low" in args for args in commands))
            self.assertFalse(any("--ignore" in arg for args in commands for arg in args))

    def test_expired_broad_duplicate_or_unbounded_exceptions_fail(self):
        today = dt.date(2026, 12, 15)
        item = {"scanner": "gitleaks", "id": "synthetic", "path": "test.go", "line_sha256": "a" * 64, "reason": "synthetic fixed fixture", "expires": "2027-01-01"}
        self.assertTrue(gate.exceptions({"version": 1, "exceptions": [item]}, today))
        for change in ({"expires": "2026-12-15"}, {"expires": "2028-01-01"}, {"path": "../secret"}, {"scanner": "all"}, {"reason": ""}, {"line_sha256": "*"}):
            with self.subTest(change=change), self.assertRaises((gate.ReportError, ValueError)):
                gate.exceptions({"version": 1, "exceptions": [{**item, **change}]}, today)
        with self.assertRaises(gate.ReportError):
            gate.exceptions({"version": 1, "exceptions": [item, item]}, today)

    def test_gitleaks_exact_content_only_and_findings_not_exit_alone(self):
        line = b"SYNTHETIC_KEY_PLACEHOLDER"
        report = [{"StartLine": 1, "EndLine": 1, "File": "test.go", "RuleID": "synthetic"}]
        key = ("synthetic", "test.go", hashlib.sha256(line).hexdigest())
        self.assertEqual(gate.check_gitleaks(report, 10, {key}, lambda *a: line)["blocking"], 0)
        self.assertEqual(gate.check_gitleaks(report, 10, {key}, lambda *a: b"SYNTHETIC_CHANGED")["blocking"], 1)
        for code in (0, 1, 2):
            with self.assertRaises(gate.ReportError):
                gate.check_gitleaks(report, code, set(), lambda *a: line)

    def test_pr_changes_are_reviewed_without_applying_candidate_policy(self):
        for paths in ("", ".github/workflows/release.yml", ".github/security/exceptions.json",
                      ".github/scripts/a\0.github/ci/b\0.github/CODEOWNERS\0SECURITY.md"):
            diff = subprocess.CompletedProcess([], 0, paths, "")
            with self.subTest(paths=paths), patch.object(gate, "command", return_value=diff) as cmd, patch.object(gate, "git", return_value="b"*40):
                summary = gate.review_summary(Path("source"), "a"*40)
                self.assertIn("--no-renames", cmd.call_args.args[0])
                self.assertEqual("Manual maintainer review" in summary, bool(paths))
                self.assertEqual("### Workflows" in summary, "workflows" in paths)
                self.assertEqual("### Security configuration" in summary, "/security/" in paths)
                for path in paths.split("\0"):
                    self.assertIn(path, summary)

    def test_review_escapes_titles_and_rejects_failed_diff(self):
        filename = ".github/scripts/a`\n## Fake <img>\0"
        with patch.object(gate, "command", return_value=subprocess.CompletedProcess([], 0, filename, "")), patch.object(gate, "git", return_value="b"*40):
            result = gate.review_summary(Path("source"), "a"*40)
            self.assertNotIn("\n## Fake", result)
            self.assertNotIn("<img>", result)
        with patch.object(gate, "command", return_value=subprocess.CompletedProcess([], 2, "", "")), self.assertRaises(gate.ReportError):
            gate.policy_changes(Path("source"), "a"*40)

    def test_pr_rejects_wrong_control_checkout(self):
        with patch.object(gate, "git", return_value="b"*40), self.assertRaises(gate.ReportError):
            gate.verify_base(Path("trusted"), "a"*40)

    def test_required_runs_actual_shell_and_rejects_missing_or_skipped_scanners(self):
        workflow = (Path(__file__).parents[1] / "workflows/security.yml").read_text()
        script = workflow.split("  required:\n")[1].split("        run: |\n")[1]
        complete = dict(SCANNERS="success", GITLEAKS="complete", GOVULNCHECK="complete", PNPM="complete")
        for key in complete:
            for status in ("", "skipped", "failure", "cancelled", complete[key]):
                with self.subTest(key=key, status=status):
                    result = subprocess.run(["bash", "-ec", script], env={**complete, key: status})
                    self.assertEqual(result.returncode == 0, status == complete[key])

    def test_only_clean_evaluated_reports_emit_scanner_receipts(self):
        for scanner in ("gitleaks", "govulncheck", "pnpm"):
            for report, expected in (({"blocking": 0}, 0), ({"blocking": 1}, 1), ({}, 2)):
                with self.subTest(scanner=scanner, report=report), tempfile.TemporaryDirectory() as tmp:
                    output = Path(tmp) / "outputs"
                    argv = ["security-gates.py", scanner, "--source", tmp, "--control", tmp]
                    with patch("sys.argv", argv), patch.object(gate, "scan", return_value=report), patch.dict(gate.os.environ, {"GITHUB_OUTPUT": str(output)}), redirect_stdout(io.StringIO()):
                        self.assertEqual(gate.main(), expected)
                    self.assertEqual(output.read_text() if output.exists() else "",
                                     f"{scanner}=complete\n" if not expected else "")

    def test_stream_truncation_or_non_objects_fail(self):
        for text in ('{"config":', '[]'):
            with self.assertRaises((ValueError, gate.ReportError)):
                gate.objects(text)

    def test_security_workflow_is_independent_and_fails_closed(self):
        workflow = (Path(__file__).parents[1] / "workflows/security.yml").read_text()
        self.assertIn("scanner: [gitleaks, govulncheck, pnpm]", workflow)
        self.assertIn("fail-fast: false", workflow)
        self.assertIn("contents: read", workflow)
        self.assertIn('test "$SCANNERS" = success', workflow)
        self.assertIn("if: always()", workflow)
        for forbidden in ("pull_request_target:", "continue-on-error:", "secrets.", "upload-artifact@"):
            self.assertNotIn(forbidden, workflow)

    def test_intermediate_history_finding_blocks_despite_clean_current_tree(self):
        with tempfile.TemporaryDirectory(prefix="pixeldesk-secret-contract-") as temporary:
            base = Path(temporary)
            root, control, work = (base / name for name in ("source", "control", "work"))
            for path in (root, control / ".github/security", work):
                path.mkdir(parents=True)
            (root / "synthetic.txt").write_text("synthetic clean current file")
            archive = base / "verified.tar.gz"
            with tarfile.open(archive, "w:gz") as stream:
                member = tarfile.TarInfo("gitleaks")
                payload = b"synthetic scanner; never executed"
                member.size = len(payload)
                stream.addfile(member, io.BytesIO(payload))
            tools = {"gitleaks": {"version": "8.30.1", "url": "https://synthetic.invalid/never-fetched", "sha256": hashlib.sha256(archive.read_bytes()).hexdigest()}, "history_floor": "a" * 40}
            (control / ".github/security/tools.json").write_text(json.dumps(tools))
            (control / ".github/security/exceptions.json").write_text('{"version":1,"exceptions":[]}')
            calls = []
            def run(args, **kwargs):
                calls.append(args)
                if args[-1] == "version":
                    return subprocess.CompletedProcess(args, 0, "8.30.1", "")
                if args[0] == "git":
                    return subprocess.CompletedProcess(args, 0, "SYNTHETIC_INTERMEDIATE_SECRET", "")
                records = [] if args[1] == "dir" else [{"File":"synthetic.txt", "RuleID":"synthetic", "StartLine":1, "EndLine":1, "Commit":"b" * 40}]
                Path(args[args.index("--report-path") + 1]).write_text(json.dumps(records))
                return subprocess.CompletedProcess(args, 10 if records else 0, "", "")
            def git(_root, *args):
                if args[0] == "ls-files": return "synthetic.txt"
                self.assertEqual(args, ("merge-base", "--is-ancestor", "a" * 40, "HEAD"))
                return ""
            with patch.object(gate, "command", side_effect=run), patch.object(gate, "git", side_effect=git), patch.object(gate.urllib.request, "urlretrieve", side_effect=lambda url, target: shutil.copyfile(archive, target)), patch.dict(gate.os.environ, {"GITHUB_EVENT_NAME":"push"}):
                self.assertEqual(gate.scan("gitleaks", root, control, work)["blocking"], 1)
            self.assertTrue(any("a" * 40 + "..HEAD" in args for args in calls))
            self.assertTrue(any("--ignore-gitleaks-allow" in args for args in calls))

    def test_scanner_exception_output_never_contains_private_raw_error(self):
        sink = io.StringIO()
        argv = ["security-gates.py", "pnpm", "--source", "/synthetic", "--control", "/synthetic"]
        with patch("sys.argv", argv), patch.object(gate, "scan", side_effect=ValueError("SYNTHETIC_SECRET_HEADER_BODY")), redirect_stdout(sink):
            self.assertEqual(gate.main(), 2)
        self.assertNotIn("SYNTHETIC_SECRET_HEADER_BODY", sink.getvalue())
        self.assertEqual(json.loads(sink.getvalue())["status"], "scanner_or_report_error")

    def test_pnpm_requires_both_documents_and_full_dependency_class_coverage(self):
        package = {"dependencies":{"synthetic-app":"1"}, "devDependencies":{"synthetic-tests":"1"}, "optionalDependencies":{"synthetic-native":"1"}}
        report = {"metadata":{"dependencies":1,"devDependencies":1,"optionalDependencies":1,"totalDependencies":3}}
        lock = "---\nlockfileVersion: '9.0'\n---\nlockfileVersion: '9.0'\n"
        gate.check_audit_coverage(report, package, lock)
        for incomplete in (lock.split("---",2)[0], lock.replace("---\n", "", 1)):
            with self.assertRaises(gate.ReportError):
                gate.check_audit_coverage(report, package, incomplete)
        for key in report["metadata"]:
            with self.subTest(key=key), self.assertRaises(gate.ReportError):
                gate.check_audit_coverage({"metadata":{**report["metadata"], key:0}}, package, lock)


class MigrationContracts(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        workflow = (Path(__file__).parents[1] / "workflows/security-migration.yml").read_text()
        cls.workflow = workflow
        cls.digest = workflow.split("  DRIVER_HASH: ")[1].splitlines()[0]
        prepare, evaluate, final = workflow.split("        run: |\n")[1:]
        cls.final = textwrap.dedent(final)
        cls.control = {"__name__": "contract"}
        for block in (prepare, evaluate):
            code = textwrap.dedent(block.split("\n      - name:")[0].split("\n  migration:")[0])
            exec(compile(code, "security-migration.yml", "exec"), cls.control)

    def test_migration_contract(self):
        for required in ("fail-fast: false", "scanner: [gitleaks, govulncheck, pnpm]",
                         "contents: read", "if: always()", "ref: ${{ github.sha }}",
                         "ref: ${{ github.event.pull_request.base.sha }}", "trusted/.github/scripts/security-gates.py",
                         "capture_output=True", 'env.pop("GITHUB_OUTPUT")'):
            self.assertIn(required, self.workflow)
        for forbidden in ("pull_request_target", "workflow_dispatch", "push:", "write", "secrets.",
                          "continue-on-error", "source/.github/scripts"):
            self.assertNotIn(forbidden, self.workflow.replace(".write_bytes", ""))

    def test_candidate(self):
        base, head, merge = "257dc79b63d85e527c04e5df378cabbe2dbc7888", "a"*40, "b"*40
        raw = b"".join(f":100644 100644 abc def M\0.github/{path}\0".encode() for path in
                       ("scripts/security-gates.py", "scripts/test_security_gates.py", "workflows/security.yml"))
        raw += b":000000 100644 000 def A\0.github/workflows/security-migration.yml\0"
        verify = self.control["verify"]
        with patch.dict(self.control):
            with patch.object(subprocess, "check_output", side_effect=[
                base.encode(), f"{merge} {base} {head}".encode(), b"false\n", b"", b"false\n", b"", raw, raw
            ]):
                verify(base, head, merge)
            with self.assertRaises(SystemExit):
                verify(head, head, merge)
            with patch.object(subprocess, "check_output", return_value=head.encode()), self.assertRaises(SystemExit):
                verify(base, head, merge)
        for bad in (raw + b":000000 100644 000 def A\0extra\0",
                    raw.replace(b"scripts/security-gates.py", b"security/pnpm-exceptions.json"),
                    raw.replace(b"100644 ", b"120000 "), raw.replace(b" M", b" D"),
                    raw.replace(b" M", b" R"), raw.replace(b"100644", b"100755")):
            with self.assertRaises(SystemExit):
                self.control["check_diff"](bad)

    def test_transform_rejects_drift(self):
        call = b"        policy_changes(root, base)\n"
        for data in (b"", call * 2, b"changed parser\n" + call):
            with self.assertRaises(SystemExit):
                self.control["transform"](data)

    def test_result_contract(self):
        validate = self.control["validate"]
        report = dict(scanner="pnpm", blocking=0, status="complete", reviewed_risk=1, moderate=2, low_info=0)
        self.assertEqual(validate("pnpm", json.dumps(report), 0), report)
        for delta in ({"blocking": False}, {"blocking": 1}, {"status": "error"}, {"reviewed_risk": 2},
                      {"scanner": "gitleaks"}, {"extra": "raw"}, {"moderate": -1}):
            with self.assertRaises(ValueError):
                validate("pnpm", json.dumps(report | delta), 0)
        for data, code in (("", 0), ("{}", 0), (json.dumps(report), 2)):
            with self.assertRaises(ValueError):
                validate("pnpm", data, code)

    def test_final_receipts(self):
        repo = "aza486/libredesk_custom"
        env = dict(GITHUB_EVENT_NAME="pull_request", GITHUB_BASE_REF="main", GITHUB_REPOSITORY=repo,
                   HEAD_REPO=repo, GITHUB_HEAD_REF="feature/security-policy-migration", SCANNERS="success",
                   GITHUB_STEP_SUMMARY=os.devnull, BASE="1"*40, PR_HEAD="2"*40, GITHUB_SHA="3"*40,
                   DRIVER_HASH=self.digest)
        for name in ("gitleaks", "govulncheck", "pnpm"):
            env[name.upper()] = f"complete:{name}:{env['BASE']}:{env['PR_HEAD']}:{env['GITHUB_SHA']}:{self.digest}"
        def run(values):
            return subprocess.run(["bash", "-c", self.final], env=values, capture_output=True).returncode
        self.assertEqual(run(env), 0)
        for delta in ({"HEAD_REPO": "fork/repo"}, {"GITHUB_HEAD_REF": "other"}, {"SCANNERS": "skipped"},
                      {"SCANNERS": "failure"}, {"GITLEAKS": ""}, {"GOVULNCHECK": env["PNPM"]},
                      {"PNPM": "complete"}, {"GITHUB_SHA": "4"*40}, {"DRIVER_HASH": "bad"}):
            self.assertNotEqual(run(env | delta), 0)


if __name__ == "__main__":
    unittest.main()
