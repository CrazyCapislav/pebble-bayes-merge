package store

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/CrazyCapislav/pebble-bayes-merge/model"
)

func key(i uint64) []byte {
	var k [KeySize]byte
	return EncodeKey(k[:], 1, i, 0)
}

// Итог через Merge совпадает с эталоном при случайном порядке событий,
// случайных границах пакетов, принудительных flush/compaction и переоткрытии базы.
func TestMergeMatchesReference(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, Options{CacheBytes: 8 << 20, MemTableBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(7, 8))
	const keys = 500
	ref := make(map[uint64]model.State)
	b := s.NewBatch()
	for i := 0; i < 200000; i++ {
		k := r.Uint64N(keys)
		d := model.Observation(r.IntN(20) == 0)
		ref[k] = ref[k].Add(d)
		if r.IntN(2) == 0 {
			if err := s.Observe(key(k), d); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := b.Observe(key(k), d); err != nil {
				t.Fatal(err)
			}
			if b.Len() >= 1+r.IntN(500) {
				if err := b.Commit(); err != nil {
					t.Fatal(err)
				}
			}
		}
		switch {
		case i%37000 == 0:
			if err := s.DB().Flush(); err != nil {
				t.Fatal(err)
			}
		case i%61000 == 0:
			if err := s.DB().Compact(context.Background(), key(0), key(keys), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := b.Commit(); err != nil {
		t.Fatal(err)
	}
	b.Close()
	check := func(stage string) {
		for k, want := range ref {
			got, err := s.Get(key(k))
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("%s: ключ %d: получено %v, ожидалось %v", stage, k, got, want)
			}
		}
	}
	check("до переоткрытия")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir, Options{CacheBytes: 8 << 20}); err != nil {
		t.Fatal(err)
	}
	check("после переоткрытия")
	if err := s.DB().Compact(context.Background(), key(0), key(keys), false); err != nil {
		t.Fatal(err)
	}
	check("после полного уплотнения")
	s.Close()
}

// Предварительное суммирование в пакете даёт тот же итог при меньшем числе операндов.
func TestAggBatch(t *testing.T) {
	s, err := Open(t.TempDir(), Options{CacheBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := rand.New(rand.NewPCG(11, 12))
	ref := make(map[uint64]model.State)
	a := s.NewAggBatch()
	const obs = 100000
	for i := 0; i < obs; i++ {
		k := r.Uint64N(50)
		d := model.Observation(r.IntN(10) == 0)
		ref[k] = ref[k].Add(d)
		a.Observe(key(k), d)
		if a.Len() == 1000 {
			if err := a.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	a.Close()
	for k, want := range ref {
		got, err := s.Get(key(k))
		if err != nil || got != want {
			t.Fatalf("ключ %d: %v (%v), ожидалось %v", k, got, err, want)
		}
	}
	if ops := a.Operands(); ops >= obs/10 {
		t.Fatalf("суммирование не сократило число операндов: %d на %d наблюдений", ops, obs)
	}
}

// Конкурентная запись: ни Merge, ни RMW с блокировками не теряют приращений.
func TestConcurrentWriters(t *testing.T) {
	for _, mode := range []string{"merge", "rmw"} {
		t.Run(mode, func(t *testing.T) {
			s, err := Open(t.TempDir(), Options{CacheBytes: 8 << 20})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			const workers, perWorker, keys = 8, 5000, 16 // мало ключей — много конфликтов
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					r := rand.New(rand.NewPCG(uint64(w), 9))
					for i := 0; i < perWorker; i++ {
						k := key(r.Uint64N(keys))
						var err error
						if mode == "merge" {
							err = s.Observe(k, model.State{S: 1})
						} else {
							err = s.ObserveRMW(k, model.State{S: 1})
						}
						if err != nil {
							t.Error(err)
							return
						}
					}
				}(w)
			}
			wg.Wait()
			var total uint64
			for k := uint64(0); k < keys; k++ {
				st, err := s.Get(key(k))
				if err != nil {
					t.Fatal(err)
				}
				total += st.S
			}
			if total != workers*perWorker {
				t.Fatalf("потеряны обновления: %d из %d", total, workers*perWorker)
			}
		})
	}
}

// Горячий путь функции слияния не выделяет память в куче.
func TestMergerZeroAlloc(t *testing.T) {
	var a, b [model.Size]byte
	op1 := model.State{S: 1}.Encode(a[:])
	op2 := model.State{F: 1}.Encode(b[:])
	allocs := testing.AllocsPerRun(10000, func() {
		m, err := newMerger(nil, op1)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 8; i++ {
			m.MergeOlder(op2)
			m.MergeNewer(op1)
		}
		_, closer, _ := m.Finish(true)
		closer.Close()
	})
	if allocs != 0 {
		t.Fatalf("функция слияния выделяет память: %.2f аллокаций на свёртку", allocs)
	}
}

func BenchmarkMerger(b *testing.B) {
	var x [model.Size]byte
	op := model.State{S: 1}.Encode(x[:])
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m, _ := newMerger(nil, op)
		for j := 0; j < 8; j++ {
			m.MergeOlder(op)
		}
		_, c, _ := m.Finish(true)
		c.Close()
	}
}
