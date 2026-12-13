// nirbench — стенд для пилотных экспериментов: Merge против «чтение — изменение — запись».
//
// Пример:
//
//	nirbench -dir F:\nirbench\db -mode merge -keys 10000000 -ops 5000000 -read 0.1 -theta 0.99 -threads 8
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/HdrHistogram/hdrhistogram-go"
	"github.com/cockroachdb/pebble/v2"

	"github.com/CrazyCapislav/pebble-bayes-merge/model"
	"github.com/CrazyCapislav/pebble-bayes-merge/store"
	"github.com/CrazyCapislav/pebble-bayes-merge/workload"
)

type config struct {
	Label      string  `json:"label"`
	Dir        string  `json:"dir"`
	Mode       string  `json:"mode"`
	Keys       uint64  `json:"keys"`
	Ops        int     `json:"ops"`
	ReadFrac   float64 `json:"read_frac"`
	Theta      float64 `json:"theta"`
	Threads    int     `json:"threads"`
	CacheMB    int64   `json:"cache_mb"`
	MemTableMB uint64  `json:"memtable_mb"`
	Sync       bool    `json:"sync"`
	Batch      int     `json:"batch"`
	PreAgg     bool    `json:"preagg"`
	FraudRate  float64 `json:"fraud_rate"`
	Seed       uint64  `json:"seed"`
	Load       bool    `json:"load"`
	Compact    bool    `json:"compact_after_load"`
	Init       string  `json:"init_state"`
	Verify     bool    `json:"verify"`
	Base       string  `json:"base,omitempty"`
	Evict      bool    `json:"evict_page_cache"`
	MemLimit   string  `json:"cgroup_memory_max,omitempty"`
}

type latency struct {
	Count  int64   `json:"count"`
	MeanUs float64 `json:"mean_us"`
	P50Us  float64 `json:"p50_us"`
	P99Us  float64 `json:"p99_us"`
	P999Us float64 `json:"p999_us"`
	MaxUs  float64 `json:"max_us"`
}

type result struct {
	Config       config  `json:"config"`
	GoVersion    string  `json:"go_version"`
	Time         string  `json:"time"`
	LoadSec      float64 `json:"load_sec,omitempty"`
	RunSec       float64 `json:"run_sec"`
	OpsPerSec    float64 `json:"ops_per_sec"`
	WritesPerSec float64 `json:"writes_per_sec"`
	Read         latency `json:"read_latency"`
	Write        latency `json:"write_latency"`
	WriteUnit    string  `json:"write_latency_unit"`
	Operands     uint64  `json:"merge_operands_written"`
	AllocsPerOp  float64 `json:"heap_allocs_per_op"`
	BytesPerOp   float64 `json:"heap_bytes_per_op"`
	GCCycles     uint64  `json:"gc_cycles"`
	GCCPUFrac    float64 `json:"gc_cpu_fraction"`
	GCPauseCount uint64  `json:"gc_pause_count"`
	GCPauseMaxUs float64 `json:"gc_pause_max_us_upper_bound"`
	HeapLiveMB   float64 `json:"heap_live_mb_end"`
	WriteAmp     float64 `json:"pebble_write_amp"`
	Compactions  int64   `json:"pebble_compactions"`
	Flushes      int64   `json:"pebble_flushes"`
	L0Tables     int64   `json:"pebble_l0_tables_end"`
	TablesMB     float64 `json:"pebble_tables_mb_end"`
	CacheHitRate float64 `json:"pebble_block_cache_hit_rate"`
	VerifyOK     *bool   `json:"verify_ok,omitempty"`
}

