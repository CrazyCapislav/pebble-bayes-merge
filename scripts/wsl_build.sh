#!/usr/bin/env bash
# Копирует прототип в файловую систему WSL, прогоняет тесты и собирает стенд (cgo включён).
set -euo pipefail
export PATH="$HOME/sdk/go/bin:/usr/local/bin:/usr/bin:/bin"
SRC="$(cd "$(dirname "$0")/.." && pwd)"
DST="$HOME/nir/prototype"
mkdir -p "$HOME/nir"
rm -rf "$DST"
cp -r "$SRC" "$DST"
cd "$DST"
rm -f nirbench.exe
echo "CGO_ENABLED=$(go env CGO_ENABLED)"
go test -count=1 ./...
go build -o nirbench ./cmd/nirbench
echo "собрано: $DST/nirbench"
echo "CPU: $(nproc), память:"; free -g | head -2
