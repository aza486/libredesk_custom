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