func main() {
	var c config
	var out string
	flag.StringVar(&c.Label, "label", "", "метка эксперимента")
	flag.StringVar(&c.Dir, "dir", "", "каталог базы данных (обязательно)")
	flag.StringVar(&c.Mode, "mode", "merge", "merge | rmw")
	flag.Uint64Var(&c.Keys, "keys", 10_000_000, "число ключей")
	flag.IntVar(&c.Ops, "ops", 5_000_000, "число операций в измеряемой фазе")
	flag.Float64Var(&c.ReadFrac, "read", 0.1, "доля операций чтения (0..1)")
	flag.Float64Var(&c.Theta, "theta", 0.99, "параметр распределения Ципфа (0 — равномерное)")
	flag.IntVar(&c.Threads, "threads", 8, "число рабочих потоков")
	flag.Int64Var(&c.CacheMB, "cache", 1024, "блочный кэш Pebble, МБ")
	flag.Uint64Var(&c.MemTableMB, "memtable", 64, "размер memtable, МБ")
	flag.BoolVar(&c.Sync, "sync", false, "fsync журнала на каждую запись")
	flag.IntVar(&c.Batch, "batch", 1, "операций записи на одну фиксацию (только merge)")
	flag.BoolVar(&c.PreAgg, "preagg", false, "суммировать приращения одного ключа внутри пакета (с -batch > 1)")
	flag.Float64Var(&c.FraudRate, "fraud", 0.05, "вероятность целевого исхода x=1")
	flag.Uint64Var(&c.Seed, "seed", 42, "зерно генератора")
	flag.BoolVar(&c.Load, "load", true, "пересоздать базу и загрузить ключи")
	flag.BoolVar(&c.Compact, "compact", true, "полное уплотнение после загрузки")
	flag.StringVar(&c.Init, "init", "random", "начальное состояние ключей: random (детерминированные ненулевые счётчики) | zero")
	flag.BoolVar(&c.Verify, "verify", true, "проверить сумму счётчиков после прогона")
	flag.StringVar(&c.Base, "base", "", "заранее загруженная база: прогон на её контрольной точке в -dir")
	flag.BoolVar(&c.Evict, "evict", false, "сбросить страничный кэш файлов базы перед прогоном (Linux)")
	flag.StringVar(&c.MemLimit, "memlimit-label", "", "ограничение памяти cgroup (только для записи в результаты)")
	flag.StringVar(&out, "out", "results.jsonl", "файл для результатов (JSON Lines)")
	flag.Parse()
	if c.Dir == "" || (c.Mode != "merge" && c.Mode != "rmw") || c.Batch < 1 {
		flag.Usage()
		os.Exit(2)
	}
	if c.PreAgg && c.Batch < 2 {
		log.Fatal("-preagg требует -batch > 1")
	}
	if c.Mode == "rmw" && c.Batch != 1 {
		log.Fatal("-batch поддерживается только в режиме merge")
	}

	res := result{Config: c, GoVersion: runtime.Version(), Time: time.Now().Format(time.RFC3339)}
	if c.Base != "" {
		// Прогон на копии заранее загруженной базы: контрольная точка Pebble
		// связывает неизменяемые таблицы жёсткими ссылками, MANIFEST копируется.
		c.Load = false
		res.Config.Load = false
		if err := os.RemoveAll(c.Dir); err != nil {
			log.Fatal(err)
		}
		base, err := store.Open(c.Base, store.Options{CacheBytes: 8 << 20})
		if err != nil {
			log.Fatal(err)
		}
		if err := base.DB().Checkpoint(c.Dir, pebble.WithFlushedWAL()); err != nil {
			log.Fatal(err)
		}
		if err := base.Close(); err != nil {
			log.Fatal(err)
		}
	}
	if c.Load {
		if err := os.RemoveAll(c.Dir); err != nil {
			log.Fatal(err)
		}
	}
	if c.Evict {
		dirs := []string{c.Dir}
		if c.Base != "" {
			dirs = append(dirs, c.Base)
		}
		n, err := evictPageCache(dirs...)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("страничный кэш сброшен для %d файлов", n)
	}
	st, err := store.Open(c.Dir, store.Options{CacheBytes: c.CacheMB << 20, MemTableBytes: c.MemTableMB << 20, Sync: c.Sync})
	if err != nil {
		log.Fatal(err)
	}
	if c.Load {
		t0 := time.Now()
		load(st, c)
		res.LoadSec = time.Since(t0).Seconds()
		log.Printf("загрузка %d ключей: %.1f с", c.Keys, res.LoadSec)
	}

	if c.Ops == 0 { // только загрузка
		if err := st.Close(); err != nil {
			log.Fatal(err)
		}
		log.Printf("база загружена в %s", c.Dir)
		return
	}
	zipf := workload.NewZipf(c.Keys, c.Theta, true)
	m0 := readRuntime()
	pm0 := st.DB().Metrics()
	t0 := time.Now()
	reads, writes, written, operands := run(st, c, zipf)
	elapsed := time.Since(t0)
	m1 := readRuntime()
	pm1 := st.DB().Metrics()

	res.RunSec = elapsed.Seconds()
	res.OpsPerSec = float64(c.Ops) / res.RunSec
	res.WritesPerSec = float64(written.N()) / res.RunSec
	res.Operands = operands
	res.Read = summarize(reads)
	res.Write = summarize(writes)
	res.WriteUnit = "op"
	if c.Batch > 1 {
		res.WriteUnit = fmt.Sprintf("batch of %d", c.Batch)
		if c.PreAgg {
			res.WriteUnit += ", preagg"
		}
	}
	res.AllocsPerOp = (m1.allocObjs - m0.allocObjs) / float64(c.Ops)
	res.BytesPerOp = (m1.allocBytes - m0.allocBytes) / float64(c.Ops)
	res.GCCycles = uint64(m1.gcCycles - m0.gcCycles)
	if cpu := m1.cpuTotal - m0.cpuTotal; cpu > 0 {
		res.GCCPUFrac = (m1.cpuGC - m0.cpuGC) / cpu
	}
	res.GCPauseCount, res.GCPauseMaxUs = pauseDelta(m0.pauses, m1.pauses)
	res.HeapLiveMB = m1.heapLive / (1 << 20)
	tot1, tot0 := pm1.Total(), pm0.Total()
	if in := tot1.TableBytesIn - tot0.TableBytesIn; in > 0 {
		res.WriteAmp = float64((tot1.TableBytesFlushed+tot1.TableBytesCompacted)-(tot0.TableBytesFlushed+tot0.TableBytesCompacted)) / float64(in)
	}
	res.Compactions = pm1.Compact.Count - pm0.Compact.Count
	res.Flushes = pm1.Flush.Count - pm0.Flush.Count
	res.L0Tables = pm1.Levels[0].TablesCount
	res.TablesMB = float64(tot1.TablesSize) / (1 << 20)
	if h, ms := pm1.BlockCache.Hits-pm0.BlockCache.Hits, pm1.BlockCache.Misses-pm0.BlockCache.Misses; h+ms > 0 {
		res.CacheHitRate = float64(h) / float64(h+ms)
	}

	if c.Verify {
		ok := verify(st, c, written)
		res.VerifyOK = &ok
	}
	if err := st.Close(); err != nil {
		log.Fatal(err)
	}
	report(res)
	appendJSON(out, res)
}

