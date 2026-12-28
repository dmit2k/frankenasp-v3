#!/bin/sh
# Build external-capture for the Echo 4th gen: a static ARM32 program, with Go alone. OUT_DIR is outside the checkout.
set -eu
ROOT=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$ROOT/../.." && pwd)
: "${OUT_DIR:?set OUT_DIR to a directory outside the checkout}"
mkdir -p "$OUT_DIR"
OUT_DIR=$(cd "$OUT_DIR" && pwd)
case "$OUT_DIR/" in "$REPO/"*) echo "OUT_DIR must be outside the checkout" >&2; exit 2 ;; esac
cd "$REPO"
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 "${GO:-go}" build -trimpath -buildvcs=false -ldflags="-s -w" \
	-o "$OUT_DIR/external-capture" ./platforms/laser/external-capture
sha256sum "$OUT_DIR/external-capture"
