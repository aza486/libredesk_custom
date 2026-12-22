"""Import a trusted logical export into a quarantined, empty local Docker installation."""
import argparse
from contextlib import contextmanager
import hashlib
import tempfile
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


class RestoreFailure(Exception):
    """Only fixed phase names and allowlisted diagnostics may reach the console."""


def diagnostic(stderr):
    # Inspect server/client diagnostics privately. Never interpolate a matched token.
    rules = (
        (b'unsupported version', 'unsupported dump archive version'),
        (b'could not find header', 'invalid dump header'),
        (b'not a valid archive', 'invalid dump format'),
        (b'could not read from input file', 'archive read failed'),
        (b'could not uncompress', 'archive decompression failed'),
        (b'could not seek', 'archive seek failed'),
        (b'extension "vector" is not available', 'pgvector unavailable'),
        (b'extension "pgcrypto" is not available', 'pgcrypto unavailable'),
        (b'could not open extension control file', 'extension control file unavailable'),
        (b'unrecognized configuration parameter "transaction_timeout"', 'client requested unsupported transaction_timeout'),
        (b'unrecognized configuration parameter', 'unsupported server configuration parameter'),
        (b'no space left on device', 'insufficient disk space'),
        (b'permission denied', 'insufficient privileges'),
        (b'violates foreign key constraint', 'foreign key constraint failed'),
        (b'duplicate key value', 'unique constraint failed'),
    )
    for line in (stderr or b'').lower().splitlines():
        # Ignore echoed SQL, CONTEXT, COPY rows, identifiers and DETAIL.
        if not re.search(rb'(?:^|: )(?:error|fatal):',line):
            continue
        for pattern, category in rules:
            if pattern in line:
                return category
        for obj in (b'role', b'relation', b'type', b'schema'):
            for suffix in (b'does not exist', b'already exists'):
                if re.search(rb'\b'+obj+rb' "[^"]+" '+suffix,line):
                    return (obj+b' '+suffix).decode()
    return 'unclassified client/server failure'


@contextmanager
def stage(label):
    print(label, flush=True)
    try:
        yield
    except subprocess.CalledProcessError as exc:
        raise RestoreFailure(f'{label}: {diagnostic(exc.stderr)} (exit {exc.returncode})') from None
    except (ValueError, KeyError, OSError, sqlite3.Error, tarfile.TarError) as exc:
        raise RestoreFailure(f'{label}: validation or I/O failed ({type(exc).__name__})') from None


def verify_config_id(reference, expected):
    # containerd can expose an index/manifest ID in inspect.Id. Hash the actual
    # selected platform config. A tag, label or registry digest alone cannot prove it.
    with tempfile.TemporaryDirectory() as tmp:
        archive=Path(tmp)/'image.tar'
        command(*DOCKER,'image','save','--platform','linux/amd64','-o',str(archive),reference)
        with tarfile.open(archive) as tar:
            record, = json.load(tar.extractfile('manifest.json'))
            member=tar.getmember(record['Config'])
            check(member.isfile() and member.size <= 16*1024*1024,'Invalid image config')
            actual='sha256:'+hashlib.sha256(tar.extractfile(member).read()).hexdigest()
            check(actual==expected,'Image config ID mismatch')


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


# pg_dumpall --roles-only emits one membership per statement in this final section.
# Match the entire record so quoted names, members and WITH options remain verbatim.
IDENT = rb'(?:"(?:[^"\r\n]|"")*"|[a-z_][a-z0-9_$]*)'
OPTION = rb'(?:ADMIN (?:OPTION|TRUE|FALSE)|INHERIT (?:TRUE|FALSE)|SET (?:TRUE|FALSE))'
MEMBERSHIP = re.compile(rb'GRANT '+IDENT+rb' TO '+IDENT+rb'(?: WITH '+OPTION+rb'(?:, '+OPTION+
                        rb')*)? GRANTED BY (?P<grantor>'+IDENT+rb');')


