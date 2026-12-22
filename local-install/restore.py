"""Import a trusted logical export into a quarantined, empty local Docker installation."""
import argparse
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import sqlite3
import subprocess
import sys
import tarfile
import time
import tomllib

from setup import initialize

INPUTS = ('libredesk/config.toml','libredesk/database.dump','libredesk/roles.sql','libredesk/uploads.tar',
          'pg-n8n/database.dump','pg-n8n/roles.sql','n8n/database.sqlite','n8n/config','n8n/encryption-key',
          'n8n/nodes.tar','n8n/storage.tar')
DOCKER = ['docker','--host','unix:///var/run/docker.sock']
PROJECT = 'pixeldesk-restore'
ADMIN = 'pixeldesk_restore_admin'


def check(ok, message):
    if not ok:
        raise ValueError(message)


def command(*args, stdin=None, data=None):
    # Imported credentials, SQL diagnostics and configuration stay out of terminal logs.
    return subprocess.run(args, stdin=stdin, input=data, capture_output=True, check=True).stdout


def unpack(source, dest, prefix):
    dest.mkdir(mode=0o700)
    links=[]
    with tarfile.open(source) as archive:
        for item in archive:
            path=Path(item.name)
            check(not path.is_absolute() and '..' not in path.parts and (item.isfile() or item.isdir() or item.issym()),
                  'Unsafe archive member')
            parts=path.parts
            if parts[:1]==(prefix,):
                parts=parts[1:]
            target=dest.joinpath(*parts)
            if item.issym():
                link=Path(item.linkname)
                check(parts and item.linkname and not link.is_absolute() and
                      (target.parent/link).resolve().is_relative_to(dest.resolve()),'Unsafe archive link')
                links.append((target,link))
            elif item.isdir():
                target.mkdir(parents=True,exist_ok=True)
            else:
                target.parent.mkdir(parents=True,exist_ok=True)
                with target.open('xb') as out, archive.extractfile(item) as src:
                    shutil.copyfileobj(src,out)
                target.chmod(0o700 if item.mode & 0o111 else 0o600)

    for target,link in links:
        check(target.parent.resolve().is_relative_to(dest.resolve()) and
              (target.parent/link).resolve().is_relative_to(dest.resolve()),'Unsafe archive link')
        target.parent.mkdir(parents=True,exist_ok=True)
        target.symlink_to(link)


def n8n_key(config, separate):
    key=config.get('encryptionKey')
    check(isinstance(key,str) and bool(key.strip()) and (not separate or separate==key),
          'Missing or conflicting n8n encryption key')
    return key


def sanitize_sqlite(path):
    with sqlite3.connect(path) as db:
        check(db.execute('PRAGMA integrity_check').fetchall()==[('ok',)],'Invalid n8n SQLite database')
        cols={r[1] for r in db.execute('pragma table_info(workflow_entity)')}
        db.execute('UPDATE workflow_entity SET active=0'+(', activeVersionId=NULL' if 'activeVersionId' in cols else ''))
        db.execute('DELETE FROM webhook_entity')
        db.execute("UPDATE execution_entity SET status='canceled', finished=1, waitTill=NULL WHERE status IN ('new','running','waiting') OR waitTill IS NOT NULL")
        check(not db.execute('SELECT 1 FROM workflow_entity WHERE active LIMIT 1').fetchone(),'Workflow still active')


