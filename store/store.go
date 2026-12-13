// Package store — компонент хранения байесовского состояния на Pebble.
//
// Два способа обновления:
//   - Observe — через операцию слияния db.Merge (запись без чтения, сложение при уплотнении);
//   - ObserveRMW — базовая схема «чтение — изменение — запись» (Get + Set) с блокировками
//     по ключу, чтобы конкурентные обновления не терялись.
package store

import (
	"encoding/binary"
	"errors"
	"hash/maphash"
	"sync"

	"github.com/cockroachdb/pebble/v2"

	"github.com/CrazyCapislav/pebble-bayes-merge/model"
)

// KeySize — размер ключа: tenant u32 | entity u64 | arm u32 (big-endian, чтобы
// ключи одной сущности шли подряд и поддерживались диапазонные сканы).
const KeySize = 16

// EncodeKey записывает ключ в dst[:16] и возвращает dst[:16].
func EncodeKey(dst []byte, tenant uint32, entity uint64, arm uint32) []byte {
	_ = dst[KeySize-1]
	binary.BigEndian.PutUint32(dst[0:4], tenant)
	binary.BigEndian.PutUint64(dst[4:12], entity)
	binary.BigEndian.PutUint32(dst[12:16], arm)
	return dst[:KeySize]
}

// Options — параметры хранилища.
type Options struct {
	CacheBytes    int64 // размер блочного кэша Pebble
	MemTableBytes uint64
	Sync          bool // fsync журнала на каждую запись
}

// Store — хранилище состояний.
type Store struct {
	db      *pebble.DB
	cache   interface{ Unref() }
	wo      *pebble.WriteOptions
	seed    maphash.Seed
	stripes [1024]sync.Mutex // блокировки для схемы RMW
}

// Open открывает (или создаёт) хранилище в каталоге dir.
func Open(dir string, o Options) (*Store, error) {
	if o.CacheBytes == 0 {
		o.CacheBytes = 256 << 20
	}
	cache := pebble.NewCache(o.CacheBytes)
	opts := &pebble.Options{
		Cache:              cache,
		Merger:             Merger,
		FormatMajorVersion: pebble.FormatNewest,
	}
	if o.MemTableBytes > 0 {
		opts.MemTableSize = o.MemTableBytes
	}
	db, err := pebble.Open(dir, opts)
	if err != nil {
		cache.Unref()
		return nil, err
	}
	wo := pebble.NoSync
	if o.Sync {
		wo = pebble.Sync
	}
	return &Store{db: db, cache: cache, wo: wo, seed: maphash.MakeSeed()}, nil
}

// DB даёт доступ к Pebble (метрики, flush, compaction).
func (s *Store) DB() *pebble.DB { return s.db }

// Close закрывает хранилище.
func (s *Store) Close() error {
	err := s.db.Close()
	s.cache.Unref()
	return err
}

// Observe учитывает приращение через операцию слияния: без чтения.
func (s *Store) Observe(key []byte, delta model.State) error {
	var buf [model.Size]byte
	return s.db.Merge(key, delta.Encode(buf[:]), s.wo)
}

// ObserveRMW учитывает приращение по схеме «чтение — изменение — запись».
func (s *Store) ObserveRMW(key []byte, delta model.State) error {
	mu := &s.stripes[maphash.Bytes(s.seed, key)%uint64(len(s.stripes))]
	mu.Lock()
	defer mu.Unlock()
	cur, err := s.Get(key)
	if err != nil {
		return err
	}
	var buf [model.Size]byte
	return s.db.Set(key, cur.Add(delta).Encode(buf[:]), s.wo)
}

// Get возвращает текущее состояние ключа; отсутствующий ключ — нулевое состояние.
func (s *Store) Get(key []byte) (model.State, error) {
	v, closer, err := s.db.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return model.State{}, nil
	}
	if err != nil {
		return model.State{}, err
	}
	st, err := model.Decode(v)
	closer.Close()
	return st, err
}

// Batch — пакет приращений для группового сохранения (одна запись в журнал).
type Batch struct {
	s *Store
	b *pebble.Batch
}

// NewBatch создаёт пакет.
func (s *Store) NewBatch() *Batch { return &Batch{s: s, b: s.db.NewBatch()} }

// Observe добавляет приращение в пакет.
func (b *Batch) Observe(key []byte, delta model.State) error {
	var buf [model.Size]byte
	return b.b.Merge(key, delta.Encode(buf[:]), nil)
}

// Set записывает состояние целиком (используется при начальной загрузке).
func (b *Batch) Set(key []byte, st model.State) error {
	var buf [model.Size]byte
	return b.b.Set(key, st.Encode(buf[:]), nil)
}

// Len — число операций в пакете.
func (b *Batch) Len() int { return int(b.b.Count()) }

// Commit сохраняет пакет и подготавливает его к повторному использованию.
func (b *Batch) Commit() error {
	if err := b.b.Commit(b.s.wo); err != nil {
		return err
	}
	b.b.Reset()
	return nil
}

// Close освобождает пакет.
func (b *Batch) Close() error { return b.b.Close() }

// AggBatch — пакет с предварительным суммированием: приращения одного ключа
// складываются в памяти до записи (это допустимо, так как операция слияния
// коммутативна и ассоциативна), и в хранилище уходит один операнд на ключ.
// Это укорачивает цепочки операндов у часто обновляемых ключей.
type AggBatch struct {
	s        *Store
	b        *pebble.Batch
	m        map[[KeySize]byte]model.State
	n        int
	operands uint64
}

// NewAggBatch создаёт пакет с предварительным суммированием.
func (s *Store) NewAggBatch() *AggBatch {
	return &AggBatch{s: s, b: s.db.NewBatch(), m: make(map[[KeySize]byte]model.State)}
}

// Observe добавляет приращение. Ключ должен иметь длину KeySize.
func (a *AggBatch) Observe(key []byte, delta model.State) {
	k := [KeySize]byte(key)
	a.m[k] = a.m[k].Add(delta)
	a.n++
}

// Len — число добавленных наблюдений.
func (a *AggBatch) Len() int { return a.n }

// Operands — сколько операндов слияния записано в хранилище за всё время.
func (a *AggBatch) Operands() uint64 { return a.operands }

// Commit записывает по одному операнду на ключ и очищает пакет.
func (a *AggBatch) Commit() error {
	var kb [KeySize]byte
	var vb [model.Size]byte
	for k, v := range a.m {
		kb = k
		if err := a.b.Merge(kb[:], v.Encode(vb[:]), nil); err != nil {
			return err
		}
	}
	a.operands += uint64(len(a.m))
	if err := a.b.Commit(a.s.wo); err != nil {
		return err
	}
	a.b.Reset()
	clear(a.m)
	a.n = 0
	return nil
}

// Close освобождает пакет.
func (a *AggBatch) Close() error { return a.b.Close() }