def map_bootstrap(sql, evidence):
    check(evidence['oid']==10 and evidence['roles_sha256']==hashlib.sha256(sql).hexdigest(),
          'Source bootstrap evidence mismatch')
    source=evidence['rolname'].encode('utf-8')
    check(0<len(source)<=63 and not any(c in source for c in (b'\x00',b'\r',b'\n')),
          'Invalid source bootstrap identifier')
    marker=b'--\n-- Role memberships\n--\n'
    check(sql.count(marker)==1,'Unknown role export layout')
    prefix,section=sql.split(marker)
    changed=0
    lines=[]
    for line in section.splitlines(keepends=True):
        record=line.removesuffix(b'\n')
        if record.startswith(b'GRANT '):
            match=MEMBERSHIP.fullmatch(record)
            check(match is not None,'Unsupported role membership syntax')
            token=match['grantor']
            name=token[1:-1].replace(b'""',b'"') if token.startswith(b'"') else token
            if name==source and name!=ADMIN.encode():
                line=line[:match.start('grantor')]+ADMIN.encode()+line[match.end('grantor'):]
                changed+=1
        else:
            check(not record or record in (b'--',b'-- PostgreSQL database cluster dump complete')
                  or re.fullmatch(rb'\\unrestrict [A-Za-z0-9]+',record),'Unexpected membership section content')
        lines.append(line)
    return prefix+marker+b''.join(lines),changed


def import_database(exec_cmd, svc, dbname, folder, data, sql):
    with stage(f'{folder}: stage seekable archive'):
        archive=exec_cmd(svc,'mktemp','/tmp/pixeldesk-restore.XXXXXXXX').decode().strip()
        check(re.fullmatch(r'/tmp/pixeldesk-restore\.[A-Za-z0-9]{8}',archive),'Unexpected temporary path')
    try:
        with stage(f'{folder}: copy custom dump'):
            with (data/folder/'database.dump').open('rb') as f:
                exec_cmd(svc,'sh','-ec','cat > "$1"','restore',archive,stdin=f)
        with stage(f'{folder}: custom archive compatibility'):
            listing=exec_cmd(svc,'pg_restore','--list',archive)
            for field in ('Dumped from database version','Dumped by pg_dump version'):
                match=re.search(rb'^;\s*'+field.encode()+rb': (\d+(?:\.\d+){0,2})(?: |$)',listing,re.M)
                if match:
                    print(field+': '+match[1].decode('ascii'),flush=True)
        if svc=='pg-n8n':
            with stage('pg-n8n: server major and extension availability'):
                major=exec_cmd(svc,*sql,'-c',"SELECT current_setting('server_version_num')::int / 10000").strip()
                if major!=b'16':
                    raise RestoreFailure('pg-n8n: expected PostgreSQL major 16')
                for ext in ('pgcrypto','vector'):
                    available=exec_cmd(svc,*sql,'-c',f"SELECT count(*) FROM pg_available_extensions WHERE name='{ext}'")
                    if available.strip()!=b'1':
                        raise RestoreFailure(f'pg-n8n: required extension unavailable: {ext}')
        with stage(f'{folder}: roles import'):
            roles=data/folder/'roles.sql'
            proof=data/folder/'bootstrap-role.json'
            if svc=='pg-n8n' and (proof.exists() or proof.is_symlink()):
                check(proof.is_file() and proof.resolve()==proof,'Unsafe bootstrap evidence path')
                evidence=json.loads(proof.read_bytes())
                actual=exec_cmd(svc,*sql,'-c',"SELECT rolname FROM pg_roles WHERE oid=10 AND rolsuper AND rolname=current_user")
                check(actual.strip()==ADMIN.encode(),'Unexpected target bootstrap role')
                mapped,count=map_bootstrap(roles.read_bytes(),evidence)
                exec_cmd(svc,*sql,'--single-transaction','-f','-',data=mapped)
                Path('state/bootstrap-grantor.json').write_text(json.dumps(dict(
                    source_oid=10,source=evidence['rolname'],target=ADMIN,roles_sha256=evidence['roles_sha256'],
                    mapped_memberships=count)))
                print(f'pg-n8n: mapped {count} bootstrap grantor records',flush=True)
            else:
                with roles.open('rb') as f:
                    exec_cmd(svc,*sql,'--single-transaction','-f','-',stdin=f)
        with stage(f'{folder}: database import (one transaction)'):
            exec_cmd(svc,'pg_restore','--exit-on-error','--single-transaction','-U',ADMIN,'-d',dbname,archive)
    finally:
        import_failed=sys.exc_info()[0] is not None
        try:
            exec_cmd(svc,'rm','-f','--',archive)
        except subprocess.CalledProcessError:
            if not import_failed:
                raise RestoreFailure('Temporary archive cleanup failed')
            print('Temporary archive cleanup failed; keep target quarantined.',file=sys.stderr)


