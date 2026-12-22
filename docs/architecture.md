# PUKEY DG-LAB — architecture

```text
Game → UE4SS / Lua ⇄ local Go bridge ⇄ DG-LAB app ⇄ Coyote 3.0
                   files             WebSocket      Bluetooth
```

## Components

- [Lua](../mod/Scripts/) reads the round, outcome and intoxication. It distinguishes missing data from an idle game. The panel and HUD show the bridge’s status, not just Lua’s preview. Only preferences are saved, never permission to start.
- [PukeyLaunch.dll](../native/launch.c) starts the adjacent Win64 bridge and passes pairing IDs through an inherited pipe. Reloading the mod rotates those IDs; closing the server alone does not. Restart the game if a QR code leaks.
- [PukeyBridge.exe](../cmd/bridge/) checks the foreground window and exchanges snapshots and commands with Lua. Each reply must match the current session and turn. An epoch change invalidates earlier requests. Opening the panel does not open a network listener.
- [The controller](../internal/device/) owns the WebSocket server and device state. It takes the latest eligible target rather than queuing past levels. App reports flow back to the HUD through the bridge. They are not measurements of physical output.

## Limits and session state

During play, each target is `round(effective limit × min(intoxication / maximum, 1))`. The maximum comes from the game or the custom scale. The lower of the mod and app limits applies per channel; a muted channel has a zero limit. In V4, raising the app limit cannot raise an active session’s ceiling until Stop → Start. A confirmed loss can temporarily replace the ratio with alternating low and high percentages of the same limits. This does not send custom waveforms.

**V4 Start grants permission, not an immediate command.** The bridge requires a current request, a focused game, a ready device, a usable channel and confirmed zero levels. It may then wait indefinitely for game data. Loss of focus, missing snapshots or unavailable game data interrupt output. While connected, the bridge requests zero on both channels and waits for confirmation. A fresh foreground snapshot is required to resume; an interrupted loss pattern is not replayed.

V4 uses temporary 250 ms intensity commands. To confirm zero after a reset, the bridge clears both queues, requests zero and reads the same device again. A reply overtaken by newer safety data cannot confirm zero. If both observations still show zero during an authorized session, the bridge may read again within the six-second deadline. It does not extend the intensity command. An unresolved check, device disconnect or received Stop revokes permission. A new manual Start is required. **Unknown** or **Stop pending** is not proof of a stop.

Legacy V3 requires a valid game phase to start and has no automatic intensity timeout. For either protocol, keep a physical way to stop the device: network delivery is not guaranteed.

## Build and verification

Use Linux with a current Go toolchain (module minimum 1.23), GCC, Make, Lua 5.4, Python 3.9+ and x86-64 MinGW-w64. Run from the repository root:

```sh
go mod download && go mod verify
export GOPROXY=off
make test
make mod-only
make package UE4SS=/path/to/UE4SS_v4.0.0.zip
```

Only the full build needs the original [UE4SS 4.0.0 release ZIP](https://github.com/UE4SS-RE/RE-UE4SS/releases/tag/v4.0.0). The [packager](../tools/package.py) checks its SHA-256. Both ZIPs include the mod’s [MIT license](../LICENSE) and separate Go, Gorilla WebSocket and go-qrcode notices. The full ZIP also includes the loader’s license. The banner is not packaged.

The [archive checks](../tests/archives.py) verify the exact file set and run Lua tests against extracted modules. `make reproducible UE4SS=…` builds twice and compares SHA-256 sums in the same toolchain. [CI](../.github/workflows/ci.yml) runs tests and the mod-only build on pull requests and pushes to `main`.

### Review and publication

- **Manual review:** run the [archive workflow](../.github/workflows/release.yml) on a branch or tag. It repeats CI and uploads both ZIPs and `SHA256SUMS` as a workflow artifact. A manual run never publishes a release.
- **Publication:** set `VERSION` in the packager and commit the release description in `.github/releases/v<VERSION>.md`. Pushing a new matching tag, such as `v0.1.0-beta.1`, triggers a fresh build and **publishes automatically**. Tags with a suffix (e.g. `-beta.1` or `-rc.1`) create a pre-release, never Latest. A plain `vX.Y.Z` creates a stable release.
- Only the publication job has write access. It checks the tag still points to the built commit, verifies the checksums and attaches that run’s ZIPs and `SHA256SUMS` as `github-actions[bot]`. It never uses a personal token or replaces an existing release.

### Optional Win64 smoke test

Use a trusted build in `dist/` with both ZIPs and `SHA256SUMS`. The [test runner](../tests/win64.sh) checks their hashes and the original [Lua 5.4.8 source archive](https://www.lua.org/ftp/lua-5.4.8.tar.gz). It builds a standalone Lua host and exercises DLL launch, bridge restart, mailbox cleanup and pairing in mock game directories. No Steam game, personal prefix or physical device is used. Network tests use a loopback emulator.

```sh
# Linux, with Proton and unzip
LUA_ARCHIVE=/path/to/lua-5.4.8.tar.gz PROTON='/path/to/Proton' bash tests/win64.sh proton

# Native Windows: Git Bash, MinGW-w64 GCC, Go modules downloaded, Python and unzip
LUA_ARCHIVE=lua-5.4.8.tar.gz PYTHON=python bash tests/win64.sh windows
```

Set `PRESSURE=1` for the separate IPC load test. These checks do not test in-game rendering or hardware.
