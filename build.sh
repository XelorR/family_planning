#!/usr/bin/env bash
# Семейный планировщик — сборка Linux / Android / Windows с одной машины Linux x86_64.
#
#   ./build.sh                        тесты + все платформы
#   ./build.sh --only linux|android|windows
#   ./build.sh --pin                  закрепить версии и sha256 (однократно; затем закоммитить
#                                     tools.lock, go.mod, go.sum)
#   ./build.sh --no-tests             не запускать тесты ядра перед сборкой
#   ./build.sh --accept-android-licenses   согласие с лицензиями Android SDK без интерактива
#   ./build.sh --install-system-deps  согласие на установку системных пакетов без вопроса
#
# Дистрибутивы: Ubuntu, Debian, Fedora, openSUSE Tumbleweed, Arch, CachyOS (и производные).
# Всё скачанное — в ./.tools/. Права администратора нужны только для системных пакетов
# сборки под Linux (компилятор C и заголовки Wayland/X11/EGL/Vulkan): скрипт показывает одну
# команду и спрашивает согласие. Если пакеты уже есть, sudo не вызывается.
# Вне проекта пишется только ключ подписи APK (FP_SIGNING_DIR), чтобы он пережил удаление
# репозитория и обновления APK ставились поверх.

set -Eeuo pipefail
umask 022

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TOOLS="$ROOT/.tools"
DL="$TOOLS/downloads"
BUILD="$ROOT/build"
DIST="$ROOT/dist"
LOCK="$ROOT/tools.lock"
LOGDIR="$BUILD/logs"
PKG="./cmd/familyplanner"
PKG_DIR="$ROOT/cmd/familyplanner"

APP_VERSION="$(tr -d ' \r\n' < "$ROOT/VERSION")"
APP_ID="app.familyplanner"
ANDROID_MIN_SDK=26
ANDROID_TARGET_SDK=34
ANDROID_ABIS="${FP_ANDROID_ABIS:-arm64,arm,amd64}"
KEY_ALIAS="familyplanner"
KEY_DIR="${FP_SIGNING_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/family-planner-signing}"
OS_RELEASE="${FP_OS_RELEASE:-/etc/os-release}"   # FP_OS_RELEASE — только для тестов скрипта

ONLY=""; PIN=0; ACCEPT_LICENSES=0; INSTALL_DEPS=0; RUN_TESTS=1

# ---------------------------------------------------------------- вывод
if [[ -t 2 ]]; then B=$'\033[1m'; R=$'\033[31m'; G=$'\033[32m'; Y=$'\033[33m'; N=$'\033[0m'; else B=; R=; G=; Y=; N=; fi
log()  { printf '%s==>%s %s\n' "$B" "$N" "$*" >&2; }
warn() { printf '%s[!]%s %s\n' "$Y" "$N" "$*" >&2; }
die()  {
  printf '%s[x]%s %s\n' "$R" "$N" "$*" >&2
  [[ -n "${REASON_FILE:-}" ]] && printf '%s\n' "$*" > "$REASON_FILE"
  exit 1
}
usage() { sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; }

while (($#)); do
  case "$1" in
    --only)   ONLY="${2:-}"; shift; shift || true ;;
    --only=*) ONLY="${1#*=}"; shift ;;
    --pin)    PIN=1; shift ;;
    --no-tests) RUN_TESTS=0; shift ;;
    --accept-android-licenses) ACCEPT_LICENSES=1; shift ;;
    --install-system-deps)     INSTALL_DEPS=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Неизвестный параметр: $1" >&2; usage; exit 2 ;;
  esac
done
case "$ONLY" in
  "") PLATFORMS=(linux android windows) ;;
  linux|android|windows) PLATFORMS=("$ONLY") ;;
  *) echo "--only принимает linux, android или windows" >&2; exit 2 ;;
esac

(( BASH_VERSINFO[0] >= 4 )) || { echo "Нужен bash 4+" >&2; exit 2; }
[[ "$(uname -s)" == Linux && "$(uname -m)" == x86_64 ]] || { echo "Сборка поддерживается только на Linux x86_64" >&2; exit 2; }

