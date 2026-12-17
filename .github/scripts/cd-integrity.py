#!/usr/bin/env python3
"""Validate local release evidence and emit allowlisted, unsigned build metadata."""
import argparse
import json
import os
from pathlib import Path
import re


def require(condition):
    if not condition:
        raise ValueError('invalid release evidence')


def write_metadata(directory, image_id, architecture, environ):
    require(re.fullmatch(r'sha256:[a-f0-9]{64}', image_id) is not None)
    require(architecture == 'amd64')
    version, commit, run_id, attempt = (
        environ[key] for key in ('PIXELDESK_VERSION', 'GITHUB_SHA', 'GITHUB_RUN_ID', 'GITHUB_RUN_ATTEMPT'))
    require(re.fullmatch(r'v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?', version) is not None)
    require(re.fullmatch(r'[a-f0-9]{40}', commit) is not None)
    require(all(re.fullmatch(r'[1-9][0-9]*', value) for value in (run_id, attempt)))
    sbom = json.loads((directory / 'sbom.cdx.json').read_text())
    require(isinstance(sbom, dict) and sbom.get('bomFormat') == 'CycloneDX')
    require(sbom.get('specVersion') == '1.7' and type(sbom.get('version')) is int and sbom['version'] >= 1)
    components = sbom.get('components')
    require(isinstance(components, list) and bool(components))
    require(all(isinstance(item, dict) and isinstance(item.get('name'), str) and
                bool(item['name'].strip()) and isinstance(item.get('type'), str) and
                bool(item['type'].strip()) for item in components))
    report = json.loads((directory / 'trivy-image.json').read_text())
    require(isinstance(report, dict) and report.get('ArtifactType') == 'container_image')
    require(isinstance(report.get('Metadata'), dict) and report['Metadata'].get('ImageID') == image_id)
    require(isinstance(report.get('Results'), list) and bool(report['Results']))
    # Deliberately never serialize the environment, Docker config, or arbitrary CLI errors.
    metadata = {'application_version': version, 'git_commit': commit, 'image_id': image_id,
                'architecture': architecture, 'workflow_run_id': run_id, 'run_attempt': attempt}
    with (directory / 'build-metadata.json').open('x') as stream:
        stream.write(json.dumps(metadata, indent=2, sort_keys=True) + '\n')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--directory', type=Path, required=True)
    parser.add_argument('--image-id', required=True)
    parser.add_argument('--architecture', required=True)
    args = parser.parse_args()
    try:
        write_metadata(args.directory, args.image_id, args.architecture, os.environ)
    except (ValueError, KeyError, TypeError, OSError):
        print('Release evidence validation failed')
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
