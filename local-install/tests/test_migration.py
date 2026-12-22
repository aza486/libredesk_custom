"""Synthetic installer command regression tests; never invoke Docker or a database."""
import contextlib
import importlib.util
import io
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT=Path(__file__).resolve().parents[1]
sys.path.insert(0,str(ROOT))
import restore


class MigrationArguments(unittest.TestCase):
    image_id='sha256:'+'a'*64

    def parse(self, args, answers=(), tty=True):
        with patch.object(restore.sys.stdin,'isatty',return_value=tty), \
             patch('builtins.input',side_effect=answers) as prompts, \
             contextlib.redirect_stdout(io.StringIO()),contextlib.redirect_stderr(io.StringIO()):
            result=restore.parse_args(args)
            return result,prompts.call_count

    def test_online_default_and_explicit_path_preserve_spaces(self):
        args,count=self.parse(['--interactive'],['/synthetic/export with spaces',''])
        self.assertEqual(args.data_dir,Path('/synthetic/export with spaces'))
        self.assertIsNone(args.offline_image_id)
        self.assertIsNone(args.offline_image_ref)
        self.assertEqual(count,2)

    def test_offline_never_derives_trust_from_local_docker(self):
        with patch.object(restore,'command',side_effect=AssertionError('No Docker in wizard')):
            args,count=self.parse(['--interactive'],['','/synthetic','invalid','offline','bad',self.image_id,'local:verified'])
        self.assertEqual(args.offline_image_id,self.image_id)
        self.assertEqual(args.offline_image_ref,'local:verified')
        self.assertEqual(count,7)

    def test_offline_reference_defaults_only_to_verified_id(self):
        args,count=self.parse(['--interactive','--data-dir','/synthetic','--offline-image-id',self.image_id],[''])
        self.assertEqual(args.offline_image_ref,self.image_id)
        self.assertEqual(count,1)

    def test_reference_without_id_prompts_for_independent_proof(self):
        args,count=self.parse(['--interactive','--data-dir','/synthetic','--offline-image-ref','local:verified'],[self.image_id])
        self.assertEqual(args.offline_image_id,self.image_id)
        self.assertEqual(count,1)

    def test_complete_options_do_not_prompt(self):
        for interactive in ([],['--interactive']):
            args,count=self.parse([*interactive,'--data-dir','/synthetic','--offline-image-id',self.image_id,
                                   '--offline-image-ref','local:verified'],tty=False)
            self.assertEqual(count,0)
            self.assertEqual(args.data_dir,Path('/synthetic'))

    def test_noninteractive_restore_still_requires_data_and_valid_identity(self):
        for args in ([],['--data-dir','/synthetic','--offline-image-ref','local:unchecked'],
                     ['--data-dir','/synthetic','--offline-image-id','bad'],
                     ['--data-dir','/synthetic','--offline-image-id',self.image_id,'--offline-image-ref=-bad']):
            with self.subTest(args=args), self.assertRaises(SystemExit) as caught:
                self.parse(args)
            self.assertEqual(caught.exception.code,2)

    def test_missing_terminal_and_eof_abort_without_docker(self):
        with patch.object(restore,'command') as command:
            with self.assertRaises(restore.RestoreFailure):
                self.parse(['--interactive'],tty=False)
            with self.assertRaises(restore.RestoreFailure):
                self.parse(['--interactive'],[EOFError()])
            command.assert_not_called()

    def test_restore_safety_preflight_still_runs_after_wizard(self):
        with tempfile.TemporaryDirectory() as tmp:
            args,_=self.parse(['--interactive'],[tmp,'online'])
            with patch.object(restore,'parse_args',return_value=args), \
                 patch.object(restore.os,'geteuid',return_value=0),patch.object(restore,'command') as command:
                with self.assertRaisesRegex(ValueError,'Missing or unsafe input'):
                    restore.main()
                command.assert_not_called()


