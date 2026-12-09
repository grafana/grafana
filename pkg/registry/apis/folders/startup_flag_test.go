package folders

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/wait"
)

func TestEvaluateAtStartup(t *testing.T) {
	backoff := wait.Backoff{Duration: time.Millisecond, Factor: 1, Steps: 4}
	details := func(value bool, code openfeature.ErrorCode) openfeature.BooleanEvaluationDetails {
		d := openfeature.BooleanEvaluationDetails{Value: value}
		d.ErrorCode = code
		return d
	}
	notReady := errors.New("provider not ready")

	for _, tc := range []struct {
		name      string
		results   []openfeature.BooleanEvaluationDetails
		errs      []error
		want      bool
		wantCalls int
	}{
		{name: "on", results: []openfeature.BooleanEvaluationDetails{details(true, "")}, errs: []error{nil}, want: true, wantCalls: 1},
		{name: "off", results: []openfeature.BooleanEvaluationDetails{details(false, "")}, errs: []error{nil}, wantCalls: 1},
		{
			name:      "retries until the provider is ready",
			results:   []openfeature.BooleanEvaluationDetails{details(false, openfeature.ProviderNotReadyCode), details(false, openfeature.ProviderNotReadyCode), details(true, "")},
			errs:      []error{notReady, notReady, nil},
			want:      true,
			wantCalls: 3,
		},
		{
			name:      "an unknown flag is off without retrying",
			results:   []openfeature.BooleanEvaluationDetails{details(false, openfeature.FlagNotFoundCode)},
			errs:      []error{errors.New("flag not found")},
			wantCalls: 1,
		},
		{
			name:      "an error that will not pass is off without retrying",
			results:   []openfeature.BooleanEvaluationDetails{details(false, openfeature.TypeMismatchCode)},
			errs:      []error{errors.New("type mismatch")},
			wantCalls: 1,
		},
		{
			name:      "gives up as off when the provider never answers",
			results:   []openfeature.BooleanEvaluationDetails{details(false, openfeature.ProviderNotReadyCode)},
			errs:      []error{notReady},
			wantCalls: 4,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got := evaluateAtStartup(t.Context(), backoff, "flag", func(context.Context) (openfeature.BooleanEvaluationDetails, error) {
				i := min(calls, len(tc.results)-1)
				calls++
				return tc.results[i], tc.errs[i]
			})
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantCalls, calls)
		})
	}
}
