package tools

import "context"

type outputKey struct{}

func WithOutput(ctx context.Context, emit func(string, string)) context.Context {
	return context.WithValue(ctx, outputKey{}, emit)
}

func OutputSink(ctx context.Context) func(string, string) {
	sink, _ := ctx.Value(outputKey{}).(func(string, string))
	return sink
}
