#!/usr/bin/env bash
# Проверка: применяется ли ограничение памяти (cgroup v2) к процессу, запущенному через systemd-run --user.
B=/sys/fs/cgroup/user.slice/user-$(id -u).slice/user@$(id -u).service
echo "service subtree_control: $(cat "$B/cgroup.subtree_control")"
echo "app.slice subtree_control: $(cat "$B/app.slice/cgroup.subtree_control" 2>&1)"
systemd-run --user --scope --unit nirtest -p MemoryMax=200M -p MemorySwapMax=0 sleep 3 &
sleep 1.5
echo "nirtest.scope memory.max: $(cat "$B/app.slice/nirtest.scope/memory.max" 2>&1)"
wait
# Практическая проверка: процесс, читающий файл больше лимита, не должен держать его в page cache сверх лимита
systemd-run --user --scope --unit nirtest2 -p MemoryMax=100M -p MemorySwapMax=0 \
  bash -c 'head -c 400M /dev/zero > /tmp/nir_cg_test; cat /tmp/nir_cg_test > /dev/null; grep -E "^(file|anon) " /sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup)/memory.stat; cat /sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup)/memory.peak'
rm -f /tmp/nir_cg_test