class InstallerDispatch(unittest.TestCase):
    def test_all_modes_forward_without_running_services(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            (root/'install.sh').write_bytes((ROOT/'install.sh').read_bytes())
            (root/'python3').write_text('#!/bin/bash\nprintf "%s\\0" "$@" > "$CAPTURE"\n')
            (root/'python3').chmod(0o755)
            (root/'uname').write_text('#!/bin/bash\necho unsupported-test-platform\n')
            (root/'uname').chmod(0o755)
            capture=root/'args'
            env=os.environ|{'PATH':str(root)+':'+os.environ['PATH'],'CAPTURE':str(capture)}
            for mode in ('--migration','--restore','--migrate','--upgrade','--rollback'):
                with self.subTest(mode=mode):
                    result=subprocess.run(['bash',str(root/'install.sh'),mode,'--data-dir','/synthetic path'],
                                          env=env,capture_output=True,text=True)
                    self.assertEqual(result.returncode,0,result.stderr)
                    expected=['restore.py','--interactive'] if mode=='--migration' else (
                        ['restore.py'] if mode=='--restore' else ['lifecycle.py',mode])
                    self.assertEqual(capture.read_bytes().decode().split('\0')[:-1],
                                     expected+['--data-dir','/synthetic path'])
            capture.unlink()
            for options in ([],['--fresh']):
                result=subprocess.run(['bash',str(root/'install.sh'),*options],env=env,capture_output=True,text=True)
                self.assertNotEqual(result.returncode,0)
                self.assertIn('Linux amd64 required',result.stderr)
                self.assertFalse(capture.exists())
            result=subprocess.run(['bash',str(root/'install.sh'),'--unknown'],env=env,capture_output=True,text=True)
            self.assertNotEqual(result.returncode,0)
            self.assertFalse(capture.exists())

    def test_real_terminal_wizard_reaches_existing_preflight_without_docker(self):
        import pty
        import select
        import time
        for answers in (['online'],['offline','sha256:'+'a'*64,'local:verified']):
            with self.subTest(mode=answers[0]), tempfile.TemporaryDirectory() as tmp:
                root=Path(tmp)
                for name in ('install.sh','restore.py','setup.py'):
                    (root/name).write_bytes((ROOT/name).read_bytes())
                export=root/'export'
                export.mkdir()
                marker=root/'docker-called'
                (root/'docker').write_text('#!/bin/bash\ntouch "$DOCKER_MARKER"\nexit 99\n')
                (root/'docker').chmod(0o755)
                master,slave=pty.openpty()
                proc=None
                try:
                    proc=subprocess.Popen(['bash',str(root/'install.sh'),'--migration'],
                        stdin=slave,stdout=slave,stderr=slave,
                        env=os.environ|{'PATH':str(root)+':'+os.environ['PATH'],
                                        'DOCKER_MARKER':str(marker),'PYTHONDONTWRITEBYTECODE':'1'})
                    os.close(slave)
                    slave=None
                    os.write(master,('\n'.join([str(export),*answers])+'\n').encode())
                    output=b''
                    deadline=time.monotonic()+10
                    while time.monotonic()<deadline:
                        if select.select([master],[],[],0.1)[0]:
                            try:
                                output+=os.read(master,65536)
                            except OSError:
                                break
                        elif proc.poll() is not None:
                            break
                    self.assertEqual(proc.wait(timeout=2),1)
                    self.assertIn(b'Logische Migration',output)
                    self.assertIn(b'Restore stopped (ValueError)',output)
                    if answers[0]=='offline':
                        self.assertIn(b'Image-ID',output)
                    self.assertFalse(marker.exists())
                finally:
                    if proc is not None and proc.poll() is None:
                        proc.kill()
                        proc.wait()
                    os.close(master)
                    if slave is not None:
                        os.close(slave)

    def test_distribution_contains_updated_entrypoint_and_restore(self):
        spec=importlib.util.spec_from_file_location('installer_package',ROOT/'package.py')
        package=importlib.util.module_from_spec(spec)
        spec.loader.exec_module(package)
        import tarfile
        with tempfile.TemporaryDirectory() as tmp:
            previous=Path.cwd()
            try:
                os.chdir(ROOT.parent)
                package.package(Path(tmp),'v0.0.1','sha256:'+'b'*64,'c'*40)
            finally:
                os.chdir(previous)
            with tarfile.open(Path(tmp)/'pixeldesk-v0.0.1-linux-amd64.tar.gz') as archive:
                self.assertEqual(archive.extractfile('pixeldesk/install.sh').read(),(ROOT/'install.sh').read_bytes())
                self.assertEqual(archive.extractfile('pixeldesk/restore.py').read(),(ROOT/'restore.py').read_bytes())
                self.assertEqual(archive.getmember('pixeldesk/install.sh').mode,0o755)
