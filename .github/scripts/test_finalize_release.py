import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest

from finalize_release import validate, REPO, IMAGE


class Finalization(unittest.TestCase):
    def test_candidate_binding(self):
        sha='a'*40
        env=dict(COMMIT=sha,DIGEST='sha256:'+'b'*64,VERSION='v2.9.0',CANDIDATE='123')
        run=dict(id=123,head_sha=sha,head_branch='main',event='workflow_dispatch',conclusion='success',
                 path='.github/workflows/release.yml',repository=dict(full_name=REPO),
                 head_repository=dict(full_name=REPO),run_attempt=1)
        manifest=dict(mode='stable-candidate',application_version='v2.9.0',planned_version='v2.9.0',image=IMAGE,
                      registry_digest=env['DIGEST'],commit=sha,run_id='123',run_attempt='1',provenance='verified',
                      platform='linux/amd64',candidate_tag='2.9.0-candidate-aaaaaaaaaaaa-123-1')
        metadata=dict(git_commit=sha,application_version='v2.9.0',workflow_run_id='123',run_attempt='1',architecture='amd64')
        validate(env,run,manifest,metadata)
        for obj,key in [(run,'path'),(manifest,'mode'),(manifest,'registry_digest'),(metadata,'application_version'),
                            (manifest,'run_attempt'),(run,'head_sha'),(run,'conclusion')]:
            with self.subTest(key=key),self.assertRaises(ValueError):
                validate(env,run|({key:'invalid'} if obj is run else {}),
                         manifest|({key:'invalid'} if obj is manifest else {}),
                         metadata|({key:'invalid'} if obj is metadata else {}))

    def test_installer_package_and_compose(self):
        with tempfile.TemporaryDirectory() as temp:
            cmd=[sys.executable,'local-install/package.py',temp,'v2.9.0','sha256:'+'1'*64,'a'*40]
            subprocess.run(cmd,check=True)
            with tarfile.open(next(Path(temp).glob('*.tar.gz'))) as archive:
                archive.extractall(temp,filter='data')
            root=Path(temp)/'pixeldesk'
            def init():
                return subprocess.run([sys.executable,'setup.py','init'],cwd=root,capture_output=True)
            self.assertEqual(init().returncode,0)
            private=root/'state/.env'
            original=private.read_bytes()
            self.assertEqual(private.stat().st_mode & 0o077,0)
            self.assertEqual(init().returncode,0)
            self.assertEqual(private.read_bytes(),original)
            for path in ('docker-compose.yml','n8n/docker-compose.yml'):
                subprocess.run(['docker','compose','--env-file','state/.env','-f',path,'config','--quiet'],cwd=root,check=True)
            self.assertNotIn('build:',(root/'docker-compose.yml').read_text())
            (root/'registry-digest.txt').write_text('changed')
            self.assertNotEqual(init().returncode,0)

class PublicationBoundary(unittest.TestCase):
    def test_exact_commit(self):
        from finalize_release import verify_commit
        a, b = 'a'*40, 'b'*40
        branch = dict(protected=True, commit=dict(sha=a))
        verify_commit(a, a, a, branch)
        for args in ((b,a,a,branch),(a,b,a,branch),(a,a,b,branch),(a,a,a,dict(branch,protected=False))):
            with self.assertRaises(ValueError):
                verify_commit(*args)

    def test_private_report(self):
        import hashlib
        from finalize_release import public_manifest, FILES
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp)
            for name in FILES:
                (path/name).write_bytes(name.encode())
            hashes = {n:hashlib.sha256(n.encode()).hexdigest() for n in FILES}
            m = dict(application_version='v2.9.0', sha256=dict(hashes))
            m['sha256']['trivy-image.json'] = 'bad'
            with self.assertRaises(ValueError):
                public_manifest(m,path,'a'*40)
            m['sha256'] = hashes
            public_manifest(m,path,'a'*40)
            self.assertFalse((path/'trivy-image.json').exists())
            self.assertEqual(set(m['sha256']),set(FILES)-{'trivy-image.json'})
            self.assertEqual(set(m['planned_assets']),set(m['sha256']))
