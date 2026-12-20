package synthesis

import (
	"context"
	"runtime"
)

// Jobs limits independent comparisons. An oracle/target pair occupies a
// single slot. It does not permit concurrent publication or model calls.
const MaxJobs = 8

type jobsKey struct{}

func DefaultJobs() int {
	return min(4, runtime.GOMAXPROCS(0))
}

func WithJobs(ctx context.Context, n int) context.Context {
	if n < 1 || n > MaxJobs {
		n = DefaultJobs()
	}
	return context.WithValue(ctx, jobsKey{}, n)
}

func Jobs(ctx context.Context) int {
	if n, ok := ctx.Value(jobsKey{}).(int); ok {
		return n
	}
	return DefaultJobs()
}
