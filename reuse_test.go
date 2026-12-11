package agentsessions

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/baum-ai/agentsessions/metrics"
	"github.com/baum-ai/agentsessions/vendors"
)

func useTestMetrics(t *testing.T) *metrics.MemorySink {
	t.Helper()
	sink := metrics.NewMemorySink()
	metrics.SetSink(sink)
	t.Cleanup(func() { metrics.SetSink(nil) })
	return sink
}

// readWork counts transcripts decoded.
func readWork(sink *metrics.MemorySink) int64 {
	var n int64
	for name, count := range sink.Counters() {
		if strings.HasPrefix(name, "sessions.map.decodes.") {
			n += count
		}
	}
	return n
}

// withoutCaches turns the mapping cache off for the test, so that every
// transcript mapped is decoded.
func withoutCaches(t *testing.T) {
	t.Helper()
	SetMapCacheLimit(0)
	t.Cleanup(func() {
		SetMapCacheLimit(DefaultMapCacheBytes)
	})
}

// settle dates every session file of the fixture an hour back, past
// racyWindow, as a store nothing has written to lately is.
func settle(t *testing.T, fx fixture) {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	for _, dir := range []string{fx.claudeDir, fx.codexDir} {
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			return os.Chtimes(path, at, at)
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// withoutGraph is s as LoadReusing returns it unmapped.
func withoutGraph(s Session) Session {
	s.Graph, s.Unmapped, s.Transcript = nil, true, HasTranscript(s.Graph)
	return s
}

func discover(t *testing.T, fx fixture) *Discovery {
	t.Helper()
	d, err := Discover(context.Background(), fx.repo, fx.options())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A session whose Key the caller accepts is not decoded, and comes back as
// Load returns it, less its graph.
func TestLoadReusingSkipsAcceptedSessions(t *testing.T) {
	withoutCaches(t)
	sink := useTestMetrics(t)
	fx := newFixture(t)
	settle(t, fx)
	ctx := context.Background()
	full, report, err := discover(t, fx).Load(ctx)
	if err != nil || len(report.Failures) != 0 {
		t.Fatalf("Load: %v %+v", err, report.Failures)
	}
	transcripts := map[string]bool{}
	for _, s := range full {
		if s.Key == "" {
			t.Errorf("%s %s has no key", s.Source, s.ID)
		}
		transcripts[s.Key] = HasTranscript(s.Graph)
	}

	before := readWork(sink)
	reused, report, err := discover(t, fx).LoadReusing(ctx, func(key string) (bool, bool) {
		transcript, ok := transcripts[key]
		return transcript, ok
	})
	if err != nil || len(report.Failures) != 0 {
		t.Fatalf("LoadReusing: %v %+v", err, report.Failures)
	}
	if n := readWork(sink) - before; n != 0 {
		t.Errorf("%d transcripts decoded, want 0", n)
	}
	if len(reused) != len(full) {
		t.Fatalf("sessions = %d, want %d", len(reused), len(full))
	}
	for i := range full {
		want := withoutGraph(full[i])
		// An unmapped session keeps its discovery warnings, not the
		// mapper's notes.
		got := reused[i]
		got.Notes, want.Notes = nil, nil
		if !sameSession(got, want) {
			t.Errorf("session %d = %+v, want %+v", i, got, want)
		}
	}

	// Refused, each is mapped again.
	before = readWork(sink)
	again, _, err := discover(t, fx).LoadReusing(ctx, func(string) (bool, bool) { return false, false })
	if err != nil {
		t.Fatal(err)
	}
	for i := range again {
		if again[i].Unmapped || again[i].Graph == nil || again[i].Key != full[i].Key {
			t.Errorf("session %d = %+v, want it mapped as before", i, again[i])
		}
	}
	if n := readWork(sink) - before; n != int64(len(full)) {
		t.Errorf("%d transcripts decoded, want %d", n, len(full))
	}
}

func sameSession(a, b Session) bool {
	return a.Source == b.Source && a.Vendor == b.Vendor && a.ID == b.ID && a.Path == b.Path &&
		a.RepoRoot == b.RepoRoot && a.WorktreeRoot == b.WorktreeRoot && a.ModifiedAt.Equal(b.ModifiedAt) &&
		a.Graph == b.Graph && slices.Equal(a.Notes, b.Notes) && a.Key == b.Key &&
		a.Unmapped == b.Unmapped && a.Transcript == b.Transcript
}

// A session file written within racyWindow could be rewritten at the same
// size and time unnoticed, so its session has no Key until it is older.
func TestRecentlyWrittenSessionsHaveNoKey(t *testing.T) {
	fx := newFixture(t)
	opts := fx.options()
	opts.Sources = []vendors.Slug{vendors.ClaudeCode, vendors.Codex}
	load := func() []Session {
		t.Helper()
		found, _, err := Load(context.Background(), fx.repo, opts)
		if err != nil || len(found) == 0 {
			t.Fatalf("Load: %v, %d sessions", err, len(found))
		}
		return found
	}
	for _, s := range load() {
		if s.Key != "" {
			t.Errorf("%s %s, written just now, has key %q", s.Source, s.ID, s.Key)
		}
	}
	settle(t, fx)
	for _, s := range load() {
		if s.Key == "" {
			t.Errorf("%s %s, written an hour ago, has no key", s.Source, s.ID)
		}
	}
	// A modification time in the future is no older.
	at := time.Now().Add(time.Hour)
	if err := filepath.WalkDir(fx.codexDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return os.Chtimes(path, at, at)
	}); err != nil {
		t.Fatal(err)
	}
	for _, s := range load() {
		if s.Source == vendors.Codex && s.Key != "" {
			t.Errorf("%s %s, dated in the future, has key %q", s.Source, s.ID, s.Key)
		}
	}
}
