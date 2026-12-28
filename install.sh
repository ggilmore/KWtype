#!/bin/sh
# Builds kwtype and installs it for the current user, or under $PREFIX.
set -eu

prefix=${PREFIX:-$HOME/.local}
bin=$prefix/bin/kwtype
apps=$prefix/share/applications

cd "$(dirname "$0")"
mkdir -p build
# Fedora's Go package turns off fetching the Go release that go.mod asks for.
GOTOOLCHAIN=${GOTOOLCHAIN:-auto} go build -o build/kwtype ./cmd/kwtype

if [ -e "$bin" ]; then
	echo "Replacing the existing $bin"
fi
install -D -m 755 build/kwtype "$bin"

# KWin lets kwtype send keys only if a desktop file names this exact binary.
sed -e "s|@prefix@|$prefix|" -e "s|@executable@|kwtype|" dist/kwtype.desktop.in > build/kwtype.desktop
install -D -m 644 build/kwtype.desktop "$apps/kwtype.desktop"
if command -v kbuildsycoca6 > /dev/null; then
	kbuildsycoca6 > /dev/null 2>&1 || echo "Could not refresh KDE's application list; log out and in before using kwtype" >&2
fi

echo "Installed $bin"
case ":$PATH:" in
*":$prefix/bin:"*) ;;
*) echo "Warning: $prefix/bin is not in PATH, so Handy may not find kwtype" >&2 ;;
esac
