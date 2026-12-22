#!/usr/bin/env bash
# Run from repository root after make package, in Git Bash or under Linux.
set -euo pipefail
case ${1:-} in
    windows) [[ $OSTYPE == msys* || $OSTYPE == cygwin* ]]; cc=${WINCC:-gcc} ;;
    proton) : "${PROTON:?Set PROTON to the Proton installation directory}"
            test -x "$PROTON/proton"; cc=${WINCC:-x86_64-w64-mingw32-gcc} ;;
    *) echo 'Usage: bash tests/win64.sh windows|proton' >&2; exit 2 ;;
esac
: "${LUA_ARCHIVE:?Set LUA_ARCHIVE to the original lua-5.4.8.tar.gz}"
version=$("${PYTHON:-python3}" -B -c 'from tools.package import VERSION; print(VERSION)' | tr -d '\r')
for kind in win64 mod-only; do
    name="PUKEY-DG-LAB-$version-$kind.zip"
    digest=$(sha256sum "dist/$name" | cut -d' ' -f1)
    grep -Fxq "$digest  $name" dist/SHA256SUMS
done
printf '%s  %s\n' 4f18ddae154e793e46eeab727c59ef1c0c0c2b744e7b94219710d76f530629ae "$LUA_ARCHIVE" | sha256sum -c -
mkdir -p .local/win-test
work=$(mktemp -d .local/win-test/check-XXXXXXXX)
tar -xzf "$LUA_ARCHIVE" -C "$work"
src=()
for path in "$work"/lua-5.4.8/src/*.c; do
    if [[ $path != */luac.c ]]; then src+=("$path"); fi
done
"$cc" -O1 -s -o "$work/lua54.exe" "${src[@]}"
printf '#include <windows.h>\n__declspec(dllexport) int one_tick(void* L){ Sleep(100); return 0; }\n__declspec(dllexport) int fast_tick(void* L){ Sleep(37); return 0; }\n' |
    "$cc" -x c - -shared -o .local/win-test/timer.dll
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -mod=readonly -c -o "$work/device.test.exe" ./internal/device
if [[ $1 == proton ]]; then
    export STEAM_COMPAT_CLIENT_INSTALL_PATH="${STEAM_COMPAT_CLIENT_INSTALL_PATH:-$HOME/.local/share/Steam}"
    export STEAM_COMPAT_DATA_PATH="$PWD/$work/isolated"
    export WINEPREFIX="$STEAM_COMPAT_DATA_PATH/pfx"
    export WINEDEBUG=-all WINEDLLOVERRIDES='mscoree,mshtml=' DISPLAY= WAYLAND_DISPLAY=
    mkdir "$STEAM_COMPAT_DATA_PATH"
    # Initialize the disposable prefix before running the console tests.
    timeout -k 2 45 "$PROTON/proton" run "$PWD/$work/lua54.exe" -e 'assert(_VERSION=="Lua 5.4")' </dev/null
    run() {
        local seconds=$1 exe=$2; shift 2
        timeout -k 2 "$seconds" "$PROTON/proton" runinprefix "$PWD/$exe" "$@" </dev/null
        timeout -k 2 15 "$PROTON/files/bin/wineserver" -w
    }
else
    run() { shift; "$@" </dev/null; }
fi
mod='PUKEY_GODDESS_SHOT_TRICK/Binaries/Win64/ue4ss/Mods/RefluxDGLab/'
for kind in win64 mod-only; do
    game="$work/Mock Game $kind"
    unzip -q "dist/PUKEY-DG-LAB-$version-$kind.zip" -d "$game"
    run 45 "$work/lua54.exe" tests/launcher.lua "$game/$mod" "$work/$kind.txt"
    test -s "$work/$kind.txt"
    # Native Windows can still be retiring the last child after Lua exits.
    for ((i=0; i<50; i++)); do
        [[ -f $game/${mod}status.txt || -f $game/${mod}frame.txt || -f $game/${mod}frame.read ]] || break
        sleep 0.1
    done
    test ! -f "$game/${mod}status.txt"
    test ! -f "$game/${mod}frame.txt"
    test ! -f "$game/${mod}frame.read"
    printf '%s: %s; IPC cleaned up\n' "$kind" "$(<"$work/$kind.txt")"
done
probe="$work/Pairing Probe"
mkdir "$probe"
cp "$game/${mod}RefluxLaunch.dll" "$probe/"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -mod=readonly -c -o "$probe/RefluxBridge.exe" ./cmd/bridge
run 25 "$work/lua54.exe" tests/pairing.lua "$probe/"
printf 'DLL pairing: stable across children, rotated on mod reload\n'
if [[ ${PRESSURE:-0} == 1 ]]; then
    run 120 "$work/lua54.exe" tests/pressure.lua "$game/$mod" "$work/pressure.txt" .local/win-test/timer.dll 2200
    printf 'IPC pressure: %s\n' "$(<"$work/pressure.txt")"
fi
run 25 "$work/lua54.exe" -e 'dofile("tests/game.lua"); dofile("tests/panel_test.lua")'
run 120 "$work/device.test.exe" -test.timeout=100s