def parse_args(argv=None):
    parser=argparse.ArgumentParser(description='Logischer Restore auf ein leeres, abgeschottetes Ziel.')
    parser.add_argument('--interactive',action='store_true',help='Fehlende Angaben interaktiv abfragen (--migration)')
    parser.add_argument('--data-dir',type=Path,help='Verzeichnis des vollständigen, vertrauenswürdigen Exports')
    parser.add_argument('--offline-image-id',help='Vor dem Transfer unabhängig verifizierte Linux-amd64-Image-ID')
    parser.add_argument('--offline-image-ref',help='Lokal geladene Referenz; nur zusammen mit verifizierter Image-ID')
    args=parser.parse_args(argv)

    def ask(prompt, default=None):
        if not sys.stdin.isatty():
            raise RestoreFailure('Fehlende Angaben benötigen ein Terminal. Alternativ --restore mit vollständigen Optionen verwenden.')
        while True:
            try:
                value=input(prompt+(f' [{default}]' if default is not None else '')+': ').strip()
            except EOFError:
                raise RestoreFailure('Migration abgebrochen: Eingabe beendet. Es wurden noch keine Dienste gestartet.') from None
            if value:
                return value
            if default is not None:
                return default
            print('Bitte einen Wert angeben.',flush=True)

    if args.interactive:
        print('Logische Migration: vorhandenen Export auf ein leeres, dediziertes Docker-Ziel importieren.\n'
              'Kein In-place-Update (--migrate). Importierte Dienste bleiben abgeschottet; '
              'Postfächer und Workflows werden deaktiviert.',flush=True)
        if args.data_dir is None:
            args.data_dir=Path(ask('Datenverzeichnis des vollständigen Exports'))
        offline=bool(args.offline_image_id or args.offline_image_ref)
        if not offline:
            while True:
                mode=ask('Image-Bezug: online (Attestation und Downloads) oder offline (vorab geprüft)', 'online').lower()
                if mode in ('online','offline'):
                    offline=mode=='offline'
                    break
                print('Bitte online oder offline wählen.',flush=True)
        if offline:
            print('Die erwartete Image-ID muss vor dem Transfer unabhängig verifiziert worden sein. '
                  'Nicht aus dem ungeprüften Zielimage übernehmen.',flush=True)
            if not args.offline_image_id:
                while True:
                    value=ask('Unabhängig verifizierte Linux-amd64-Image-ID (sha256:...)')
                    if re.fullmatch('sha256:[0-9a-f]{64}',value):
                        args.offline_image_id=value
                        break
                    print('Image-ID muss sha256: und 64 kleine Hex-Zeichen enthalten.',flush=True)
            if not args.offline_image_ref:
                args.offline_image_ref=ask('Lokal geladene Image-Referenz (Tag oder ID)',args.offline_image_id)
    if args.data_dir is None:
        parser.error('--data-dir ist erforderlich (oder --migration für die geführte Eingabe).')
    if args.offline_image_ref and (not args.offline_image_id or args.offline_image_ref.startswith('-')):
        parser.error('--offline-image-ref benötigt eine verifizierte --offline-image-id und eine gültige Referenz.')
    if args.offline_image_id and not re.fullmatch('sha256:[0-9a-f]{64}',args.offline_image_id):
        parser.error('--offline-image-id muss sha256: und 64 kleine Hex-Zeichen enthalten.')
    return args


