package store

import (
	"io"
	"sync"

	"github.com/cockroachdb/pebble/v2"

	"github.com/CrazyCapislav/pebble-bayes-merge/model"
)

// MergerName записывается Pebble на диск: открыть базу с другой функцией слияния нельзя.
// При изменении формата значения имя нужно менять (и мигрировать данные).
const MergerName = "nirbayes.betabernoulli.v1"

// counterMerger сворачивает операнды слияния — 16-байтовые пары счётчиков.
// Операция коммутативна, поэтому MergeNewer и MergeOlder совпадают.
// Объекты берутся из пула и возвращаются в него через Close(), который
// Pebble вызывает, когда результат Finish больше не нужен: горячий путь
// слияния не выделяет память в куче.
type counterMerger struct {
	acc model.State
	buf [model.Size]byte
}

var mergerPool = sync.Pool{New: func() any { return new(counterMerger) }}

func (m *counterMerger) add(value []byte) error {
	s, err := model.Decode(value)
	if err != nil {
		return err
	}
	m.acc = m.acc.Add(s)
	return nil
}

// MergeNewer добавляет более новый операнд.
func (m *counterMerger) MergeNewer(value []byte) error { return m.add(value) }

// MergeOlder добавляет более старый операнд.
func (m *counterMerger) MergeOlder(value []byte) error { return m.add(value) }

// Finish возвращает срез внутреннего буфера; он действителен до вызова Close.
func (m *counterMerger) Finish(includesBase bool) ([]byte, io.Closer, error) {
	return m.acc.Encode(m.buf[:]), m, nil
}

// Close возвращает объект в пул.
func (m *counterMerger) Close() error {
	m.acc = model.State{}
	mergerPool.Put(m)
	return nil
}

func newMerger(key, value []byte) (pebble.ValueMerger, error) {
	m := mergerPool.Get().(*counterMerger)
	m.acc = model.State{}
	if err := m.add(value); err != nil {
		mergerPool.Put(m)
		return nil, err
	}
	return m, nil
}

// Merger — функция слияния для pebble.Options.Merger.
var Merger = &pebble.Merger{Name: MergerName, Merge: newMerger}
