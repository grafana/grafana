package features

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/baggage"
)

func TestWithTransactionContextMiddleware(t *testing.T) {
	t.Run("sets OF transaction context from baggage", func(t *testing.T) {
		var capturedReq *http.Request
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedReq = r
		})

		handler := WithTransactionContextMiddleware(next)
		req := baggageCtx(t, "slug=mystack,plan=pro,namespace=stacks-42")
		handler.ServeHTTP(httptest.NewRecorder(), req)

		require.NotNil(t, capturedReq)
		tctx := openfeature.TransactionContext(capturedReq.Context())
		assert.Equal(t, "stacks-42", tctx.TargetingKey())
		assert.Equal(t, "mystack", tctx.Attributes()["slug"])
		assert.Equal(t, "pro", tctx.Attributes()["plan"])
	})

	t.Run("empty baggage results in empty transaction context", func(t *testing.T) {
		var capturedReq *http.Request
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedReq = r
		})

		handler := WithTransactionContextMiddleware(next)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		handler.ServeHTTP(httptest.NewRecorder(), req)

		require.NotNil(t, capturedReq)
		tctx := openfeature.TransactionContext(capturedReq.Context())
		assert.Empty(t, tctx.TargetingKey())
		assert.Empty(t, tctx.Attributes())
	})

	t.Run("merges with existing transaction context", func(t *testing.T) {
		var capturedReq *http.Request
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedReq = r
		})

		handler := WithTransactionContextMiddleware(next)

		existing := openfeature.NewEvaluationContext("prior-key", map[string]any{
			"cluster": "prod-eu-center-1",
			"slug":    "old-slug",
		})
		req := baggageCtx(t, "namespace=stacks-42,slug=mystack")
		req = req.WithContext(openfeature.WithTransactionContext(req.Context(), existing))

		handler.ServeHTTP(httptest.NewRecorder(), req)

		require.NotNil(t, capturedReq)
		tctx := openfeature.TransactionContext(capturedReq.Context())

		// baggage wins on targeting key
		assert.Equal(t, "stacks-42", tctx.TargetingKey())
		// baggage wins on conflicting attribute
		assert.Equal(t, "mystack", tctx.Attributes()["slug"])
		// prior context values that don't conflict are preserved
		assert.Equal(t, "prod-eu-center-1", tctx.Attributes()["cluster"])
	})

	t.Run("calls next handler", func(t *testing.T) {
		called := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})

		handler := WithTransactionContextMiddleware(next)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.True(t, called)
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}

func setFlags(t *testing.T, flags ...memprovider.InMemoryFlag) {
	t.Helper()
	byKey := make(map[string]memprovider.InMemoryFlag, len(flags))
	for _, f := range flags {
		byKey[f.Key] = f
	}
	require.NoError(t, openfeature.SetProviderAndWait(nullObjectProvider{memprovider.NewInMemoryProvider(byKey)}))
	t.Cleanup(func() {
		_ = openfeature.SetProviderAndWait(openfeature.NoopProvider{})
	})
}

// nullObjectProvider resolves the object flag "null" to nil, as OFREP does
// for a JSON null. InMemoryProvider replaces nil with the default value.
type nullObjectProvider struct {
	memprovider.InMemoryProvider
}

func (p nullObjectProvider) ObjectEvaluation(ctx context.Context, flag string, defaultValue any, flatCtx openfeature.FlattenedContext) openfeature.InterfaceResolutionDetail {
	if flag == "null" {
		return openfeature.InterfaceResolutionDetail{
			ProviderResolutionDetail: openfeature.ProviderResolutionDetail{Reason: openfeature.StaticReason},
		}
	}
	return p.InMemoryProvider.ObjectEvaluation(ctx, flag, defaultValue, flatCtx)
}

func staticFlag(key string, value any) memprovider.InMemoryFlag {
	return memprovider.InMemoryFlag{
		Key:            key,
		State:          memprovider.Enabled,
		DefaultVariant: "only",
		Variants:       map[string]any{"only": value},
	}
}

func serveThrough(t *testing.T, mw func(http.Handler) http.Handler, req *http.Request) (int, bool) {
	t.Helper()
	served := false
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		served = true
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code, served
}

