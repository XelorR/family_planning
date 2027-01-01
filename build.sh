#!/usr/bin/env bash
# Family Planner: build on Linux and macOS (on Windows use build.cmd).
#
#   ./build.sh                  core tests + Android + the current platform
#                               (Linux: x86-64, macOS: Apple Silicon)
#   ./build.sh --only linux,android,windows,macos,server
#   ./build.sh --arch x86-64,arm,ppc | all
#   ./build.sh --all            all platforms and architectures (whatever is impossible here is skipped)
#   ./build.sh --package deb,rpm,arch,flatpak,zip,winget,scoop,dmg,aab
#   ./build.sh --package-all    all formats for the built platforms
#   ./build.sh --play           .aab for Google Play;  --fdroid: APK for F-Droid
#   ./build.sh --pin            pin versions and sha256 (then commit tools.lock, go.mod, go.sum)
#   ./build.sh --no-tests | --accept-android-licenses | --install-system-deps | --dry-run | --help
#
# Sync server as a systemd service (Linux only; see docs/sync-server.md):
#   ./build.sh --install-server [--server-url https://host:8443] [--server-listen :8443]
#                               [--server-host name-or-ip]... [--server-max-families N] [--server-plain-http]
#   ./build.sh --remove-server [--purge]
#
# This script only installs the pinned Go into .tools/ (verifying sha256) and starts
# the builder tools/fpbuild, which is shared by build.sh and build.cmd.
# It also works with the old bash 3.2 that ships with macOS.
set -euo pipefail
umask 022

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TOOLS="$ROOT/.tools"
LOCK="$ROOT/tools.lock"

die() { printf '[x] %s\n' "$*" >&2; exit 2; }
log() { printf '==> %s\n' "$*" >&2; }

case "$(uname -s)" in
  Linux)  HOST_OS=linux ;;
  Darwin) HOST_OS=darwin ;;
  *) die "This system is not supported by build.sh. On Windows run build.cmd." ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  HOST_ARCH=amd64 ;;
  aarch64|arm64) HOST_ARCH=arm64 ;;
  ppc64le)       HOST_ARCH=ppc64le ;;
  *) die "Architecture $(uname -m) is not supported" ;;
esac
# bash under Rosetta on Apple Silicon sees x86_64: use the native Go
if [[ $HOST_OS == darwin && $HOST_ARCH == amd64 ]] && [[ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" == 1 ]]; then
  HOST_ARCH=arm64
fi

# ---------------------------------------------------------------- arguments
# Server options are handled here; everything else goes to fpbuild unchanged.
PIN=0
SERVER_MODE=""          # "", install, remove
SERVER_HELP=0
SERVER_PURGE=0
SERVER_URL=""
SERVER_LISTEN=":8443"
SERVER_MAX_FAMILIES=""
SERVER_PLAIN=0
SERVER_HOSTS=()
PASS=()
need_value() { [[ $# -ge 2 && -n "$2" ]] || die "$1: value required"; }
while [[ $# -gt 0 ]]; do
  a="$1"
  case "$a" in
    --pin) PIN=1; PASS+=("$a") ;;
    --install-server) SERVER_MODE=install ;;
    --remove-server|--uninstall-server) SERVER_MODE=remove ;;
    --purge) SERVER_PURGE=1 ;;
    --server-url) need_value "$@"; SERVER_URL="$2"; shift ;;
    --server-url=*) SERVER_URL="${a#*=}" ;;
    --server-listen) need_value "$@"; SERVER_LISTEN="$2"; shift ;;
    --server-listen=*) SERVER_LISTEN="${a#*=}" ;;
    --server-host) need_value "$@"; SERVER_HOSTS+=("$2"); shift ;;
    --server-host=*) SERVER_HOSTS+=("${a#*=}") ;;
    --server-max-families) need_value "$@"; SERVER_MAX_FAMILIES="$2"; shift ;;
    --server-max-families=*) SERVER_MAX_FAMILIES="${a#*=}" ;;
    --server-plain-http) SERVER_PLAIN=1 ;;
    -h|--help) SERVER_HELP=1; PASS+=("$a") ;;
    *) PASS+=("$a") ;;
  esac
  shift
