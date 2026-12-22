"""Check the distribution as a consumer, independently of the packaging list."""
import hashlib
from pathlib import Path
import re
import subprocess
import sys
from tempfile import TemporaryDirectory
from zipfile import ZipFile

BASE = 'PUKEY_GODDESS_SHOT_TRICK/Binaries/Win64/'
MOD = BASE + 'ue4ss/Mods/RefluxDGLab/'
SCRIPTS = ('main', 'game', 'link', 'settings', 'panel', 'panel_state',
           'panel_umg', 'i18n', 'panel_i18n')
NOTICES = {
    'Go.txt': '911f8f5782931320f5b8d1160a76365b83aea6447ee6c04fa6d5591467db9dad',
    'websocket.txt': '2be1b548b0387ca8948e1bb9434e709126904d15f622cc2d0d8e7f186e4d122d',
    'go-qrcode.txt': '4cdab772de606bdf53e174b2f5d6a2c398156380ca1f763122198cece531d02c',
}


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def verify(path, loader, lua):
    files = {MOD + 'enabled.txt': b'# RefluxDGLab\n', MOD + 'LICENSE': Path('LICENSE').read_bytes()}
    require(files[MOD + 'LICENSE'].startswith(b'MIT License\n') and
            b'THE SOFTWARE IS PROVIDED "AS IS"' in files[MOD + 'LICENSE'], 'Missing MIT terms')
    for binary in ('RefluxBridge.exe', 'RefluxLaunch.dll'):
        files[MOD + binary] = (Path('build') / binary).read_bytes()
    for name in SCRIPTS:
        script = f'Scripts/{name}.lua'
        files[MOD + script] = (Path('mod') / script).read_bytes()
    if loader:
        with ZipFile(loader) as original:
            for name in ('dwmapi.dll', 'ue4ss/UE4SS.dll', 'ue4ss/UE4SS-settings.ini',
                         'ue4ss/LICENSE', 'ue4ss/UE4SS_SDK_Backends/UE4SS.json'):
                files[BASE + name] = original.read(name)
        files[BASE + 'ue4ss/Mods/mods.txt'] = b'RefluxDGLab : 1\r\n'

    with ZipFile(path) as archive, TemporaryDirectory() as tmp:
        names = archive.namelist()
        expected = set(files) | {MOD + 'licenses/' + n for n in NOTICES}
        require(len(names) == len(expected) and set(names) == expected,
                f'{path}: duplicate or unexpected/missing entries: {expected ^ set(names)}')
        for name, data in files.items():
            require(data and archive.read(name) == data, f'{path}: invalid {name}')
        for name, digest in NOTICES.items():
            notice = archive.read(MOD + 'licenses/' + name)
            require(hashlib.sha256(notice).hexdigest() == digest, f'{path}: changed {name}')

        # Only packaged Lua is on the relative search path. The i18n source
        # scanner also needs the four Go files that define IPC messages.
        root = Path(tmp)
        for name in SCRIPTS:
            script = f'Scripts/{name}.lua'
            dest = root / 'mod' / script
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(archive.read(MOD + script))
        for name in ('cmd/bridge/bridge.go', 'internal/device/control.go',
                     'internal/device/server.go', 'internal/device/protocol.go'):
            (root / name).parent.mkdir(parents=True, exist_ok=True)
            (root / name).write_bytes(Path(name).read_bytes())
        for test in ('game', 'panel_test', 'integration', 'i18n'):
            subprocess.run([lua, '-E', '-e', 'package.path="";package.cpath=""',
                            Path(f'tests/{test}.lua').resolve()], cwd=root, check=True)
        print(f'{path}: {len(names)} files, notices and isolated Lua tests OK')


if __name__ == '__main__':
    lua, *extra = sys.argv[1:]
    jobs = [('mod-only', None)]
    if extra:
        jobs.append(('win64', extra[0]))
    lines = Path('dist/SHA256SUMS').read_text('ascii').splitlines()
    require(len(lines) == len(jobs), 'Unexpected checksum count')
    version = None
    for line, (kind, loader) in zip(lines, jobs):
        match = re.fullmatch(r'([a-f0-9]{64})  PUKEY-DG-LAB-([0-9A-Za-z.-]+)-' + kind + r'\.zip', line)
        require(match and version in (None, match[2]), 'Unexpected archive name or version')
        version = match[2]
        path = Path('dist') / line[66:]
        require(hashlib.sha256(path.read_bytes()).hexdigest() == match[1], f'{path}: SHA-256 mismatch')
        verify(path, loader, lua)
