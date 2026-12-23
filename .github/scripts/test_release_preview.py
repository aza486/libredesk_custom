import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import release_preview as release

ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = (ROOT / '.github/workflows/release.yml').read_text()


class ReleasePreview(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name)
        self.env = dict(PROVENANCE='success', VERIFY_RESULT='success', GITHUB_SHA='a'*40,
                        DIGEST='sha256:' + 'b'*64, GITHUB_RUN_ID='12', GITHUB_RUN_ATTEMPT='1',
                        ATTESTATION_ID='23', ARTIFACT_ID='45', SECRET='PRIVATE_MARKER')
        self.built = 'v2.9.0-dev'
        self.metadata = dict(application_version=self.built, architecture='amd64', git_commit='a'*40,
                             workflow_run_id='12', run_attempt='1', image_id='sha256:' + 'c'*64)
        self.prepare()

    def prepare(self):
        for name in release.FILES:
            data = self.metadata if name == 'build-metadata.json' else {'test': 'PRIVATE_MARKER'}
            (self.directory / name).write_text(json.dumps(data))
        sums = subprocess.check_output(['sha256sum', *release.FILES], cwd=self.directory)
        (self.directory / 'SHA256SUMS').write_bytes(sums)
        self.env['SUMS_HASH'] = hashlib.sha256(sums).hexdigest()

    def test_stable_preflight_is_bound_to_commit_version_and_digest(self):
        sha = self.env['GITHUB_SHA']
        digest = self.env['DIGEST']
        target = 'v2.9.0'
        checks = dict.fromkeys(release.REQUIRED_CHECKS, (sha, 'success'))
        build = dict(mode='stable', version=target, fresh=True, commit=sha, digest=digest)
        proof = (sha, target, digest, 'success')
        inputs = dict(tag=target, commit=sha, protected_main_sha=sha, source_ref='refs/heads/main',
                      checks=checks, collision=False, build=build, security=proof,
                      artifacts=proof, provenance=proof, approval=proof)
        self.assertEqual(len(release.stable_plan(target, **inputs)), 7)
        invalid = [dict(tag='v02.9.0'), dict(tag='v2.9.1'), dict(collision=True),
                   dict(collision=None), dict(protected_main_sha='c'*40),
                   dict(source_ref='refs/heads/feature/continuous-delivery'), dict(checks={}),
                   dict(checks=dict.fromkeys(checks, ('d'*40, 'success'))),
                   dict(checks=dict.fromkeys(checks, (sha, 'skipped')))]
        invalid += [dict(build={**build, **delta}) for delta in
                    (dict(mode='development'), dict(version=self.built), dict(fresh=False),
                     dict(digest='sha256:bad'), dict(commit='b'*40))]
        invalid += [{key: value} for key in ('security', 'artifacts', 'provenance', 'approval')
                    for value in (None, (sha, target, digest, 'failure'), (sha, target, 'other', 'success'))]
        for change in invalid:
            with self.subTest(change=change), self.assertRaises(ValueError):
                release.stable_plan(target, **{**inputs, **change})

    def test_versions(self):
        for mode in ('development', 'release-dry-run'):
            self.assertEqual(release.version('v2.9.0\n', mode), self.built)
        self.assertEqual(release.version('v0.0.0', 'stable'), 'v0.0.0')
        for raw in ('', '2.9.0', 'v02.9.0', 'v2.09.0', 'v2.9.00', 'v2..0', 'v2.9.0-dev',
                    'v2.9.0\n\n', 'v2.9.0;echo bad', 'v2.9.$(id)', ' v2.9.0'):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                release.version(raw, 'stable')

    def test_reachable_tags_only(self):
        with patch.object(release, 'git', return_value='v2.7.1\nv2.7.0\nv2.9.0-rc1\nv1.10.0') as git:
            self.assertEqual(release.comparison('a'*40), 'v2.7.1')
            git.assert_called_once_with('tag', '--merged', 'a'*40)
        with patch.object(release, 'git', return_value='v1.9.0\nv1.10.0'):
            self.assertEqual(release.comparison('a'*40), 'v1.10.0')
        with patch.object(release, 'git', return_value=''):
            with self.assertRaises(ValueError):
                release.comparison('a'*40)

    def test_candidate_bundle(self):
        self.env['RELEASE_MODE'] = 'stable-candidate'
        out = self.directory.parent / (self.directory.name + '-candidate')
        import shutil
        self.addCleanup(shutil.rmtree, out, True)
        with self.assertRaises(ValueError):
            release.preview('v2.9.0', self.directory, out, self.env)
        self.metadata['application_version'] = 'v2.9.0'
        self.prepare()
        with patch.object(release, 'git', side_effect=['a'*40, 'v2.7.1', '123']):
            release.preview('v2.9.0', self.directory, out, self.env)
        manifest = json.loads((out / 'release-manifest.json').read_text())
        self.assertTrue(set(release.PUBLIC_ASSETS) <= {p.name for p in out.iterdir()})
        self.assertEqual(manifest['candidate_tag'], '2.9.0-candidate-aaaaaaaaaaaa-12-1')
        self.assertEqual(manifest['attestation'], 'https://github.com/aza486/pixeldesk/attestations/23')
        self.assertEqual(manifest['evidence'], 'https://github.com/aza486/pixeldesk/actions/runs/12/artifacts/45')
        self.assertFalse(manifest['publishable'])
        subprocess.run(['sha256sum', '-c', 'SHA256SUMS'], cwd=out, check=True)

    def test_development_only(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        out = Path(tmp.name) / 'out'
        with patch.object(release, 'git', side_effect=['a'*40, 'v2.7.1', '123']):
            release.preview('v2.9.0', self.directory, out, self.env)
        self.assertEqual(sorted(p.name for p in out.iterdir()), ['release-manifest.json', 'release-preview.md'])
        manifest = json.loads((out / 'release-manifest.json').read_text())
        self.assertIs(manifest['publishable'], False)
        self.assertEqual(manifest['development_version'], self.built)
        for file in out.iterdir():
            self.assertNotIn('PRIVATE_MARKER', file.read_text())
        self.metadata['application_version'] = 'v2.9.0'
        self.prepare()
        with self.assertRaises(ValueError):
            release.validate(self.directory, self.env, self.built)

    def test_failed_or_skipped_verification_and_bad_digest(self):
        for key, value in [('PROVENANCE', 'failure'), ('VERIFY_RESULT', 'skipped'),
                           ('DIGEST', 'sha256:abc'), ('DIGEST', 'x@' + self.env['DIGEST']),
                           ('GITHUB_RUN_ATTEMPT', '2'), ('GITHUB_SHA', 'd'*40)]:
            with self.subTest(key=key), self.assertRaises(ValueError):
                release.validate(self.directory, {**self.env, key: value}, self.built)

    def test_missing_and_replaced_evidence(self):
        for name in (*release.FILES, 'SHA256SUMS'):
            path = self.directory / name
            original = path.read_bytes()
            path.unlink()
            with self.assertRaises(ValueError):
                release.validate(self.directory, self.env, self.built)
            path.write_bytes(b'changed')
            with self.assertRaises(ValueError):
                release.validate(self.directory, self.env, self.built)
            path.write_bytes(original)
        (self.directory / release.FILES[0]).write_bytes(b'changed')
        (self.directory / 'SHA256SUMS').write_bytes(
            subprocess.check_output(['sha256sum', *release.FILES], cwd=self.directory))
        with self.assertRaises(ValueError):
            release.validate(self.directory, self.env, self.built)

    def test_read_only_workflow(self):
        job = WORKFLOW.split('\n  release-dry-run:\n')[1]
        def check(source):
            self.assertIn('needs: [build, publishing, provenance]', source)
            self.assertIn('permissions:\n      contents: read\n    steps:', source)
            self.assertIn('digest-mismatch: error', source)
            self.assertNotRegex(source, r': write|secrets\.|continue-on-error|always\(')
            self.assertIn('base=59442bf3f72317fb4db5d851bc91f2b3da525d44', source)
            self.assertIn('git merge-base --is-ancestor "$base" "$GITHUB_SHA"', source)
            self.assertIn('refs/tags/v2.7.1^{commit}', source)
            self.assertNotIn('git push', source)
            self.assertEqual([s.strip() for s in source.splitlines() if 'run:' in s],
                             ['run: |', 'run: python3 .github/scripts/release_preview.py release-dry-run'])
        check(job)
        for invalid in (job.replace('read', 'write'), job.replace('release-dry-run', 'stable'),
                        job.replace('[build, publishing, provenance]', 'build')):
            with self.assertRaises(AssertionError):
                check(invalid)
        self.assertNotEqual(subprocess.run(['python3', '.github/scripts/release_preview.py', 'stable'],
                                           cwd=ROOT, capture_output=True).returncode, 0)


class CandidateAdmission(unittest.TestCase):
    def test_api_contract(self):
        from candidate_preflight import admit
        sha = 'a'*40
        env = dict(GITHUB_REPOSITORY='aza486/pixeldesk', GITHUB_REF='refs/heads/main',
                   GITHUB_EVENT_NAME='workflow_dispatch', GITHUB_REF_PROTECTED='true',
                   GITHUB_SHA=sha, GITHUB_RUN_ID='12', GITHUB_RUN_ATTEMPT='1')
        def read(path):
            if '/workflows/' in path:
                name = path.split('/workflows/')[1].split('/')[0]
                return [dict(workflow_runs=[dict(id=10, run_attempt=1, head_sha=sha, head_branch='main',
                             event='push', path=f'.github/workflows/{name}', conclusion='success')])]
            if path.endswith('/jobs'):
                return [dict(jobs=[dict(name=n, conclusion='success', head_sha=sha, html_url='synthetic')
                                   for n in release.REQUIRED_CHECKS])]
            if path.endswith('/branches/main'):
                return [dict(protected=True, commit=dict(sha=sha))]
            return [[]]
        admit(env, 'v2.9.0', read)
        for suffix, response in [('/jobs', [dict(jobs=[])]), ('/branches/main', [dict(protected=False)]),
                                 ('/v2.9.0', [[dict(ref='refs/tags/v2.9.0')]]),
                                 ('/releases', [[dict(tag_name='v2.9.0')]]),
                                 ('/versions', [[dict(metadata=dict(container=dict(tags=['2.9.0'])))]] )]:
            with self.subTest(suffix=suffix), self.assertRaises(ValueError):
                admit(env, 'v2.9.0', lambda path: response if path.endswith(suffix) else read(path))
        with self.assertRaises(ValueError):
            admit(env | dict(GITHUB_REF='refs/heads/feature'), 'v2.9.0', read)
        # Historical attestations remain valid for their release, but the old
        # repository identity must never admit a new publication candidate.
        with self.assertRaises(ValueError):
            admit(env | dict(GITHUB_REPOSITORY='aza486/libredesk_custom'), 'v2.9.0', read)