def main():
    args=parse_args()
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
        image=args.offline_image_ref or args.offline_image_id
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
        if info['Id']!=args.offline_image_id:
            with stage('Offline PixelDesk image configuration verification'):
                verify_config_id(info['Id'],args.offline_image_id)
        image=info['Id']
    root=base/'restore-state'
    root.mkdir(mode=0o700)
    os.chdir(root)
    (root/'config.sample.toml').symlink_to(base/'config.sample.toml')
    (root/'registry-digest.txt').symlink_to(base/'registry-digest.txt')
    initialize()
    passwords=dict(line.split('=',1) for line in Path('state/.env').read_text().splitlines())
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
        with stage(f'Image preflight: {service}'):
            if not args.offline_image_id:
                command(*DOCKER,'pull',services[service]['image'])
            dependency=json.loads(command(*DOCKER,'image','inspect',services[service]['image']))[0]
            check((dependency['Os'],dependency['Architecture'])==('linux','amd64'),'Incorrect service image platform')
    if not args.offline_image_id:
        command(*DOCKER,'build','-t',anon,str(base/'n8n/anonymizer'))
    with stage('Image preflight: anonymizer'):
        dependency=json.loads(command(*DOCKER,'image','inspect',anon))[0]
        check((dependency['Os'],dependency['Architecture'])==('linux','amd64'),'Incorrect anonymizer platform')
    with stage('Configuration copy'):
        shutil.copyfile(data/'libredesk/config.toml',Path('state/imported-config.toml'))
    config=Path('state/config.toml')
    text=config.read_text()
    generated=tomllib.loads(text)['app']['encryption_key']
    config.write_text(text.replace(f'encryption_key = "{generated}"','encryption_key = '+json.dumps(key,ensure_ascii=False))
                      .replace('user = "libredesk"','user = '+json.dumps(role)))
    check(tomllib.loads(config.read_text())['db']['user']==role,'Unexpected configuration template')
    with stage('Uploads extraction'):
        unpack(data/'libredesk/uploads.tar',root/'uploads','uploads')
    home=root/'n8n-home'
    home.mkdir()
    with stage('n8n configuration copy'):
        shutil.copyfile(data/'n8n/config',home/'config')
    with stage('n8n SQLite copy'):
        shutil.copyfile(data/'n8n/database.sqlite',home/'database.sqlite')
    with stage('n8n SQLite integrity and workflow quarantine'):
        sanitize_sqlite(home/'database.sqlite')
    with stage('n8n nodes extraction'):
        unpack(data/'n8n/nodes.tar',home/'nodes','nodes')
    with stage('n8n storage extraction'):
        unpack(data/'n8n/storage.tar',home/'storage','storage')
    for path in [home,*home.rglob('*')]:
        os.chown(path,1000,1000,follow_symlinks=False)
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
            with stage(f'{folder}: final PostgreSQL TCP readiness'):
                wait(lambda:exec_cmd(svc,'pg_isready','-h','127.0.0.1','-p','5432','-U',ADMIN,'-d',dbname))
                exec_cmd(svc,*sql,'-c','SELECT 1')
            import_database(exec_cmd,svc,dbname,folder,data,sql)
            with stage(f'{folder}: login validation and password rotation'):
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
                with stage('pg-n8n: imported extensions and Learning schema validation'):
                    count=exec_cmd(svc,*sql,'-c',"SELECT count(*) FROM pg_extension WHERE extname IN ('pgcrypto','vector')")
                    if count.strip()!=b'2':
                        raise RestoreFailure('pg-n8n: required extension missing after import')
                    exec_cmd(svc,*sql,'-c',"SELECT NULL::vector, count(*) FROM learning_reviews")
        Path('state/local-logins.json').write_text(json.dumps(rolesets))
        with stage('PixelDesk: database upgrade'):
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
            try:
                command(*compose,'stop')
            except subprocess.CalledProcessError:
                print('Compose stop failed. Check service state before recovery.', file=sys.stderr)
    print('Restore completed. Imported services remain quarantined.')


if __name__=='__main__':
    os.umask(0o077)
    try:
        main()
    except KeyboardInterrupt:
        sys.exit("Migration/Restore abgebrochen. Falls der Import bereits lief: Ziel abgeschottet lassen und Wiederherstellungshinweise prüfen.")
    except RestoreFailure as exc:
        sys.exit(str(exc))
    except Exception as exc:
        sys.exit(f'Restore stopped ({type(exc).__name__}). Check prerequisites and recovery instructions.')
