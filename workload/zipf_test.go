package workload

import (
	"math"
	"math/rand/v2"
	"testing"
)

// Частота ранга k должна быть пропорциональна 1/(k+1)^theta.
func TestZipfShape(t *testing.T) {
	const n, draws = 1000, 2_000_000
	z := NewZipf(n, 0.99, false)
	r := rand.New(rand.NewPCG(1, 1))
	cnt := make([]int, n)
	for i := 0; i < draws; i++ {
		v := z.Next(r)
		if v >= n {
			t.Fatalf("индекс вне диапазона: %d", v)
		}
		cnt[v]++
	}
	for _, k := range []int{0, 1, 9} {
		want := draws / math.Pow(float64(k+1), 0.99) / z.zetan
		if got := float64(cnt[k]); math.Abs(got-want)/want > 0.05 {
			t.Errorf("ранг %d: %v, ожидалось ≈ %v", k, got, want)
		}
	}
}

func TestUniformAndScrambledRange(t *testing.T) {
	r := rand.New(rand.NewPCG(2, 2))
	for _, z := range []*Zipf{NewZipf(777, 0, false), NewZipf(777, 0.99, true)} {
		for i := 0; i < 100000; i++ {
			if v := z.Next(r); v >= 777 {
				t.Fatalf("индекс вне диапазона: %d", v)
			}
		}
	}
}
