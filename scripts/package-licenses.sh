#!/usr/bin/env bash
# Сохраняем относительные ссылки из THIRD_PARTY.md во всех пакетах.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
destination="${1:?Укажите каталог пакета}"
cmp "$root/web/static/reader-font/OFL.txt" "$root/docs/third_party/roboto-flex/OFL.txt"
mkdir -p "$destination/docs"
cp "$root/LICENSE" "$destination/"
cp "$root/docs/THIRD_PARTY.md" "$destination/docs/"
cp -R "$root/docs/third_party" "$destination/docs/"
