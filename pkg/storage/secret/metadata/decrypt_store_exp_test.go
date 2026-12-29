package metadata

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/puzpuzpuz/xsync/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	decryptcontracts "github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
)

func TestExperimentalDecryptMany(t *testing.T) {
	t.Parallel()
	testDecryptManyKeeperRouting(t, true)
}

func TestDecryptManyKeeperRouting(t *testing.T) {
	t.Parallel()
	testDecryptManyKeeperRouting(t, false)
}

func testDecryptManyKeeperRouting(t *testing.T, experimental bool) {
	t.Helper()
	const namespace xkube.Namespace = "ns1"
	newValue := func(name, keeper string) *secretv1beta1.SecureValue {
		return &secretv1beta1.SecureValue{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace.String()},
			Status:     secretv1beta1.SecureValueStatus{Keeper: keeper, Version: 1},
		}
	}
	plain := newValue("plain", "system")
	bad := newValue("bad", "system")
	omitted := newValue("omitted", "system")
	ref := newValue("ref", "remote")
	ref.Spec.Ref = new("remote/reference")
	remoteValue := newValue("remote-value", "remote")
	refOnly := newValue("ref-only", "reference-only")
	refOnly.Spec.Ref = new("remote/reference")

	retrieve := func(ref string) (secretv1beta1.ExposedSecureValue, error) {
		assert.Equal(t, "remote/reference", ref)
		return secretv1beta1.NewExposedSecureValue("referenced value"), nil
	}

	calls := make(map[string]int)
	values := experimentalValueMetadata{values: map[string]*secretv1beta1.SecureValue{
		"plain":        plain,
		"bad":          bad,
		"omitted":      omitted,
		"ref":          ref,
		"remote-value": remoteValue,
		"ref-only":     refOnly,
		"denied":       newValue("denied", "system"),
		"canceled":     newValue("canceled", "unavailable"),
		"unsupported":  newValue("unsupported", "single"),
	}}
	keepers := experimentalKeeperDirectory{
		keepers: map[string]contracts.Keeper{
			"system": experimentalBatchKeeper{expose: func(values []*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error) {
				calls["system"]++
				require.ElementsMatch(t, []*secretv1beta1.SecureValue{plain, bad, omitted}, values)
				results := xsync.NewMap[string, decryptcontracts.DecryptResult]()
				results.Store("plain", decryptcontracts.NewDecryptResultValue(new(secretv1beta1.NewExposedSecureValue("local value"))))
				results.Store("bad", decryptcontracts.NewDecryptResultErr(errors.New("internal keeper error")))
				results.Store("unrequested", decryptcontracts.NewDecryptResultErr(contracts.ErrDecryptFailed))
				return results, nil
			}},
			"remote": experimentalBatchKeeper{
				expose: func(values []*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error) {
					calls["remote"]++
					require.Equal(t, []*secretv1beta1.SecureValue{remoteValue}, values)
					results := xsync.NewMap[string, decryptcontracts.DecryptResult]()
					results.Store("remote-value", decryptcontracts.NewDecryptResultValue(new(secretv1beta1.NewExposedSecureValue("remote value"))))
					return results, nil
				},
				retrieve: retrieve,
			},
			"reference-only": experimentalBatchKeeper{
				expose: func([]*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error) {
					t.Error("reference-only keeper should not receive a batch")
					return nil, contracts.ErrDecryptFailed
				},
				retrieve: retrieve,
			},
			"unavailable": experimentalBatchKeeper{expose: func([]*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error) {
				calls["unavailable"]++
				return nil, context.Canceled
			}},
			"single": singleOnlyTestKeeper{},
		},
	}
	base := &decryptStorage{
		tracer:                     noop.NewTracerProvider().Tracer("test"),
		secureValueMetadataStorage: values,
		keeperMetadataStorage:      keepers,
		keeperService:              keepers,
		decryptAuthorizer:          experimentalDecryptAuthorizer{},
	}
	var storage contracts.DecryptStorage = base
	if experimental {
		storage = &experimentalDecryptStorage{decryptStorage: base}
	}
	logger := &experimentalAuditLogger{}
	ctx := identity.WithServiceIdentityContext(t.Context(), 1, identity.WithServiceIdentityName("test-decrypter"))
	names := []string{"plain", "bad", "omitted", "ref", "remote-value", "ref-only", "denied", "canceled", "unsupported", "missing"}
	results, err := storage.DecryptMany(logging.Context(ctx, logger), namespace, append(names, "plain"))
	require.NoError(t, err)
	require.Equal(t, len(names), results.Size())
	require.Equal(t, map[string]int{"system": 1, "remote": 1, "unavailable": 1}, calls)
	require.ElementsMatch(t, names, logger.names)

	wantValues := map[string]string{"plain": "local value", "remote-value": "remote value", "ref": "referenced value", "ref-only": "referenced value"}
	wantErrors := map[string]error{
		"bad":      contracts.ErrDecryptFailed,
		"omitted":  contracts.ErrDecryptFailed,
		"denied":   contracts.ErrDecryptNotAuthorized,
		"canceled": context.Canceled,
		"missing":  contracts.ErrDecryptNotFound,
	}
	if experimental {
		wantErrors["unsupported"] = contracts.ErrDecryptFailed
	} else {
		wantValues["unsupported"] = "single value"
	}
	for name, want := range wantValues {
		result, ok := results.Load(name)
		require.True(t, ok, name)
		require.NoError(t, result.Error(), name)
		require.NotNil(t, result.Value(), name)
		require.Equal(t, want, result.Value().DangerouslyExposeAndConsumeValue())
	}
	for name, want := range wantErrors {
		result, ok := results.Load(name)
		require.True(t, ok, name)
		require.EqualError(t, result.Error(), want.Error(), name)
	}
}

