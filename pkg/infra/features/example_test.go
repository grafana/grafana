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

func ExampleFlagEquals() {
	isOn := features.FlagEquals(true)
	fmt.Println(isOn(true), isOn(false))

	isEU := features.FlagEquals(map[string]any{"region": "eu"})
	fmt.Println(isEU(map[string]any{"region": "eu"}), isEU(map[string]any{"region": "us"}))
	// Output:
	// true false
	// true false
}

func ExampleFlagOneOf() {
	allow := features.FlagOneOf("unified", "hybrid")
	fmt.Println(allow("unified"), allow("hybrid"), allow("legacy"))
	// Output:
	// true true false
}

func ExampleFlagAtLeast() {
	allow := features.FlagAtLeast(int64(3))
	fmt.Println(allow(2), allow(3), allow(4))
	// Output:
	// false true true
}
