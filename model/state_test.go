package model

import (
	"math"
	"math/rand/v2"
	"testing"
)

func randState(r *rand.Rand) State {
	return State{S: r.Uint64N(1 << 40), F: r.Uint64N(1 << 40)}
}

// Свойства моноида: ассоциативность, коммутативность, нейтральный элемент.
func TestMonoidLaws(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 100000; i++ {
		a, b, c := randState(r), randState(r), randState(r)
		if a.Add(b).Add(c) != a.Add(b.Add(c)) {
			t.Fatalf("нарушена ассоциативность: %v %v %v", a, b, c)
		}
		if a.Add(b) != b.Add(a) {
			t.Fatalf("нарушена коммутативность: %v %v", a, b)
		}
		if a.Add(State{}) != a {
			t.Fatalf("нарушен нейтральный элемент: %v", a)
		}
	}
}

// Итог не зависит от порядка и группировки наблюдений.
func TestOrderAndBatchingIndependence(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	obs := make([]State, 10000)
	var want State
	for i := range obs {
		obs[i] = Observation(r.IntN(10) == 0)
		want = want.Add(obs[i])
	}
	for trial := 0; trial < 50; trial++ {
		r.Shuffle(len(obs), func(i, j int) { obs[i], obs[j] = obs[j], obs[i] })
		var got State
		for i := 0; i < len(obs); {
			n := 1 + r.IntN(100) // случайная граница пакета
			var part State
			for j := i; j < i+n && j < len(obs); j++ {
				part = part.Add(obs[j])
			}
			got = got.Add(part)
			i += n
		}
		if got != want {
			t.Fatalf("итог зависит от порядка: %v != %v", got, want)
		}
	}
}

// Иллюстрация, почему счётчики целые: сложение float64 неассоциативно.
func TestFloatIsNotAssociative(t *testing.T) {
	x, y, z := 1e30, -1e30, 1.0
	if (x+y)+z == x+(y+z) {
		t.Fatal("ожидалась неассоциативность float64")
	}
}

func TestEncodeDecode(t *testing.T) {
	var buf [Size]byte
	s := State{S: 123456789, F: math.MaxUint64}
	got, err := Decode(s.Encode(buf[:]))
	if err != nil || got != s {
		t.Fatalf("roundtrip: %v %v", got, err)
	}
	if _, err := Decode(buf[:15]); err != ErrBadSize {
		t.Fatalf("ожидалась ErrBadSize, получено %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(make([]byte, 16))
	f.Add([]byte{1, 2, 3})
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := Decode(b)
		if err != nil {
			return
		}
		var buf [Size]byte
		if string(s.Encode(buf[:])) != string(b) {
			t.Fatal("encode(decode(b)) != b")
		}
	})
}

func TestPosterior(t *testing.T) {
	p := DefaultPrior
	s := State{S: 8, F: 2}
	if m := p.Mean(s); math.Abs(m-9.0/12) > 1e-12 {
		t.Fatalf("mean = %v", m)
	}
	r := rand.New(rand.NewPCG(5, 6))
	var sum float64
	const n = 200000
	for i := 0; i < n; i++ {
		v := p.Sample(s, r)
		if v < 0 || v > 1 {
			t.Fatalf("выборка вне [0,1]: %v", v)
		}
		sum += v
	}
	if got := sum / n; math.Abs(got-p.Mean(s)) > 0.005 {
		t.Fatalf("среднее выборки %v, ожидалось %v", got, p.Mean(s))
	}
}

func BenchmarkEncodeDecode(b *testing.B) {
	var buf [Size]byte
	s := State{S: 1, F: 2}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s2, _ := Decode(s.Encode(buf[:]))
		s = s2.Add(Observation(i&1 == 0))
	}
}
