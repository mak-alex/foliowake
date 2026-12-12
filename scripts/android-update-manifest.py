#!/usr/bin/env python3
import hashlib
import json
from pathlib import Path
import sys

config_path, apk_path = map(Path, sys.argv[1:])
config = json.loads(config_path.read_text())
version = config['version']
major, minor, patch = map(int, version.split('-', 1)[0].split('.'))
code = config.get('android', {}).get('versionCode') or (major * 10000 + minor * 100 + patch)
assert 0 < code <= 2100000000
with apk_path.open('rb') as apk:
    digest = hashlib.file_digest(apk, 'sha256').hexdigest()
manifest = {'version': version, 'version_code': code, 'size': apk_path.stat().st_size, 'sha256': digest}
changelog = Path(__file__).resolve().parent.parent / 'CHANGELOG.md'
active_section = False
changes = []
for line in changelog.read_text(encoding='utf-8').splitlines():
    if line.startswith('## '):
        if active_section:
            break
        active_section = line[3:].strip() == version
    elif active_section and line.startswith('- '):
        changes.append(line[2:].strip())
if changes:
    if len(changes) > 8 or any(not 0 < len(change.encode('utf-8')) <= 384 for change in changes):
        raise ValueError(f'Проверьте количество и длину пунктов списка изменений для {version}')
    manifest['changes'] = changes
print(json.dumps(manifest, ensure_ascii=False))
