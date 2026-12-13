#!/usr/bin/env bash
# Пилотный эксперимент 1: данные помещаются в оперативную память.
# Сравнение Merge (по одной операции и пакетами) со схемой «чтение — изменение — запись».
set -euo pipefail
BIN="$HOME/nir/prototype/nirbench"
DATA="$HOME/nirdata/pilot1"
OUT="$HOME/nir/results/pilot1.jsonl"
KEYS=${KEYS:-10000000}
OPS=${OPS:-5000000}
THREADS=${THREADS:-6}
REPEAT=${REPEAT:-3}
mkdir -p "$(dirname "$OUT")"

run() { # label mode read theta batch
  for rep in $(seq 1 "$REPEAT"); do
    "$BIN" -dir "$DATA" -label "$1#$rep" -mode "$2" -read "$3" -theta "$4" -batch "$5" \
      -keys "$KEYS" -ops "$OPS" -threads "$THREADS" -cache 1024 -out "$OUT" 2>&1 \
      | grep -v -e "Found 0 WALs" -e "^$"
  done
}

for read in 0.1 0.5; do
  run "zipf99_r${read}_merge"   merge "$read" 0.99 1
  run "zipf99_r${read}_merge_b100" merge "$read" 0.99 100
  run "zipf99_r${read}_rmw"     rmw   "$read" 0.99 1
done
run "uniform_r0.1_merge" merge 0.1 0 1
run "uniform_r0.1_rmw"   rmw   0.1 0 1
rm -rf "$DATA"
echo "готово: $OUT"
