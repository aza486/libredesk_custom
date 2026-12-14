"""Synthetic preflight contracts: never probe host libraries, Docker or apt."""
import tempfile
from pathlib import Path
import unittest
from types import SimpleNamespace
import importlib.util
spec = importlib.util.spec_from_file_location("frontend_runner_preflight", Path(__file__).with_name("frontend-runner-preflight.py"))
preflight = importlib.util.module_from_spec(spec)
spec.loader.exec_module(preflight)


class PreflightContracts(unittest.TestCase):
    def test_binary_check_collects_all_missing_libraries_without_raw_errors(self):
        result = SimpleNamespace(returncode=0, stdout="libA.so => not found\nlibB.so => not found\n")
        problems = preflight.binary_problems("/synthetic/Cypress", run=lambda *a, **k: result)
        self.assertEqual(problems, [("Cypress shared library: libA.so", None),
                                    ("Cypress shared library: libB.so", None)])

    def test_binary_check_rejects_failed_ldd(self):
        result = SimpleNamespace(returncode=1, stdout="SYNTHETIC diagnostic")
        self.assertEqual(preflight.binary_problems("/synthetic/Cypress", run=lambda *a, **k: result),
                         [("Cypress native linkage check failed", None)])

    def test_quality_does_not_probe_browser_or_optional_renderer(self):
        def forbidden(*args):
            self.fail("No native libraries belong to the quality preflight")
        self.assertEqual(preflight.collect("quality", which=lambda _: "/synthetic/tool",
                                          find=forbidden, load=forbidden), [])
        self.assertEqual(preflight.QUALITY_TOOLS["shellcheck"], "shellcheck")
        self.assertNotIn("shellcheck", preflight.RUNTIME_TOOLS)

    def test_all_missing_runtime_requirements_are_collected(self):
        problems = preflight.collect("runtime", which=lambda _: None, find=lambda _: None)
        self.assertEqual(len(problems), len(preflight.COMMON_TOOLS | preflight.RUNTIME_TOOLS)
                         + len(preflight.CYPRESS_LIBRARIES))
        self.assertNotIn("rsvg-2", preflight.CYPRESS_LIBRARIES)
        self.assertNotIn("unzip", preflight.RUNTIME_TOOLS)
        self.assertIn(("tool: docker", None), problems)

    def test_present_and_transitively_unloadable_libraries(self):
        def load(name):
            if name == "gtk-3":
                raise OSError("SYNTHETIC missing transitive library")
        problems = preflight.collect("runtime", which=lambda _: "/synthetic/tool",
                                     find=lambda name: name, load=load)
        self.assertEqual(problems, [("library: gtk-3 (missing or unloadable)", "libgtk-3-0t64")])

    def test_local_execution_is_rejected_before_os_metadata(self):
        with self.assertRaises(SystemExit):
            preflight.require_hosted_runner(environ={}, os_release=Path("/does-not-exist"))

    def test_only_hosted_ubuntu_2404_is_accepted(self):
        env = {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted",
               "RUNNER_OS": "Linux", "RUNNER_ARCH": "X64"}
        with tempfile.TemporaryDirectory() as directory:
            metadata = Path(directory) / "os-release"
            metadata.write_text('ID=ubuntu\nVERSION_ID="24.04"\n')
            preflight.require_hosted_runner(env, lambda: "Linux", lambda: "x86_64", metadata)
            metadata.write_text('ID=ubuntu\nVERSION_ID="26.04"\n')
            with self.assertRaises(SystemExit):
                preflight.require_hosted_runner(env, lambda: "Linux", lambda: "x86_64", metadata)

    SOURCE = """Types: deb
URIs: mirror+file:/etc/apt/apt-mirrors.txt
Suites: noble noble-updates noble-backports noble-security
Components: main restricted universe multiverse
Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg
"""

    def repair_fixture(self, problems, run, guard=lambda: None):
        with tempfile.TemporaryDirectory() as directory:
            source, key = Path(directory) / "ubuntu.sources", Path(directory) / "keyring"
            source.write_text(self.SOURCE)
            key.touch()
            preflight.repair(problems, run=run, guard=guard, sources=source, keyring=key, sleep=lambda _: None)

    def test_repair_uses_identical_isolated_sources_and_unique_known_packages(self):
        calls = []
        def run(args, **kwargs):
            calls.append((args, kwargs))
            if args[2] == "apt-get":
                source = next(v.split("=", 1)[1] for v in args if v.startswith("Dir::Etc::sourcelist="))
                text = Path(source).read_text()
                self.assertNotIn("mirror+file", text)
                self.assertIn("https://archive.ubuntu.com/ubuntu/", text)
                self.assertIn("https://security.ubuntu.com/ubuntu/", text)
                self.assertIn("Signed-By: " + preflight.UBUNTU_KEYRING, text)
                parts = next(v.split("=", 1)[1] for v in args if v.startswith("Dir::Etc::sourceparts="))
                self.assertEqual(list(Path(parts).iterdir()), [])
            return SimpleNamespace(returncode=0)
        self.repair_fixture([("a", "libnss3"), ("b", "libnss3"), ("unrepairable", None)], run)
        self.assertEqual(len(calls), 3)  # update, install, scoped cleanup
        update, install = calls[0][0], calls[1][0]
        self.assertEqual(update[:-1], install[:-4])
        self.assertEqual(install[-4:], ["install", "-y", "--no-install-recommends", "libnss3"])
        self.assertTrue(any(v.startswith("Dir::Etc::sourceparts=/") for v in update))
        self.assertTrue(any(v.startswith("Dir::State::lists=/") for v in update))
        self.assertIn("APT::Update::Error-Mode=any", update)
        self.assertIn("APT::Get::AllowUnauthenticated=false", install)
        self.assertNotIn("--allow-unauthenticated", install)
        calls.clear()
        preflight.repair([("unrepairable", None)], run=lambda *a, **k: calls.append(a))
        self.assertEqual(calls, [])

    def test_sources_accept_official_deb822_and_reject_untrusted_options(self):
        for uri in ["https://archive.ubuntu.com/ubuntu/", "http://azure.archive.ubuntu.com/ubuntu",
                    "http://us-east-2.ec2.archive.ubuntu.com/ubuntu", "mirror+file:/etc/apt/apt-mirrors.txt"]:
            self.assertIn("Architectures: amd64", preflight.ubuntu_sources(self.SOURCE.replace("mirror+file:/etc/apt/apt-mirrors.txt", uri)))
        for change in ["URIs: https://packages.microsoft.com/ubuntu", "URIs: https://archive.ubuntu.com.evil.invalid/ubuntu",
                       "Signed-By: /synthetic/other-key", "Trusted: yes", "Allow-Insecure: yes",
                       "Architectures: arm64", "Types: deb-src", "Suites: noble", "Components: main", "Enabled: no"]:
            key = change.split(":")[0]
            lines = [line for line in self.SOURCE.splitlines() if not line.startswith(key + ":")]
            with self.subTest(change=change), self.assertRaises(ValueError):
                preflight.ubuntu_sources("\n".join(lines + [change]))
        with self.assertRaises(ValueError):
            preflight.ubuntu_sources(self.SOURCE + "URIs: https://archive.ubuntu.com/ubuntu\n")
        with self.assertRaises(ValueError):
            preflight.ubuntu_sources("")

    def test_repair_rejects_non_allowlisted_packages_before_any_command(self):
        calls = []
        with self.assertRaises(SystemExit):
            self.repair_fixture([("synthetic", "unapproved-package")], lambda *a, **k: calls.append(a))
        self.assertEqual(calls, [])

    def test_direct_repair_rejects_local_execution_before_source_read_or_command(self):
        calls = []
        def guard():
            preflight.require_hosted_runner(environ={}, os_release=Path("/does-not-exist"))
        with self.assertRaises(SystemExit):
            self.repair_fixture([("synthetic", "libnotify4")], lambda *a, **k: calls.append(a), guard)
        self.assertEqual(calls, [])

    def test_only_identified_transient_acquisition_errors_retry_with_bound(self):
        calls, pauses = [], []
        def run(args, **kwargs):
            calls.append(args)
            return SimpleNamespace(returncode=100 if len(calls) < 3 else 0,
                                   stdout="", stderr="Temporary failure resolving SYNTHETIC")
        preflight.apt_call(["synthetic"], run, pauses.append)
        self.assertEqual((len(calls), pauses), (3, [2, 4]))
        calls.clear()
        with self.assertRaises(SystemExit):
            preflight.apt_call(["synthetic"], lambda *a, **k: SimpleNamespace(returncode=100, stdout="", stderr="503 Service Unavailable"), lambda _: calls.append(1))
        self.assertEqual(len(calls), 2)

    def test_permanent_or_unknown_errors_are_never_retried_or_ignored(self):
        for detail in ["403 Forbidden", "NO_PUBKEY", "not signed", "Hash Sum mismatch", "unknown SYNTHETIC", "403 Temporary failure resolving"]:
            calls = []
            def run(args, **kwargs):
                calls.append(args)
                return SimpleNamespace(returncode=100, stdout="", stderr=detail)
            with self.subTest(detail=detail), self.assertRaises(SystemExit):
                preflight.apt_call(["synthetic"], run, lambda _: self.fail("No permanent retry"))
            self.assertEqual(len(calls), 1)

    def test_failed_update_prevents_install_but_always_cleans_private_lists(self):
        calls = []
        def run(args, **kwargs):
            calls.append(args)
            return SimpleNamespace(returncode=100, stdout="", stderr="403 Forbidden")
        with self.assertRaises(SystemExit):
            self.repair_fixture([("synthetic", "libnotify4")], run)
        self.assertEqual(len(calls), 2)
        self.assertEqual(calls[-1][:5], ["sudo", "-n", "rm", "-rf", "--"])
        self.assertNotIn("install", calls[0])

    def test_invalid_source_and_missing_key_fail_before_apt(self):
        calls = []
        with tempfile.TemporaryDirectory() as directory:
            source, key = Path(directory) / "ubuntu.sources", Path(directory) / "missing-key"
            source.write_text(self.SOURCE)
            with self.assertRaises(SystemExit):
                preflight.repair([("synthetic", "libnotify4")], guard=lambda: None, sources=source,
                                 keyring=key, run=lambda *a, **k: calls.append(a))
            key.touch()
            source.write_text(self.SOURCE + "Trusted: yes\n")
            with self.assertRaises(SystemExit):
                preflight.repair([("synthetic", "libnotify4")], guard=lambda: None, sources=source,
                                 keyring=key, run=lambda *a, **k: calls.append(a))
        self.assertEqual(calls, [])

    def test_full_profile_is_rechecked_after_repair_and_remaining_failures_block(self):
        from unittest.mock import patch
        for remaining in [[], [("tool: node", None)]]:
            with self.subTest(remaining=remaining), patch.object(preflight, "require_hosted_runner"), \
                    patch.object(preflight, "repair") as repair, \
                    patch.object(preflight, "collect", side_effect=[[("library: notify", "libnotify4")], remaining]) as collect, \
                    patch.object(preflight, "check_runtime_paths", return_value=[]), \
                    patch("sys.argv", ["preflight", "runtime", "--install-missing"]):
                if remaining:
                    with self.assertRaises(SystemExit):
                        preflight.main()
                else:
                    preflight.main()
                self.assertEqual(collect.call_args_list, [unittest.mock.call("runtime"), unittest.mock.call("runtime")])
                repair.assert_called_once()

    def test_timeout_and_unknown_subprocess_failure_never_retry(self):
        import subprocess
        calls = []
        def run(*args, **kwargs):
            calls.append(args)
            raise subprocess.TimeoutExpired("synthetic", 180)
        with self.assertRaises(SystemExit):
            preflight.apt_call(["synthetic"], run, lambda _: self.fail("No timeout retry"))
        self.assertEqual(len(calls), 1)


if __name__ == "__main__":
    unittest.main()
