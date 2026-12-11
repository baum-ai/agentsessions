package metrics

import "testing"

func TestMemorySinkCountersAndGaugeReplay(t *testing.T) {
	t.Cleanup(func() { SetSink(nil) })

	// Register a gauge before installing a sink to verify replay on SetSink.
	SetSink(nil)
	var current int64 = 42
	Gauge("test.before_sink", func() int64 { return current })
	Inc("test.dropped")

	sink := NewMemorySink()
	SetSink(sink)

	Inc("test.count")
	Add("test.count", 4)
	if got := sink.Counter("test.count"); got != 5 {
		t.Fatalf("Counter(test.count) = %d, want 5", got)
	}
	if got := sink.Counter("test.dropped"); got != 0 {
		t.Fatalf("Counter(test.dropped) = %d, want 0", got)
	}

	sink.gaugesMu.Lock()
	read, ok := sink.gauges["test.before_sink"]
	sink.gaugesMu.Unlock()
	if !ok {
		t.Fatal("replayed gauge missing")
	}
	if got := read(); got != 42 {
		t.Fatalf("replayed gauge = %d, want 42", got)
	}
}
