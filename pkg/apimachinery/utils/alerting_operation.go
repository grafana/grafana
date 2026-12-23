package utils

import "context"

type prometheusRuleConversionKey struct{}

// WithPrometheusRuleConversion identifies an internal converted-rule write. It must not be
// derived from request headers or rule metadata, or persisted beyond the operation.
func WithPrometheusRuleConversion(ctx context.Context) context.Context {
	return context.WithValue(ctx, prometheusRuleConversionKey{}, true)
}

func IsPrometheusRuleConversion(ctx context.Context) bool {
	conversion, _ := ctx.Value(prometheusRuleConversionKey{}).(bool)
	return conversion
}
