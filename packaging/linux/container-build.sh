#!/usr/bin/env bash
# Run by fpbuild inside Debian: cross-builds the Linux version for architecture $1.
set -euo pipefail
ARCH="$1"
declare -A DEB=([amd64]=amd64 [arm64]=arm64 [ppc64le]=ppc64el)
declare -A TRI=([amd64]=x86_64-linux-gnu [arm64]=aarch64-linux-gnu [ppc64le]=powerpc64le-linux-gnu)
D="${DEB[$ARCH]}"; T="${TRI[$ARCH]}"
NATIVE="$(dpkg --print-architecture)"
export DEBIAN_FRONTEND=noninteractive
LIBS="libwayland-dev libffi-dev libx11-dev libx11-xcb-dev libxcursor-dev libxkbcommon-dev libxkbcommon-x11-dev libegl-dev libgles-dev libvulkan-dev"
if [[ "$D" == "$NATIVE" ]]; then
  apt-get update -q && apt-get install -yq --no-install-recommends gcc libc6-dev pkg-config $LIBS
  CC=gcc
else
  dpkg --add-architecture "$D"
  apt-get update -q
  apt-get install -yq --no-install-recommends "gcc-${T//_/-}" "libc6-dev-$D-cross" pkg-config $(for l in $LIBS; do echo "$l:$D"; done)
  CC="$T-gcc"
  export PKG_CONFIG_LIBDIR="/usr/lib/$T/pkgconfig:/usr/share/pkgconfig"
fi
export PATH="$FP_GOROOT/bin:$PATH" GOPATH=/src/.tools/gopath GOMODCACHE=/src/.tools/gopath/pkg/mod \
  GOCACHE="/src/.tools/gocache-container-$ARCH" GOPROXY=off GOFLAGS=-mod=readonly GOTOOLCHAIN=local
CGO_ENABLED=1 GOOS=linux GOARCH="$ARCH" CC="$CC" go build -trimpath -ldflags "$FP_LDFLAGS" -o "$FP_OUT" ./cmd/familyplanner
chown -R "$FP_UID:$FP_GID" "$(dirname "$FP_OUT")" "$GOCACHE" 2>/dev/null || true
