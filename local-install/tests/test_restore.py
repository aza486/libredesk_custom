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
