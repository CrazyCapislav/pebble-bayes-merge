#!/usr/bin/env bash
# Ждёт окончания серии 1, затем пересобирает стенд и запускает серии 1b и 2.
set -euo pipefail
SRC="$(cd "$(dirname "$0")/.." && pwd)"
while pgrep -f "scripts/pilot1.sh" > /dev/null; do sleep 20; done
echo "== серия 1 завершена: $(date)"
cp "$HOME/nir/results/pilot1.jsonl" "$HOME/nir/results/pilot1.done.jsonl"
bash "$SRC/scripts/wsl_build.sh"
echo "== серия 1b: $(date)"
bash "$HOME/nir/prototype/scripts/pilot1b.sh"
echo "== серия 2: $(date)"
bash "$HOME/nir/prototype/scripts/pilot2.sh"
echo "== всё готово: $(date)"
