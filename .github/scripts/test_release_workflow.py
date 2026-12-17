"""Small source contracts; actionlint validates the actual Actions expressions."""
from pathlib import Path
import re
import unittest
import importlib.util
import json
import subprocess
import tempfile

SPEC = importlib.util.spec_from_file_location("cd_integrity", Path(__file__).with_name("cd-integrity.py"))
integrity = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(integrity)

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
                  'Generate and verify SBOM and release integrity files',
                  'Preserve verified SBOM and integrity evidence',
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

    def test_sbom_uses_existing_binary_and_local_image_before_strict_upload(self):
        step = self.steps['Generate and verify SBOM and release integrity files']
        for expected in ('docker image inspect pixeldesk:cd-smoke',
                         '--image-src docker --format cyclonedx --list-all-pkgs',
                         '--output "$EVIDENCE_DIR/sbom.cdx.json" "$IMAGE_ID"',
                         'python3 .github/scripts/cd-integrity.py',
                         'sha256sum sbom.cdx.json trivy-image.json build-metadata.json > SHA256SUMS',
                         'sha256sum -c SHA256SUMS'):
            self.assertIn(expected, step)
        self.assertNotRegex(step, r'docker (build|pull)|curl |continue-on-error|\|\| true')
        upload = self.steps['Preserve verified SBOM and integrity evidence']
        self.assertIn('if-no-files-found: error', upload)
        self.assertIn('retention-days: 14', upload)
        self.assertEqual(upload.count('${{ runner.temp }}/pixeldesk-release-evidence/'), 4)
        self.assertIn('github.run_id', upload)
        self.assertIn('File SHA-256 checksums: verified (unsigned)', self.steps['Build summary'])

    def test_no_new_write_permissions_or_publish_contract_change(self):
        self.assertEqual(re.findall(r'^\s+(\w+): write$', self.source.split('\n  provenance:')[0], re.M), ['packages'])
        self.assertIn('test "$(docker image inspect "$TARGET" --format \'{{.Id}}\')" = "$LOCAL_ID"', self.source)
        self.assertIn('docker logout ghcr.io', self.source)
        self.assertIn('persist-credentials: false', self.source)


class ProvenanceContracts(unittest.TestCase):
    def check_policy(self, source):
        build, job = source.split('\n  provenance:')
        self.assertIn('    needs: build\n', job)
        for block, expected in (
            (build, ['contents: read', 'packages: write']),
            (job, ['contents: read', 'packages: write', 'id-token: write', 'attestations: write']),
        ):
            permissions = re.search(
                r'    permissions:\n((?:      [^\n]+\n)+)', block)[1]
            self.assertCountEqual(permissions.splitlines(), ['      ' + x for x in expected])
        for required in ('actions/attest@1e69f48acb82d1966a394da916b4c1698aa569d6',
                         'subject-name: ghcr.io/aza486/pixeldesk\n',
                         'subject-digest: ${{ needs.build.outputs.digest }}',
                         'push-to-registry: true', 'create-storage-record: false',
                         'steps.sign.outputs.bundle-path', '--bundle "$BUNDLE"',
                         '--repo aza486/libredesk_custom',
                         '--signer-workflow aza486/libredesk_custom/.github/workflows/release.yml',
                         '--source-digest "$GITHUB_SHA"', '--predicate-type https://slsa.dev/provenance/v1'):
            self.assertIn(required, job)
        verify = job.split('id: verify')[1].split('      - name:')[0]
        self.assertIn('gh attestation verify "oci://ghcr.io/aza486/pixeldesk@$DIGEST"', verify)
        self.assertNotRegex(job.split('      - name: Provenance summary')[0], r'if:|continue-on-error|[|][|]')

    def test_signing_policy_and_negative_mutations(self):
        source = WORKFLOW.read_text()
        self.check_policy(source)
        for before, after in [('packages: write', 'packages: write\n      id-token: write'),
                              ('contents: read', 'contents: write'),
                              ('attestations: write', 'attestations: read'),
                              ('gh attestation verify', 'echo skipped')]:
            with self.subTest(before=before), self.assertRaises(AssertionError):
                self.check_policy(source.replace(before, after))

    def test_actual_digest_export_rejects_bad_registry_references(self):
        source = WORKFLOW.read_text()
        script = 'REGISTRY_DIGEST=' + source.split('          REGISTRY_DIGEST=')[1].split('          echo "GHCR_IMAGE=')[0]
        image = 'ghcr.io/aza486/pixeldesk'
        digest = 'sha256:' + 'a' * 64
        valid = image + '@' + digest
        for value in (valid, digest, valid[:-1], valid + '0', valid[:-1] + 'g',
                      image + ':dev@' + digest, 'other@' + digest, valid + '\n' + valid, ''):
            with self.subTest(value=value), tempfile.NamedTemporaryFile() as output:
                result = subprocess.run(['bash', '-ec', script], env={
                    'IMAGE': image, 'DIGEST': value, 'GITHUB_OUTPUT': output.name})
                self.assertEqual(result.returncode == 0, value == valid)
                self.assertEqual(output.read(), ('digest=' + digest + '\n').encode() if value == valid else b'')