func TestRequireFlagMiddleware(t *testing.T) {
	setFlags(t,
		staticFlag("boolOn", true),
		staticFlag("boolOff", false),
		staticFlag("color", "blue"),
		staticFlag("limit", int64(5)),
		staticFlag("ratio", 0.25),
		staticFlag("plan", map[string]any{"tier": "gold", "seats": 10.0}),
		staticFlag("other", map[string]any{"region": "eu"}),
	)

	type plan struct {
		Tier  string `json:"tier"`
		Seats int    `json:"seats"`
	}

	cases := map[string]struct {
		mw         func(http.Handler) http.Handler
		wantServed bool
	}{
		"bool flag on":                       {RequireFlagMiddleware("boolOn", false, FlagEquals(true)), true},
		"bool flag off":                      {RequireFlagMiddleware("boolOff", true, FlagEquals(true)), false},
		"bool flag off, wanted off":          {RequireFlagMiddleware("boolOff", true, FlagEquals(false)), true},
		"string flag matches":                {RequireFlagMiddleware("color", "", FlagEquals("blue")), true},
		"string flag differs":                {RequireFlagMiddleware("color", "blue", FlagEquals("red")), false},
		"int flag at threshold":              {RequireFlagMiddleware("limit", int64(0), FlagAtLeast(int64(5))), true},
		"float flag below threshold":         {RequireFlagMiddleware("ratio", 1.0, FlagAtLeast(0.5)), false},
		"custom predicate":                   {RequireFlagMiddleware("limit", int64(0), func(v int64) bool { return v%5 == 0 }), true},
		"object flag matches a map":          {RequireFlagMiddleware("plan", nil, FlagEquals(map[string]any{"tier": "gold", "seats": 10.0})), true},
		"object flag differs from a map":     {RequireFlagMiddleware("plan", nil, FlagEquals(map[string]any{"tier": "gold"})), false},
		"object flag matches a struct":       {RequireFlagMiddleware("plan", plan{}, FlagEquals(plan{Tier: "gold", Seats: 10})), true},
		"object flag differs from a struct":  {RequireFlagMiddleware("plan", plan{}, FlagEquals(plan{Tier: "silver", Seats: 10})), false},
		"object flag into int, uses value":   {RequireFlagMiddleware("limit", 0, FlagEquals(5)), true},
		"undefined flag, default wanted":     {RequireFlagMiddleware("missing", true, FlagEquals(true)), true},
		"undefined flag, default not wanted": {RequireFlagMiddleware("missing", false, FlagEquals(true)), false},
		"undefined object flag, default":     {RequireFlagMiddleware("missing", plan{Tier: "gold"}, FlagEquals(plan{Tier: "gold"})), true},
		"flag of another type, uses default": {RequireFlagMiddleware("color", true, FlagEquals(true)), true},
		"object not decodable, uses default": {RequireFlagMiddleware("color", plan{Tier: "x"}, FlagEquals(plan{Tier: "x"})), true},
		"object with other fields, default":  {RequireFlagMiddleware("other", plan{Tier: "x"}, FlagEquals(plan{Tier: "x"})), true},
		"null object flag, uses default":     {RequireFlagMiddleware("null", plan{Tier: "x"}, FlagEquals(plan{Tier: "x"})), true},
		"null object flag, pointer default":  {RequireFlagMiddleware("null", &plan{Tier: "x"}, func(p *plan) bool { return p.Tier == "x" }), true}}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			status, served := serveThrough(t, c.mw, req)

			assert.Equal(t, c.wantServed, served)
			if c.wantServed {
				assert.Equal(t, http.StatusNoContent, status)
			} else {
				assert.Equal(t, http.StatusNotFound, status)
			}
		})
	}
}

func TestFlagPredicates(t *testing.T) {
	type tier string
	type withAny struct{ Extra any }

	cases := map[string]struct {
		allow bool
		want  bool
	}{
		"equals, named string type, same":    {FlagEquals(tier("gold"))("gold"), true},
		"equals, named string type, differs": {FlagEquals(tier("gold"))("silver"), false},
		"equals, slice, same":                {FlagEquals([]any{"a", 1.0})([]any{"a", 1.0}), true},
		"equals, slice, differs":             {FlagEquals([]any{"a"})([]any{"b"}), false},
		"equals, struct holding a map":       {FlagEquals(withAny{map[string]any{"a": 1.0}})(withAny{map[string]any{"a": 1.0}}), true},
		"one of, member":                     {FlagOneOf("a", "b")("b"), true},
		"one of, not a member":               {FlagOneOf("a", "b")("c"), false},
		"one of, no values":                  {FlagOneOf[string]()("a"), false},
		"at least, above":                    {FlagAtLeast(int64(3))(4), true},
		"at least, equal":                    {FlagAtLeast(int64(3))(3), true},
		"at least, below":                    {FlagAtLeast(int64(3))(2), false},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, c.allow)
		})
	}
}

func TestRequireFlagMiddleware_EvaluatesWithBaggageContext(t *testing.T) {
	evaluator := func(f memprovider.InMemoryFlag, flatCtx openfeature.FlattenedContext) (any, openfeature.ProviderResolutionDetail) {
		return flatCtx[openfeature.TargetingKey] == "stacks-42", openfeature.ProviderResolutionDetail{}
	}
	setFlags(t, memprovider.InMemoryFlag{
		Key:              "perStack",
		State:            memprovider.Enabled,
		ContextEvaluator: &evaluator,
	})
	mw := RequireFlagMiddleware("perStack", false, FlagEquals(true))

	for members, wantServed := range map[string]bool{
		"namespace=stacks-42": true,
		"namespace=stacks-7":  false,
	} {
		t.Run(members, func(t *testing.T) {
			bag, err := baggage.Parse(members)
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(baggage.ContextWithBaggage(t.Context(), bag), http.MethodGet, "/", nil)

			_, served := serveThrough(t, mw, req)
			assert.Equal(t, wantServed, served)
		})
	}
}
