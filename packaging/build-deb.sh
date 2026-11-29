#!/usr/bin/env bash
# Builds a Debian package from a compiled ssh-manager binary.
# Usage: packaging/build-deb.sh <binary> <version> <goarch>
set -euo pipefail
BIN=$1; VERSION=$2; GOARCH=${3:-amd64}
case "$GOARCH" in
  amd64) ARCH=amd64 ;; arm64) ARCH=arm64 ;; 386) ARCH=i386 ;; arm) ARCH=armhf ;;
  *) echo "unsupported GOARCH $GOARCH" >&2; exit 1 ;;
esac
ROOT=$(cd "$(dirname "$0")/.." && pwd)
STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT
PKG="$STAGE/ssh-manager_${VERSION}_${ARCH}"

install -Dm755 "$BIN" "$PKG/usr/bin/ssh-manager"
install -Dm644 "$ROOT/README.md" "$PKG/usr/share/doc/ssh-manager/README.md"
install -Dm644 "$ROOT/ARCHITECTURE.md" "$PKG/usr/share/doc/ssh-manager/ARCHITECTURE.md"
install -Dm644 "$ROOT/packaging/deb/copyright" "$PKG/usr/share/doc/ssh-manager/copyright"
install -Dm644 "$ROOT/packaging/deb/ssh-manager.1" "$PKG/usr/share/man/man1/ssh-manager.1"
gzip -9n "$PKG/usr/share/man/man1/ssh-manager.1"
printf 'ssh-manager (%s) stable; urgency=medium\n\n  * Release %s.\n\n -- ssh-manager maintainers <ssh-manager@users.noreply.github.com>  %s\n' \
  "$VERSION" "$VERSION" "$(date -R)" | gzip -9n > "$PKG/usr/share/doc/ssh-manager/changelog.gz"
chmod 644 "$PKG/usr/share/doc/ssh-manager/changelog.gz"

SIZE=$(du -sk "$PKG/usr" | cut -f1)
mkdir -p "$PKG/DEBIAN"
sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE/" \
  "$ROOT/packaging/deb/control.in" > "$PKG/DEBIAN/control"
find "$PKG" -type d -exec chmod 755 {} +

mkdir -p "$ROOT/dist"
dpkg-deb --root-owner-group --build "$PKG" "$ROOT/dist/ssh-manager_${VERSION}_${ARCH}.deb"
echo "built dist/ssh-manager_${VERSION}_${ARCH}.deb"
