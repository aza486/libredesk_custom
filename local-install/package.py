"""Build the allowlisted Linux installer from tracked distribution inputs."""
import io
import re
import subprocess
import sys
import tarfile
from pathlib import Path


def package(out, version, digest, commit):
    if not re.fullmatch(r'v(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}', version) or not re.fullmatch('sha256:[a-f0-9]{64}', digest):
        raise ValueError('invalid release identity')
    if not re.fullmatch('[a-f0-9]{40}', commit):
        raise ValueError('invalid candidate commit')
    files = ['LICENSE','config.sample.toml','docker-compose.yml','local-install/install.sh',
             'local-install/restore.py','local-install/lifecycle.py','local-install/setup.py','local-install/INSTALL.md','local-install/n8n/docker-compose.yml']
    files += [name for name in subprocess.check_output(
        ['git','ls-files','local-install/n8n/anonymizer','local-install/n8n-postgres'],text=True).splitlines()
              if '/tests/' not in name]
    with tarfile.open(out/f'pixeldesk-{version}-linux-amd64.tar.gz','w:gz') as archive:
        for name in files + ['registry-digest.txt','release-commit.txt','release-version.txt']:
            data = (digest+'\n').encode() if name=='registry-digest.txt' else ((commit+'\n').encode() if name=='release-commit.txt' else ((version+'\n').encode() if name=='release-version.txt' else Path(name).read_bytes()))
            if name=='docker-compose.yml':
                if data.count(b'    build: .\n')!=1:
                    raise ValueError('unexpected app build contract')
                data=data.replace(b'    build: .\n',f'    image: ghcr.io/aza486/pixeldesk@{digest}\n'.encode()).replace(b'"9000:9000"',b'"127.0.0.1:9000:9000"')
            if name=='local-install/n8n/docker-compose.yml':
                for port in (5434,5678,8001):
                    data=data.replace(f'- {port}:'.encode(),f'- 127.0.0.1:{port}:'.encode())
            info=tarfile.TarInfo('pixeldesk/'+name.removeprefix('local-install/'))
            info.mode=0o755 if name.endswith('install.sh') else 0o644
            info.size=len(data)
            archive.addfile(info,io.BytesIO(data))


if __name__=='__main__':
    package(Path(sys.argv[1]), *sys.argv[2:])
