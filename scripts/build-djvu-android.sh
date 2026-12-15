#!/bin/sh
set -eu

: "${ANDROID_NDK_HOME:?Укажите каталог Android NDK 28 или новее}"
output=${1:-var/djvu-android}
mkdir -p "$output"
output=$(cd "$output" && pwd)
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
ndk_bin=""
for candidate in "$ANDROID_NDK_HOME"/toolchains/llvm/prebuilt/*/bin; do
    if [ -x "$candidate/aarch64-linux-android26-clang" ]; then
        ndk_bin=$candidate
        break
    fi
done
if [ -z "$ndk_bin" ]; then
    printf '%s\n' 'Компиляторы Android NDK не найдены' >&2
    exit 1
fi

cd "$root/apps/android/internal/djvuandroid/decoder"
# Cargo сверяет каждый архив с закреплённым SHA-256 в Cargo.lock.
rustup target add aarch64-linux-android armv7-linux-androideabi x86_64-linux-android >&2
unset RUSTFLAGS CARGO_ENCODED_RUSTFLAGS
build() {
    target=$1 abi=$2 clang=$3
    linker=$(printf '%s' "$target" | tr '[:lower:]-' '[:upper:]_')
    env "CARGO_TARGET_${linker}_LINKER=$ndk_bin/$clang" \
        "CARGO_TARGET_${linker}_RUSTFLAGS=-C link-arg=-Wl,-z,max-page-size=16384" \
        cargo build --locked --release --target "$target" --target-dir "$output/target" >&2
    mkdir -p "$output/jniLibs/$abi"
    "$ndk_bin/llvm-strip" -o "$output/jniLibs/$abi/libfoliowake_djvu.so" \
        "$output/target/$target/release/foliowake-djvu"
}
build aarch64-linux-android arm64-v8a aarch64-linux-android26-clang
build armv7-linux-androideabi armeabi-v7a armv7a-linux-androideabi26-clang
build x86_64-linux-android x86_64 x86_64-linux-android26-clang
cargo metadata --locked --format-version 1 | python3 -c '
import json, sys
from pathlib import Path

output = Path(sys.argv[1])
packages = [package for package in json.load(sys.stdin)["packages"] if package["source"] is not None]
djvu = next(package for package in packages if package["name"] == "djvu-rs")
djvu_root = Path(djvu["manifest_path"]).parent
djvu_revision = json.loads((djvu_root / ".cargo_vcs_info.json").read_text())["git"]["sha1"]
for package in packages:
    name = package["name"]
    root = Path(package["manifest_path"]).parent
    texts = sorted({p for pattern in ("LICENSE*", "LICENCE*", "COPYING*") for p in root.glob(pattern) if p.is_file()})
    if not texts and name.startswith("djvu-") and package["license"] == "MIT" and package["repository"] == djvu["repository"]:
        revision = json.loads((root / ".cargo_vcs_info.json").read_text())["git"]["sha1"]
        if revision == djvu_revision:
            texts = [djvu_root / "LICENSE"]
    if not texts:
        raise SystemExit(f"Missing license for {name}")
    directory = output / (name + "-" + package["version"])
    directory.mkdir(parents=True, exist_ok=True)
    for notice in texts:
        (directory / notice.name).write_bytes(notice.read_bytes())
' "$output/assets/third-party/djvu"
printf '%s\n' "$output/jniLibs"