// load записывает все ключи с нулевым состоянием в порядке возрастания.
func load(st *store.Store, c config) {
	b := st.NewBatch()
	var k [store.KeySize]byte
	for i := uint64(0); i < c.Keys; i++ {
		if err := b.Set(store.EncodeKey(k[:], 1, i, 0), initState(c.Init, i)); err != nil {
			log.Fatal(err)
		}
		if b.Len() == 100_000 {
			if err := b.Commit(); err != nil {
				log.Fatal(err)
			}
		}
	}
	if err := b.Commit(); err != nil {
		log.Fatal(err)
	}
	b.Close()
	if err := st.DB().Flush(); err != nil {
		log.Fatal(err)
	}
	if c.Compact {
		var lo, hi [store.KeySize]byte
		store.EncodeKey(lo[:], 0, 0, 0)
		store.EncodeKey(hi[:], math.MaxUint32, math.MaxUint64, math.MaxUint32)
		if err := st.DB().Compact(context.Background(), lo[:], hi[:], true); err != nil {
			log.Fatal(err)
		}
	}
}

// run выполняет c.Ops операций в c.Threads потоках (замкнутый цикл).
func run(st *store.Store, c config, zipf *workload.Zipf) (reads, writes *hdrhistogram.Histogram, written model.State, operands uint64) {
	type part struct {
		r, w     *hdrhistogram.Histogram
		sum      model.State
		operands uint64
	}
	parts := make([]part, c.Threads)
	var wg sync.WaitGroup
	for t := 0; t < c.Threads; t++ {
		n := c.Ops / c.Threads
		if t < c.Ops%c.Threads {
			n++
		}
		wg.Add(1)
		go func(t, n int) {
			defer wg.Done()
			p := &parts[t]
			p.r = hdrhistogram.New(1, 10_000_000_000, 3)
			p.w = hdrhistogram.New(1, 10_000_000_000, 3)
			rng := rand.New(rand.NewPCG(c.Seed, uint64(t)))
			var k [store.KeySize]byte
			var batch *store.Batch
			var agg *store.AggBatch
			switch {
			case c.Batch > 1 && c.PreAgg:
				agg = st.NewAggBatch()
				defer agg.Close()
			case c.Batch > 1:
				batch = st.NewBatch()
				defer batch.Close()
			}
			var bStart time.Time
			for i := 0; i < n; i++ {
				key := store.EncodeKey(k[:], 1, zipf.Next(rng), 0)
				if rng.Float64() < c.ReadFrac {
					t0 := time.Now()
					if _, err := st.Get(key); err != nil {
						log.Fatal(err)
					}
					p.r.RecordValue(time.Since(t0).Nanoseconds())
					continue
				}
				d := model.Observation(rng.Float64() < c.FraudRate)
				p.sum = p.sum.Add(d)
				switch {
				case c.Mode == "rmw":
					t0 := time.Now()
					if err := st.ObserveRMW(key, d); err != nil {
						log.Fatal(err)
					}
					p.w.RecordValue(time.Since(t0).Nanoseconds())
				case agg != nil:
					if agg.Len() == 0 {
						bStart = time.Now()
					}
					agg.Observe(key, d)
					if agg.Len() >= c.Batch {
						if err := agg.Commit(); err != nil {
							log.Fatal(err)
						}
						p.w.RecordValue(time.Since(bStart).Nanoseconds())
					}
				case batch == nil:
					t0 := time.Now()
					if err := st.Observe(key, d); err != nil {
						log.Fatal(err)
					}
					p.w.RecordValue(time.Since(t0).Nanoseconds())
				default:
					if batch.Len() == 0 {
						bStart = time.Now()
					}
					if err := batch.Observe(key, d); err != nil {
						log.Fatal(err)
					}
					if batch.Len() >= c.Batch {
						if err := batch.Commit(); err != nil {
							log.Fatal(err)
						}
						p.w.RecordValue(time.Since(bStart).Nanoseconds())
					}
				}
			}
			if batch != nil && batch.Len() > 0 {
				if err := batch.Commit(); err != nil {
					log.Fatal(err)
				}
			}
			if agg != nil {
				if agg.Len() > 0 {
					if err := agg.Commit(); err != nil {
						log.Fatal(err)
					}
				}
				p.operands = agg.Operands()
			} else if c.Mode == "merge" {
				p.operands = p.sum.N()
			}
		}(t, n)
	}
	wg.Wait()
	reads = hdrhistogram.New(1, 10_000_000_000, 3)
	writes = hdrhistogram.New(1, 10_000_000_000, 3)
	for _, p := range parts {
		reads.Merge(p.r)
		writes.Merge(p.w)
		written = written.Add(p.sum)
		operands += p.operands
	}
	return reads, writes, written, operands
}

