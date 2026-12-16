"""Dependency-free contracts for the actual runtime-step conditions.

This deliberately reads only the known step layout, never executes YAML or a
GitHub expression. actionlint separately validates the complete YAML/contexts.
"""
from pathlib import Path
import re
import unittest

WORKFLOW = Path(__file__).resolve().parents[1] / "workflows/frontend-ci.yml"
REQUIRED = {"runtime_prerequisites", "runtime_dependencies", "cypress_binary",
            "runtime_build", "runtime_assets", "runtime_inputs"}


def runtime_plan(source):
    body = source.split("\n  runtime:\n", 1)[1]
    body = re.split(r"\n  [A-Za-z_][\w-]*:\n", body, maxsplit=1)[0]
    header, steps_text = body.split("    steps:\n", 1)
    records = []
    for block in re.split(r"(?m)^    - name: ", steps_text)[1:]:
        fields = {key: value.strip() for key, value in
                  re.findall(r"(?m)^      (id|if|continue-on-error): (.+)$", block)}
        records.append({"name": block.splitlines()[0], **fields})
    steps = {step["id"]: step for step in records if "id" in step}
    if len(steps) != len([step for step in records if "id" in step]):
        raise ValueError("duplicate_step_identity")
    return header, records, steps


def condition_gates(expression):
    match = re.fullmatch(r"\$\{\{\s*!cancelled\(\)\s*&&\s*(.*?)\s*\}\}", expression)
    if not match:
        raise ValueError("explicit_cancellation_guard_required")
    gates = []
    for term in re.split(r"\s*&&\s*", match[1]):
        gate = re.fullmatch(r"steps\.([a-z_]+)\.outcome == 'success'", term)
        if not gate:
            raise ValueError("only_positive_prerequisite_outcomes_allowed")
        gates.append(gate[1])
    if set(gates) != REQUIRED or len(gates) != len(REQUIRED):
        raise ValueError("all_runtime_safety_gates_required")
    return gates


def would_run(expression, outcomes, cancelled=False):
    gates = condition_gates(expression)
    return not cancelled and all(outcomes.get(gate) == "success" for gate in gates)


class RuntimeWorkflowContracts(unittest.TestCase):
    def setUp(self):
        self.source = WORKFLOW.read_text()
        self.header, self.records, self.steps = runtime_plan(self.source)
        self.condition = self.steps["runtime_e2e"]["if"]
        self.outcomes = {gate: "success" for gate in REQUIRED}

    def test_quality_and_all_prerequisites_remain_mandatory_in_one_runtime_job(self):
        self.assertRegex(self.header, r"(?m)^    needs: quality$")
        positions = {step.get("id"): index for index, step in enumerate(self.records) if step.get("id")}
        self.assertTrue(REQUIRED <= self.steps.keys())
        for gate in REQUIRED:
            self.assertLess(positions[gate], positions["components"])
            self.assertNotIn("if", self.steps[gate])  # Default success() preserves the preceding setup chain.
        self.assertLess(positions["components"], positions["runtime_e2e"])
        self.assertEqual(sum(step["name"] == "Build main, widget, backend and stuff runtime assets" for step in self.records), 1)

    def test_component_failure_allows_e2e_but_component_is_still_a_required_step(self):
        self.assertNotIn("if", self.steps["components"])
        self.assertTrue(all("continue-on-error" not in step for step in self.records))
        self.assertFalse("continue-on-error" in self.header)
        for component in ("success", "failure"):
            with self.subTest(component=component):
                self.assertTrue(would_run(self.condition, self.outcomes | {"components": component}))
        # A failed mandatory component step still fails the GitHub job; its
        # outcome is deliberately not rewritten or included in the E2E gate.
        self.assertNotIn("components", condition_gates(self.condition))

    def test_each_failed_skipped_or_cancelled_prerequisite_blocks_e2e(self):
        for gate in REQUIRED:
            for outcome in ("failure", "skipped", "cancelled"):
                with self.subTest(gate=gate, outcome=outcome):
                    self.assertFalse(would_run(self.condition, self.outcomes | {gate: outcome}))
        self.assertFalse(would_run(self.condition, self.outcomes, cancelled=True))

    def test_weakened_or_re_coupled_conditions_are_rejected(self):
        mutations = [
            self.condition.replace("!cancelled()", "always()"),
            self.condition.replace(" && steps.runtime_assets.outcome == 'success'", ""),
            self.condition.replace("steps.runtime_build.outcome == 'success'", "steps.runtime_build.outcome != 'failure'"),
            self.condition.replace(" }}", " && steps.components.outcome == 'success' }}"),
            self.condition.replace(" && steps.runtime_inputs", " || steps.runtime_inputs")]
        for index, expression in enumerate(mutations):
            with self.subTest(index=index), self.assertRaises(ValueError):
                condition_gates(expression)

    def test_new_contracts_run_in_both_existing_helper_test_stages(self):
        smoke = WORKFLOW.with_name("ci-infrastructure.yml").read_text()
        self.assertTrue("test_frontend_workflow.py" in self.source)
        self.assertTrue("node .github/scripts/test-infra-cypress.cjs" in self.source)
        self.assertTrue("node .github/scripts/test-infra-cypress.cjs" in smoke)
        self.assertTrue("-p 'test_*.py'" in smoke)


class CypressEnvironmentContracts(unittest.TestCase):
    def test_locked_cypress_uses_public_expose_and_async_secret_access(self):
        root = WORKFLOW.parents[2]
        config = (root / "frontend/cypress.config.js").read_text()
        commands = (root / "frontend/cypress/support/commands.js").read_text()
        self.assertIn("allowCypressEnv: false", config)
        public = config.split("expose:", 1)[1].split("},", 1)[0]
        self.assertNotIn("PASSWORD", public)
        self.assertNotIn("TOKEN", public)
        self.assertIn("cy.env(['SYSTEM_PASSWORD'], { log: false })", commands)
        self.assertIn(".type(password, { log: false })", commands)
        for path in (root / "frontend/cypress").rglob("*.js"):
            self.assertNotIn("Cypress.env(", path.read_text(), str(path))


if __name__ == "__main__":
    unittest.main()
