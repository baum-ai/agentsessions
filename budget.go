package agentsessions

import (
	"context"
	"runtime"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/baum-ai/agentsessions/collector"
	"github.com/baum-ai/agentsessions/session"
)

// DefaultDecodeBudgetBytes bounds the transcript bytes decoded at once across
// the process. A decode holds the whole transcript and its decoded lines, so
// this is a few times its resident cost. Sessions wait for budget; one larger
// than the whole budget runs alone. It sits beside DefaultMapCacheBytes, which
// bounds what is kept after decoding.
const DefaultDecodeBudgetBytes = 256 << 20

// BackgroundParallel is how many sessions a background pass decodes at once.
// A pass is not latency-sensitive, so it trades speed for memory.
const BackgroundParallel = 2

// maxParallel bounds how many sessions are mapped at once.
func maxParallel() int {
	return min(runtime.GOMAXPROCS(0), 8)
}

// ParallelFor returns how many concurrent decodes a load under ctx allows.
func ParallelFor(ctx context.Context) int {
	return parallelFor(ctx)
}

// AcquireDecodeBudget reserves n bytes from the process-wide decode budget,
// waiting until available or ctx is cancelled. Callers must invoke release.
func AcquireDecodeBudget(ctx context.Context, n int64) (release func(), err error) {
	return decodeBudget.acquire(ctx, n)
}

// GraphBytes estimates the in-memory footprint of g in bytes.
func GraphBytes(g *session.Graph) int64 {
	return graphBytes(g)
}

type mapped struct {
	graph *session.Graph
	notes []string
	err   error
}

// mapAll maps each found session, several at once. The outcome of each is at
// its index; only a cancelled context is an error.
func mapAll(ctx context.Context, found []collector.Session) ([]mapped, error) {
	out := make([]mapped, len(found))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(parallelFor(ctx))
	for i, s := range found {
		group.Go(func() error {
			if err := groupCtx.Err(); err != nil {
				return err
			}
			graph, notes, err := mapCtx(groupCtx, s)
			if ctxErr := groupCtx.Err(); ctxErr != nil {
				return ctxErr
			}
			out[i].graph, out[i].notes, out[i].err = graph, notes, err
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return out, ctx.Err()
}

type backgroundKey struct{}

// WithBackground marks ctx as a background pass: loads under it decode at
// most BackgroundParallel sessions at once. A context value is used because
// the pass reaches Discovery.Load through several packages that already pass
// the context down, so no signature changes.
func WithBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

// parallelFor is how many sessions a load under ctx decodes at once.
func parallelFor(ctx context.Context) int {
	if background, _ := ctx.Value(backgroundKey{}).(bool); background {
		return min(BackgroundParallel, maxParallel())
	}
	return maxParallel()
}

// decodeObserver, when set, is called as a decode starts and its result as it
// ends; tests count concurrent decodes with it.
var decodeObserver func(cost int64) (done func())

// decodeBudget is the process-wide budget; tests replace it.
var decodeBudget = newDecodeBudget(DefaultDecodeBudgetBytes)

type budget struct {
	size int64
	sem  *semaphore.Weighted
}

func newDecodeBudget(size int64) *budget {
	return &budget{size: size, sem: semaphore.NewWeighted(size)}
}

// acquire waits for n bytes of budget, clamped to the whole budget so a
// larger session runs alone instead of waiting forever. It returns the
// release, or ctx's error.
func (b *budget) acquire(ctx context.Context, n int64) (release func(), err error) {
	n = max(0, min(n, b.size))
	if n == 0 {
		return func() {}, ctx.Err()
	}
	if err := b.sem.Acquire(ctx, n); err != nil {
		return nil, err
	}
	return func() { b.sem.Release(n) }, nil
}
