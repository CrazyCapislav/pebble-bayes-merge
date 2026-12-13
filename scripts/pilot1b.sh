#!/usr/bin/env bash
# Пилотный эксперимент 1b: способы снизить стоимость чтения длинных цепочек операндов (гипотеза Г2).
#  - размер memtable: при сбросе на диск Pebble сворачивает операнды, цепочка в памяти короче;
#  - предварительное суммирование приращений одного ключа внутри пакета (коммутативность).
set -euo pipefail
BIN="$HOME/nir/prototype/nirbench"
DATA="$HOME/nirdata/pilot1b"
OUT="$HOME/nir/results/pilot1b.jsonl"
KEYS=${KEYS:-10000000}
OPS=${OPS:-5000000}
THREADS=${THREADS:-6}
REPEAT=${REPEAT:-3}
mkdir -p "$(dirname "$OUT")"

run() { # label extra-args...
  local label=$1; shift
  for rep in $(seq 1 "$REPEAT"); do
    "$BIN" -dir "$DATA" -label "$label#$rep" -read 0.1 -theta 0.99 \
      -keys "$KEYS" -ops "$OPS" -threads "$THREADS" -cache 1024 -init zero -out "$OUT" "$@" 2>&1 \
      | grep -v -e "Found 0 WALs" -e "^$"
  done
}

for mt in 4 16; do
  run "merge_mt${mt}" -mode merge -memtable "$mt"
  run "rmw_mt${mt}"   -mode rmw   -memtable "$mt"
done
run "merge_b100_preagg"  -mode merge -batch 100  -preagg
run "merge_b1000_preagg" -mode merge -batch 1000 -preagg
run "merge_mt4_b1000_preagg" -mode merge -memtable 4 -batch 1000 -preagg
rm -rf "$DATA"
echo "готово: $OUT"
