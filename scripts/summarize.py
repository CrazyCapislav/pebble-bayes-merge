"""Сводка результатов nirbench (JSON Lines) в таблицу Markdown: медиана по повторам.

Запуск: python summarize.py results/pilot1.jsonl [results/pilot2.jsonl ...]
"""
import json
import statistics
import sys
from collections import OrderedDict

COLS = [
    ("ops_per_sec", "Опер./с", "{:,.0f}"),
    ("writes_per_sec", "Записей/с", "{:,.0f}"),
    (("write_latency", "p50_us"), "Запись p50, мкс", "{:.1f}"),
    (("write_latency", "p99_us"), "Запись p99, мкс", "{:.1f}"),
    (("read_latency", "p50_us"), "Чтение p50, мкс", "{:.1f}"),
    (("read_latency", "p99_us"), "Чтение p99, мкс", "{:.1f}"),
    ("heap_allocs_per_op", "Аллок./оп", "{:.2f}"),
    ("gc_cpu_fraction", "Доля CPU на GC, %", "{:.2%}"),
    ("pebble_write_amp", "Усиление записи", "{:.2f}"),
    ("pebble_block_cache_hit_rate", "Попадания в кэш, %", "{:.1%}"),
]


def get(r, k):
    if isinstance(k, tuple):
        return r[k[0]][k[1]]
    if k == "writes_per_sec" and "merge_operands_written" not in r and r["config"].get("batch", 1) > 1:
        # старые записи (до исправления): считалось число пакетов, а не операций
        return r[k] * r["config"]["batch"]
    return r[k]


def main(paths):
    sys.stdout.reconfigure(encoding="utf-8")
    groups = OrderedDict()
    for p in paths:
        with open(p, encoding="utf-8") as f:
            for line in f:
                r = json.loads(line)
                label = r["config"]["label"].split("#")[0]
                groups.setdefault(label, []).append(r)
    head = ["Конфигурация", "n"] + [c[1] for c in COLS] + ["Проверка"]
    print("| " + " | ".join(head) + " |")
    print("|" + "---|" * len(head))
    for label, rs in groups.items():
        row = [label, str(len(rs))]
        for key, _, fmt in COLS:
            vals = [get(r, key) for r in rs]
            v = statistics.median(vals)
            s = fmt.format(v).replace(",", " ")
            if len(vals) > 1 and key in ("ops_per_sec", "writes_per_sec"):
                spread = (max(vals) - min(vals)) / v if v else 0
                s += f" (±{spread / 2:.0%})"
            if fmt.endswith("%}"):
                s = s.replace("%", "")
            row.append(s)
        ver = [r.get("verify_ok") for r in rs]
        row.append("—" if all(v is None for v in ver) else ("ok" if all(ver) else "ОШИБКА"))
        print("| " + " | ".join(row) + " |")


if __name__ == "__main__":
    main(sys.argv[1:])
