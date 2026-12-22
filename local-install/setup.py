"""Generate private configuration once and initialize the dedicated workflow database."""
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile

ROLES=('schema_owner','n8n_workflow','libredesk_learning','n8n_case_publisher','n8n_vector')


def initialize():
    if Path('state').exists():
        for name in ('config.toml','.env','roles.env','identity'):
            if not Path('state',name).is_file():
                raise SystemExit('Incomplete state directory. Restore the complete backup.')
        if Path('state/identity').read_bytes()!=Path('registry-digest.txt').read_bytes():
            raise SystemExit('Existing state belongs to another release. Follow the upgrade procedure.')
        return
    with tempfile.TemporaryDirectory(dir='.') as tmp:
        private=Path(tmp)/'state'
        private.mkdir(mode=0o700)
        key=secrets.token_hex
        db=key(32)
        env=dict(POSTGRES_PASSWORD=db,LIBREDESK_SYSTEM_USER_PASSWORD='Aa9!'+key(24),
                 N8N_POSTGRES_PASSWORD=key(32),N8N_ENCRYPTION_KEY=key(32))
        text=Path('config.sample.toml').read_text()
        for old,new in [('your-32-char-random-string-here!',key(16)),('password = "libredesk"',f'password = "{db}"')]:
            if text.count(old)!=1:
                raise ValueError('unexpected config template')
            text=text.replace(old,new)
        (private/'config.toml').write_text(text)
        (private/'.env').write_text(''.join(f'{k}={v}\n' for k,v in env.items()))
        (private/'roles.env').write_text(''.join(f'{r}={key(32)}\n' for r in ROLES))
        (private/'identity').write_bytes(Path('registry-digest.txt').read_bytes())
        private.rename('state')


def schema():
    passwords=dict(line.split('=',1) for line in Path('state/roles.env').read_text().splitlines())
    env=os.environ | dict(PGHOST='127.0.0.1',PGPORT='5434',PGDATABASE='n8n',PGUSER='n8n',
                          PGPASSWORD=os.environ['N8N_POSTGRES_PASSWORD'],PGCONNECT_TIMEOUT='5')
    directory=Path('n8n-postgres')
    def sql(statement):
        subprocess.run(['psql','-Xq','-v','ON_ERROR_STOP=1'],input=statement,text=True,cwd=directory,
                       env=env,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    sql('\\i sql/000_extensions.sql\n')
    for role in ROLES:
        import re
        password=passwords[role]
        if not re.fullmatch('[a-f0-9]{64}',password):
            raise ValueError('invalid generated role credential')
        sql(f"SELECT 'CREATE ROLE {role} LOGIN PASSWORD ''{password}''' WHERE NOT EXISTS "
            f"(SELECT FROM pg_roles WHERE rolname='{role}')\\gexec\n")
    sql('GRANT CREATE ON SCHEMA public TO schema_owner;')
    env.update(PGUSER='schema_owner',PGPASSWORD=passwords['schema_owner'])
    for args in (['install.py'],['install.py','--check'],['configure_roles.py','--workflow-role','n8n_workflow',
                 '--case-publisher-role','n8n_case_publisher','--vector-role','n8n_vector']):
        subprocess.run([sys.executable,*args],cwd=directory,env=env,check=True)


if __name__=='__main__':
    os.umask(0o077)
    {'init':initialize,'schema':schema}[sys.argv[1]]()