// verify сверяет сумму счётчиков по всем ключам с числом записанных наблюдений.
func verify(st *store.Store, c config, want model.State) bool {
	it, err := st.DB().NewIter(nil)
	if err != nil {
		log.Fatal(err)
	}
	var got model.State
	for i := uint64(0); i < c.Keys; i++ { // ожидаемая сумма = начальные состояния + записанные приращения
		want = want.Add(initState(c.Init, i))
	}
	var n uint64
	for it.First(); it.Valid(); it.Next() {
		v, err := it.ValueAndErr()
		if err != nil {
			log.Fatal(err)
		}
		s, err := model.Decode(v)
		if err != nil {
			log.Fatal(err)
		}
		got = got.Add(s)
		n++
	}
	if err := it.Close(); err != nil {
		log.Fatal(err)
	}
	ok := got == want && n == c.Keys
	log.Printf("проверка: ключей %d (ожидалось %d), сумма %+v (ожидалось %+v) → %v", n, c.Keys, got, want, ok)
	return ok
}

func summarize(h *hdrhistogram.Histogram) latency {
	us := func(ns int64) float64 { return float64(ns) / 1000 }
	return latency{
		Count:  h.TotalCount(),
		MeanUs: h.Mean() / 1000,
		P50Us:  us(h.ValueAtQuantile(50)),
		P99Us:  us(h.ValueAtQuantile(99)),
		P999Us: us(h.ValueAtQuantile(99.9)),
		MaxUs:  us(h.Max()),
	}
}

type rtSnap struct {
	allocObjs, allocBytes, gcCycles float64
	cpuGC, cpuTotal, heapLive       float64
	pauses                          *metrics.Float64Histogram
}

