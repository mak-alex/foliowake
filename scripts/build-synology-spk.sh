#!/usr/bin/env bash
# Собирает сервер Foliowake в пакет DSM для моделей платформы v1000.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
destination="${1:-$root/artifacts/releases}"
go_cmd="${GO:-go}"
version="$(sed -n 's/^const Version = "\([^"]*\)"$/\1/p' "$root/service/app.go")"
if [[ ! "$version" =~ ^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$ ]]; then
  printf 'Неверная версия Foliowake: %s\n' "$version" >&2
  exit 2
fi
build="${2:-$(python3 -B "$root/scripts/synology_spk.py" "$version")}"
if [[ ! "$build" =~ ^[1-9][0-9]{0,8}$ ]]; then
  printf 'Неверный номер сборки DSM: %s\n' "$build" >&2
  exit 2
fi

# DSM требует обе точки входа даже при обновлении без миграции.
for hook in preupgrade postupgrade; do
  if [[ ! -x "$root/packaging/synology/scripts/$hook" ]]; then
    printf 'Отсутствует исполняемый сценарий обновления DSM: %s\n' "$hook" >&2
    exit 2
  fi
done

ui="$root/packaging/synology/ui"
if [[ ! -s "$ui/index.html" ]] || ! grep -Eq '^[[:space:]]*"url":[[:space:]]*"/webman/3rdparty/Foliowake/index\.html",?[[:space:]]*$' "$ui/config"; then
  printf 'В ярлыке DSM требуется абсолютный адрес страницы Foliowake в /webman/3rdparty.\n' >&2
  exit 2
fi

mkdir -p "$destination"
destination="$(cd "$destination" && pwd)"
stage="$(mktemp -d "$destination/.foliowake-spk.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/payload/bin" "$stage/spk"
(
  cd "$root"
  GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 "$go_cmd" build -buildvcs=false -trimpath \
    -ldflags='-s -w' -o "$stage/payload/bin/foliowake" ./cmd/libreshelf
)
cp -R "$root/packaging/synology/." "$stage/spk"
cp "$root/CHANGELOG.md" "$stage/payload/"
bash "$root/scripts/package-licenses.sh" "$stage/payload"
mkdir -p "$stage/payload/scripts" "$stage/payload/narration"
cp "$root/scripts/install-shtorm.py" "$stage/payload/scripts/"
cp "$root/narration/shtorm.py" "$stage/payload/narration/"
wizard="$stage/spk/WIZARD_UIFILES"
cp "$wizard/render-uifile.sh" "$wizard/install_uifile.sh"
mv "$wizard/render-uifile.sh" "$wizard/upgrade_uifile.sh"
mv "$stage/spk/ui" "$stage/payload/ui"
mkdir "$stage/payload/ui/images"
for size in 16 24 32 48 64 72; do
  cp "$stage/spk/PACKAGE_ICON.PNG" "$stage/payload/ui/images/app_$size.png"
done
cp "$stage/spk/PACKAGE_ICON_256.PNG" "$stage/payload/ui/images/app_256.png"
# Метаданные архива не содержат имя пользователя сборочной машины.
export COPYFILE_DISABLE=1
if tar --version | grep -q '^bsdtar'; then
  ownership=(--uid 0 --gid 0 --uname root --gname root)
else
  ownership=(--owner=0 --group=0 --numeric-owner)
fi
tar "${ownership[@]}" --format=ustar -czf "$stage/spk/package.tgz" -C "$stage/payload" bin CHANGELOG.md LICENSE docs ui scripts narration
digest="$(openssl dgst -md5 -r "$stage/spk/package.tgz" | awk '{print $1}')"
cat > "$stage/spk/INFO" <<INFO
package="Foliowake"
displayname="Foliowake"
version="$version-$build"
os_min_ver="7.0-40356"
description="Foliowake personal ebook library and reader"
arch="v1000"
maintainer="Foliowake"
maintainer_url="https://github.com/mak-alex/foliowake"
thirdparty="yes"
dsmuidir="ui"
dsmappname="com.foliowake.DSM"
checksum="$digest"
INFO

archive="foliowake-${version}-${build}-dsm7-v1000.spk"
tar "${ownership[@]}" --format=ustar -cf "$stage/$archive" -C "$stage/spk" INFO package.tgz scripts conf WIZARD_UIFILES PACKAGE_ICON.PNG PACKAGE_ICON_256.PNG
mv "$stage/$archive" "$destination/$archive"
printf '%s\n' "$destination/$archive"
