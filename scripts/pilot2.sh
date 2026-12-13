#!/usr/bin/env bash
# Пилотный эксперимент 2: объём данных многократно превышает доступную память.
# Память процесса (куча Go, кэш Pebble и страничный кэш ОС) ограничена через cgroup v2
# (systemd-run --user, MemoryMax). Масштаб уменьшен из-за места на диске, соотношение
# «данные : память» сохраняется не ниже 8–10 : 1.
set -euo pipefail
BIN="$HOME/nir/prototype/nirbench"
BASE="$HOME/nirdata/pilot2_base"
RUN="$HOME/nirdata/pilot2_run"
OUT="$HOME/nir/results/pilot2.jsonl"
KEYS=${KEYS:-600000000}
OPS=${OPS:-3000000}
THREADS=${THREADS:-6}
MEM=${MEM:-1G}
REPEAT=${REPEAT:-2}
mkdir -p "$(dirname "$OUT")"

if [ ! -d "$BASE" ]; then
  echo "== загрузка базы: $KEYS ключей"
  "$BIN" -dir "$BASE" -keys "$KEYS" -ops 0 -load -compact -cache 256 -out /dev/null 2>&1 | grep -v "Found 0 WALs"
fi
echo "== размер базы: $(du -sh "$BASE" | cut -f1); свободно: $(df -h "$HOME" | tail -1 | awk '{print $4}')"

run() { # label mode read theta
  for rep in $(seq 1 "$REPEAT"); do
    systemd-run --user --scope --quiet -p MemoryMax="$MEM" -p MemorySwapMax=0 \
      "$BIN" -dir "$RUN" -base "$BASE" -evict -label "$1#$rep" -mode "$2" -read "$3" -theta "$4" \
      -keys "$KEYS" -ops "$OPS" -threads "$THREADS" -cache 128 -memtable 32 -verify=false \
      -memlimit-label "$MEM" -out "$OUT" 2>&1 | grep -v -e "Found 0 WALs" -e "^$"
    rm -rf "$RUN"
  done
}

for theta in 0.99 0; do
  run "ooc_t${theta}_r0.1_merge" merge 0.1 "$theta"
  run "ooc_t${theta}_r0.1_rmw"   rmw   0.1 "$theta"
done
run "ooc_t0.99_r0.5_merge" merge 0.5 0.99
run "ooc_t0.99_r0.5_rmw"   rmw   0.5 0.99
echo "готово: $OUT (база сохранена в $BASE; удалить: rm -rf $BASE)"
