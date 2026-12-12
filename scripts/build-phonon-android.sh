#!/bin/sh
set -eu

: "${ANDROID_NDK_HOME:?Укажите каталог Android NDK 28 или новее}"
output=${1:-var/phonon-android}
mkdir -p "$output"
output=$(cd "$output" && pwd)
revision=c1a88c1a00ca6c8ab4bbf9fd103c179a60d1748b
checksum=01216dc8fcb5164cfc049c8d68d140dd91c663aa3f546d520562d9494741150a
archive="$output/source-v0.8.4.tar.gz"
if [ ! -f "$archive" ]; then
    pending=$(mktemp "$output/source-download.XXXXXX")
    trap 'rm -f "$pending"' EXIT
    curl -fsSL --max-time 120 "https://codeload.github.com/gradium-ai/xn-ptts/tar.gz/$revision" -o "$pending"
else
    pending=$archive
fi
python3 - "$pending" "$checksum" <<'PY'
import hashlib
import sys
with open(sys.argv[1], "rb") as archive:
    if hashlib.file_digest(archive, "sha256").hexdigest() != sys.argv[2]:
        raise SystemExit("Контрольная сумма исходников Phonon не совпала")
PY
if [ "$pending" != "$archive" ]; then
    mv "$pending" "$archive"
fi
tar -xzf "$archive" -C "$output"
source="$output/xn-ptts-$revision"

ndk_bin=""
for candidate in "$ANDROID_NDK_HOME"/toolchains/llvm/prebuilt/*/bin; do
    if [ -x "$candidate/aarch64-linux-android26-clang" ]; then
        ndk_bin="$candidate"
        break
    fi
done
if [ -z "$ndk_bin" ]; then
    printf '%s\n' 'Компилятор Android NDK для ARM64 не найден' >&2
    exit 1
fi

rustup target add aarch64-linux-android >&2
export CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER="$ndk_bin/aarch64-linux-android26-clang"
export CC_aarch64_linux_android="$CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER"
export AR_aarch64_linux_android="$ndk_bin/llvm-ar"
# Базовые инструкции ARM64 сохраняют совместимость с устройствами без ARMv8.2.
export CARGO_TARGET_AARCH64_LINUX_ANDROID_RUSTFLAGS="-C target-cpu=generic -C strip=symbols -C link-arg=-Wl,-z,max-page-size=16384"
unset RUSTFLAGS CARGO_ENCODED_RUSTFLAGS
cd "$source"
cargo build --locked --release --target aarch64-linux-android --target-dir "$output/target" -p ptts-ffi >&2
cp LICENSE-APACHE LICENSE-MIT "$output/"
printf '%s\n' "$output/target/aarch64-linux-android/release/libptts_ffi.a"