class EvidenceValidation(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='pixeldesk-evidence-test-')
        self.addCleanup(self.temp.cleanup)
        self.directory = Path(self.temp.name)
        self.image_id = 'sha256:' + 'a' * 64
        self.environ = {'PIXELDESK_VERSION': 'v2.9.0-dev', 'GITHUB_SHA': 'b' * 40,
                        'GITHUB_RUN_ID': '123', 'GITHUB_RUN_ATTEMPT': '2',
                        'SYNTHETIC_SECRET': 'SYNTHETIC_NOT_FOR_ARTIFACTS'}
        self.sbom = {'bomFormat': 'CycloneDX', 'specVersion': '1.7', 'version': 1,
                     'components': [{'type': 'library', 'name': 'synthetic', 'version': '1'}]}
        self.report = {'ArtifactType': 'container_image', 'Metadata': {'ImageID': self.image_id},
                       'Results': [{'Target': 'synthetic'}]}
        self.fixtures()

    def fixtures(self):
        (self.directory / 'sbom.cdx.json').write_text(json.dumps(self.sbom))
        (self.directory / 'trivy-image.json').write_text(json.dumps(self.report))

    def generate(self, image_id=None, architecture='amd64', environ=None):
        integrity.write_metadata(self.directory, image_id or self.image_id,
                                 architecture, environ or self.environ)

    def test_valid_metadata_is_allowlisted_and_matches_runtime_version(self):
        self.generate()
        text = (self.directory / 'build-metadata.json').read_text()
        data = json.loads(text)
        self.assertEqual(set(data), {'application_version', 'git_commit', 'image_id',
                                    'architecture', 'workflow_run_id', 'run_attempt'})
        self.assertEqual(data['application_version'], 'v2.9.0-dev')
        self.assertEqual(data['image_id'], self.image_id)
        self.assertNotIn('SYNTHETIC_NOT_FOR_ARTIFACTS', text)
        with self.assertRaises(FileExistsError):
            self.generate()

    def test_wrong_format_schema_and_empty_or_invalid_components_fail(self):
        for change in ({'bomFormat': 'SPDX'}, {'specVersion': '0.0'}, {'version': True},
                       {'components': []}, {'components': [{}]}, {'components': 'synthetic'}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                (self.directory / 'sbom.cdx.json').write_text(json.dumps({**self.sbom, **change}))
                self.generate()
        self.assertFalse((self.directory / 'build-metadata.json').exists())

    def test_missing_and_malformed_inputs_fail(self):
        for name in ('sbom.cdx.json', 'trivy-image.json'):
            with self.subTest(name=name):
                self.fixtures()
                path = self.directory / name
                path.write_text('{synthetic invalid json')
                with self.assertRaises(ValueError):
                    self.generate()
                path.unlink()
                with self.assertRaises(FileNotFoundError):
                    self.generate()

    def test_scan_report_must_match_local_image_and_contain_results(self):
        for change in ({'Metadata': {'ImageID': 'sha256:' + 'c' * 64}},
                       {'ArtifactType': 'filesystem'}, {'Results': []}, {'Metadata': None}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                (self.directory / 'trivy-image.json').write_text(json.dumps({**self.report, **change}))
                self.generate()

    def test_invalid_identity_metadata_fail(self):
        for key, value in (('GITHUB_SHA', 'short'), ('PIXELDESK_VERSION', 'synthetic\nsecret'),
                           ('GITHUB_RUN_ID', '0'), ('GITHUB_RUN_ATTEMPT', 'invalid')):
            with self.subTest(key=key), self.assertRaises(ValueError):
                self.generate(environ={**self.environ, key: value})
        with self.assertRaises(ValueError):
            self.generate(image_id='sha256:short')
        with self.assertRaises(ValueError):
            self.generate(architecture='arm64')

    def test_real_sha256_verification_rejects_each_modified_file(self):
        self.generate()
        names = ['sbom.cdx.json', 'trivy-image.json', 'build-metadata.json']
        sums = subprocess.check_output(['sha256sum', *names], cwd=self.directory)
        (self.directory / 'SHA256SUMS').write_bytes(sums)
        self.assertEqual(subprocess.run(['sha256sum', '-c', 'SHA256SUMS'], cwd=self.directory,
                                       capture_output=True).returncode, 0)
        for name in names:
            path = self.directory / name
            original = path.read_bytes()
            path.write_bytes(original + b'SYNTHETIC_TAMPER')
            self.assertNotEqual(subprocess.run(['sha256sum', '-c', 'SHA256SUMS'], cwd=self.directory,
                                              capture_output=True).returncode, 0)
            path.write_bytes(original)


if __name__ == '__main__':
    unittest.main()
