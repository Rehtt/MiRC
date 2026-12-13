#!/bin/sh
# Builds the app and re-signs it ad hoc with a designated requirement on the
# bundle identifier. The default ad-hoc requirement is the cdhash, which changes
# on every build, so macOS would forget the Accessibility grant each time.
set -e
cd "$(dirname "$0")"
CGO_ENABLED=1 go tool mygo build -skip-dmg
APP="build/darwin-arm64/MiRC Receiver.app"
codesign --force --deep --sign - \
    -r='designated => identifier "local.mirc.receiver"' "$APP"
codesign -d -r- "$APP" 2>&1 | tail -1
