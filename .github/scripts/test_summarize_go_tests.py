"""Pure synthetic streams for the existing Go result gate; no Go/DB processes."""
from contextlib import redirect_stdout
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location("go_summary", Path(__file__).with_name("summarize-go-tests.py"))
gate = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(gate)
ROLE = (gate.MODULE + "/cmd", "TestValidateAgentRequestEmptyRolesSlice")
EXPORT = (gate.MODULE + "/internal/conversation", "TestServiceWorkflowRegistryQueryMatchesLocalExport")


def event(action, key):
    return {"Action": action, "Package": key[0], "Test": key[1]}


class GoResultGateTests(unittest.TestCase):
    def run_stream(self, events):
        output = io.StringIO()
        with tempfile.TemporaryDirectory(prefix="pixeldesk-go-summary-") as temporary:
            path = Path(temporary) / "synthetic.jsonl"
            path.write_text("\n".join(json.dumps(item) for item in events))
            with patch.object(gate, "required_tests", return_value={ROLE}), patch.dict(gate.os.environ, {"GITHUB_ACTIONS": "false"}), redirect_stdout(output):
                failed = gate.summarize("general", path)
        return failed, output.getvalue()

    def completed(self):
        return [event("run", ROLE), event("pass", ROLE), {"Action": "pass", "Package": ROLE[0]}]

    def test_reactivated_role_regression_passes(self):
        self.assertNotIn(ROLE, gate.KNOWN_SKIPS)
        self.assertFalse(self.run_stream(self.completed())[0])

    def test_role_regression_may_no_longer_skip(self):
        events = [event("run", ROLE), event("skip", ROLE), {"Action": "pass", "Package": ROLE[0]}]
        self.assertTrue(self.run_stream(events)[0])

    def test_optional_private_export_skip_remains(self):
        self.assertIn(EXPORT, gate.KNOWN_SKIPS)
        events = self.completed() + [event("run", EXPORT), event("skip", EXPORT), {"Action": "pass", "Package": EXPORT[0]}]
        self.assertFalse(self.run_stream(events)[0])

    def test_unknown_skip_or_missing_regression_fails(self):
        self.assertTrue(self.run_stream(self.completed() + [event("skip", (ROLE[0], "TestUnexpectedSkip"))])[0])
        self.assertTrue(self.run_stream([{"Action": "pass", "Package": ROLE[0]}])[0])

    def test_arbitrary_output_does_not_enter_summary(self):
        failed, output = self.run_stream(self.completed() + [{"Action": "output", "Package": ROLE[0], "Output": "SYNTHETIC_PRIVATE_LOG"}])
        self.assertFalse(failed)
        self.assertNotIn("SYNTHETIC_PRIVATE_LOG", output)

    def test_reviewed_security_test_cannot_be_removed_from_source(self):
        with patch.object(gate.Path, "read_text", return_value="func TestSyntheticReplacement(t *testing.T) {}"):
            with self.assertRaises(ValueError):
                gate.required_tests("general")

    def test_started_without_completion_or_failed_package_fails(self):
        self.assertTrue(self.run_stream([event("run", ROLE), {"Action": "pass", "Package": ROLE[0]}])[0])
        self.assertTrue(self.run_stream([event("run", ROLE), event("pass", ROLE), {"Action": "fail", "Package": ROLE[0]}])[0])

    def test_test_results_without_start_or_package_completion_fail(self):
        self.assertTrue(self.run_stream([event("pass", ROLE), {"Action": "pass", "Package": ROLE[0]}])[0])
        other = (gate.MODULE + "/synthetic", "TestSynthetic")
        self.assertTrue(self.run_stream(self.completed() + [event("run", other), event("pass", other)])[0])


if __name__ == "__main__":
    unittest.main()
