#!/usr/bin/env bash
# Исполняемые файлы для переносимого диска собираются без архива и без профиля.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
destination="${1:-$root/artifacts/platforms}"
go_cmd="${GO:-go}"
mkdir -p "$destination"
destination="$(cd "$destination" && pwd)"
stage="$(mktemp -d "${TMPDIR:-/tmp}/libreshelf-platforms.XXXXXX")"
windows_source=""
cleanup() {
  rm -rf "$stage"
  if [[ -n "$windows_source" ]]; then rm -rf "$windows_source"; fi
}
trap cleanup EXIT
cd "$root"

if [[ -n "${LIBRESHELF_WINDOWS_ICON:-}" ]]; then
  # Рабочий каталог сохраняет относительную ссылку ../.. в модуле Go.
  mkdir -p "$root/var"
  windows_source="$(mktemp -d "$root/var/.windows-release.XXXXXX")"
  cp -R "$root/apps/desktop/." "$windows_source/"
  cp "$LIBRESHELF_WINDOWS_ICON" "$stage/app.ico"
  printf '%s\n' '1 ICON "app.ico"' > "$stage/app.rc"
  (
    cd "$stage"
    llvm-rc /fo app.res app.rc
    llvm-cvtres /machine:x64 "/out:$windows_source/icon_windows_amd64.syso" app.res
    llvm-cvtres /machine:arm64 "/out:$windows_source/icon_windows_arm64.syso" app.res
  )
fi

for target in darwin-arm64 linux-amd64 linux-386 linux-arm64 linux-arm windows-amd64 windows-386 windows-arm64; do
  os="${target%%-*}"
  arch="${target#*-}"
  suffix=""
  desktop_flags="-s -w"
  desktop_source="$root/apps/desktop"
  if [[ "$os" == windows ]]; then
    suffix=".exe"
    desktop_flags="$desktop_flags -H windowsgui"
    desktop_source="${windows_source:-$desktop_source}"
  fi
  mkdir -p "$stage/$target"
  (
    export GOOS="$os" GOARCH="$arch" CGO_ENABLED=0
    if [[ "$arch" == arm ]]; then export GOARM=7; fi
    "$go_cmd" build -buildvcs=false -trimpath -ldflags='-s -w' -o "$stage/$target/libreshelf$suffix" ./cmd/libreshelf
    if [[ "$arch" == amd64 || "$arch" == arm64 ]]; then
      "$go_cmd" -C "$desktop_source" build -buildvcs=false -trimpath -ldflags="$desktop_flags" -o "$stage/$target/libreshelf-desktop$suffix" .
    fi
  )
  printf '%s\n' "$target"
done
for target_dir in "$stage"/*/; do cp -R "${target_dir%/}" "$destination/"; done
