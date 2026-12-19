package features_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"

	"github.com/grafana/grafana/pkg/infra/features"
)

func ExampleRequireFlagMiddleware() {
	err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		"newAPI":  {State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}},
		"betaAPI": {State: memprovider.Enabled, DefaultVariant: "off", Variants: map[string]any{"off": false}},
	}))
	if err != nil {
		panic(err)
	}

	hello := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "hello")
	})

	mux := http.NewServeMux()
	mux.Handle("/new", features.RequireFlagMiddleware("newAPI", false, features.FlagEquals(true))(hello))
	mux.Handle("/beta", features.RequireFlagMiddleware("betaAPI", false, features.FlagEquals(true))(hello))
	// An undefined flag evaluates to the default, which is true here.
	mux.Handle("/legacy", features.RequireFlagMiddleware("undefinedFlag", true, features.FlagEquals(true))(hello))

	for _, path := range []string{"/new", "/beta", "/legacy"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		fmt.Println(path, rec.Code)
	}
	// Output:
	// /new 200
	// /beta 404
	// /legacy 200
}

func ExampleRequireFlagMiddleware_object() {
	err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		"exportLimits": {
			State:          memprovider.Enabled,
			DefaultVariant: "gold",
			Variants:       map[string]any{"gold": map[string]any{"tier": "gold", "maxRows": 50000.0}},
		},
	}))
	if err != nil {
		panic(err)
	}

	type limits struct {
		Tier    string `json:"tier"`
		MaxRows int    `json:"maxRows"`
	}

	allowBigExports := func(l limits) bool {
		return l.Tier == "gold" && l.MaxRows >= 10000
	}

	handler := features.RequireFlagMiddleware("exportLimits", limits{}, allowBigExports)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, "exporting")
		}),
	)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/export", nil))
	fmt.Println(rec.Code, rec.Body.String())
	// Output:
	// 200 exporting
}

func ExampleRequireFlagMiddleware_variants() {
	err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		"searchBackend": {State: memprovider.Enabled, DefaultVariant: "hybrid", Variants: map[string]any{"hybrid": "hybrid"}},
	}))
	if err != nil {
		panic(err)
	}

	hello := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "hello")
	})

	mux := http.NewServeMux()
	mux.Handle("/search/v2", features.RequireFlagMiddleware("searchBackend", "legacy", features.FlagOneOf("unified", "hybrid"))(hello))
	mux.Handle("/search/v1", features.RequireFlagMiddleware("searchBackend", "legacy", features.FlagEquals("legacy"))(hello))

	for _, path := range []string{"/search/v2", "/search/v1"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		fmt.Println(path, rec.Code)
	}
	// Output:
	// /search/v2 200
	// /search/v1 404
}

func ExampleRequireFlagMiddleware_number() {
	err := openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		"rolloutPhase": {State: memprovider.Enabled, DefaultVariant: "two", Variants: map[string]any{"two": int64(2)}},
	}))
	if err != nil {
		panic(err)
	}

	hello := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "hello")
	})

	// Integer flags evaluate as int64, so the default and the predicate use int64.
	mux := http.NewServeMux()
	mux.Handle("/phase1", features.RequireFlagMiddleware("rolloutPhase", int64(0), features.FlagAtLeast(int64(1)))(hello))
	mux.Handle("/phase3", features.RequireFlagMiddleware("rolloutPhase", int64(0), features.FlagAtLeast(int64(3)))(hello))
	mux.Handle("/even", features.RequireFlagMiddleware("rolloutPhase", int64(0), func(phase int64) bool { return phase%2 == 0 })(hello))

	for _, path := range []string{"/phase1", "/phase3", "/even"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		fmt.Println(path, rec.Code)
	}
	// Output:
	// /phase1 200
	// /phase3 404
	// /even 200
}
