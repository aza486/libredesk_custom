"""Cold backup and image-only transition on the local Linux Compose host."""
import argparse
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import uuid

APP = 'libredesk_app'
WRITERS = (APP, 'n8n', 'anonymizer')
STORES = ('libredesk_db', 'pg-n8n', 'libredesk_redis')
SERVICES = WRITERS + STORES
DOCKER = ('docker', '--host', 'unix:///var/run/docker.sock')
IMAGE = 'ghcr.io/aza486/pixeldesk'
TAR = ('tar', '--numeric-owner', '--acls', '--xattrs', '--xattrs-include=*', '--selinux', '--sparse')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def run(*args):
    return subprocess.check_output(args, text=True, stderr=subprocess.DEVNULL).strip()


def docker(*args):
    return run(*DOCKER, *args)


def inspect(name):
    return json.loads(docker('inspect', name))[0]


def confirm(mode, identity):
    phrase = f'{mode.upper()} {identity}'
    require(sys.stdin.isatty() and input(f'Type {phrase} to continue: ') == phrase, 'Confirmation required')


def inventory():
    paths = set()
    services = {}
    for name in SERVICES:
        info = inspect(name)
        labels = info['Config']['Labels']
        prefix = 'com.docker.compose.'
        project = labels[prefix+'project']
        require(project == ('libredesk-custom' if name in (APP, STORES[0], STORES[2]) else 'n8n'),
                'Unexpected Compose project')
        work = Path(labels[prefix+'project.working_dir'])
        files = labels[prefix+'project.config_files'].split(',')
        envs = labels.get(prefix+'project.environment_file', '').split(',')
        envs = [str(work / e) for e in envs if e]
        compose = ['compose','--project-directory',str(work),'-p',project]
        for env in envs:
            compose.extend(['--env-file',env])
        for file in files:
            compose.extend(['-f',file])
        paths.update(map(Path, [*envs,*files]))
        for optional in (work/'.env',work/'state'):
            if optional.exists():
                paths.add(optional)
        mounts = {}
        for m in info['Mounts']:
            require(m['Type'] in ('bind','volume'), 'Unsupported persistent mount')
            if m['Type']=='volume':
                v=json.loads(docker('volume','inspect',m['Name']))[0]
                require(v['Driver']=='local' and not v['Options'], 'External volume needs independent backup')
            src=Path(m['Source'])
            require(run('findmnt','-n','-o','FSTYPE','-T',str(src)) in ('ext4','xfs','btrfs','zfs'),
                    'Use a local filesystem for persistent mounts')
            paths.add(src)
            mounts[m['Destination']]=str(src)
        services[name]=dict(id=info['Id'],image=info['Image'],mounts=mounts,compose=compose,
                            service=labels[prefix+'service'],config_hash=labels[prefix+'config-hash'],
                            reference=info['Config']['Image'],work=str(work))
    for path in list(paths):
        require(path.is_absolute() and path.exists(), 'Missing backup input')
        paths.add(path.resolve())
    roots=sorted((p for p in paths if not any(parent in paths for parent in p.parents)),key=str)
    require(all(p != Path('/') and (p.is_file() or p.is_dir()) for p in roots),'Unsupported backup root')
    # Other running containers must not write into the cold backup.
    for cid in docker('ps','-q','--no-trunc').splitlines():
        if cid not in {s['id'] for s in services.values()}:
            for m in inspect(cid)['Mounts']:
                if m.get('RW') and m.get('Source'):
                    p=Path(m['Source']).resolve()
                    require(not any(p==r or p in r.parents or r in p.parents for r in roots),'Another container shares backup data')
    return services,roots


def stop():
    for group in (WRITERS,STORES):
        docker('stop','--timeout','120',*group)
    for name in SERVICES:
        state=inspect(name)['State']
        require(state['Status']=='exited' and state['ExitCode']!=137 and (name not in STORES or state['ExitCode']==0),'Container failed clean shutdown')


def archive(path, target):
    run(*TAR,'-cf',str(target),'-C',str(path.parent),'--',path.name)
    run(*TAR,'-df',str(target),'-C',str(path.parent))


def verify(directory, entries):
    names=['transition.json','app-image.tar',*[f'data-{i}.tar' for i in range(len(entries))]]
    lines=(directory/'SHA256SUMS').read_text().splitlines()
    require(len(lines)==len(names) and all(re.fullmatch('[a-f0-9]{64}  '+re.escape(n),l)
            for n,l in zip(names,lines)), 'Incomplete backup')
    subprocess.run(['sha256sum','--status','-c','SHA256SUMS'],cwd=directory,check=True)


def backup(directory, services, paths):
    require(not directory.exists() and all(directory!=p and p not in directory.parents for p in paths),
            'Choose a new backup outside all source paths')
    require(all(p.is_symlink() or p.stat().st_dev == p.parent.stat().st_dev for p in paths),
            'Use data subdirectories within mount points for recoverable staging')
    directory.mkdir(mode=0o700)
    docker('image','save','-o',str(directory/'app-image.tar'),services[APP]['image'])
    stop()
    for i,path in enumerate(paths):
        archive(path,directory/f'data-{i}.tar')
    meta=dict(host=Path('/etc/machine-id').read_text().strip(),daemon=docker('info','--format','{{.ID}}'),
              services=services,paths=list(map(str,paths)))
    (directory/'transition.json').write_text(json.dumps(meta))
    names=['transition.json','app-image.tar',*[f'data-{i}.tar' for i in range(len(paths))]]
    with (directory/'checksums.partial').open('x') as out:
        subprocess.run(['sha256sum',*names],cwd=directory,stdout=out,check=True)
    (directory/'checksums.partial').rename(directory/'SHA256SUMS')
    verify(directory,paths)
    os.sync()


