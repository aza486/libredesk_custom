"""Development version resolution and read-only release planning."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

STABLE = re.compile(r'v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)')
FILES = ('sbom.cdx.json', 'trivy-image.json', 'build-metadata.json')
IMAGE = 'ghcr.io/aza486/pixeldesk'


def require(valid):
    if not valid:
        raise ValueError('invalid release input')


def version(raw, mode):
    base = raw.removesuffix('\n')
    require(STABLE.fullmatch(base))
    require(mode in ('development', 'release-dry-run', 'stable'))
    return base if mode == 'stable' else base + '-dev'


PUBLIC_ASSETS = ('sbom.cdx.json', 'SHA256SUMS', 'build-metadata.json',
                 'release-manifest.json', 'registry-digest.txt', 'provenance-url.txt',
                 'release-notes.md')

REQUIRED_CHECKS = (
    'Go / Format, modules, build, vet',
    'Go / Unit, PostgreSQL, provider security',
    'Go / Learning and publisher PostgreSQL',
    'Go / Learning availability and lifecycle race',
    'Frontend / lint, Vitest, i18n, branding',
    'Frontend / packed runtime, Cypress components and E2E',
    'Security / Required',
)


def stable_plan(raw, *, tag, commit, protected_main_sha, source_ref, checks,
                collision, build, security, artifacts, provenance, approval):
    """Pure preflight only. Future trusted control must supply verified evidence."""
    target = version(raw, 'stable')
    require(tag == target and source_ref == 'refs/heads/main')
    require(re.fullmatch('[a-f0-9]{40}', commit) and commit == protected_main_sha)
    require(collision is False)
    for check in REQUIRED_CHECKS:
        require(checks.get(check) == (commit, 'success'))
    require(build['commit'] == commit and build['mode'] == 'stable')
    require(build['fresh'] is True and build['version'] == target)
    digest = build['digest']
    require(re.fullmatch('sha256:[a-f0-9]{64}', digest))
    for evidence in (security, artifacts, provenance, approval):
        require(evidence == (commit, target, digest, 'success'))
    return PUBLIC_ASSETS


def git(*args):
    return subprocess.check_output(['git', *args], text=True).strip()


def comparison(commit):
    # Ignore non-release names and tags outside this commit's ancestry.
    tags = git('tag', '--merged', commit).splitlines()
    candidates = [m for tag in tags if (m := STABLE.fullmatch(tag))]
    require(candidates)
    return max(candidates, key=lambda m: tuple(map(int, m.groups())))[0]


def validate(directory, env, built):
    require(env['PROVENANCE'] == 'success' and env['VERIFY_RESULT'] == 'success')
    require(re.fullmatch(r'sha256:[a-f0-9]{64}', env['DIGEST']))
    require(re.fullmatch(r'[a-f0-9]{40}', env['GITHUB_SHA']))
    for key in ('GITHUB_RUN_ID', 'GITHUB_RUN_ATTEMPT', 'ATTESTATION_ID', 'ARTIFACT_ID'):
        require(re.fullmatch('[1-9][0-9]*', env[key]))
    require({p.name for p in directory.iterdir()} == {*FILES, 'SHA256SUMS'})
    require(all(p.is_file() and not p.is_symlink() for p in directory.iterdir()))
    sums = (directory / 'SHA256SUMS').read_bytes()
    require(hashlib.sha256(sums).hexdigest() == env['SUMS_HASH'])
    hashes = {name: hashlib.sha256((directory / name).read_bytes()).hexdigest() for name in FILES}
    require(sums == ''.join(f'{h}  {name}\n' for name, h in hashes.items()).encode())
    data = json.loads((directory / 'build-metadata.json').read_bytes())
    require(data['application_version'] == built)
    require(data['git_commit'] == env['GITHUB_SHA'] and data['architecture'] == 'amd64')
    require(data['workflow_run_id'] == env['GITHUB_RUN_ID'] and data['run_attempt'] == env['GITHUB_RUN_ATTEMPT'])
    require(re.fullmatch('sha256:[a-f0-9]{64}', data['image_id']))
    return hashes


def preview(raw, directory, output, env):
    planned = version(raw, 'stable')
    candidate = env.get('RELEASE_MODE') == 'stable-candidate'
    built = planned if candidate else version(raw, 'release-dry-run')
    hashes = validate(directory, env, built)
    sha, digest = env['GITHUB_SHA'], env['DIGEST']
    require(git('rev-parse', 'HEAD') == sha)
    base = comparison(sha)
    count = int(git('rev-list', '--count', f'{base}..{sha}'))
    repo = 'https://github.com/aza486/libredesk_custom'
    evidence = f"{repo}/actions/runs/{env['GITHUB_RUN_ID']}/artifacts/{env['ARTIFACT_ID']}"
    proof = f"{repo}/attestations/{env['ATTESTATION_ID']}"
    notes = (f'{count} commits since reachable stable tag {base}. '
             'First PixelDesk release introduction and change highlights pending editorial review.')
    assets = list(PUBLIC_ASSETS)
    manifest = dict(product='PixelDesk', mode='release-dry-run', publishable=False,
                    planned_version=planned, development_version=built, commit=sha,
                    image=IMAGE, registry_digest=digest, platform='linux/amd64',
                    development_evidence=evidence, sbom=FILES[0], sha256=hashes,
                    provenance='verified', attestation=proof, planned_assets=assets,
                    comparison_base=base, release_notes_preview=notes)
    lines = ['# PixelDesk release preview — DEVELOPMENT ONLY', '',
             f'Planned {planned}. Actual build {built}. Not approved for stable use.',
             f'- Commit `{sha}`', f'- Development image `{IMAGE}@{digest}` (linux/amd64)',
             f'- [Verified build provenance]({proof})', f'- [Development evidence]({evidence})',
             f'- CycloneDX SBOM `{FILES[0]}`', '', '## Planned assets (regenerate for stable)',
             *[f'- `{name}`' for name in assets], '', '## Development SHA-256 (unsigned)',
             *[f'- `{h}  {name}`' for name, h in hashes.items()], '', '## Release notes draft', notes]
    output.mkdir()
    if candidate:
        manifest.pop('development_version')
        manifest.pop('development_evidence')
        manifest.update(mode='stable-candidate', application_version=built, evidence=evidence,
                        run_id=env['GITHUB_RUN_ID'], run_attempt=env['GITHUB_RUN_ATTEMPT'],
                        candidate_tag=f"{built[1:]}-candidate-{sha[:12]}-{env['GITHUB_RUN_ID']}-{env['GITHUB_RUN_ATTEMPT']}")
        for name in (*FILES, 'SHA256SUMS'):
            shutil.copyfile(directory / name, output / name)
        (output / 'registry-digest.txt').write_text(digest + '\n')
        (output / 'provenance-url.txt').write_text(proof + '\n')
        (output / 'release-notes.md').write_text(f'# PixelDesk {built} — candidate draft\n\n{notes}\n')
        lines = [f'# PixelDesk {built} stable candidate', f'{IMAGE}@{digest}', notes]
    (output / 'release-preview.md').write_text('\n'.join(lines) + '\n')
    (output / 'release-manifest.json').write_text(json.dumps(manifest, indent=2) + '\n')


if __name__ == '__main__':
    raw = Path('RELEASE_VERSION').read_bytes().decode('ascii')
    if sys.argv[1:] == ['development']:
        print(version(raw, 'development'))
    elif sys.argv[1:] == ['stable-candidate']:
        print(version(raw, 'stable'))
    elif sys.argv[1:] == ['release-dry-run']:
        temp = Path(os.environ['RUNNER_TEMP'])
        preview(raw, temp / 'development-evidence', temp / 'release-preview', os.environ)
    else:
        sys.exit('Unsupported or inactive release mode')