# ================================================================ системные зависимости
# Набор для Linux — по официальной инструкции Gio (gioui.org/doc/install/linux):
# Wayland, X11, xkbcommon, GLES, EGL, libXcursor, заголовки Vulkan (для лучшей производительности).
# Требование: cmd:<программа>, pc:<модуль pkg-config>, hdr:libc или hdr:vulkan (заголовки C).
# Проверяется наличие, а не имя пакета: когда всё есть, sudo не вызывается.
COMMON_REQS=(cmd:curl cmd:tar cmd:gzip cmd:unzip cmd:sha256sum cmd:awk cmd:sed cmd:find)
LINUX_REQS=(cmd:gcc hdr:libc cmd:pkg-config
  pc:wayland-client pc:wayland-cursor pc:wayland-egl
  pc:x11 pc:x11-xcb pc:xcursor pc:xkbcommon pc:xkbcommon-x11
  pc:egl pc:glesv2 hdr:vulkan)

reqs_for() {
  case "$1" in
    linux) echo "${COMMON_REQS[@]}" "${LINUX_REQS[@]}" ;;
    *)     echo "${COMMON_REQS[@]}" ;;
  esac
}

try_compile() { # заголовок
  command -v gcc >/dev/null 2>&1 &&
    printf '#include <%s>\nint main(void){return 0;}\n' "$1" | gcc -x c - -c -o /dev/null >/dev/null 2>&1
}

req_ok() {
  case "$1" in
    cmd:curl)   command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 ;;
    cmd:*)      command -v "${1#cmd:}" >/dev/null 2>&1 ;;
    # --cflags --libs, а не --exists: так ловятся и зависимости .pc-файла (например, libffi у wayland)
    pc:*)       command -v pkg-config >/dev/null 2>&1 && pkg-config --cflags --libs "${1#pc:}" >/dev/null 2>&1 ;;
    hdr:libc)   try_compile stdlib.h ;;
    hdr:vulkan) try_compile vulkan/vulkan.h ;;
    *) return 1 ;;
  esac
}

# Пакеты для требования. Fedora и openSUSE ставят модули pkg-config по «capability»
# pkgconfig(имя) — без угадывания имён пакетов, которые отличаются между версиями.
pkg_for() {
  local pm="$1" r="$2"
  case "$pm:$r" in
    apt:cmd:curl)             echo "curl ca-certificates" ;;
    *:cmd:curl)               echo "curl" ;;
    *:cmd:tar)                echo "tar" ;;
    *:cmd:gzip)               echo "gzip" ;;
    *:cmd:unzip)              echo "unzip" ;;
    *:cmd:sha256sum)          echo "coreutils" ;;
    *:cmd:awk)                echo "gawk" ;;
    *:cmd:sed)                echo "sed" ;;
    *:cmd:find)               echo "findutils" ;;
    *:cmd:gcc)                echo "gcc" ;;
    apt:hdr:libc)             echo "libc6-dev" ;;
    pacman:hdr:libc)          echo "glibc" ;;
    *:hdr:libc)               echo "glibc-devel" ;;
    apt:hdr:vulkan)           echo "libvulkan-dev" ;;
    *:hdr:vulkan)             echo "vulkan-headers" ;;
    apt:cmd:pkg-config)       echo "pkg-config" ;;
    pacman:cmd:pkg-config)    echo "pkgconf" ;;
    *:cmd:pkg-config)         echo "pkgconf-pkg-config" ;;
    dnf:pc:*|zypper:pc:*)     echo "pkgconfig(${r#pc:})" ;;
    apt:pc:wayland-*)         echo "libwayland-dev libffi-dev" ;;
    apt:pc:x11)               echo "libx11-dev" ;;
    apt:pc:x11-xcb)           echo "libx11-xcb-dev" ;;
    apt:pc:xcursor)           echo "libxcursor-dev" ;;
    apt:pc:xkbcommon)         echo "libxkbcommon-dev" ;;
    apt:pc:xkbcommon-x11)     echo "libxkbcommon-x11-dev" ;;
    apt:pc:egl)               echo "libegl-dev" ;;
    apt:pc:glesv2)            echo "libgles-dev" ;;
    pacman:pc:wayland-*)      echo "wayland" ;;
    pacman:pc:x11|pacman:pc:x11-xcb) echo "libx11" ;;
    pacman:pc:xcursor)        echo "libxcursor" ;;
    pacman:pc:xkbcommon)      echo "libxkbcommon" ;;
    pacman:pc:xkbcommon-x11)  echo "libxkbcommon-x11" ;;
    pacman:pc:egl|pacman:pc:glesv2) echo "libglvnd mesa" ;;
    *) return 1 ;;
  esac
}

# Подсказка для модуля pkg-config вне списка (если сборка Gio попросит ещё что-то).
pkg_hint_for_module() {
  case "$1" in
    dnf|zypper) echo "pkgconfig($2)" ;;
    apt)        echo "lib$2-dev" ;;
    pacman)     echo "$2" ;;
    *)          echo "модуль pkg-config $2" ;;
  esac
}

