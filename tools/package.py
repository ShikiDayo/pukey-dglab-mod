"""Deterministic local Windows / Proton archives, with a closed input list."""
import hashlib
from pathlib import Path
import struct
import subprocess
import sys
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

VERSION = '0.1.0-beta.1'  # Set to the reviewed version (without the v prefix) before tagging.
BASE = 'PUKEY_GODDESS_SHOT_TRICK/Binaries/Win64/'
MOD = BASE + 'ue4ss/Mods/PukeyDGLab/'
LOADER_HASH = '251ad0d1381a241750e036f5918cbf2b5d7ec58ebc608cb2dd09d459d0c81e45'
OUT = Path('dist')


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def loader(path):
    if sha(path) != LOADER_HASH:
        raise SystemExit('Expected the original UE4SS v4.0.0 release archive; SHA-256 mismatch')
    files = {BASE + 'ue4ss/Mods/mods.txt': b'PukeyDGLab : 1\r\n'}
    with ZipFile(path) as src:
        for name in ('dwmapi.dll', 'ue4ss/UE4SS.dll', 'ue4ss/LICENSE',
                     'ue4ss/UE4SS-settings.ini', 'ue4ss/UE4SS_SDK_Backends/UE4SS.json'):
            files[BASE + name] = src.read(name)
    return files


def binary(name):
    data = (Path('build') / name).read_bytes()
    pe, = struct.unpack_from('<I', data, 60)
    if data[pe:pe+6] != b'PE\0\0\x64\x86':
        raise SystemExit('Not Win64: ' + name)
    if name.endswith('.exe') and struct.unpack_from('<H', data, pe+24+68)[0] != 2:
        raise SystemExit('The controller must use the GUI subsystem')
    if name.endswith('.dll') and any(export not in data for export in (b'pukey_begin\x00', b'pukey_launch\x00')):
        raise SystemExit('Missing launcher export')
    return data


def go(*args):
    return Path(subprocess.check_output(['go', *args], text=True).strip())


def mod():
    files = {MOD+'enabled.txt': b'# PukeyDGLab\n'}
    for name in ('PukeyLaunch.dll', 'PukeyBridge.exe'):
        files[MOD+name] = binary(name)
    for name in ('main', 'settings', 'link', 'game', 'i18n',
                 'panel', 'panel_umg', 'panel_state', 'panel_i18n'):
        path = 'Scripts/' + name + '.lua'
        files[MOD+path] = (Path('mod') / path).read_bytes()
    files[MOD+'LICENSE'] = Path('LICENSE').read_bytes()
    license_path = go('env', 'GOROOT') / 'LICENSE'
    if not license_path.is_file():  # Arch splits this out of GOROOT.
        license_path = Path('/usr/share/licenses/go/LICENSE')
    files[MOD+'licenses/Go.txt'] = license_path.read_bytes()
    for module in ('github.com/gorilla/websocket', 'github.com/skip2/go-qrcode'):
        root = go('list', '-mod=readonly', '-m', '-f', '{{.Dir}}', module)
        files[MOD+'licenses/'+module.split('/')[-1]+'.txt'] = (root/'LICENSE').read_bytes()
    return files


def package(flavor, files):
    path = OUT / f'PUKEY-DG-LAB-{VERSION}-{flavor}.zip'
    with ZipFile(path, 'w') as archive:
        for name, data in sorted(files.items()):
            entry = ZipInfo(name, (2026, 12, 20, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = (0o100755 if name.endswith(('.dll', '.exe')) else 0o100644) << 16
            archive.writestr(entry, data, compress_type=ZIP_DEFLATED, compresslevel=9)
    with ZipFile(path) as archive:
        if archive.testzip() or set(archive.namelist()) != set(files):
            raise SystemExit('Archive integrity check failed: ' + str(path))
    print(path, path.stat().st_size, 'bytes')
    return sha(path) + '  ' + path.name + '\n'


if __name__ == '__main__':
    OUT.mkdir(exist_ok=True)
    extra = loader(Path(sys.argv[1])) if len(sys.argv) > 1 else None
    files = mod()
    checksums = package('mod-only', files)
    if extra:
        checksums += package('win64', files | extra)
    (OUT / 'SHA256SUMS').write_text(checksums, encoding='ascii')
