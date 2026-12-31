#!/usr/bin/env bash
# Добавляет «Семейный планировщик» в меню приложений текущего пользователя (без sudo).
# Программа остаётся там, где лежит; если папку перенести — запустите скрипт снова.
# Удалить ярлык: ./install-desktop.sh --remove
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
id=app.familyplanner
data="${XDG_DATA_HOME:-$HOME/.local/share}"
if [[ "${1:-}" == "--remove" ]]; then
  rm -f "$data/applications/$id.desktop"
  find "$data/icons/hicolor" -name "$id.png" -delete 2>/dev/null || true
  echo "Ярлык удалён."
  exit 0
fi
mkdir -p "$data/applications"
for d in "$here"/icons/*/; do
  sz="$(basename "$d")"
  mkdir -p "$data/icons/hicolor/$sz/apps"
  cp "$d/apps/$id.png" "$data/icons/hicolor/$sz/apps/$id.png"
done
sed "s|^Exec=.*|Exec=\"$here/family-planner\"|" "$here/$id.desktop" > "$data/applications/$id.desktop"
if command -v update-desktop-database >/dev/null; then update-desktop-database "$data/applications" 2>/dev/null || true; fi
if command -v gtk-update-icon-cache >/dev/null; then gtk-update-icon-cache -q -t "$data/icons/hicolor" 2>/dev/null || true; fi
echo "Готово: «Семейный планировщик» появится в меню приложений."