func TestExperimentalDecryptManyAuditsAuthenticationFailure(t *testing.T) {
	t.Parallel()

	storage := &experimentalDecryptStorage{decryptStorage: &decryptStorage{
		tracer: noop.NewTracerProvider().Tracer("test"),
	}}
	logger := &experimentalAuditLogger{}
	results, err := storage.DecryptMany(logging.Context(t.Context(), logger), "ns1", []string{"first", "second", "first"})
	require.ErrorIs(t, err, contracts.ErrDecryptNotAuthorized)
	require.Nil(t, results)
	require.ElementsMatch(t, []string{"first", "second"}, logger.names)
}

type experimentalValueMetadata struct {
	contracts.SecureValueMetadataStorage
	values map[string]*secretv1beta1.SecureValue
}

func (f experimentalValueMetadata) ReadMany(context.Context, xkube.Namespace, []string) (map[string]*secretv1beta1.SecureValue, error) {
	return f.values, nil
}

type experimentalKeeperDirectory struct {
	contracts.KeeperMetadataStorage
	keepers map[string]contracts.Keeper
}

func (f experimentalKeeperDirectory) GetKeeperConfig(_ context.Context, _ string, name string, _ contracts.ReadOpts) (secretv1beta1.KeeperConfig, error) {
	return secretv1beta1.NewNamedKeeperConfig(name, &secretv1beta1.SystemKeeperConfig{}), nil
}

func (f experimentalKeeperDirectory) KeeperForConfig(cfg secretv1beta1.KeeperConfig) (contracts.Keeper, error) {
	return f.keepers[cfg.GetName()], nil
}

type experimentalBatchKeeper struct {
	contracts.Keeper
	expose   func([]*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error)
	retrieve func(string) (secretv1beta1.ExposedSecureValue, error)
}

func (k experimentalBatchKeeper) ExposeMany(_ context.Context, _ secretv1beta1.KeeperConfig, _ xkube.Namespace, values []*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error) {
	return k.expose(values)
}

func (k experimentalBatchKeeper) RetrieveReference(_ context.Context, _ secretv1beta1.KeeperConfig, _ xkube.Namespace, ref string) (secretv1beta1.ExposedSecureValue, error) {
	return k.retrieve(ref)
}

type singleOnlyTestKeeper struct {
	contracts.Keeper
}

func (singleOnlyTestKeeper) Expose(context.Context, secretv1beta1.KeeperConfig, xkube.Namespace, string, int64) (secretv1beta1.ExposedSecureValue, error) {
	return secretv1beta1.NewExposedSecureValue("single value"), nil
}

type experimentalDecryptAuthorizer struct{}

func (experimentalDecryptAuthorizer) Authorize(_ context.Context, _ xkube.Namespace, name string, _ []string, _ []metav1.OwnerReference) (string, bool, string) {
	return "test-decrypter", name != "denied", ""
}

type experimentalAuditLogger struct {
	logging.Logger
	names []string
}

func (l *experimentalAuditLogger) Info(message string, args ...any) {
	if message != "Secrets Audit Log" {
		return
	}
	for i := 0; i < len(args); i += 2 {
		if args[i] == "secret_name" {
			l.names = append(l.names, args[i+1].(string))
			return
		}
	}
}

func (l *experimentalAuditLogger) WithContext(context.Context) logging.Logger {
	return l
}
