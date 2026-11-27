package features

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"reflect"

	"github.com/open-feature/go-sdk/openfeature"
)

// WithTransactionContextMiddleware is an HTTP middleware that reads OTel baggage
// from the incoming request and sets it as the OpenFeature transaction context.
// Register it in each MT service's HTTP middleware chain.
func WithTransactionContextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := WithTransactionContextFromBaggage(r.Context())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireFlagMiddleware returns an HTTP middleware that evaluates flag on each
// request and answers 404 unless allow returns true for its value. The flag
// evaluates to defaultValue when it is undefined, has another type, or the
// provider fails. The evaluation context includes the request's OTel baggage,
// as set by WithTransactionContextMiddleware.
//
// A T other than bool, string, int, int64, float32 or float64 is evaluated
// as an object flag and decoded into T with encoding/json. A null value, or
// an object with a field T does not declare, evaluates to defaultValue.
// Object flags from OFREP decode numbers as float64, so a map[string]any
// value holds float64 for numbers.
//
// FlagEquals, FlagOneOf and FlagAtLeast build common allow functions.
func RequireFlagMiddleware[T any](flag string, defaultValue T, allow func(T) bool) func(http.Handler) http.Handler {
	client := openfeature.NewDefaultClient()
	return func(next http.Handler) http.Handler {
		return WithTransactionContextMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allow(evaluate(r.Context(), client, flag, defaultValue)) {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}

func evaluate[T any](ctx context.Context, client *openfeature.Client, flag string, defaultValue T) T {
	evalCtx := openfeature.EvaluationContextFromContext(ctx)
	var value any
	switch d := any(defaultValue).(type) {
	case bool:
		value = client.Boolean(ctx, flag, d, evalCtx)
	case string:
		value = client.String(ctx, flag, d, evalCtx)
	case int:
		value = client.Int(ctx, flag, int64(d), evalCtx)
	case int64:
		value = client.Int(ctx, flag, d, evalCtx)
	case float32:
		value = client.Float(ctx, flag, float64(d), evalCtx)
	case float64:
		value = client.Float(ctx, flag, d, evalCtx)
	default:
		value = client.Object(ctx, flag, defaultValue, evalCtx)
	}
	if value == nil {
		return defaultValue
	}
	if v, ok := value.(T); ok {
		return v
	}

	b, err := json.Marshal(value)
	if err != nil {
		return defaultValue
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var v T
	if err := dec.Decode(&v); err != nil {
		return defaultValue
	}
	return v
}

// FlagEquals returns an allow function that reports whether a flag value
// equals want. Values of basic kinds compare with ==, and all others, such as
// maps, slices and structs, with reflect.DeepEqual.
func FlagEquals[T any](want T) func(T) bool {
	switch reflect.TypeFor[T]().Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return func(v T) bool { return any(v) == any(want) }
	default:
		return func(v T) bool { return reflect.DeepEqual(v, want) }
	}
}

// FlagOneOf returns an allow function that reports whether a flag value is one
// of values.
func FlagOneOf[T comparable](values ...T) func(T) bool {
	set := make(map[T]struct{}, len(values))
	for _, v := range values {
		set[v] = struct{}{}
	}
	return func(v T) bool {
		_, ok := set[v]
		return ok
	}
}

// FlagAtLeast returns an allow function that reports whether a flag value is
// at least minimum.
func FlagAtLeast[T cmp.Ordered](minimum T) func(T) bool {
	return func(v T) bool { return v >= minimum }
}
