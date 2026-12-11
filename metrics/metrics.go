// Package metrics provides optional counter and gauge hooks for agentsessions.
// By default all operations are no-ops; callers can plug in a Sink via SetSink
// to observe cache sizes, decoded bytes, and incremental tailing stats.
package metrics

import (
	"maps"
	"sync"
	"sync/atomic"
)

// Sink receives counter increments and gauge registrations.
type Sink interface {
	Add(name string, delta int64)
	Gauge(name string, read func() int64)
}

var (
	mu     sync.RWMutex
	sink   Sink
	gauges = map[string]func() int64{}
)

// SetSink installs s as the active metrics sink (or clears it when nil).
// Any gauges registered before SetSink are replayed into s.
func SetSink(s Sink) {
	mu.Lock()
	sink = s
	snapshot := maps.Clone(gauges)
	mu.Unlock()
	if s != nil {
		for name, read := range snapshot {
			s.Gauge(name, read)
		}
	}
}

// Add adds delta to the named counter if a sink is installed.
func Add(name string, delta int64) {
	mu.RLock()
	s := sink
	mu.RUnlock()
	if s != nil {
		s.Add(name, delta)
	}
}

// Inc increments the named counter by one if a sink is installed.
func Inc(name string) { Add(name, 1) }

// Gauge registers a callback for the named gauge and forwards it to the active
// sink (and any sink installed later via SetSink).
func Gauge(name string, read func() int64) {
	mu.Lock()
	gauges[name] = read
	s := sink
	mu.Unlock()
	if s != nil {
		s.Gauge(name, read)
	}
}

// MemorySink is a concurrency-safe in-memory Sink useful in tests and
// lightweight callers.
type MemorySink struct {
	counters sync.Map // string -> *atomic.Int64
	gaugesMu sync.Mutex
	gauges   map[string]func() int64
}

// NewMemorySink returns an empty MemorySink.
func NewMemorySink() *MemorySink {
	return &MemorySink{gauges: map[string]func() int64{}}
}

// Add implements Sink.
func (m *MemorySink) Add(name string, delta int64) {
	v, ok := m.counters.Load(name)
	if !ok {
		v, _ = m.counters.LoadOrStore(name, new(atomic.Int64))
	}
	v.(*atomic.Int64).Add(delta)
}

// Gauge implements Sink.
func (m *MemorySink) Gauge(name string, read func() int64) {
	m.gaugesMu.Lock()
	m.gauges[name] = read
	m.gaugesMu.Unlock()
}

// Counter returns the current value of the named counter.
func (m *MemorySink) Counter(name string) int64 {
	if v, ok := m.counters.Load(name); ok {
		return v.(*atomic.Int64).Load()
	}
	return 0
}

// Counters returns a snapshot of all counter values.
func (m *MemorySink) Counters() map[string]int64 {
	out := map[string]int64{}
	m.counters.Range(func(key, value any) bool {
		out[key.(string)] = value.(*atomic.Int64).Load()
		return true
	})
	return out
}