detect_pm() {
  local id="" like="" w c
  if [[ -r "$OS_RELEASE" ]]; then
    id="$(. "$OS_RELEASE"; echo "${ID:-}")"; like="$(. "$OS_RELEASE"; echo "${ID_LIKE:-}")"
  fi
  for w in $id $like; do
    case "$w" in
      debian|ubuntu)                    command -v apt-get >/dev/null 2>&1 && { echo apt; return; } ;;
      fedora|rhel|centos)               command -v dnf     >/dev/null 2>&1 && { echo dnf; return; } ;;
      opensuse*|suse|sles)              command -v zypper  >/dev/null 2>&1 && { echo zypper; return; } ;;
      arch|cachyos|manjaro|endeavouros) command -v pacman  >/dev/null 2>&1 && { echo pacman; return; } ;;
    esac
  done
  for c in apt-get:apt dnf:dnf zypper:zypper pacman:pacman; do
    command -v "${c%%:*}" >/dev/null 2>&1 && { echo "${c#*:}"; return; }
  done
  echo unknown
}

distro_name() {
  if [[ -r "$OS_RELEASE" ]]; then (. "$OS_RELEASE"; echo "${PRETTY_NAME:-${NAME:-$ID}}"); else echo "неизвестный дистрибутив"; fi
}

install_cmd() { # pm пакеты...
  local pm="$1"; shift
  local s="" q="" p
  [[ $EUID -ne 0 ]] && s="sudo "
  for p in "$@"; do q+=" $(printf '%q' "$p")"; done
  case "$pm" in
    apt)    echo "${s}apt-get update && ${s}env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends$q" ;;
    dnf)    echo "${s}dnf install -y$q" ;;
    zypper) echo "${s}zypper --non-interactive install --no-recommends$q" ;;
    pacman) echo "${s}pacman -S --needed --noconfirm$q" ;;
  esac
}

