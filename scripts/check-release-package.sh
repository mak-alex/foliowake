#!/usr/bin/env bash
set -euo pipefail

cli="$1"
desktop="$2"
go_command="$3"
output="${4:-}"
initial_manifest="${5:-}"
coverage="${6:-}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
stage="$(mktemp -d "${TMPDIR:-/tmp}/libreshelf-package.XXXXXX")"
new_candidate=""
cleanup() {
  rm -rf "$stage"
  if [[ -n "$new_candidate" ]]; then
    rm -rf "$new_candidate"
  fi
}
trap cleanup EXIT
package="$stage/package"
unpacked="$stage/unpacked"
mkdir -p "$package" "$unpacked"

version="$("$cli" version)"
product_version="${version##* }"
cp "$cli" "$package/libreshelf"
case "$(uname -s)/$(uname -m)" in
  Darwin/arm64)
    platform=darwin-arm64
    LIBRESHELF_VERSION="$product_version" bash "$root/scripts/package-macos.sh" "$desktop" "$package"
    desktop_path="Foliowake.app/Contents/MacOS/Foliowake"
    ;;
  Linux/x86_64)
    platform=linux-amd64
    cp "$desktop" "$package/libreshelf-desktop"
    desktop_path="libreshelf-desktop"
    ;;
  *)
    printf '%s\n' 'Проверка пакета доступна на macOS arm64 и Linux amd64.' >&2
    exit 1
    ;;
esac
bash "$root/scripts/package-licenses.sh" "$package"
cp "$root/README.md" "$root/RELEASE.md" "$package/"
cp "$root/docs/INSTALL.md" "$root/docs/NATIVE_TESTS.md" "$package/docs/"
# Системный tar macOS переносит расширенные атрибуты в скрытые записи AppleDouble.
COPYFILE_DISABLE=1 tar --no-xattrs -czf "$stage/libreshelf.tar.gz" -C "$package" .
python3 - "$stage/libreshelf.tar.gz" <<'PY'
import sys
import tarfile

with tarfile.open(sys.argv[1], "r|gz") as archive:
    for entry in archive:
        if any(part.startswith("._") for part in entry.name.split("/")):
            sys.exit(f"Архив содержит служебную запись AppleDouble: {entry.name}")
        if any(".xattr." in key for key in entry.pax_headers):
            sys.exit(f"Архив содержит расширенные атрибуты: {entry.name}")
PY
tar -xzf "$stage/libreshelf.tar.gz" -C "$unpacked"
cmp "$root/LICENSE" "$unpacked/LICENSE"
cmp "$root/docs/THIRD_PARTY.md" "$unpacked/docs/THIRD_PARTY.md"
diff -r "$root/docs/third_party" "$unpacked/docs/third_party"

