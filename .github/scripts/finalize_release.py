"""Verify one approved candidate and assemble the files for a draft release."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess

from candidate_preflight import api, verify_checks, verify_collisions, REPO
from release_preview import require, version, IMAGE, FILES


def validate(env, run, manifest, metadata):
    sha, digest, target, rid = (env[k] for k in ('COMMIT', 'DIGEST', 'VERSION', 'CANDIDATE'))
    require(re.fullmatch('[a-f0-9]{40}', sha) and re.fullmatch('sha256:[a-f0-9]{64}', digest))
    require(re.fullmatch('[1-9][0-9]*', rid) and str(run['id']) == rid)
    require(run['head_sha'] == sha and run['head_branch'] == 'main' and run['event'] == 'workflow_dispatch'
            and run['conclusion'] == 'success' and run['path'] == '.github/workflows/release.yml'
            and run['repository']['full_name'] == REPO and run['head_repository']['full_name'] == REPO)
    attempt = str(run['run_attempt'])
    expected = dict(mode='stable-candidate', application_version=target, planned_version=target,
                    image=IMAGE, registry_digest=digest, commit=sha, run_id=rid, run_attempt=attempt,
                    provenance='verified', platform='linux/amd64',
                    candidate_tag=f'{target[1:]}-candidate-{sha[:12]}-{rid}-{attempt}')
    require(all(manifest[k] == v for k, v in expected.items()))
    require(metadata['git_commit'] == sha and metadata['application_version'] == target
            and metadata['workflow_run_id'] == rid and metadata['run_attempt'] == attempt
            and metadata['architecture'] == 'amd64')


def verify_commit(candidate, workflow, checkout, branch):
    require(branch['protected'] is True and candidate == workflow == checkout == branch['commit']['sha'])


def public_manifest(manifest, directory, commit):
    raw = 'trivy-image.json'
    hashes = {name: hashlib.sha256((directory/name).read_bytes()).hexdigest() for name in FILES}
    require(manifest['sha256'] == hashes)
    (directory/raw).unlink()  # The verified candidate archive retains the full report.
    manifest['sha256'] = {name: value for name, value in hashes.items() if name != raw}
    manifest['planned_assets'] = sorted(path.name for path in directory.iterdir())
    manifest.update(mode='stable', release_version=manifest['application_version'], installer_commit=commit)


def main():
    e = os.environ
    sha, rid, target, digest = (e[k] for k in ('COMMIT', 'CANDIDATE', 'VERSION', 'DIGEST'))
    require(target == version(Path('RELEASE_VERSION').read_text(), 'stable'))
    require(re.fullmatch('[1-9][0-9]*', rid) and re.fullmatch('[a-f0-9]{40}', sha))
    root = 'repos/' + REPO
    branch, = api(root + '/branches/main')
    verify_commit(sha, e['GITHUB_SHA'], subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip(), branch)
    require(subprocess.check_output(['git','show',sha+':RELEASE_VERSION'],text=True).strip() == target)
    run, = api(f'{root}/actions/runs/{rid}')
    name = f"release-preview-stable-candidate-{sha}-{rid}-{run['run_attempt']}"
    artifacts = [a for p in api(f'{root}/actions/runs/{rid}/artifacts') for a in p['artifacts'] if a['name']==name]
    require(len(artifacts)==1 and artifacts[0]['expired'] is False)
    out = Path('dist-release')
    out.mkdir()
    # Read fixed entries only. Never extract paths supplied by the archive.
    import zipfile
    archive = Path(os.environ['RUNNER_TEMP']) / 'candidate.zip'
    with archive.open('xb') as f:
        subprocess.run(['gh','api',f"{root}/actions/artifacts/{artifacts[0]['id']}/zip"],stdout=f,check=True)
    require('sha256:'+hashlib.sha256(archive.read_bytes()).hexdigest()==artifacts[0]['digest'])
    with zipfile.ZipFile(archive) as z:
        for n in (*FILES,'release-manifest.json','SHA256SUMS','registry-digest.txt','provenance-url.txt'):
            require(z.namelist().count(n)==1)
            (out/n).write_bytes(z.read(n))
    m=json.loads((out/'release-manifest.json').read_text())
    validate(e, run, m, json.loads((out/'build-metadata.json').read_text()))
    sums=''.join(f"{hashlib.sha256((out/n).read_bytes()).hexdigest()}  {n}\n" for n in FILES)
    require((out/'SHA256SUMS').read_text()==sums and (out/'registry-digest.txt').read_text()==digest+'\n')
    require(re.fullmatch(r'https://github\.com/aza486/libredesk_custom/attestations/[1-9][0-9]*',m['attestation'])
            and (out/'provenance-url.txt').read_text()==m['attestation']+'\n')
    verify_checks(root, sha)
    verify_collisions(root,target)
    subprocess.run(['gh','attestation','verify','oci://'+IMAGE+'@'+digest,'--repo',REPO,
                    '--signer-workflow',REPO+'/.github/workflows/release.yml','--source-digest',sha,
                    '--source-ref','refs/heads/main','--predicate-type','https://slsa.dev/provenance/v1'],check=True)
    subprocess.run(['python3','local-install/package.py',str(out.resolve()),target,digest,sha],check=True)
    shutil.copyfile('local-install/RELEASE-NOTES.md',out/'release-notes.md')
    public_manifest(m, out, sha)
    (out/'release-manifest.json').write_text(json.dumps(m,indent=2)+'\n')
    (out/'SHA256SUMS').write_text(''.join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n"
                                           for p in sorted(out.iterdir()) if p.name!='SHA256SUMS'))
    subprocess.run(['sha256sum','-c','SHA256SUMS'],cwd=out,check=True)


if __name__=='__main__':
    main()