done

# ---------------------------------------------------------------- sync server service
SVC=fpsync-server
SVC_USER=fpsync
SVC_BIN=/usr/local/bin/fpsync-server
SVC_DATA=/var/lib/fpsync-server
SVC_ENV=/etc/fpsync-server.env
SVC_UNIT=/etc/systemd/system/fpsync-server.service

server_usage() {
  cat <<USAGE
Sync server as a systemd service (Linux with systemd).

  ./build.sh --install-server [options]
      Builds fpsync-server (core tests included unless --no-tests), installs it to
      $SVC_BIN, creates the system user "$SVC_USER" and the data folder $SVC_DATA,
      writes $SVC_UNIT, enables and starts the service and prints the server code
      plus step-by-step connection instructions. Running it again upgrades the binary
      and keeps the data, token and certificate (so existing codes keep working).

      --server-url URL          address devices use, e.g. https://planner.example.org:8443
                                (default: https://<this machine's LAN IP><listen port>)
      --server-listen ADDR      listen address (default :8443; ports below 1024 work too)
      --server-host NAME        extra host name or IP for the self-signed certificate
                                (repeatable; devices pin the key, so this is cosmetic)
      --server-max-families N   how many families may be created (default 20)
      --server-plain-http       no TLS: only behind a TLS reverse proxy (Caddy, nginx) on
                                this machine; combine with --server-listen 127.0.0.1:PORT
      --no-tests                skip the core tests

  ./build.sh --remove-server [--purge]
      Stops and disables the service and removes the binary, unit and settings.
      The data folder $SVC_DATA and the user are kept unless --purge is given
      (then the token and certificate are gone and every device needs a new code).

Administrator rights are requested once per run (sudo).
USAGE
}

need_systemd() {
  [[ $HOST_OS == linux ]] || die "The sync server service needs Linux with systemd. On macOS run dist/fpsync-server-* by hand (see docs/sync-server.md)."
  command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]] ||
    die "systemd is not running on this machine. Run fpsync-server by hand or under your init system (see docs/sync-server.md)."
}

as_root() {
  if [[ $(id -u) -eq 0 ]]; then bash -s -- "$@"
  elif command -v sudo >/dev/null 2>&1; then sudo bash -s -- "$@"
  else die "Administrator rights are required: install sudo or run as root."; fi
}

# lan_ip prints the address other devices on the network most likely use for this machine.
lan_ip() {
  local ip=""
  if command -v ip >/dev/null 2>&1; then
    ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i=1;i<NF;i++) if ($i=="src") {print $(i+1); exit}}')"
  fi
  if [[ -z $ip ]] && command -v hostname >/dev/null 2>&1; then
    ip="$(hostname -I 2>/dev/null | awk '{print $1}')" || true
  fi
  printf '%s' "$ip"
}

listen_port() { printf '%s' "${SERVER_LISTEN##*:}"; }

# plain reports whether a value has only characters that are safe inside the unit's
# environment file and command line (IPv6 brackets are allowed).
plain() { local v="${1//[\[\]]/}"; [[ $v =~ ^[A-Za-z0-9.:/_-]+$ ]]; }

remove_server() {
  need_systemd
  log "Removing the $SVC service (purge data: $([[ $SERVER_PURGE -eq 1 ]] && echo yes || echo no))"
  as_root "$SVC" "$SVC_BIN" "$SVC_ENV" "$SVC_UNIT" "$SVC_DATA" "$SVC_USER" "$SERVER_PURGE" <<'ROOT'
set -eu
svc="$1" bin="$2" env="$3" unit="$4" data="$5" user="$6" purge="$7"
if systemctl list-unit-files "$svc.service" >/dev/null 2>&1; then
  systemctl disable --now "$svc.service" >/dev/null 2>&1 || true
fi
rm -f "$unit" "$env" "$bin"
systemctl daemon-reload
systemctl reset-failed "$svc.service" >/dev/null 2>&1 || true
if [ "$purge" = 1 ]; then
  rm -rf "$data"
  if id "$user" >/dev/null 2>&1; then userdel "$user" >/dev/null 2>&1 || true; fi
  echo "Service, data folder and user removed."
else
  echo "Service removed. Data (token, certificate, family logs) kept in $data."
  echo "Reinstalling with --install-server reuses it, so existing codes keep working."
  echo "Delete everything: ./build.sh --remove-server --purge"
fi
ROOT
}

