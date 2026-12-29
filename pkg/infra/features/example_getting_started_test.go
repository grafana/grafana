package features_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"go.opentelemetry.io/otel/baggage"

	"github.com/grafana/grafana/pkg/infra/features"
)

// Call InitOpenFeature once at startup, before serving requests.
func ExampleInitOpenFeature() {
	// Optional: without an HTTPClient the provider uses a plain default one.
	// This one caches evaluation responses for a minute.
	httpClient, err := features.CreateHTTPClient(features.HTTPClientOptions{
		CacheTTL:  time.Minute,
		UserAgent: "my-service",
	})
	if err != nil {
		panic(err)
	}

	providerURL, err := url.Parse("http://ofrep-service")
	if err != nil {
		panic(err)
	}

	err = features.InitOpenFeature(features.OpenFeatureConfig{
		URL:        providerURL,
		HTTPClient: httpClient,
	})
	if err != nil {
		panic(err)
	}

	fmt.Println(openfeature.NamedProviderMetadata("").Name)
	// Output: OpenFeature Remote Evaluation Protocol Provider
}

// Install WithTransactionContextMiddleware in the HTTP handler chain. Handlers
// then evaluate flags with the request context, and the client applies the
// caller's baggage as evaluation context.
func ExampleWithTransactionContextMiddleware() {
	useInMemoryProvider() // stands in for the provider set up by InitOpenFeature

	client := openfeature.NewDefaultClient()
	handler := features.WithTransactionContextMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The client applies the transaction context from the request context
		// by itself, so there is no need to pass it as the evaluation context.
		if client.Boolean(r.Context(), "new-ui", false, openfeature.EvaluationContext{}) {
			_, _ = fmt.Fprintln(w, "new ui")
			return
		}
		_, _ = fmt.Fprintln(w, "old ui")
	}))

	req := httptest.NewRequestWithContext(incomingContext("plan=pro,namespace=stacks-42"), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	fmt.Print(rec.Body.String())
	// Output: new ui
}

// Call WithTransactionContextFromBaggage at entry points that are not HTTP,
// such as a gRPC interceptor.
func ExampleWithTransactionContextFromBaggage() {
	useInMemoryProvider() // stands in for the provider set up by InitOpenFeature

	client := openfeature.NewDefaultClient()

	ctx := incomingContext("plan=pro,namespace=stacks-42")
	ctx = features.WithTransactionContextFromBaggage(ctx)

	enabled := client.Boolean(ctx, "new-ui", false, openfeature.EvaluationContext{})
	fmt.Println(enabled)
	// Output: true
}

// useInMemoryProvider sets a provider that enables "new-ui" for the pro plan.
func useInMemoryProvider() {
	evaluate := func(_ memprovider.InMemoryFlag, evalCtx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
		return evalCtx["plan"] == "pro", openfeature.ProviderResolutionDetail{Reason: openfeature.TargetingMatchReason}
	}
	flags := map[string]memprovider.InMemoryFlag{
		"new-ui": {
			Key:              "new-ui",
			State:            memprovider.Enabled,
			DefaultVariant:   "off",
			Variants:         map[string]any{"off": false},
			ContextEvaluator: &evaluate,
		},
	}
	if err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(flags)); err != nil {
		panic(err)
	}
}

// incomingContext returns a context carrying the baggage that OTel
// propagation sets on an incoming request.
func incomingContext(members string) context.Context {
	bag, err := baggage.Parse(members)
	if err != nil {
		panic(err)
	}
	return baggage.ContextWithBaggage(context.Background(), bag)
}