# Одна проверка и не более одного вопроса и одного вызова sudo на весь запуск.
declare -A DEPS_FAIL=()
check_system_deps() {
  local -a missing=(); local -A seen=()
  local p r
  for p in "${PLATFORMS[@]}"; do
    for r in $(reqs_for "$p"); do
      [[ -n "${seen[$r]:-}" ]] && continue; seen[$r]=1
      req_ok "$r" || missing+=("$r")
    done
  done
  (( ${#missing[@]} == 0 )) && return 0

  local pm; pm="$(detect_pm)"
  local -a pkgs=(); local -A pseen=()
  if [[ $pm != unknown ]]; then
    local pk
    for r in "${missing[@]}"; do
      for pk in $(pkg_for "$pm" "$r" || true); do
        [[ -n "${pseen[$pk]:-}" ]] || { pkgs+=("$pk"); pseen[$pk]=1; }
      done
    done
  fi

  echo >&2
  warn "$(distro_name): не хватает компонентов сборки: ${missing[*]}"
  if [[ $pm == unknown || ${#pkgs[@]} -eq 0 ]]; then
    warn "Менеджер пакетов не распознан. Установите эквиваленты вручную (pc: — модуль pkg-config, hdr: — заголовки C)."
  else
    local cmd; cmd="$(install_cmd "$pm" "${pkgs[@]}")"
    echo "  Будет выполнено (один раз, с правами администратора):" >&2
    echo "    $cmd" >&2
    local go=0
    if (( INSTALL_DEPS )); then go=1
    elif [[ -t 0 ]]; then
      local ans; read -r -p "  Установить сейчас? [y/N] " ans
      [[ $ans == [yYдД]* ]] && go=1
    fi
    if (( go )); then
      if [[ $EUID -ne 0 ]] && ! command -v sudo >/dev/null 2>&1; then
        warn "Нет sudo. Выполните команду выше от root и запустите сборку снова."
      elif ! bash -c "$cmd"; then
        warn "Установка завершилась с ошибкой."
        [[ $pm == pacman ]] && warn "На Arch/CachyOS частая причина — устаревшая база пакетов: выполните «sudo pacman -Syu» и повторите."
      fi
      hash -r
    else
      warn "Установка пропущена. Выполните команду выше сами или запустите с --install-system-deps."
    fi
  fi

  for p in "${PLATFORMS[@]}"; do
    local -a still=()
    for r in $(reqs_for "$p"); do req_ok "$r" || still+=("$r"); done
    (( ${#still[@]} == 0 )) || DEPS_FAIL[$p]="Нет системных компонентов: ${still[*]}"
  done
}

# ================================================================ tools.lock и загрузки
lock_field() { awk -F'|' -v n="$1" -v f="$2" '!/^[[:space:]]*#/ && $1==n {print $f; ok=1} END{exit ok?0:1}' "$LOCK"; }
lock_set() { # имя номер_поля значение
  local tmp; tmp="$(mktemp "$LOCK.XXXX")"
  awk -F'|' -v OFS='|' -v n="$1" -v f="$2" -v s="$3" '!/^[[:space:]]*#/ && $1==n {$f=s} {print}' "$LOCK" > "$tmp"
  mv "$tmp" "$LOCK"
}
http_get() {
  if command -v curl >/dev/null 2>&1; then curl -fL --retry 3 --connect-timeout 30 --progress-bar -o "$2" "$1"
  else wget -q --show-progress -O "$2" "$1"; fi
}
http_get_stdout() {
  if command -v curl >/dev/null 2>&1; then curl -fsL --retry 3 --connect-timeout 30 "$1"; else wget -qO- "$1"; fi
}
sha_of() { sha256sum "$1" | awk '{print $1}'; }

official_sha() { # имя url → sha256 из официального списка поставщика
  local file; file="$(basename "$2")"
  case "$1" in
    go)    http_get_stdout "https://go.dev/dl/?mode=json&include=all" | tr '{},' '\n\n\n' |
             awk -v f="\"filename\": \"$file\"" 'index($0,f){hit=1} hit && /"sha256"/ {gsub(/.*: *"|".*/,""); print; exit}' ;;
    jdk-*) http_get_stdout "$2.sha256.txt" | awk '{print $1; exit}' ;;
    *)     return 1 ;;
  esac
}

FETCHED=""
fetch() {
  local name="$1" url sha file got
  url="$(lock_field "$name" 3)" || die "В tools.lock нет записи «$name»."
  sha="$(lock_field "$name" 4)"
  file="$DL/$(basename "$url")"
  mkdir -p "$DL"
  if [[ -f "$file" && -n "$sha" && "$(sha_of "$file")" == "$sha" ]]; then
    FETCHED="$file"; return 0
  fi
  [[ -n "$sha" || $PIN -eq 1 ]] || die "Для «$name» не закреплён sha256 в tools.lock. Выполните один раз: ./build.sh --pin"
  log "Скачиваю $name: $url"
  rm -f "$file.part"
  http_get "$url" "$file.part" || die "Не удалось скачать $url"
  got="$(sha_of "$file.part")"
  if [[ -n "$sha" ]]; then
    [[ "$got" == "$sha" ]] || { rm -f "$file.part"; die "sha256 $name не совпал: ожидалось $sha, получено $got. Файл удалён."; }
  else
    local official; official="$(official_sha "$name" "$url" || true)"
    if [[ -n "$official" ]]; then
      [[ "$official" == "$got" ]] || { rm -f "$file.part"; die "sha256 $name не совпадает с официальным ($official ≠ $got)."; }
      log "sha256 $name совпал с официальным списком поставщика"
    else
      warn "Для $name нет машиночитаемого официального sha256. Сверьте вручную со страницей загрузки: $got"
    fi
    lock_set "$name" 4 "$got"
    log "Закреплено в tools.lock: $name $got"
  fi
  mv "$file.part" "$file"
  FETCHED="$file"
}

# ================================================================ Go и gogio
ensure_go() {
  local ver; ver="$(lock_field go 2)"
  GOROOT_DIR="$TOOLS/go-$ver"
  if [[ ! -x "$GOROOT_DIR/bin/go" || ! -f "$GOROOT_DIR/.fp-ok" ]]; then
    fetch go
    rm -rf "$GOROOT_DIR"; mkdir -p "$GOROOT_DIR"
    tar -xzf "$FETCHED" -C "$GOROOT_DIR" --strip-components=1
    touch "$GOROOT_DIR/.fp-ok"
  fi
  # Всё состояние Go — внутри .tools; ~/go и ~/.config/go не трогаются.
  export PATH="$GOROOT_DIR/bin:$TOOLS/bin:$PATH"
  export GOPATH="$TOOLS/gopath" GOMODCACHE="$TOOLS/gopath/pkg/mod" GOCACHE="$TOOLS/gocache"
  export GOBIN="$TOOLS/bin" GOENV="$TOOLS/go.env" GOTOOLCHAIN=local GOFLAGS=-modcacherw
  export XDG_CONFIG_HOME="$TOOLS/xdg-config" XDG_CACHE_HOME="$TOOLS/xdg-cache"
  [[ -f "$XDG_CONFIG_HOME/go/telemetry/mode" ]] || go telemetry off >/dev/null 2>&1 || true
}

pin_go_modules() {
  log "Закрепляю версии Go-модулей (целостность проверяется по sum.golang.org)"
  (cd "$ROOT" && go get gioui.org@latest && go mod tidy) || die "go get gioui.org не удался"
  local gv; gv="$(cd "$ROOT" && go list -m -f '{{.Version}}' gioui.org/cmd@latest)" || die "не удалось узнать версию gioui.org/cmd"
  lock_set gogio 2 "$gv"
  log "gioui.org: $(cd "$ROOT" && go list -m -f '{{.Version}}' gioui.org), gogio: $gv"
}

ensure_gogio() {
  local ver; ver="$(lock_field gogio 2)"
  [[ -n "$ver" ]] || die "Версия gogio не закреплена. Выполните: ./build.sh --pin"
  grep -Eq '^(require[[:space:]]+)?[[:space:]]*gioui\.org[[:space:]]+v' "$ROOT/go.mod" ||
    die "gioui.org не закреплён в go.mod. Выполните: ./build.sh --pin"
  if [[ ! -x "$TOOLS/bin/gogio" || "$(cat "$TOOLS/bin/.gogio-version" 2>/dev/null)" != "$ver" ]]; then
    log "Устанавливаю gogio $ver в .tools/bin"
    (cd "$TOOLS" && go install "gioui.org/cmd/gogio@$ver") || die "go install gogio не удался"
    echo "$ver" > "$TOOLS/bin/.gogio-version"
  fi
}

go_ldflags() { echo "-s -w -X main.version=$APP_VERSION"; }

# gogio кладёт ресурс Windows (.syso, формат COFF) в папку пакета. Go определяет платформу
# файла по имени до ПЕРВОЙ точки, поэтому имя с версией (FamilyPlanner-0.1.0-…_windows_amd64.syso)
# попадает во все сборки и ломает компоновку под Android. Чистим до и после каждого шага.
clean_syso() {
  local f
  for f in "$PKG_DIR"/*.syso; do
    [[ -e $f ]] || continue
    log "Удаляю сгенерированный ресурс: ${f#$ROOT/}"
    rm -f -- "$f"
  done
}

# ================================================================ тесты ядра
run_tests() {
  ensure_go
  log "go test ./internal/... (ядро: модель, сетка, жесты, хранение, печать)"
  (cd "$ROOT" && go test -count=1 ./internal/...) || die "Тесты ядра не прошли — сборка остановлена"
}

# ================================================================ Linux
build_linux() {
  [[ -z "${DEPS_FAIL[linux]:-}" ]] || die "${DEPS_FAIL[linux]}"
  ensure_go
  clean_syso
  local stage="$BUILD/linux/FamilyPlanner"
  rm -rf "$BUILD/linux"; mkdir -p "$stage"
  log "go build (Linux: Wayland + X11; Vulkan, при его отсутствии — OpenGL ES)"
  local blog="$BUILD/linux/go-build.log"
  # app.ID — Wayland app_id: по нему окружение находит .desktop и значок окна
  if ! (cd "$ROOT" && CGO_ENABLED=1 go build -trimpath -ldflags "$(go_ldflags) -X gioui.org/app.ID=$APP_ID" -o "$stage/family-planner" "$PKG") > "$blog" 2>&1; then
    cat "$blog" >&2
    # pkg-config/pkgconf: «Package 'x' … not found», «Package x was not found», «No package 'x' found»
    local -a mods=()
    mapfile -t mods < <(grep -oE "(Package '[^']+'|Package [A-Za-z0-9_.+-]+ was not found|No package '[^']+')" "$blog" |
                        sed -E "s/^(No )?[Pp]ackage '?([^' ]+)'?.*/\\2/" | sort -u)
    if (( ${#mods[@]} )); then
      local pm m; local -a hint=(); pm="$(detect_pm)"
      for m in "${mods[@]}"; do hint+=("$(pkg_hint_for_module "$pm" "$m")"); done
      die "Сборке Gio не хватает модулей pkg-config: ${mods[*]}. Установите: $(install_cmd "$pm" "${hint[@]}")"
    fi
    die "go build для Linux не удался (см. build/linux/go-build.log)"
  fi
  # Значок и ярлык. Имя .desktop совпадает с app_id, иначе Wayland не сопоставит окно с ярлыком.
  cp -r "$ROOT/assets/icon/hicolor" "$stage/icons"
  cp "$ROOT/packaging/linux/install-desktop.sh" "$stage/"
  chmod +x "$stage/install-desktop.sh"
  cat > "$stage/$APP_ID.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Семейный планировщик
Comment=План дня для всей семьи
Exec=family-planner
Icon=$APP_ID
StartupWMClass=$APP_ID
Terminal=false
Categories=Office;Calendar;
EOF
  mkdir -p "$DIST"
  local out="$DIST/FamilyPlanner-$APP_VERSION-linux-x64.tar.gz"
  tar -C "$BUILD/linux" -czf "$out" FamilyPlanner
  echo "$out" > "$ARTIFACT_FILE"
}

# ================================================================ Windows
build_windows() {
  [[ -z "${DEPS_FAIL[windows]:-}" ]] || die "${DEPS_FAIL[windows]}"
  ensure_go
  ensure_gogio
  clean_syso
  local tmp="$BUILD/windows"
  rm -rf "$tmp"; mkdir -p "$tmp" "$DIST"
  log "gogio (Windows: чистый Go без cgo, манифест DPI встраивается)"
  # имя без точек: см. clean_syso
  if ! (cd "$ROOT" && gogio -target windows -arch amd64 -icon "$ROOT/assets/icon/appicon.png" -ldflags "$(go_ldflags)" -o "$tmp/FamilyPlanner.exe" "$PKG"); then
    clean_syso
    die "gogio для Windows не удался"
  fi
  clean_syso
  local out="$DIST/FamilyPlanner-$APP_VERSION-windows-x64.exe"
  cp "$tmp/FamilyPlanner.exe" "$out"
  echo "$out" > "$ARTIFACT_FILE"
}

# ================================================================ Android
ensure_jdk() {
  local ver; ver="$(lock_field jdk-linux 2)"
  JAVA_HOME="$TOOLS/jdk-$ver"
  if [[ ! -x "$JAVA_HOME/bin/javac" || ! -f "$JAVA_HOME/.fp-ok" ]]; then
    fetch jdk-linux
    rm -rf "$JAVA_HOME"; mkdir -p "$JAVA_HOME"
    tar -xzf "$FETCHED" -C "$JAVA_HOME" --strip-components=1
    touch "$JAVA_HOME/.fp-ok"
  fi
  export JAVA_HOME PATH="$JAVA_HOME/bin:$PATH"
}

ensure_android_sdk() {
  SDK="$TOOLS/android-sdk"
  BT_VER="$(lock_field android-build-tools 2)"; PLATFORM="$(lock_field android-platform 2)"; NDK_VER="$(lock_field android-ndk 2)"
  export ANDROID_USER_HOME="$TOOLS/android-user-home" ANDROID_PREFS_ROOT="$TOOLS/android-user-home"
  export ANDROID_HOME="$SDK" ANDROID_SDK_ROOT="$SDK" ANDROID_NDK_ROOT="$SDK/ndk/$NDK_VER" ANDROID_NDK_HOME="$SDK/ndk/$NDK_VER"
  local sm="$SDK/cmdline-tools/latest/bin/sdkmanager"
  if [[ ! -x "$sm" ]]; then
    fetch android-cmdline-tools
    local tmp="$TOOLS/cmdline-tools.tmp"
    rm -rf "$tmp"; mkdir -p "$tmp" "$SDK/cmdline-tools"
    unzip -q "$FETCHED" -d "$tmp"
    rm -rf "$SDK/cmdline-tools/latest"; mv "$tmp/cmdline-tools" "$SDK/cmdline-tools/latest"; rm -rf "$tmp"
  fi
  if [[ -x "$SDK/build-tools/$BT_VER/aapt2" && -f "$SDK/platforms/$PLATFORM/android.jar" && -d "$SDK/ndk/$NDK_VER/toolchains" ]]; then
    return 0
  fi
  if [[ ! -f "$SDK/licenses/android-sdk-license" ]]; then
    if [[ -t 0 ]]; then  # stdout идёт через tee, поэтому проверяем только stdin
      log "Нужно согласие с лицензиями Android SDK. sdkmanager покажет тексты; сборка APK продолжится только при ответе «y»."
      "$sm" --sdk_root="$SDK" --licenses || true
    elif (( ACCEPT_LICENSES )); then
      log "Лицензии Android SDK приняты параметром --accept-android-licenses"
      { yes 2>/dev/null || true; } | "$sm" --sdk_root="$SDK" --licenses >/dev/null
    else
      die "Требуется согласие с лицензиями Android SDK. Запустите в терминале или добавьте --accept-android-licenses, если вы их прочитали и принимаете."
    fi
    [[ -f "$SDK/licenses/android-sdk-license" ]] || die "Лицензии Android SDK не приняты — APK не собирается."
  fi
  # sdkmanager сам проверяет контрольные суммы пакетов по подписанному манифесту Google.
  log "Устанавливаю build-tools;$BT_VER, platforms;$PLATFORM, ndk;$NDK_VER в .tools/android-sdk"
  "$sm" --sdk_root="$SDK" --install "build-tools;$BT_VER" "platforms;$PLATFORM" "ndk;$NDK_VER" ||
    die "sdkmanager не смог установить пакеты Android SDK"
}

ensure_keystore() {
  KS="$KEY_DIR/release.p12"; KS_PASS="$KEY_DIR/release.pass"
  [[ -f "$KS" && -f "$KS_PASS" ]] && return 0
  [[ -f "$KS" || -f "$KS_PASS" ]] && die "В $KEY_DIR есть только один из файлов release.p12 / release.pass. Ничего не перезаписываю — восстановите пару из резервной копии."
  log "Создаю ключ подписи APK (один раз): $KS"
  ( umask 077; mkdir -p "$KEY_DIR"; od -An -tx1 -N24 /dev/urandom | tr -d ' \n' > "$KS_PASS" )
  keytool -genkeypair -keystore "$KS" -storetype PKCS12 -storepass:file "$KS_PASS" -alias "$KEY_ALIAS" \
    -keyalg RSA -keysize 4096 -validity 10950 -dname "CN=Family Planner, O=Local build" >/dev/null 2>&1 ||
    die "keytool не смог создать ключ"
  chmod 600 "$KS" "$KS_PASS"
  warn "Сделайте резервную копию папки $KEY_DIR. Без этого ключа новая версия APK не встанет поверх установленной."
}

build_android() {
  [[ -z "${DEPS_FAIL[android]:-}" ]] || die "${DEPS_FAIL[android]}"
  ensure_go
  ensure_gogio
  ensure_jdk
  ensure_android_sdk
  clean_syso
  local bt="$SDK/build-tools/$BT_VER" ajar="$SDK/platforms/$PLATFORM/android.jar" out="$BUILD/android"
  rm -rf "$out"; mkdir -p "$out/gen" "$out/classes" "$out/dex" "$out/aar"

  log "gogio: Go-код и Java-часть Gio → .aar ($ANDROID_ABIS)"
  (cd "$ROOT" && gogio -target android -buildmode archive -arch "$ANDROID_ABIS" -minsdk "$ANDROID_MIN_SDK" \
     -appid "$APP_ID" -ldflags "$(go_ldflags)" -o "$out/gio.aar" "$PKG")
  unzip -q "$out/gio.aar" -d "$out/aar"
  [[ -f "$out/aar/classes.jar" ]] || die "В gio.aar нет classes.jar (содержимое: $(cd "$out/aar" && find . -type f | head -20 | tr '\n' ' '))"
  local -a libs=(); local so
  while IFS= read -r so; do libs+=("$so"); done < <(cd "$out/aar" && find jni -name '*.so' | sort)
  (( ${#libs[@]} > 0 )) || die "В gio.aar нет нативных библиотек jni/*/*.so"

  local IFS=.; local -a v=($APP_VERSION); unset IFS
  local vcode=$(( ${v[0]:-0}*10000 + ${v[1]:-0}*100 + ${v[2]:-0} ))

  log "aapt2: манифест и ресурсы"
  "$bt/aapt2" compile --dir "$ROOT/android/res" -o "$out/res.zip"
  local -a extra=()
  if [[ -d "$out/aar/res" ]] && [[ -n "$(find "$out/aar/res" -type f | head -1)" ]]; then
    "$bt/aapt2" compile --dir "$out/aar/res" -o "$out/gio-res.zip"
    extra=(-R "$out/gio-res.zip" --extra-packages org.gioui --auto-add-overlay)
  fi
  "$bt/aapt2" link -o "$out/base.apk" -I "$ajar" --manifest "$ROOT/android/AndroidManifest.xml" \
    --java "$out/gen" --min-sdk-version "$ANDROID_MIN_SDK" --target-sdk-version "$ANDROID_TARGET_SDK" \
    --version-code "$vcode" --version-name "$APP_VERSION" "${extra[@]}" "$out/res.zip"

  log "javac + d8"
  find "$ROOT/android/src" "$out/gen" -name '*.java' > "$out/sources.txt"
  javac -encoding UTF-8 --release 11 -nowarn -Xlint:-options -classpath "$ajar:$out/aar/classes.jar" -d "$out/classes" @"$out/sources.txt"
  find "$out/classes" -name '*.class' > "$out/classes.txt"
  "$bt/d8" --release --min-api "$ANDROID_MIN_SDK" --lib "$ajar" --output "$out/dex" @"$out/classes.txt" "$out/aar/classes.jar"

  log "Упаковка, выравнивание, подпись"
  local -a add=("$out/dex/classes.dex=classes.dex")
  for so in "${libs[@]}"; do add+=("$out/aar/$so=lib/${so#jni/}"); done
  java "$ROOT/android/tools/ApkAdd.java" "$out/base.apk" "$out/unsigned.apk" "${add[@]}"
  "$bt/zipalign" -p -f 4 "$out/unsigned.apk" "$out/aligned.apk"
  ensure_keystore
  mkdir -p "$DIST"
  local apk="$DIST/FamilyPlanner-$APP_VERSION.apk"
  "$bt/apksigner" sign --ks "$KS" --ks-key-alias "$KEY_ALIAS" --ks-pass "file:$KS_PASS" --out "$apk" "$out/aligned.apk"
  "$bt/apksigner" verify "$apk"
  rm -f "$apk.idsig"
  echo "$apk" > "$ARTIFACT_FILE"
}

# ================================================================ запуск
mkdir -p "$LOGDIR"
check_system_deps

declare -A STATUS DETAIL
STEPS=()
(( PIN )) && STEPS+=(pin)
(( RUN_TESTS )) && STEPS+=(tests)
STEPS+=("${PLATFORMS[@]}")

step_pin()   { ensure_go; pin_go_modules; echo "tools.lock, go.mod, go.sum" > "$ARTIFACT_FILE"; }
step_tests() { run_tests; echo "ядро: все тесты прошли" > "$ARTIFACT_FILE"; }

for s in "${STEPS[@]}"; do
  log "${B}Шаг: $s${N}"
  REASON_FILE="$LOGDIR/$s.reason"; ARTIFACT_FILE="$LOGDIR/$s.artifact"
  rm -f "$REASON_FILE" "$ARTIFACT_FILE"
  fn="build_$s"; [[ $s == pin || $s == tests ]] && fn="step_$s"
  set +e
  (
    set -Eeuo pipefail
    trap 'rc=$?; [[ -s "$REASON_FILE" ]] || printf "команда «%s» завершилась с кодом %s\n" "$BASH_COMMAND" "$rc" > "$REASON_FILE"' ERR
    "$fn"
  ) 2>&1 | tee "$LOGDIR/$s.log"
  rc=${PIPESTATUS[0]}
  set -e
  if (( rc == 0 )) && [[ -s "$ARTIFACT_FILE" ]]; then
    STATUS[$s]=ok; DETAIL[$s]="$(cat "$ARTIFACT_FILE")"
    [[ -f "$ROOT/${DETAIL[$s]#$ROOT/}" ]] && DETAIL[$s]="$(realpath --relative-to="$ROOT" "${DETAIL[$s]}")"
  else
    STATUS[$s]=fail; DETAIL[$s]="$(cat "$REASON_FILE" 2>/dev/null || echo "см. build/logs/$s.log")"
    # без закреплённых версий или с упавшими тестами собирать платформы бессмысленно
    if [[ $s == pin || $s == tests ]]; then
      for p in "${PLATFORMS[@]}"; do STATUS[$p]=fail; DETAIL[$p]="пропущено: не прошёл шаг «$s»"; done
      break
    fi
  fi
done

echo
printf '%s%s%s\n' "$B" "Шаг       Статус  Результат" "$N"
failed=0
for s in "${STEPS[@]}"; do
  [[ -n "${STATUS[$s]:-}" ]] || continue
  if [[ ${STATUS[$s]} == ok ]]; then printf '%-9s %sOK%s      %s\n' "$s" "$G" "$N" "${DETAIL[$s]}"
  else printf '%-9s %sОШИБКА%s  %s\n' "$s" "$R" "$N" "${DETAIL[$s]}"; failed=1; fi
done
(( failed == 0 )) || { echo "Полные логи: build/logs/"; exit 1; }
