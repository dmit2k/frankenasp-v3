#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "$0")" && pwd)
: "${OUT_DIR:?private output directory outside repository}" "${BIONIC_ROOT:?owner original Bionic runtime}"
BIONIC_CC=${BIONIC_CC:-arm-linux-gnueabihf-gcc}
BIONIC_LD=${BIONIC_LD:-arm-linux-gnueabihf-ld}
OUT_DIR=$(realpath -m "$OUT_DIR")
case "$OUT_DIR/" in "$ROOT/"*) echo "build outside tracked Git tree" >&2; exit 2;; esac
mkdir -p "$OUT_DIR/objects"
flags=(-std=c11 -O2 -Wall -Wextra -Werror -Wpedantic -fno-builtin -fno-stack-protector
 -fno-strict-aliasing -fPIC -ffreestanding -march=armv7-a -marm -mfpu=neon -mfloat-abi=softfp
 -nostdinc -I"$ROOT/src" -I"$ROOT/../rook/src" -DASP_BIONIC ${EXTRA_CFLAGS:-})
objects=()
for f in descriptor io runtime factory state child bionic_entry; do
 "$BIONIC_CC" "${flags[@]}" -c "$ROOT/src/$f.c" -o "$OUT_DIR/objects/$f.o"
 objects+=("$OUT_DIR/objects/$f.o")
done
# Reuse the factory-file digest already used by the Rook helper.
"$BIONIC_CC" "${flags[@]}" -c "$ROOT/../rook/src/sha256.c" -o "$OUT_DIR/objects/sha256.o"
objects+=("$OUT_DIR/objects/sha256.o")
"$BIONIC_CC" "${flags[@]}" -c "$ROOT/src/start32.S" -o "$OUT_DIR/objects/start32.o"
objects+=("$OUT_DIR/objects/start32.o")
LIBGCC=$("$BIONIC_CC" -march=armv7-a -marm -mfloat-abi=softfp -print-libgcc-file-name)
"$BIONIC_LD" -m armelf_linux_eabi -pie --no-undefined --hash-style=both --dynamic-linker=/system/bin/linker \
 -z now -z relro -z noexecstack -e _start -o "$OUT_DIR/asp1-child" "${objects[@]}" \
 -rpath-link "$BIONIC_ROOT/system/lib" -L"$BIONIC_ROOT/system/lib" -l:libdl.so -l:libc.so "$LIBGCC"
arm-linux-gnueabihf-readelf -h -l -d "$OUT_DIR/asp1-child" > "$OUT_DIR/asp1-child.elf.txt"
grep -q '/system/bin/linker' "$OUT_DIR/asp1-child.elf.txt"
sha256sum "$OUT_DIR/asp1-child"
# The binder stand-in preloaded into the child (src/nobinder.c).
"$BIONIC_CC" "${flags[@]}" -c "$ROOT/src/nobinder.c" -o "$OUT_DIR/objects/nobinder.o"
"$BIONIC_LD" -m armelf_linux_eabi -shared --no-undefined --hash-style=both -z now -z relro -z noexecstack \
 -soname nobinder.so -o "$OUT_DIR/nobinder.so" "$OUT_DIR/objects/nobinder.o" \
 -rpath-link "$BIONIC_ROOT/system/lib" -L"$BIONIC_ROOT/system/lib" -l:libc.so "$LIBGCC"
arm-linux-gnueabihf-readelf -h -d --dyn-syms "$OUT_DIR/nobinder.so" > "$OUT_DIR/nobinder.elf.txt"
sha256sum "$OUT_DIR/nobinder.so"
