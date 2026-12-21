package download

import "context"

// TotalEstimator may be implemented by a Progress. It is told, for the file
// being downloaded, whether the totals passed to Update are estimates (a
// stream sized from its length or its first segments) or the real size.
// Start resets it to "real".
type TotalEstimator interface {
	TotalEstimated(bool)
}

type estimateKey struct{}

// withEstimates lets the fetchers below tell p whether their totals are estimates.
func withEstimates(ctx context.Context, p Progress) context.Context {
	if te, ok := p.(TotalEstimator); ok {
		return context.WithValue(ctx, estimateKey{}, te)
	}
	return ctx
}

func noteEstimate(ctx context.Context, estimated bool) {
	if te, ok := ctx.Value(estimateKey{}).(TotalEstimator); ok {
		te.TotalEstimated(estimated)
	}
}
