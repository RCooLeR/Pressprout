// Package blockrender carries the host's optional renderer timing callback.
package blockrender

import "context"

type Timing interface {
	Start(module, block string, version int) bool
	Finish(failed bool)
}

type timingKey struct{}

func WithTiming(ctx context.Context, newTiming func() Timing) context.Context {
	return context.WithValue(ctx, timingKey{}, newTiming)
}

func FromContext(ctx context.Context) Timing {
	if newTiming, ok := ctx.Value(timingKey{}).(func() Timing); ok {
		return newTiming()
	}
	return nil
}
