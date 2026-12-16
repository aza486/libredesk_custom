"""Deterministic scanner contracts: no network, scanners or application processes."""
import datetime as dt
from contextlib import redirect_stdout
import hashlib
import io
import json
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

    def test_pr_policy_changes_cannot_approve_themselves(self):
        with patch.object(gate, "git", return_value=".github/security/exceptions.json"), self.assertRaises(gate.ReportError):
            gate.policy_changes(Path("/synthetic"), "a" * 40)
        with patch.object(gate, "git", return_value=""):
            gate.policy_changes(Path("/synthetic"), "a" * 40)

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


if __name__ == "__main__":
    unittest.main()
