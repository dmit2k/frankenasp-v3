#!/usr/bin/env bash
# tests/test_nobinder.c as an ARM32 Bionic program with the built nobinder.so preloaded, under qemu-arm, with the
# owner's factory runtime as /. Needs bubblewrap, a static qemu-arm and the ARM cross compiler.
#   BIONIC_ROOT=/path/to/factory-runtime NOBINDER=/path/to/nobinder.so tests/run_nobinder_qemu.sh
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
SRC=$HERE/../src
: "${BIONIC_ROOT:?owner original Bionic runtime}" "${NOBINDER:?built nobinder.so}"
CC=${BIONIC_CC:-arm-linux-gnueabihf-gcc}
LD=${BIONIC_LD:-arm-linux-gnueabihf-ld}
QEMU=${QEMU:-$(command -v qemu-arm)}
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
flags=(-std=c11 -O2 -Wall -Wextra -Werror -fno-builtin -fno-stack-protector -fPIE -ffreestanding -march=armv7-a
 -marm -mfpu=neon -mfloat-abi=softfp -nostdinc -I"$SRC" -DASP_BIONIC)
"$CC" "${flags[@]}" -c "$HERE/test_nobinder.c" -o "$OUT/test.o"
"$CC" "${flags[@]}" -c "$SRC/bionic_entry.c" -o "$OUT/entry.o"
"$CC" "${flags[@]}" -c "$SRC/start32.S" -o "$OUT/start.o"
LIBGCC=$("$CC" -march=armv7-a -marm -mfloat-abi=softfp -print-libgcc-file-name)
"$LD" -m armelf_linux_eabi -pie --no-undefined --hash-style=both --dynamic-linker=/system/bin/linker -e _start \
 -o "$OUT/test_nobinder" "$OUT/test.o" "$OUT/entry.o" "$OUT/start.o" \
 -rpath-link "$BIONIC_ROOT/system/lib" -L"$BIONIC_ROOT/system/lib" -l:libdl.so -l:libc.so "$LIBGCC"
# A fresh PID namespace: Bionic's mutexes deadlock under qemu with pids above 65535.
bwrap --unshare-pid --unshare-net --die-with-parent --tmpfs / \
 --ro-bind "$BIONIC_ROOT/system" /system --proc /proc --dev /dev --tmpfs /tmp \
 --ro-bind "$(realpath "$QEMU")" /qemu-arm --ro-bind "$OUT/test_nobinder" /test_nobinder \
 --ro-bind "$(realpath "$NOBINDER")" /nobinder.so \
 --clearenv --setenv LD_LIBRARY_PATH /system/lib --setenv LD_PRELOAD /nobinder.so /qemu-arm /test_nobinder
echo "nobinder.so: all checks passed under qemu-arm"
