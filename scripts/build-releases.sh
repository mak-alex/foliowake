#!/usr/bin/env bash
# Пакеты для загрузки содержат исполняемые файлы и материалы установки.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
destination="${1:-$root/artifacts/releases}"
go_cmd="${GO:-go}"
build_version="$(sed -n 's/^const Version = "\([^"]*\)"$/\1/p' "$root/service/app.go")"
if [[ ! "$build_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf '%s\n' 'В service/app.go не найдена версия выпуска.' >&2
  exit 2
fi
mkdir -p "$destination"
destination="$(cd "$destination" && pwd)"
stage="$(mktemp -d "$destination/.foliowake-release.XXXXXX")"
trap 'rm -rf "$stage"' EXIT

LIBRESHELF_WINDOWS_ICON="$root/assets/brand/icon.ico" bash "$root/scripts/build-portable.sh" "$stage/bin"
mkdir -p "$stage/archives" "$stage/packages"

for binaries in "$stage/bin"/*; do
  target="${binaries##*/}"
  label="$target"
  if [[ "$target" == linux-arm ]]; then label=linux-armv7; fi
  stem="foliowake-$build_version-$label"
  package="$stage/packages/$stem"
  mkdir -p "$package/docs"
  cp "$root/CHANGELOG.md" "$package/"
  cp "$root/docs/INSTALL.md" "$root/docs/USER_GUIDE.md" "$root/docs/NATIVE_TESTS.md" "$root/docs/THIRD_PARTY.md" "$package/docs/"
  cp -R "$root/docs/third_party" "$package/docs/"
  if [[ -f "$root/LICENSE" ]]; then cp "$root/LICENSE" "$package/"; fi

  case "$target" in
    darwin-arm64)
      cp "$binaries/libreshelf" "$package/foliowake"
      LIBRESHELF_VERSION="$build_version" bash "$root/scripts/package-macos.sh" "$binaries/libreshelf-desktop" "$package"
      launch=Foliowake.app
      ;;
    linux-amd64|linux-arm64)
      cp "$binaries/libreshelf" "$package/foliowake"
      cp "$binaries/libreshelf-desktop" "$package/foliowake-desktop"
      cp "$root/assets/brand/icon.png" "$package/foliowake.png"
      launch=./foliowake-desktop
      ;;
    windows-amd64|windows-arm64)
      cp "$binaries/libreshelf.exe" "$package/foliowake-cli.exe"
      cp "$binaries/libreshelf-desktop.exe" "$package/Foliowake.exe"
      launch=Foliowake.exe
      ;;
    linux-386|linux-arm)
      cp "$binaries/libreshelf" "$package/foliowake"
      cp "$root/assets/brand/icon.png" "$package/foliowake.png"
      cat > "$package/start-foliowake" <<'EOF'
#!/bin/sh
set -eu
directory=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
exec "$directory/foliowake" serve --addr 127.0.0.1:0 --open-browser "$@"
EOF
      chmod 0755 "$package/start-foliowake"
      launch=./start-foliowake
      ;;
    windows-386)
      cp "$binaries/libreshelf.exe" "$package/foliowake-cli.exe"
      cp "$root/assets/brand/icon.ico" "$package/foliowake.ico"
      printf '%s\r\n' '@echo off' '"%~dp0foliowake-cli.exe" serve --addr 127.0.0.1:0 --open-browser %*' 'if errorlevel 1 pause' > "$package/Foliowake.cmd"
      launch=Foliowake.cmd
      ;;
  esac
  cat > "$package/START-HERE.txt" <<EOF
Foliowake $build_version · $label

Запуск / Launch / Іске қосу · $launch
Установка и системные требования · docs/INSTALL.md
Foliowake · https://mak-alex.github.io/foliowake/

FolioWake + FolioInk · BOOX Picco
Русский · https://mak-alex.github.io/folioink/ru/ · https://github.com/mak-alex/folioink/wiki/RU-FolioWake
English · https://mak-alex.github.io/folioink/ · https://github.com/mak-alex/folioink/wiki/EN-FolioWake
Қазақша · https://mak-alex.github.io/folioink/kk/ · https://github.com/mak-alex/folioink/wiki/KK-FolioWake
EOF
  {
    printf 'Foliowake %s · %s\n' "$build_version" "$label"
    for binary in "$binaries"/*; do
      printf '\n%s\n' "${binary##*/}"
      "$go_cmd" version -m "$binary" | sed '1s/^.*: /Toolchain: /'
    done
  } > "$package/BUILD-INFO.txt"
  (
    cd "$stage/packages"
    COPYFILE_DISABLE=1 zip -X -q -r "$stage/archives/$stem.zip" "$stem"
  )
done

(
  cd "$stage/archives"
  if command -v sha256sum >/dev/null; then
    sha256sum ./*.zip > SHA256SUMS
  else
    shasum -a 256 ./*.zip > SHA256SUMS
  fi
)
mv "$stage/archives/"* "$destination/"
printf 'Архивы выпуска: %s\n' "$destination"
