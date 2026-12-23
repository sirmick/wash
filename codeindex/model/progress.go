package model

import "context"

type progressObserver struct{}

// WithProgress installs an optional observer; progress never changes facts or
// operation results. Adapters may coalesce it independently of publication.
func WithProgress(ctx context.Context, observe func(Progress)) context.Context {
	return context.WithValue(ctx, progressObserver{}, observe)
}

func ReportProgress(ctx context.Context, p Progress) {
	if observe, ok := ctx.Value(progressObserver{}).(func(Progress)); ok {
		observe(p)
	}
}
