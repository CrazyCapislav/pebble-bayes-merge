// Package model реализует состояние модели Beta–Bernoulli и его бинарный формат.
//
// Состояние ключа — пара целочисленных счётчиков (S, F): число успехов и неудач.
// Пары с покомпонентным сложением образуют коммутативный моноид (ℕ², +) с нулём (0, 0),
// поэтому приращения можно складывать в любом порядке и любыми порциями.
// Счётчики целые: сложение float64 неассоциативно из-за округления.
package model

import (
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
)

// Size — размер закодированного состояния и операнда слияния в байтах.
const Size = 16

// ErrBadSize возвращается при попытке декодировать значение неверной длины.
var ErrBadSize = errors.New("model: значение должно иметь длину 16 байт")

// State — достаточная статистика модели Beta–Bernoulli.
type State struct {
	S uint64 // число успехов (целевых событий)
	F uint64 // число неудач
}

// Observation возвращает приращение для одного наблюдения x ∈ {0, 1}.
func Observation(x bool) State {
	if x {
		return State{S: 1}
	}
	return State{F: 1}
}

// Add — операция моноида: покомпонентное сложение.
func (a State) Add(b State) State { return State{S: a.S + b.S, F: a.F + b.F} }

// N — общее число наблюдений.
func (a State) N() uint64 { return a.S + a.F }

// Encode записывает состояние в dst[:16] (little-endian) и возвращает dst[:16].
func (a State) Encode(dst []byte) []byte {
	_ = dst[Size-1]
	binary.LittleEndian.PutUint64(dst[0:8], a.S)
	binary.LittleEndian.PutUint64(dst[8:16], a.F)
	return dst[:Size]
}

// Decode разбирает 16-байтовое значение.
func Decode(b []byte) (State, error) {
	if len(b) != Size {
		return State{}, ErrBadSize
	}
	return State{
		S: binary.LittleEndian.Uint64(b[0:8]),
		F: binary.LittleEndian.Uint64(b[8:16]),
	}, nil
}

// Prior — параметры априорного бета-распределения. Применяется при чтении,
// поэтому его можно менять без перезаписи хранимых данных.
type Prior struct{ Alpha, Beta float64 }

// DefaultPrior — равномерное априорное распределение Beta(1, 1).
var DefaultPrior = Prior{Alpha: 1, Beta: 1}

// Posterior — параметры апостериорного распределения Beta(α₀ + S, β₀ + F).
func (p Prior) Posterior(s State) (alpha, beta float64) {
	return p.Alpha + float64(s.S), p.Beta + float64(s.F)
}

// Mean — апостериорное среднее E[θ] = (α₀ + S) / (α₀ + β₀ + S + F).
func (p Prior) Mean(s State) float64 {
	a, b := p.Posterior(s)
	return a / (a + b)
}

// Variance — апостериорная дисперсия αβ / ((α+β)²(α+β+1)).
func (p Prior) Variance(s State) float64 {
	a, b := p.Posterior(s)
	n := a + b
	return a * b / (n * n * (n + 1))
}

// Sample — случайная выборка θ из апостериорного распределения (Thompson sampling).
func (p Prior) Sample(s State, r *rand.Rand) float64 {
	a, b := p.Posterior(s)
	x := gamma(a, r)
	y := gamma(b, r)
	return x / (x + y)
}

// gamma — выборка из Gamma(shape, 1) методом Marsaglia–Tsang.
func gamma(shape float64, r *rand.Rand) float64 {
	if shape < 1 {
		// Gamma(a) = Gamma(a+1) · U^(1/a)
		return gamma(shape+1, r) * math.Pow(r.Float64(), 1/shape)
	}
	d := shape - 1.0/3
	c := 1 / math.Sqrt(9*d)
	for {
		x := r.NormFloat64()
		v := 1 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		u := r.Float64()
		if u < 1-0.0331*x*x*x*x || math.Log(u) < 0.5*x*x+d*(1-v+math.Log(v)) {
			return d * v
		}
	}
}
