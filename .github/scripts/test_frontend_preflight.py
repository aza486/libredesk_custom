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

    def test_repair_uses_only_unique_known_packages(self):
        calls = []
        preflight.repair([("a", "libnss3"), ("b", "libnss3"), ("unrepairable", None)],
                         run=lambda args, **kwargs: calls.append((args, kwargs)))
        self.assertEqual(len(calls), 2)
        self.assertEqual(calls[1][0], ["sudo", "-n", "apt-get", "install", "-y", "--no-install-recommends", "libnss3"])
        self.assertTrue(all(call[1]["check"] and call[1]["timeout"] == 180 for call in calls))
        calls.clear()
        preflight.repair([("unrepairable", None)], run=lambda *a, **k: calls.append(a))
        self.assertEqual(calls, [])


if __name__ == "__main__":
    unittest.main()