if [[ "$desktop_path" == Foliowake.app/* ]]; then
  plutil -lint "$unpacked/Foliowake.app/Contents/Info.plist"
  codesign --verify --deep --strict "$unpacked/Foliowake.app"
fi
mygo_module=github.com/egoist/mygo
mygo_version="$(awk -v module="$mygo_module" '$1 == module { print $2; exit }' "$root/apps/desktop/go.mod")"
mygo_sum="$(awk -v module="$mygo_module" -v version="$mygo_version" '$1 == module && $2 == version { print $3; exit }' "$root/apps/desktop/go.sum")"
if ! "$go_command" version -m "$unpacked/$desktop_path" | awk -v module="$mygo_module" -v version="$mygo_version" -v sum="$mygo_sum" '
  $1 == "dep" && $2 == module && $3 == version && $4 == sum && sum != "" { found = 1 }
  END { exit !found }
'; then
  printf '%s\n' 'В поставке отсутствует зафиксированный в Go-модуле MyGo.' >&2
  exit 1
fi
[[ "$("$unpacked/libreshelf" version)" == "$version" ]]
[[ "$("$unpacked/$desktop_path" --version)" == "$version · MyGo $mygo_version" ]]
for bundled_binary in "$unpacked/libreshelf" "$unpacked/$desktop_path"; do
  if ! "$go_command" version -m "$bundled_binary" | awk -v os="GOOS=${platform%-*}" -v arch="GOARCH=${platform#*-}" '
    $1 == "build" && $2 == os { os_matches = 1 }
    $1 == "build" && $2 == arch { arch_matches = 1 }
    END { exit !(os_matches && arch_matches) }
  '; then
    printf 'Платформа исполняемого файла не соответствует %s: %s\n' "$platform" "$bundled_binary" >&2
    exit 1
  fi
done

data="$stage/data"
"$unpacked/libreshelf" demo --data "$data"
"$unpacked/libreshelf" doctor --data "$data"
"$unpacked/libreshelf" verify --data "$data"
"$unpacked/libreshelf" backup --data "$data" --output "$stage/backup.json"
"$unpacked/libreshelf" restore --from "$stage/backup.json" --preview
"$unpacked/libreshelf" restore --from "$stage/backup.json" --data "$stage/restored"
"$unpacked/libreshelf" restore --from "$stage/backup.json" --data "$stage/restored" --preview
"$unpacked/libreshelf" restore --from "$stage/backup.json" --data "$stage/restored" --mode merge
"$unpacked/libreshelf" restore --from "$stage/backup.json" --data "$stage/restored" --mode replace
"$unpacked/libreshelf" verify --data "$stage/restored"
printf '%s\n' 'Архив распакован, CLI исполнен, версия desktop и происхождение MyGo подтверждены.'

native_test="$root/tests/e2e/desktop/test_desktop.py"
native_result=0
if [[ "$desktop_path" == Foliowake.app/* ]]; then
  python3 "$native_test" "$unpacked/libreshelf" "$unpacked/$desktop_path" || native_result=$?
  if [[ "$native_result" != 0 && "$native_result" != 77 ]]; then
    exit "$native_result"
  fi
else
  LC_ALL=C.UTF-8 xvfb-run -a -s "-screen 0 1700x1100x24" dbus-run-session -- \
    /usr/bin/python3 "$native_test" "$unpacked/libreshelf" "$unpacked/$desktop_path"
fi

if [[ -n "$output" ]]; then
  python3 "$root/scripts/release-source-manifest.py" "$root" >"$stage/SOURCE-MANIFEST.json"
  if [[ -z "$initial_manifest" ]] || ! cmp -s "$initial_manifest" "$stage/SOURCE-MANIFEST.json"; then
    printf '%s\n' 'Исходники изменились между сборкой и проверкой кандидата.' >&2
    exit 1
  fi
  stem="foliowake-$product_version-$platform"
  mkdir -p "$output"
  candidate="$output/$stem"
  mkdir "$candidate"
  new_candidate="$candidate"
  cp "$stage/libreshelf.tar.gz" "$candidate/$stem.tar.gz"
  cp "$stage/SOURCE-MANIFEST.json" "$candidate/"
  {
    printf 'version=%s\nplatform=%s\nmygo=%s\n' "$product_version" "$platform" "$mygo_version"
    if [[ "$native_result" == 77 ]]; then
      printf 'native_test=skipped (Aqua или AX недоступны)\n'
    else
      printf 'native_test=passed\n'
    fi
    printf '\nCLI\n'
    "$go_command" version -m "$unpacked/libreshelf" | sed '1s/^.*: /toolchain: /'
    printf '\nMyGo\n'
    "$go_command" version -m "$unpacked/$desktop_path" | sed '1s/^.*: /toolchain: /'
  } >"$candidate/BUILD-INFO.txt"
  if [[ -n "$coverage" ]]; then
    mkdir "$candidate/coverage"
    for report in core.out core.txt desktop.out desktop.txt web.lcov browser.json; do
      cp "$coverage/$report" "$candidate/coverage/"
    done
  fi
  (
    cd "$candidate"
    files=("$stem.tar.gz" SOURCE-MANIFEST.json BUILD-INFO.txt)
    if [[ -n "$coverage" ]]; then
      files+=(coverage/*)
    fi
    if command -v sha256sum >/dev/null; then
      sha256sum "${files[@]}" > SHA256SUMS
    else
      shasum -a 256 "${files[@]}" > SHA256SUMS
    fi
  )
  new_candidate=""
  printf 'Кандидат выпуска: %s\n' "$candidate"
fi
