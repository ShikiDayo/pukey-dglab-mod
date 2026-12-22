.PHONY: all test win64 package mod-only reproducible
WINCC ?= x86_64-w64-mingw32-gcc
LUA ?= lua5.4
LUAC ?= luac5.4
UE4SS ?= .local/UE4SS_v4.0.0.zip

all: test package

test:
	go mod verify
	go vet -mod=readonly ./...
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet -mod=readonly ./...
	go test -mod=readonly -count=1 -race ./...
	@set -e; for src in mod/Scripts/*.lua tests/*.lua tools/*.lua; do $(LUAC) -p "$$src"; done
	$(LUA) tests/game.lua
	$(LUA) tests/i18n.lua
	$(LUA) tests/panel_test.lua
	$(LUA) tests/integration.lua

win64:
	mkdir -p build
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -trimpath -ldflags '-s -w -H windowsgui' -o build/RefluxBridge.exe ./cmd/bridge
	$(WINCC) -std=c11 -O2 -Wall -Wextra -Werror -s -shared -Wl,--no-insert-timestamp -o build/RefluxLaunch.dll native/launch.c -lbcrypt

mod-only: win64
	python3 tools/package.py
	python3 -B tests/archives.py "$(LUA)"

package: win64
	python3 tools/package.py "$(UE4SS)"
	python3 -B tests/archives.py "$(LUA)" "$(UE4SS)"

reproducible: package
	cp dist/SHA256SUMS build/first.sha256
	$(MAKE) package
	cmp build/first.sha256 dist/SHA256SUMS
