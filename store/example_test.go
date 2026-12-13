package store_test

import (
	"fmt"
	"log"
	"os"

	"github.com/CrazyCapislav/pebble-bayes-merge/model"
	"github.com/CrazyCapislav/pebble-bayes-merge/store"
)

// Учёт наблюдений через операцию слияния и получение апостериорной оценки.
func Example() {
	dir, _ := os.MkdirTemp("", "bayes")
	defer os.RemoveAll(dir)

	s, err := store.Open(dir, store.Options{CacheBytes: 64 << 20})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	var k [store.KeySize]byte
	key := store.EncodeKey(k[:], 1, 42, 0) // арендатор 1, сущность 42, вариант 0

	// Каждое событие — запись приращения без чтения (db.Merge).
	for i := 0; i < 100; i++ {
		if err := s.Observe(key, model.Observation(i%20 == 0)); err != nil {
			log.Fatal(err)
		}
	}

	// Пакет с предварительным суммированием: один операнд на ключ.
	b := s.NewAggBatch()
	for i := 0; i < 100; i++ {
		b.Observe(key, model.Observation(false))
	}
	if err := b.Commit(); err != nil {
		log.Fatal(err)
	}
	b.Close()

	st, err := s.Get(key)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("успехов %d, неудач %d, E[θ] = %.4f\n", st.S, st.F, model.DefaultPrior.Mean(st))
	// Output: успехов 5, неудач 195, E[θ] = 0.0297
}
