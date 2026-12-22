"""Read-only admission for a fresh stable candidate on protected main."""
import json
import os
from pathlib import Path
import subprocess

from release_preview import REQUIRED_CHECKS, require, version

REPO = 'aza486/libredesk_custom'


def api(path):
    pages = json.loads(subprocess.check_output(['gh', 'api', '--paginate', '--slurp', path]))
    require(isinstance(pages, list) and pages)
    return pages


def admit(env, raw, read=api):
    sha = env['GITHUB_SHA']
    require(env['GITHUB_REPOSITORY'] == REPO and env['GITHUB_REF'] == 'refs/heads/main'
            and env['GITHUB_EVENT_NAME'] == 'workflow_dispatch' and env['GITHUB_REF_PROTECTED'] == 'true')
    root = f'repos/{REPO}'
    target = version(raw, 'stable')
    tag = f"{target[1:]}-candidate-{sha[:12]}-{env['GITHUB_RUN_ID']}-{env['GITHUB_RUN_ATTEMPT']}"
    verify_checks(root, sha, read)
    verify_collisions(root, target, [tag], read)
    branch, = read(f'{root}/branches/main')
    require(branch['protected'] is True and branch['commit']['sha'] == sha)


def verify_checks(root, sha, read=api):
    for workflow, required in [('go.yml', REQUIRED_CHECKS[:4]), ('frontend-ci.yml', REQUIRED_CHECKS[4:6]),
                               ('security.yml', REQUIRED_CHECKS[6:])]:
        path = f'{root}/actions/workflows/{workflow}/runs?branch=main&event=push&head_sha={sha}'
        runs = [r for page in read(path) for r in page['workflow_runs']]
        run = max(runs, key=lambda r: r['id'])
        require(run['head_sha'] == sha and run['head_branch'] == 'main' and run['event'] == 'push'
                and run['path'] == f'.github/workflows/{workflow}' and run['conclusion'] == 'success')
        jobs = [j for page in read(f"{root}/actions/runs/{run['id']}/attempts/{run['run_attempt']}/jobs") for j in page['jobs']]
        for name in required:
            matches = [j for j in jobs if j['name'] == name]
            require(len(matches) == 1 and matches[0]['head_sha'] == sha and matches[0]['conclusion'] == 'success')
            print(f"{name}: {matches[0]['html_url']}")


def verify_collisions(root, target, extra_tags=(), read=api):
    refs = read(f'{root}/git/matching-refs/tags/{target}')
    require(all(r['ref'] != f'refs/tags/{target}' for page in refs for r in page))
    require(all(r['tag_name'] != target for page in read(f'{root}/releases') for r in page))
    verify_registry_tags(target, extra_tags, read)


def verify_registry_tags(target, extra_tags=(), read=api):
    versions = read('users/aza486/packages/container/pixeldesk/versions')
    require(all(not {target, target[1:], *extra_tags}.intersection(v['metadata']['container']['tags'])
                for page in versions for v in page))

if __name__ == '__main__':
    admit(os.environ, Path('RELEASE_VERSION').read_text())