def restore(path,target):
    # Preserve displaced files outside the restored tree, including DB WAL.
    if path.is_dir() and not path.is_symlink():
        saved=path.parent/(path.name+'.before-rollback-'+uuid.uuid4().hex)
        if path.stat().st_dev != path.parent.stat().st_dev:
            raise ValueError('Rollback requires staging on the same filesystem beside the data directory')
        saved.mkdir(mode=0o700)
        for child in path.iterdir():
            if child != saved:
                child.rename(saved/child.name)
    elif path.exists() or path.is_symlink():
        path.rename(path.parent/(path.name+'.before-rollback-'+uuid.uuid4().hex))
    run(*TAR,'-xpf',str(target),'-C',str(path.parent))


def apply(app, image):
    override=Path(app['work'])/('pixeldesk-image-'+uuid.uuid4().hex+'.json')
    with override.open('x') as stream:
        json.dump({'services':{'app':{'image':image}}},stream)
    docker('start',*STORES)
    docker(*app['compose'],'-f',str(override),'up','-d','--no-deps','--no-build','--pull','never',app['service'])
    docker('start','anonymizer','n8n')
    require(inspect(APP)['Image']==docker('image','inspect','--format','{{.Id}}',image),'Wrong running image')
    for _ in range(60):
        try:
            docker('exec',APP,'wget','-qO','/dev/null','http://127.0.0.1:9000/')
            docker('exec',APP,'./libredesk','--check-system-tags','--config','/libredesk/config.toml')
            require(all(inspect(n)['State']['Running'] for n in SERVICES),'Incomplete stack')
            print('Verified. Include this Compose override last:',override)
            return
        except subprocess.CalledProcessError:
            time.sleep(2)
    raise ValueError('Readiness failed. Keep maintenance mode active.')


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('mode',choices=('migrate','upgrade','rollback'))
    parser.add_argument('--backup',required=True,type=Path)
    args=parser.parse_args([sys.argv[1].removeprefix('--'),*sys.argv[2:]])
    require(os.geteuid()==0 and run('uname','-sm')=='Linux x86_64','Local root and Linux amd64 required')
    directory=args.backup.resolve()
    with Path('/run/lock/pixeldesk-compose.lock').open('a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
        services,paths=inventory()
        app=services[APP]
        if args.mode=='rollback':
            require(directory.stat().st_uid==0 and directory.stat().st_mode & 0o077==0, 'Root-private backup required')
            meta=json.loads((directory/'transition.json').read_text())
            verify(directory,meta['paths'])
            require(meta['host']==Path('/etc/machine-id').read_text().strip() and
                    meta['daemon']==docker('info','--format','{{.ID}}'),'Wrong host or Docker daemon')
            for n in SERVICES:
                old=meta['services'][n]
                require(services[n]['mounts']==old['mounts'] and (n==APP or services[n]['id']==old['id']),
                        'Service identity or storage changed')
            require(set(meta['paths']) <= set(map(str,paths)), 'Installation paths changed')
            print('Current and restore image IDs:',app['image'],meta['services'][APP]['image'])
            confirm(args.mode,'libredesk-custom')
            rescue=directory.parent/(directory.name+'-before-rollback-'+uuid.uuid4().hex)
            backup(rescue,services,paths)
            for i,path in enumerate(meta['paths']):
                restore(Path(path),directory/f'data-{i}.tar')
            docker('image','load','-i',str(directory/'app-image.tar'))
            alias='pixeldesk-rollback:'+uuid.uuid4().hex
            docker('tag',meta['services'][APP]['image'],alias)
            return apply(meta['services'][APP],alias)
        digest=Path('registry-digest.txt').read_text().strip()
        commit=Path('release-commit.txt').read_text().strip()
        version=Path('release-version.txt').read_text().strip()
        require(re.fullmatch('sha256:[a-f0-9]{64}',digest) and re.fullmatch('[a-f0-9]{40}',commit)
                and re.fullmatch(r'v\d+\.\d+\.\d+',version),'Invalid release identity')
        target=IMAGE+'@'+digest
        require((args.mode=='upgrade')==(app['reference'].startswith(IMAGE+'@')) and app['reference']!=target,
                'Wrong mode or release already installed')
        require(docker(*app['compose'],'config','--hash',app['service']).split()[-1]==app['config_hash'],
                'Effective Compose configuration differs from running application')
        current=docker('exec',APP,'./libredesk','--version')
        previous=re.search(r'(?<![\w.])v?(\d+)\.(\d+)\.(\d+)',current)
        require(previous and tuple(map(int,previous.groups()))<=tuple(map(int,version[1:].split('.'))),'Unsupported downgrade')
        run('gh','attestation','verify','oci://'+target,'--repo','aza486/libredesk_custom','--source-digest',commit,
            '--source-ref','refs/heads/main','--signer-workflow','aza486/libredesk_custom/.github/workflows/release.yml',
            '--predicate-type','https://slsa.dev/provenance/v1')
        print('Current:',current,app['image'],docker('image','inspect','--format','{{json .RepoDigests}}',app['image']))
        print('Target:',version,target)
        confirm(args.mode,'libredesk-custom')
        backup(directory,services,paths)
        docker('pull',target)
        require(docker('image','inspect','--format','{{index .Config.Labels "org.opencontainers.image.version"}}',target)==version,
                'Image version mismatch')
        apply(app,target)


if __name__=='__main__':
    os.umask(0o077)
    try:
        main()
    except (ValueError,OSError,subprocess.CalledProcessError) as error:
        sys.exit(str(error) if isinstance(error,ValueError) else
                 'Operation failed. Keep writers blocked. Inspect containers and backup before resuming.')
