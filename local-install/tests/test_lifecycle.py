import importlib.util
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('lifecycle',Path(__file__).resolve().parents[1]/'lifecycle.py')
life = importlib.util.module_from_spec(spec)
spec.loader.exec_module(life)


class Lifecycle(unittest.TestCase):
    def test_cold_restore(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            data=root/'postgres'
            data.mkdir()
            (data/'key').write_bytes(b'synthetic')
            (data/'key').chmod(0o600)
            (data/'link').symlink_to('key')
            location=root/'restore'
            def docker(*args):
                if args[:2]==('image','save'):
                    Path(args[3]).write_bytes(b'synthetic-image')
                return 'daemon'
            with patch.object(life,'docker',side_effect=docker), patch.object(life,'stop') as stop:
                life.backup(location,{life.APP:{'image':'synthetic'}},[data])
                stop.assert_called_once()
            (data/'key').write_bytes(b'changed')
            (data/'extra').touch()
            life.restore(data,location/'data-0.tar')
            self.assertEqual((data/'link').read_bytes(),b'synthetic')
            self.assertEqual((data/'key').stat().st_mode & 0o777,0o600)
            self.assertFalse((data/'extra').exists())
            self.assertTrue(next(root.glob('postgres.before-rollback-*')).joinpath('extra').exists())
            (location/'data-0.tar').write_bytes(b'bad')
            with self.assertRaises(life.subprocess.CalledProcessError):
                life.verify(location,[data])

    def test_writers_before_stores(self):
        with patch.object(life,'docker') as docker, patch.object(life,'inspect',return_value={'State':{'Status':'exited','ExitCode':137}}):
            with self.assertRaises(ValueError):
                life.stop()
            self.assertEqual(docker.call_args_list[0].args[3:],life.WRITERS)
            self.assertEqual(docker.call_args_list[1].args[3:],life.STORES)

    def test_confirmation(self):
        with patch.object(life.sys.stdin,'isatty',return_value=True), patch('builtins.input',return_value='yes'):
            with self.assertRaises(ValueError):
                life.confirm('migrate','libredesk-custom')

    def test_nested_backup_rejected_before_stopping(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(life,'stop') as stop:
            with self.assertRaises(ValueError):
                life.backup(Path(tmp)/'copy',{},[Path(tmp)])
            stop.assert_not_called()
