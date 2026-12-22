"""Standalone integration regression; requires PostgreSQL 16 server tools on PATH."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

sys.path.insert(0,str(Path(__file__).resolve().parents[1]))
import restore


def call(*args, **kw):
    return subprocess.run(args,capture_output=True,check=True,**kw).stdout


def test():
    with tempfile.TemporaryDirectory() as tmp:
        base=Path(tmp)
        running=[]
        def sql(name,query):
            return call('psql','-XAt','-v','ON_ERROR_STOP=1','-h',str(base/name),'-U',name,
                        '-d','postgres','-c',query).strip()
        try:
            for name in ('n8n',restore.ADMIN):
                sock=base/name
                sock.mkdir(mode=0o700)
                cluster=sock/'data'
                call('initdb','-D',cluster,'-U',name,'--no-locale','-A','trust')
                call('pg_ctl','-D',cluster,'-l',sock/'server.log','-o',f"-c listen_addresses='' -k {sock}",'-w','start')
                running.append(cluster)
                assert sql(name,"select current_setting('server_version_num')::int/10000")==b'16'
            for query in ('CREATE ROLE learning_case_publisher','CREATE ROLE delegate_role','CREATE ROLE reader',
                          'CREATE ROLE "Another Member"',
                          'GRANT learning_case_publisher TO delegate_role WITH ADMIN TRUE, INHERIT FALSE, SET FALSE GRANTED BY n8n',
                          'GRANT learning_case_publisher TO reader WITH ADMIN FALSE, INHERIT TRUE, SET FALSE GRANTED BY delegate_role',
                          'GRANT learning_case_publisher TO "Another Member" WITH ADMIN FALSE, INHERIT FALSE, SET TRUE GRANTED BY n8n'):
                sql('n8n',query)
            dump=call('pg_dumpall','--roles-only','--no-role-passwords','-h',str(base/'n8n'),'-U','n8n')
            source=json.loads(sql('n8n',"select json_build_object('oid',oid::int,'rolname',rolname) from pg_roles where oid=10"))
            source['roles_sha256']=hashlib.sha256(dump).hexdigest()
            psql=['psql','-X','-v','ON_ERROR_STOP=1','--single-transaction','-h',str(base/restore.ADMIN),
                  '-U',restore.ADMIN,'-d','postgres','-f','-']
            failed=subprocess.run(psql,input=dump,capture_output=True)
            assert failed.returncode and b'permission denied to grant privileges as role "n8n"' in failed.stderr
            assert b'The grantor must have the ADMIN option on role "learning_case_publisher"' in failed.stderr
            assert sql(restore.ADMIN,"select count(*) from pg_roles where rolname='n8n'")==b'0'
            assert sql(restore.ADMIN,"select rolname from pg_roles where oid=10 and rolsuper and rolname=current_user")==restore.ADMIN.encode()
            mapped,count=restore.map_bootstrap(dump,source)
            assert count==2
            call(*psql,input=mapped)
            query="""select json_agg(json_build_array(r.rolname,m.rolname,g.rolname,a.admin_option,
                         a.inherit_option,a.set_option) order by r.rolname,m.rolname,g.rolname)
                     from pg_auth_members a join pg_roles r on r.oid=a.roleid
                     join pg_roles m on m.oid=a.member join pg_roles g on g.oid=a.grantor"""
            expected=json.loads(sql('n8n',query))
            for row in expected:
                if row[2]=='n8n':
                    row[2]=restore.ADMIN
            assert json.loads(sql(restore.ADMIN,query))==expected
            print('PostgreSQL',sql('n8n','show server_version').decode(),': original error, rollback and complete memberships verified')
        finally:
            for cluster in reversed(running):
                call('pg_ctl','-D',cluster,'-m','fast','-w','stop')


if __name__=='__main__':
    test()
