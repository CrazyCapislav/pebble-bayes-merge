// Package workload — генераторы ключей для экспериментов.
package workload

import (
	"math"
	"math/rand/v2"
)

// Zipf — генератор индексов [0, n) с распределением Ципфа по алгоритму
// Gray et al. (используется в YCSB, ZipfianGenerator). В отличие от rand.Zipf,
// допускает параметр theta < 1 (стандарт YCSB — 0,99).
// Scrambled: индексы перемешиваются хешем, чтобы «горячие» ключи не шли подряд.
// theta = 0 — равномерное распределение.
type Zipf struct {
	n         uint64
	theta     float64
	alpha     float64
	zetan     float64
	eta       float64
	scrambled bool
}

// NewZipf предвычисляет константы (O(n) для дзета-функции).
func NewZipf(n uint64, theta float64, scrambled bool) *Zipf {
	z := &Zipf{n: n, theta: theta, scrambled: scrambled}
	if theta == 0 {
		return z
	}
	z.zetan = zeta(n, theta)
	zeta2 := zeta(2, theta)
	z.alpha = 1 / (1 - theta)
	z.eta = (1 - math.Pow(2/float64(n), 1-theta)) / (1 - zeta2/z.zetan)
	return z
}

func zeta(n uint64, theta float64) float64 {
	var s float64
	for i := uint64(1); i <= n; i++ {
		s += 1 / math.Pow(float64(i), theta)
	}
	return s
}

// Next возвращает следующий индекс. Генератор r не потокобезопасен —
// у каждого потока свой.
func (z *Zipf) Next(r *rand.Rand) uint64 {
	if z.theta == 0 {
		return r.Uint64N(z.n)
	}
	u := r.Float64()
	uz := u * z.zetan
	var rank uint64
	switch {
	case uz < 1:
		rank = 0
	case uz < 1+math.Pow(0.5, z.theta):
		rank = 1
	default:
		rank = uint64(float64(z.n) * math.Pow(z.eta*u-z.eta+1, z.alpha))
		if rank >= z.n {
			rank = z.n - 1
		}
	}
	if z.scrambled {
		return fnv64(rank) % z.n
	}
	return rank
}

// fnv64 — FNV-1a по 8 байтам числа (как в YCSB).
func fnv64(v uint64) uint64 {
	h := uint64(0xcbf29ce484222325)
	for i := 0; i < 8; i++ {
		h ^= v & 0xff
		h *= 0x100000001b3
		v >>= 8
	}
	return h
}