def wait(fn):
    for _ in range(90):
        try:
            fn()
            return
        except subprocess.CalledProcessError:
            time.sleep(2)
    raise ValueError('Service readiness timeout')


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--data-dir',type=Path,required=True)
    parser.add_argument('--offline-image-id',help='Image ID independently verified before offline transfer')
    args=parser.parse_args()
    base=Path.cwd()
    data=args.data_dir.resolve(strict=True)
    check(os.geteuid()==0 and os.uname().machine=='x86_64','Local root and Linux amd64 required')
    for k in list(os.environ):
        if k.startswith(('COMPOSE_','DOCKER_','LIBREDESK_','POSTGRES_','N8N_','OPENAI_','TRANSCRIPTION_')):
            os.environ.pop(k)
    for name in INPUTS:
        path=data/name
        check(path.is_file() and path.resolve()==path and (name=='n8n/encryption-key' or path.stat().st_size>0),
              'Missing or unsafe input: '+name)
    check(not any((data/'n8n'/('database.sqlite'+s)).exists() for s in ('-wal','-journal')),
          'Supply a consistent standalone SQLite backup')
    check(not (base/'state').exists() and not (base/'restore-state').exists(),'Use an empty package directory')
    for options in (('ps','-aq'),('volume','ls','-q'),('network','ls','--filter','type=custom','-q')):
        check(not command(*DOCKER,*options).strip(),'Restore requires an empty dedicated Docker daemon')
    cfg=tomllib.loads((data/INPUTS[0]).read_text())
    key=cfg['app']['encryption_key']
    check(isinstance(key,str) and len(key.encode())==32,'Invalid PixelDesk encryption key')
    role=cfg['db']['user']
    check(re.fullmatch('[A-Za-z_][A-Za-z_0-9]{0,62}',role) and role!=ADMIN,'Unsupported application role')
    nconfig=json.loads((data/'n8n/config').read_bytes())
    n8n_key(nconfig,(data/'n8n/encryption-key').read_text().rstrip('\r\n'))
    digest=(base/'registry-digest.txt').read_text().strip()
    commit=(base/'release-commit.txt').read_text().strip()
    check(re.fullmatch('sha256:[0-9a-f]{64}',digest) and re.fullmatch('[0-9a-f]{40}',commit),'Invalid release identity')
    image='ghcr.io/aza486/pixeldesk@'+digest
    if args.offline_image_id:
        check(re.fullmatch('sha256:[0-9a-f]{64}',args.offline_image_id),'Invalid verified local image ID')
        image=args.offline_image_id
    else:
        command('gh','attestation','verify','oci://'+image,'--repo','aza486/libredesk_custom','--source-digest',commit,
                '--source-ref','refs/heads/main','--signer-workflow','aza486/libredesk_custom/.github/workflows/release.yml',
                '--predicate-type','https://slsa.dev/provenance/v1')
        command(*DOCKER,'pull',image)
    info=json.loads(command(*DOCKER,'image','inspect',image))[0]
    check(info['Architecture']=='amd64' and info['Os']=='linux' and
          info['Config']['Labels']['org.opencontainers.image.revision']==commit and
          info['Config']['Labels']['org.opencontainers.image.version']==(base/'release-version.txt').read_text().strip(),
          'Incorrect local release image')
    if args.offline_image_id:
        check(info['Id']==args.offline_image_id,'Local image ID mismatch')
    root=base/'restore-state'
    root.mkdir(mode=0o700)
    os.chdir(root)
    (root/'config.sample.toml').symlink_to(base/'config.sample.toml')
    (root/'registry-digest.txt').symlink_to(base/'registry-digest.txt')
    initialize()
    passwords=dict(line.split('=',1) for line in Path('state/.env').read_text().splitlines())
    shutil.copyfile(data/'libredesk/config.toml',Path('state/imported-config.toml'))
    config=Path('state/config.toml')
    text=config.read_text()
    generated=tomllib.loads(text)['app']['encryption_key']
    config.write_text(text.replace(f'encryption_key = "{generated}"','encryption_key = '+json.dumps(key,ensure_ascii=False))
                      .replace('user = "libredesk"','user = '+json.dumps(role)))
    check(tomllib.loads(config.read_text())['db']['user']==role,'Unexpected configuration template')
    unpack(data/'libredesk/uploads.tar',root/'uploads','uploads')
    home=root/'n8n-home'
    home.mkdir()
    shutil.copyfile(data/'n8n/config',home/'config')
    shutil.copyfile(data/'n8n/database.sqlite',home/'database.sqlite')
    sanitize_sqlite(home/'database.sqlite')
    unpack(data/'n8n/nodes.tar',home/'nodes','nodes')
    unpack(data/'n8n/storage.tar',home/'storage','storage')
    for path in [home,*home.rglob('*')]:
        os.chown(path,1000,1000,follow_symlinks=False)
    # Derive service images from the same packaged Compose definitions as fresh installation.
    def model(file):
        return json.loads(command(*DOCKER,'compose','--env-file','state/.env','-f',str(file),'config','--format','json'))['services']
    core=model(base/'docker-compose.yml')
    integration=model(base/'n8n/docker-compose.yml')
    services={k:{'image':v['image']} for k,v in (core|integration).items() if k!='anonymizer'}
    services['app']['image']=image
    anon='pixeldesk-restore-anonymizer:local'
    services['anonymizer']={'image':anon,'network_mode':'none'}
    for service in ('db','pg-n8n','redis','n8n'):
        if not args.offline_image_id:
            command(*DOCKER,'pull',services[service]['image'])
        command(*DOCKER,'image','inspect',services[service]['image'])
    if not args.offline_image_id:
        command(*DOCKER,'build','-t',anon,str(base/'n8n/anonymizer'))
    command(*DOCKER,'image','inspect',anon)
    rolesets={}
    for service,dbname in [('db','libredesk'),('pg-n8n','n8n')]:
        services[service].update(environment=dict(POSTGRES_USER=ADMIN,POSTGRES_PASSWORD=secrets.token_hex(32),
                                                  POSTGRES_DB=dbname),volumes=[f'{service}-data:/var/lib/postgresql/data'])
    services['redis']['volumes']=['redis-data:/data']
    services['app'].update(command=['./libredesk','--config','/libredesk/config.toml'],
                           volumes=[f'{config.resolve()}:/libredesk/config.toml:ro',f'{root}/uploads:/libredesk/uploads'],
                           ports=['127.0.0.1:9000:9000'])
    services['n8n'].update(network_mode='none',volumes=[f'{home}:/home/node/.n8n'],
                           environment=dict(N8N_DIAGNOSTICS_ENABLED='false',N8N_VERSION_NOTIFICATIONS_ENABLED='false',
                                            N8N_TEMPLATES_ENABLED='false',N8N_COMMUNITY_PACKAGES_ENABLED='false',
                                            N8N_RUNNERS_ENABLED='false',N8N_REINSTALL_MISSING_PACKAGES='false'))
    for svc in services.values():
        svc['logging']={'driver':'none'}
        if 'network_mode' not in svc:
            svc['dns']=['127.0.0.1']  # Docker resolves service names locally; external lookups have no upstream.
    spec=dict(services=services,networks={'default':{'internal':True,'driver_opts':
                   {'com.docker.network.bridge.gateway_mode_ipv4':'isolated'}}},
              volumes={k:{} for k in ('db-data','pg-n8n-data','redis-data')})
    Path('compose.json').write_text(json.dumps(spec))
    compose=[*DOCKER,'compose','-p',PROJECT,'-f','compose.json']
    def exec_cmd(svc,*argv,**kw):
        return command(*compose,'exec','-T',svc,*argv,**kw)
    started=False
    try:
        started=True
        command(*compose,'up','-d','--pull','never','db','pg-n8n','redis')
        for svc,dbname,folder in [('db','libredesk','libredesk'),('pg-n8n','n8n','pg-n8n')]:
            sql=['psql','-X','-qAt','-v','ON_ERROR_STOP=1','-U',ADMIN,'-d',dbname]
            wait(lambda:exec_cmd(svc,*sql,'-c','SELECT 1'))
            print(f'Importing {folder} roles and database',flush=True)
            with (data/folder/'roles.sql').open('rb') as f:
                exec_cmd(svc,*sql,'--single-transaction','-f','-',stdin=f)
            with (data/folder/'database.dump').open('rb') as f:
                exec_cmd(svc,'pg_restore','--exit-on-error','--single-transaction','-U',ADMIN,'-d',dbname,stdin=f)
            names=json.loads(exec_cmd(svc,*sql,'-c',"SELECT json_agg(rolname) FROM pg_roles WHERE rolcanlogin"))
            check(svc!='db' or role in names,'Application login missing')
            rolesets[svc]={}
            for login in names:
                if login==ADMIN:
                    continue
                password=passwords['POSTGRES_PASSWORD'] if (svc,login)==('db',role) else secrets.token_hex(32)
                ident='"'+login.replace('"','""')+'"'
                exec_cmd(svc,*sql,data=f"ALTER ROLE {ident} PASSWORD '{password}';".encode())
                rolesets[svc][login]=password
            if svc=='db':
                exec_cmd(svc,*sql,data=f'ALTER DATABASE libredesk OWNER TO "{role}";'.encode())
            if svc=='pg-n8n':
                exec_cmd(svc,*sql,'-c',"SELECT NULL::vector, count(*) FROM learning_reviews")
        Path('state/local-logins.json').write_text(json.dumps(rolesets))
        command(*compose,'run','--rm','--no-deps','--pull','never','app','./libredesk','--upgrade','--yes','--config','/libredesk/config.toml')
        exec_cmd('db','psql','-X','-v','ON_ERROR_STOP=1','-U',ADMIN,'-d','libredesk','-c',
                 'BEGIN; UPDATE inboxes SET enabled=false; UPDATE automation_rules SET enabled=false; UPDATE webhooks SET is_active=false; COMMIT;')
        command(*compose,'up','-d','--pull','never','--no-build')
        wait(lambda:exec_cmd('app','wget','-qO','/dev/null','http://127.0.0.1:9000/'))
        exec_cmd('app','./libredesk','--check-system-tags','--config','/libredesk/config.toml')
        wait(lambda:exec_cmd('n8n','node','-e',"fetch('http://127.0.0.1:5678/healthz/readiness').then(r=>process.exit(+!r.ok)).catch(()=>process.exit(1))"))
        wait(lambda:exec_cmd('anonymizer','python','-c',"import urllib.request;urllib.request.urlopen('http://localhost:8001/openapi.json',timeout=3)"))
        check(exec_cmd('redis','redis-cli','ping').strip()==b'PONG','Redis readiness failed')
        Path('COMPLETE').touch()
    finally:
        if started and not Path('COMPLETE').exists():
            command(*compose,'stop')
    print('Restore completed. Imported services remain quarantined.')


if __name__=='__main__':
    os.umask(0o077)
    try:
        main()
    except Exception as exc:
        sys.exit(f'Restore stopped ({type(exc).__name__}). Check prerequisites and recovery instructions.')
