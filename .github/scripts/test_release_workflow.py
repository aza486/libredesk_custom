"""Small source contracts; actionlint validates the actual Actions expressions."""
from pathlib import Path
import re
import unittest

WORKFLOW = Path(__file__).resolve().parents[1] / 'workflows/release.yml'


class ContainerScanWorkflow(unittest.TestCase):
    def setUp(self):
        self.source = WORKFLOW.read_text()
        self.steps = {
            block.splitlines()[0]: block
            for block in self.source.split('      - name: ')[1:]
        }
        self.scan = self.steps['Scan smoke-tested local image with Trivy']
        self.gate = self.steps['Block publication on HIGH or CRITICAL container findings']
        self.upload = self.steps['Preserve container scan report including failed gates']

    def test_smoke_scan_gate_report_publish_order(self):
        names = list(self.steps)
        wanted = ['Build Docker image', 'Verify Docker image',
                  'Scan smoke-tested local image with Trivy',
                  'Block publication on HIGH or CRITICAL container findings',
                  'Preserve container scan report including failed gates',
                  'Publish development image to GHCR']
        self.assertEqual(sorted(wanted, key=names.index), wanted)
        for name in wanted:
            if name != wanted[4]:
                self.assertNotRegex(self.steps[name], r'\n        (if|continue-on-error):')

    def test_reviewed_full_action_pins_and_fixed_binary(self):
        for action in re.findall(r'uses: ([^\s]+)', self.source):
            self.assertRegex(action, r'^[\w/-]+@[0-9a-f]{40}$')
        self.assertIn('aquasecurity/trivy-action@ed142fd0673e97e23eac54620cfb913e5ce36c25', self.scan)
        self.assertIn('version: v0.77.0', self.scan)
        self.assertIn('actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9', self.upload)

    def test_local_image_complete_report_and_no_shared_exceptions(self):
        for setting in ('image-ref: pixeldesk:cd-smoke', 'TRIVY_IMAGE_SRC: docker',
                        'scanners: vuln', 'vuln-type: os,library',
                        'severity: UNKNOWN,LOW,MEDIUM,HIGH,CRITICAL',
                        "ignore-unfixed: 'false'", "exit-code: '0'",
                        "TRIVY_SKIP_DB_UPDATE: 'false'", "TRIVY_SKIP_JAVA_DB_UPDATE: 'false'",
                        "cache: 'false'", 'trivy-config: ${{ runner.temp }}/pixeldesk-trivy.yaml',
                        'TRIVY_IGNOREFILE: ${{ runner.temp }}/pixeldesk-trivy.ignore'):
            self.assertIn(setting, self.scan)
        self.assertNotIn('.github/security/', self.scan + self.gate)
        self.assertNotIn('continue-on-error:', self.source)

    def test_mandatory_gate_and_failure_report(self):
        self.assertIn('--severity HIGH,CRITICAL --exit-code 1', self.gate)
        self.assertNotIn('--ignore-unfixed', self.gate)  # convert keeps all reported statuses
        self.assertIn('pixeldesk-trivy-image.json', self.gate)
        self.assertNotRegex(self.gate, r'\|\|\s*true|set \+e')
        self.assertIn("always() && (steps.trivy_scan.outcome == 'success' || steps.trivy_scan.outcome == 'failure')", self.upload)
        self.assertIn('path: ${{ runner.temp }}/pixeldesk-trivy-image.json', self.upload)
        self.assertIn('if-no-files-found: ignore', self.upload)

    def test_no_new_write_permissions_or_publish_contract_change(self):
        self.assertEqual(re.findall(r'^\s+(\w+): write$', self.source, re.M), ['packages'])
        self.assertIn('test "$(docker image inspect "$TARGET" --format \'{{.Id}}\')" = "$LOCAL_ID"', self.source)
        self.assertIn('docker logout ghcr.io', self.source)
        self.assertIn('persist-credentials: false', self.source)


if __name__ == '__main__':
    unittest.main()
