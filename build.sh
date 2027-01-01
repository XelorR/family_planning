#!/usr/bin/env bash
# Семейный планировщик — сборка на Linux и macOS (на Windows — build.cmd).
#
#   ./build.sh                  тесты ядра + Android + текущая платформа
#                               (Linux — x86-64, macOS — Apple Silicon)
#   ./build.sh --only linux,android,windows,macos,server
#   ./build.sh --arch x86-64,arm,ppc | all
#   ./build.sh --all            все платформы и архитектуры (невозможное здесь — пропуск)
#   ./build.sh --package deb,rpm,arch,flatpak,zip,winget,scoop,dmg,aab
#   ./build.sh --package-all    все форматы для собранных платформ
#   ./build.sh --play           .aab для Google Play;  --fdroid — APK для F-Droid
#   ./build.sh --pin            закрепить версии и sha256 (затем закоммитить tools.lock, go.mod, go.sum)
#   ./build.sh --no-tests | --accept-android-licenses | --install-system-deps | --dry-run | --help
#
# Этот скрипт только ставит закреплённый Go в .tools/ (проверяя sha256) и запускает
# сборщик tools/fpbuild — он один и тот же для build.sh и build.cmd.
# Работает и со старым bash 3.2 из macOS.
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
  *) die "Эта система не поддерживается build.sh. На Windows запустите build.cmd." ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  HOST_ARCH=amd64 ;;
  aarch64|arm64) HOST_ARCH=arm64 ;;
  ppc64le)       HOST_ARCH=ppc64le ;;
  *) die "Архитектура $(uname -m) не поддерживается" ;;
esac
# bash под Rosetta на Apple Silicon видит x86_64 — берём «родной» Go
if [[ $HOST_OS == darwin && $HOST_ARCH == amd64 ]] && [[ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" == 1 ]]; then
  HOST_ARCH=arm64
fi

PIN=0
for a in "$@"; do [[ $a == --pin ]] && PIN=1; done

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
lock_field() { awk -F'|' -v n="$1" -v f="$2" '!/^[[:space:]]*#/ && $1==n {print $f; ok=1} END{exit ok?0:1}' "$LOCK"; }
lock_set_sha() {
  local tmp; tmp="$(mktemp "$LOCK.XXXX")"
  awk -F'|' -v OFS='|' -v n="$1" -v s="$2" '!/^[[:space:]]*#/ && $1==n {$4=s} {print}' "$LOCK" > "$tmp"
  mv "$tmp" "$LOCK"
}

NAME="go-$HOST_OS-$HOST_ARCH"
VER="$(lock_field "$NAME" 2)" || die "В tools.lock нет записи $NAME"
URL="$(lock_field "$NAME" 3)"
SHA="$(lock_field "$NAME" 4)"
GOROOT_DIR="$TOOLS/go-$VER-$HOST_OS-$HOST_ARCH"

if [[ ! -x "$GOROOT_DIR/bin/go" || ! -f "$GOROOT_DIR/.fp-ok" ]]; then
  mkdir -p "$TOOLS/downloads"
  FILE="$TOOLS/downloads/$(basename "$URL")"
  if ! [[ -f "$FILE" && -n "$SHA" && "$(sha256 "$FILE")" == "$SHA" ]]; then
    [[ -n "$SHA" || $PIN -eq 1 ]] || die "Для $NAME не закреплён sha256 в tools.lock. Выполните один раз: ./build.sh --pin"
    log "Скачиваю Go $VER: $URL"
    rm -f "$FILE.part"
    http_get "$URL" "$FILE.part" || die "Не удалось скачать $URL"
    GOT="$(sha256 "$FILE.part")"
    if [[ -n "$SHA" ]]; then
      [[ "$GOT" == "$SHA" ]] || { rm -f "$FILE.part"; die "sha256 Go не совпал: ожидалось $SHA, получено $GOT. Файл удалён."; }
    else
      # официальный список go.dev (машиночитаемый)
      OFF="$(http_text "https://go.dev/dl/?mode=json&include=all" | tr '{},' '\n\n\n' |
             awk -v f="\"filename\": \"$(basename "$URL")\"" 'index($0,f){hit=1} hit && /"sha256"/ {gsub(/.*: *"|".*/,""); print; exit}')"
      [[ -n "$OFF" ]] || { rm -f "$FILE.part"; die "Не удалось получить официальный sha256 Go с go.dev"; }
      [[ "$OFF" == "$GOT" ]] || { rm -f "$FILE.part"; die "sha256 Go не совпадает с официальным ($OFF ≠ $GOT)"; }
      lock_set_sha "$NAME" "$GOT"
      log "Закреплено в tools.lock: $NAME $GOT"
    fi
    mv "$FILE.part" "$FILE"
  fi
  rm -rf "$GOROOT_DIR"; mkdir -p "$GOROOT_DIR"
  tar -xzf "$FILE" -C "$GOROOT_DIR" --strip-components=1
  touch "$GOROOT_DIR/.fp-ok"
fi

# Всё состояние Go — внутри .tools; ~/go и ~/.config/go не трогаются.
export PATH="$GOROOT_DIR/bin:$TOOLS/bin:$PATH"
export GOPATH="$TOOLS/gopath" GOMODCACHE="$TOOLS/gopath/pkg/mod" GOCACHE="$TOOLS/gocache"
export GOBIN="$TOOLS/bin" GOENV="$TOOLS/go.env" GOTOOLCHAIN=local GOFLAGS=-modcacherw
export XDG_CONFIG_HOME="$TOOLS/xdg-config" XDG_CACHE_HOME="$TOOLS/xdg-cache"
[[ -f "$XDG_CONFIG_HOME/go/telemetry/mode" ]] || go telemetry off >/dev/null 2>&1 || true

mkdir -p "$TOOLS/bin"
(cd "$ROOT/tools/fpbuild" && go build -o "$TOOLS/bin/fpbuild" .) || die "Не удалось собрать tools/fpbuild"
FP_ROOT="$ROOT" exec "$TOOLS/bin/fpbuild" "$@"