install_server() {
  need_systemd
  [[ $HOST_ARCH == amd64 || $HOST_ARCH == arm64 ]] || die "fpsync-server is built for x86-64 and arm64 only (this machine: $HOST_ARCH)"
  local version label bin port ip url args h
  version="$(tr -d '[:space:]' < "$ROOT/VERSION")"
  label=x64; [[ $HOST_ARCH == arm64 ]] && label=arm64
  log "Building fpsync-server $version for Linux $HOST_ARCH"
  FP_ROOT="$ROOT" "$TOOLS/bin/fpbuild" --only server --arch "$HOST_ARCH" ${PASS[@]+"${PASS[@]}"} ||
    die "fpsync-server build failed (see build/logs/)"
  bin="$ROOT/dist/fpsync-server-$version-linux-$label"
  [[ -x $bin ]] || die "Build result not found: $bin"

  [[ $SERVER_LISTEN =~ :[0-9]+$ ]] && plain "$SERVER_LISTEN" || die "--server-listen: expected [host]:port, got $SERVER_LISTEN"
  port="$(listen_port)"
  ip="$(lan_ip)"
  url="$SERVER_URL"
  if [[ -z $url ]]; then
    [[ -n $ip ]] || die "Could not detect this machine's IP address. Pass --server-url https://host:$port"
    url="https://$ip"; [[ $port != 443 ]] && url="$url:$port"
  fi
  [[ $url == https://* ]] || die "--server-url must start with https:// (devices only talk TLS)"
  args="-listen $SERVER_LISTEN -url ${url%/}"
  [[ $SERVER_PLAIN -eq 1 ]] && args="-plain-http $args"
  [[ -n $ip ]] && args="$args -host $ip"
  plain "$url" || die "--server-url: unexpected characters in $url"
  for h in ${SERVER_HOSTS[@]+"${SERVER_HOSTS[@]}"}; do
    plain "$h" || die "--server-host: invalid name $h"
    args="$args -host $h"
  done
  if [[ -n $SERVER_MAX_FAMILIES ]]; then
    [[ $SERVER_MAX_FAMILIES =~ ^[0-9]+$ ]] || die "--server-max-families: a number is required"
    args="$args -max-families $SERVER_MAX_FAMILIES"
  fi

  log "Installing the $SVC service (administrator rights are needed once)"
  as_root "$bin" "$SVC" "$SVC_BIN" "$SVC_ENV" "$SVC_UNIT" "$SVC_DATA" "$SVC_USER" "$args" <<'ROOT'
set -eu
src="$1" svc="$2" bin="$3" env="$4" unit="$5" data="$6" user="$7" args="$8"
if ! id "$user" >/dev/null 2>&1; then
  nologin="$(command -v nologin 2>/dev/null || true)"
  for c in /usr/sbin/nologin /sbin/nologin /usr/bin/nologin; do [ -n "$nologin" ] || { [ -x "$c" ] && nologin="$c"; }; done
  useradd --system --home-dir "$data" --no-create-home --shell "${nologin:-/bin/false}" "$user"
fi
install -d -m 0700 -o "$user" -g "$(id -gn "$user")" "$data"
install -m 0755 "$src" "$bin.new" && mv -f "$bin.new" "$bin"
command -v restorecon >/dev/null 2>&1 && restorecon "$bin" "$data" >/dev/null 2>&1 || true
cat > "$env" <<ENV
# Options for fpsync-server (see: $bin -h). Apply: systemctl restart $svc
FPSYNC_ARGS=$args
ENV
chmod 0644 "$env"
cat > "$unit" <<UNIT
[Unit]
Description=Family Planner real-time sync server
Documentation=https://github.com/xelorr/family_planning/blob/master/docs/sync-server.md
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$user
Group=$(id -gn "$user")
EnvironmentFile=$env
ExecStart=$bin -data $data \$FPSYNC_ARGS
Restart=on-failure
RestartSec=5
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
LockPersonality=true
ReadWritePaths=$data

[Install]
WantedBy=multi-user.target
UNIT
chmod 0644 "$unit"
systemctl daemon-reload
systemctl enable "$svc.service" >/dev/null 2>&1
systemctl restart "$svc.service"
sleep 1
if ! systemctl is-active --quiet "$svc.service"; then
  echo "[x] The service did not start. Last log lines:" >&2
  journalctl -u "$svc.service" -n 30 --no-pager >&2 || true
  exit 1
fi
# The code subcommand reads the same token and certificate as the service.
# shellcheck disable=SC2086
runuser -u "$user" -- "$bin" -data "$data" $args code || echo "[!] Could not print the code; see the commands below." >&2
if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
  echo "[!] firewalld is active on this machine: open the port (command below) or devices cannot connect." >&2
elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "Status: active"; then
  echo "[!] ufw is active on this machine: open the port (command below) or devices cannot connect." >&2
fi
ROOT
  port="$(listen_port)"
  cat <<INFO

==> fpsync-server is running as the systemd service "$SVC" and starts on boot.

How to connect (see docs/sync-server.md for details and screenshots):
  1. Make sure your devices can reach $url
     - same Wi-Fi/LAN: nothing else to do (the address above is this machine's LAN IP);
     - from outside: forward TCP port $port on your router to this machine, or use a VPN
       such as WireGuard/Tailscale, and reinstall with --server-url https://<public name or IP>:$port
     - if a firewall is active on this machine, open the port:
         firewalld: sudo firewall-cmd --permanent --add-port=$port/tcp && sudo firewall-cmd --reload
         ufw:       sudo ufw allow $port/tcp
  2. On the FIRST device: Settings → Real-time sync → paste the server code printed above
     → "Create family". The field then shows the family code → "Copy code".
  3. On EVERY OTHER device: Settings → Real-time sync → paste the family code → "Connect".
     The family code contains the encryption key: send it only to family members.

Manage the service:
  status:        systemctl status $SVC
  logs:          journalctl -u $SVC -f
  options:       sudo nano $SVC_ENV && sudo systemctl restart $SVC
  print code:    sudo runuser -u $SVC_USER -- $SVC_BIN -data $SVC_DATA \$(sed -n 's/^FPSYNC_ARGS=//p' $SVC_ENV) code
  upgrade:       git pull && ./build.sh --install-server   (data, token and certificate are kept)
  remove:        ./build.sh --remove-server  [--purge deletes the data and invalidates all codes]
INFO
}

if [[ -n $SERVER_MODE && $SERVER_HELP -eq 1 ]]; then server_usage; exit 0; fi
if [[ $SERVER_MODE == remove ]]; then remove_server; exit 0; fi
if [[ $SERVER_PURGE -eq 1 ]]; then die "--purge is only valid with --remove-server"; fi
if [[ -z $SERVER_MODE && ( -n $SERVER_URL || ${#SERVER_HOSTS[@]} -gt 0 || -n $SERVER_MAX_FAMILIES || $SERVER_PLAIN -eq 1 || $SERVER_LISTEN != ":8443" ) ]]; then
  die "--server-* options are only valid with --install-server"
fi
if [[ $SERVER_MODE == install ]]; then need_systemd; fi

# ---------------------------------------------------------------- pinned Go
lock_field() { awk -F'|' -v n="$1" -v f="$2" '!/^[[:space:]]*#/ && $1==n {print $f; ok=1} END{exit ok?0:1}' "$LOCK"; }
lock_set_sha() {
  local tmp; tmp="$(mktemp "$LOCK.XXXX")"
  awk -F'|' -v OFS='|' -v n="$1" -v s="$2" '!/^[[:space:]]*#/ && $1==n {$4=s} {print}' "$LOCK" > "$tmp"
  mv "$tmp" "$LOCK"
}
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'
  else shasum -a 256 "$1" | awk '{print $1}'; fi
}
http_get() {
  if command -v curl >/dev/null 2>&1; then curl -fL --retry 3 --connect-timeout 30 --progress-bar -o "$2" "$1"
  else wget -q --show-progress -O "$2" "$1"; fi
}
http_text() {
  if command -v curl >/dev/null 2>&1; then curl -fsL --retry 3 --connect-timeout 30 "$1"; else wget -qO- "$1"; fi
}

NAME="go-$HOST_OS-$HOST_ARCH"
VER="$(lock_field "$NAME" 2)" || die "tools.lock has no entry $NAME"
URL="$(lock_field "$NAME" 3)"
SHA="$(lock_field "$NAME" 4)"
GOROOT_DIR="$TOOLS/go-$VER-$HOST_OS-$HOST_ARCH"

if [[ ! -x "$GOROOT_DIR/bin/go" || ! -f "$GOROOT_DIR/.fp-ok" ]]; then
  mkdir -p "$TOOLS/downloads"
  FILE="$TOOLS/downloads/$(basename "$URL")"
  if ! [[ -f "$FILE" && -n "$SHA" && "$(sha256 "$FILE")" == "$SHA" ]]; then
    [[ -n "$SHA" || $PIN -eq 1 ]] || die "No sha256 pinned for $NAME in tools.lock. Run once: ./build.sh --pin"
    log "Downloading Go $VER: $URL"
    rm -f "$FILE.part"
    http_get "$URL" "$FILE.part" || die "Could not download $URL"
    GOT="$(sha256 "$FILE.part")"
    if [[ -n "$SHA" ]]; then
      [[ "$GOT" == "$SHA" ]] || { rm -f "$FILE.part"; die "Go sha256 mismatch: expected $SHA, got $GOT. The file was deleted."; }
    else
      # the official go.dev list (machine-readable)
      OFF="$(http_text "https://go.dev/dl/?mode=json&include=all" | tr '{},' '\n\n\n' |
             awk -v f="\"filename\": \"$(basename "$URL")\"" 'index($0,f){hit=1} hit && /"sha256"/ {gsub(/.*: *"|".*/,""); print; exit}')"
      [[ -n "$OFF" ]] || { rm -f "$FILE.part"; die "Could not get the official Go sha256 from go.dev"; }
      [[ "$OFF" == "$GOT" ]] || { rm -f "$FILE.part"; die "Go sha256 does not match the official one ($OFF ≠ $GOT)"; }
      lock_set_sha "$NAME" "$GOT"
      log "Pinned in tools.lock: $NAME $GOT"
    fi
    mv "$FILE.part" "$FILE"
  fi
  rm -rf "$GOROOT_DIR"; mkdir -p "$GOROOT_DIR"
  tar -xzf "$FILE" -C "$GOROOT_DIR" --strip-components=1
  touch "$GOROOT_DIR/.fp-ok"
fi

# All Go state lives inside .tools; ~/go and ~/.config/go are not touched.
export PATH="$GOROOT_DIR/bin:$TOOLS/bin:$PATH"
export GOPATH="$TOOLS/gopath" GOMODCACHE="$TOOLS/gopath/pkg/mod" GOCACHE="$TOOLS/gocache"
export GOBIN="$TOOLS/bin" GOENV="$TOOLS/go.env" GOTOOLCHAIN=local GOFLAGS=-modcacherw
export XDG_CONFIG_HOME="$TOOLS/xdg-config" XDG_CACHE_HOME="$TOOLS/xdg-cache"
[[ -f "$XDG_CONFIG_HOME/go/telemetry/mode" ]] || go telemetry off >/dev/null 2>&1 || true

mkdir -p "$TOOLS/bin"
(cd "$ROOT/tools/fpbuild" && go build -o "$TOOLS/bin/fpbuild" .) || die "Could not build tools/fpbuild"
if [[ $SERVER_MODE == install ]]; then install_server; exit 0; fi
FP_ROOT="$ROOT" exec "$TOOLS/bin/fpbuild" ${PASS[@]+"${PASS[@]}"}
