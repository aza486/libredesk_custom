import importlib.util
import io
from pathlib import Path
import sqlite3
import sys
import tarfile
import tempfile
import unittest

sys.path.insert(0,str(Path(__file__).resolve().parents[1]))
import restore


class Restore(unittest.TestCase):
    def test_key_fallback_and_mismatch(self):
        for separate in ('','synthetic'):
            self.assertEqual(restore.n8n_key({'encryptionKey':'synthetic'},separate),'synthetic')
        for config,other in [({},''),({'encryptionKey':' '},''),({'encryptionKey':'a'},'b')]:
            with self.assertRaises(ValueError):
                restore.n8n_key(config,other)

    def test_quarantine_keeps_workflow_and_credentials(self):
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/'database.sqlite'
            with sqlite3.connect(path) as db:
                db.executescript("""
                    create table workflow_entity(active,activeVersionId,name);
                    insert into workflow_entity values(1,'rev','test');
                    create table execution_entity(status,finished,waitTill);
                    insert into execution_entity values('waiting',0,'tomorrow');
                    create table webhook_entity(path); insert into webhook_entity values('test');
                    create table credentials_entity(data); insert into credentials_entity values('SYNTHETIC');
                """)
            restore.sanitize_sqlite(path)
            with sqlite3.connect(path) as db:
                self.assertEqual(db.execute('select * from workflow_entity').fetchone(),(0,None,'test'))
                self.assertEqual(db.execute('select * from credentials_entity').fetchone(),('SYNTHETIC',))
                self.assertEqual(db.execute('select * from execution_entity').fetchone(),('canceled',1,None))
                self.assertFalse(db.execute('select * from webhook_entity').fetchall())

    def test_archive_layout_and_rejections(self):
        for name,kind,valid in [('uploads/a',tarfile.REGTYPE,True),('../escape',tarfile.REGTYPE,False),
                                 ('uploads/l',tarfile.SYMTYPE,False)]:
            with tempfile.TemporaryDirectory() as temp:
                root=Path(temp)
                with tarfile.open(root/'input','w') as archive:
                    info=tarfile.TarInfo(name)
                    info.type=kind
                    if valid:
                        info.size=4
                    archive.addfile(info,io.BytesIO(b'test'))
                if valid:
                    restore.unpack(root/'input',root/'out','uploads')
                    self.assertEqual((root/'out/a').read_bytes(),b'test')
                else:
                    with self.assertRaises(ValueError):
                        restore.unpack(root/'input',root/'out','uploads')


class RestoreDiagnostics(unittest.TestCase):
    def test_report_contains_only_stage_and_category(self):
        import subprocess
        marker=b'SYNTHETIC_PRIVATE'
        failure=subprocess.CalledProcessError(1,[marker],stderr=b'pg_restore: error: could not execute query: ERROR:  role "SYNTHETIC_PRIVATE" does not exist\nDETAIL: SYNTHETIC_PRIVATE')
        with self.assertRaises(restore.RestoreFailure) as caught:
            with restore.stage('pg-n8n: database import'):
                raise failure
        self.assertEqual(str(caught.exception),'pg-n8n: database import: role does not exist (exit 1)')
        self.assertEqual(restore.diagnostic(b'DETAIL: SYNTHETIC_PRIVATE'), 'unclassified client/server failure')

    def test_containerd_config_digest(self):
        import hashlib
        import json
        from unittest.mock import patch
        blob=b'{"architecture":"amd64"}'
        def save(*args):
            with tarfile.open(args[-2],'w') as archive:
                for name,data in [('manifest.json',json.dumps([{'Config':'config.json'}]).encode()),('config.json',blob)]:
                    item=tarfile.TarInfo(name)
                    item.size=len(data)
                    archive.addfile(item,io.BytesIO(data))
        with patch.object(restore,'command',side_effect=save):
            restore.verify_config_id('immutable-local-id','sha256:'+hashlib.sha256(blob).hexdigest())
            with self.assertRaises(ValueError):
                restore.verify_config_id('immutable-local-id','sha256:'+'0'*64)

    def test_restore_order(self):
        import inspect
        source=inspect.getsource(restore.main)
        self.assertLess(source.index("stage('Image preflight: anonymizer')"),source.index('shutil.copyfile'))
        helper=inspect.getsource(restore.import_database)
        self.assertLess(helper.index('roles import'),helper.index('database import (one transaction)'))
        self.assertLess(source.index('            import_database('),source.index('imported extensions and Learning'))
        self.assertIn("'pg_restore','--exit-on-error','--single-transaction'",helper)

    def test_import_failure_stages_and_cleanup(self):
        import subprocess
        with tempfile.TemporaryDirectory() as tmp:
            directory=Path(tmp)/'pg-n8n'
            directory.mkdir()
            for filename in ('roles.sql','database.dump'):
                (directory/filename).touch()
            for failing,expected in [('roles','roles import'),('dump','database import')]:
                calls=[]
                def execute(svc,*argv,**kwargs):
                    calls.append(argv)
                    if argv[0]=='mktemp':
                        return b'/tmp/pixeldesk-restore.ABCDEFGH'
                    if 'server_version_num' in argv[-1]:
                        return b'16'
                    if 'pg_available_extensions' in argv[-1]:
                        return b'1'
                    if (failing=='roles' and argv[0]=='psql' and '-f' in argv) or (failing=='dump' and '--exit-on-error' in argv):
                        raise subprocess.CalledProcessError(1,'PRIVATE',stderr=b'PRIVATE')
                    return b''
                with self.assertRaisesRegex(restore.RestoreFailure,expected):
                    restore.import_database(execute,'pg-n8n','n8n','pg-n8n',Path(tmp),['psql'])
                self.assertEqual(calls[-1][0],'rm')
                self.assertEqual(any('--exit-on-error' in call for call in calls),failing=='dump')


class BootstrapGrantor(unittest.TestCase):
    def test_scoped_rewrite_and_evidence(self):
        import hashlib
        prefix=b"COMMENT ON ROLE n8n IS 'GRANTED BY n8n';\n--\n-- Role memberships\n--\n"
        record=b'GRANT "n8n" TO n8n WITH ADMIN OPTION, INHERIT FALSE, SET TRUE GRANTED BY "n8n";\n'
        delegated=b'GRANT "n8n" TO reader GRANTED BY delegate;\n'
        original=prefix+record+delegated
        proof=dict(oid=10,rolname='n8n',roles_sha256=hashlib.sha256(original).hexdigest())
        mapped,count=restore.map_bootstrap(original,proof)
        self.assertEqual(count,1)
        self.assertEqual(mapped,prefix+record.replace(b'BY "n8n"',b'BY pixeldesk_restore_admin')+delegated)
        for bad in (dict(oid=42),dict(roles_sha256='0'*64)):
            with self.assertRaises(ValueError):
                restore.map_bootstrap(original,proof|bad)
        malformed=original+b'GRANT malformed;\n'
        with self.assertRaises(ValueError):
            restore.map_bootstrap(malformed,proof|dict(roles_sha256=hashlib.sha256(malformed).hexdigest()))
