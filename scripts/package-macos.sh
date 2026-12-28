#!/usr/bin/env bash
# Скрипт формирует пакет приложения из готового исполняемого файла Darwin/arm64.
set -euo pipefail

if [[ "${1:-}" == "--help" || "${1:-}" == "-h" ]]; then
  printf '%s\n' 'Использование: package-macos.sh [--replace] [darwin-arm64-binary] [output-directory]'
  exit 0
fi

replace=0
if [[ "${1:-}" == "--replace" ]]; then
  replace=1
  shift
fi

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
build_version="${LIBRESHELF_VERSION:-$(sed -n 's/^const Version = "\([^"]*\)"$/\1/p' "$repo_root/service/app.go")}"
if [[ ! "$build_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf '%s\n' 'LIBRESHELF_VERSION должна иметь вид 0.1.0.' >&2
  exit 2
fi

binary="${1:-$repo_root/artifacts/platforms/darwin-arm64/libreshelf-desktop}"
output_dir="${2:-$repo_root/artifacts/platforms/darwin-arm64}"
if [[ ! -f "$binary" ]]; then
  printf 'Исполняемый файл не найден: %s\n' "$binary" >&2
  exit 2
fi
case "$(file -b "$binary")" in
  *Mach-O*arm64*) ;;
  *) printf '%s\n' 'Нужен исполняемый файл Mach-O для arm64; исходный файл не запускается.' >&2; exit 2 ;;
esac

mkdir -p "$output_dir"
output_dir="$(cd "$output_dir" && pwd)"
bundle="$output_dir/Foliowake.app"
if [[ -L "$bundle" || ( -e "$bundle" && "$replace" != 1 ) ]]; then
  printf '%s\n' 'Пакет уже существует либо является символической ссылкой. Для замены собственного пакета укажите --replace.' >&2
  exit 2
fi

stage="$(mktemp -d "$output_dir/.libreshelf-app.XXXXXX")"
backup=""
cleanup() {
  rm -rf "$stage"
  if [[ -n "$backup" && -d "$backup" && ! -e "$bundle" ]]; then
    mv "$backup" "$bundle"
  fi
}
trap cleanup EXIT

app="$stage/Foliowake.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$binary" "$app/Contents/MacOS/Foliowake"
chmod 0755 "$app/Contents/MacOS/Foliowake"
cp "$repo_root/assets/brand/icon.icns" "$app/Contents/Resources/AppIcon.icns"
bash "$repo_root/scripts/package-licenses.sh" "$app/Contents/Resources"

# Минимальная версия 12.0 соответствует конфигурации упаковщика MyGo v0.7.4.
cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleName</key><string>Foliowake</string>
  <key>CFBundleDisplayName</key><string>Foliowake</string>
  <key>CFBundleIdentifier</key><string>dev.libreshelf.desktop</string>
  <key>CFBundleExecutable</key><string>Foliowake</string>
  <key>CFBundleIconFile</key><string>AppIcon.icns</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key><string>dev.libreshelf.desktop.annotation</string>
      <key>CFBundleURLSchemes</key><array><string>libreshelf</string></array>
    </dict>
  </array>
  <key>CFBundleVersion</key><string>$build_version</string>
  <key>CFBundleShortVersionString</key><string>$build_version</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSSupportsAutomaticGraphicsSwitching</key><true/>
  <key>NSAppTransportSecurity</key>
  <dict><key>NSAllowsLocalNetworking</key><true/></dict>
</dict>
</plist>
EOF

cat > "$app/Contents/Resources/BUILD-STATUS.txt" <<'EOF'
При упаковке на macOS применяется локальная ad-hoc подпись. Подпись Developer ID
и нотарификация Apple не выполняются.
EOF

if [[ "$(uname -s)" == Darwin ]]; then
  plutil -lint "$app/Contents/Info.plist"
  codesign --force --sign - "$app"
  codesign --verify --deep --strict "$app"
fi

if [[ -e "$bundle" ]]; then
  backup="$(mktemp -d "$output_dir/.libreshelf-previous.XXXXXX")"
  rmdir "$backup"
  mv "$bundle" "$backup"
fi
mv "$app" "$bundle"
if [[ -n "$backup" ]]; then
  rm -rf "$backup"
  backup=""
fi
printf 'Создано: %s\n' "$bundle"
printf '%s\n' 'Developer ID и нотарификация отсутствуют. Результат запуска фиксируется отдельной проверкой пакета.'