func readRuntime() rtSnap {
	names := []string{
		"/gc/heap/allocs:objects",
		"/gc/heap/allocs:bytes",
		"/gc/cycles/total:gc-cycles",
		"/cpu/classes/gc/total:cpu-seconds",
		"/cpu/classes/total:cpu-seconds",
		"/memory/classes/heap/objects:bytes",
		"/sched/pauses/total/gc:seconds",
	}
	s := make([]metrics.Sample, len(names))
	for i, n := range names {
		s[i].Name = n
	}
	metrics.Read(s)
	val := func(i int) float64 {
		switch s[i].Value.Kind() {
		case metrics.KindUint64:
			return float64(s[i].Value.Uint64())
		case metrics.KindFloat64:
			return s[i].Value.Float64()
		}
		return 0
	}
	snap := rtSnap{allocObjs: val(0), allocBytes: val(1), gcCycles: val(2), cpuGC: val(3), cpuTotal: val(4), heapLive: val(5)}
	if s[6].Value.Kind() == metrics.KindFloat64Histogram {
		h := s[6].Value.Float64Histogram()
		snap.pauses = &metrics.Float64Histogram{Counts: append([]uint64(nil), h.Counts...), Buckets: h.Buckets}
	}
	return snap
}

// pauseDelta — число пауз GC за прогон и верхняя граница самой длинной.
func pauseDelta(a, b *metrics.Float64Histogram) (count uint64, maxUs float64) {
	if a == nil || b == nil {
		return 0, 0
	}
	for i := range b.Counts {
		d := b.Counts[i] - a.Counts[i]
		if d > 0 {
			count += d
			if hi := b.Buckets[i+1]; !math.IsInf(hi, 1) {
				maxUs = hi * 1e6
			}
		}
	}
	return count, maxUs
}

func report(r result) {
	c := r.Config
	fmt.Printf("\n=== %s | mode=%s keys=%d ops=%d read=%.2f theta=%.2f threads=%d batch=%d ===\n",
		c.Label, c.Mode, c.Keys, c.Ops, c.ReadFrac, c.Theta, c.Threads, c.Batch)
	fmt.Printf("время %.2f с, %.0f оп/с (запись %.0f оп/с)\n", r.RunSec, r.OpsPerSec, r.WritesPerSec)
	fmt.Printf("чтение, мкс: p50 %.1f  p99 %.1f  p999 %.1f  max %.1f  (n=%d)\n", r.Read.P50Us, r.Read.P99Us, r.Read.P999Us, r.Read.MaxUs, r.Read.Count)
	fmt.Printf("запись (%s), мкс: p50 %.1f  p99 %.1f  p999 %.1f  max %.1f  (n=%d)\n", r.WriteUnit, r.Write.P50Us, r.Write.P99Us, r.Write.P999Us, r.Write.MaxUs, r.Write.Count)
	fmt.Printf("куча: %.2f аллокаций/оп, %.0f Б/оп; GC: циклов %d, доля CPU %.2f%%, пауз %d (max ≤ %.0f мкс)\n",
		r.AllocsPerOp, r.BytesPerOp, r.GCCycles, r.GCCPUFrac*100, r.GCPauseCount, r.GCPauseMaxUs)
	fmt.Printf("Pebble: усиление записи %.2f, уплотнений %d, сбросов %d, файлов L0 %d, таблицы %.0f МБ, попадания в кэш %.1f%%\n",
		r.WriteAmp, r.Compactions, r.Flushes, r.L0Tables, r.TablesMB, r.CacheHitRate*100)
	if r.VerifyOK != nil {
		fmt.Printf("проверка суммы счётчиков: %v\n", *r.VerifyOK)
	}
}

func appendJSON(path string, r result) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(r); err != nil {
		log.Fatal(err)
	}
}

// initState — начальное состояние ключа i. Ненулевые значения нужны, чтобы
// размер базы на диске был реалистичным (нули сжимаются почти полностью).
// Значение детерминировано, поэтому ожидаемую сумму можно пересчитать при проверке.
func initState(kind string, i uint64) model.State {
	if kind == "zero" {
		return model.State{}
	}
	h := i + 0x9e3779b97f4a7c15 // splitmix64
	h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
	h = (h ^ (h >> 27)) * 0x94d049bb133111eb
	h ^= h >> 31
	return model.State{S: h & 0xff, F: (h >> 8) & 0xfffff}
}
