package metadata_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	grpcmetadata "google.golang.org/grpc/metadata"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/decrypt"
	"github.com/grafana/grafana/pkg/registry/apis/secret/testutils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/storage/secret/metadata"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationDecrypt(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	t.Parallel()

	t.Run("when no auth info is present, it returns an error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		sut := testutils.Setup(t)

		exposed, err := sut.DecryptStorage.Decrypt(ctx, "default", "name")
		require.Equal(t, err.Error(), contracts.ErrDecryptNotAuthorized.Error()) // make sure we are stripping the error details
		require.Empty(t, exposed)
	})

	t.Run("when secure value cannot be found, it returns an error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		// Create auth context with proper permissions
		svcIdentity := "svc"
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues/group1:decrypt"}, svcIdentity, types.TypeUser)

		fakeLogger := &mockLogger{}
		loggerCtx := logging.Context(authCtx, fakeLogger)

		sut := testutils.Setup(t)

		exposed, err := sut.DecryptStorage.Decrypt(loggerCtx, "default", "non-existent-value")
		require.Equal(t, err.Error(), contracts.ErrDecryptNotFound.Error()) // make sure we are stripping the error details
		require.Empty(t, exposed)

		require.Len(t, fakeLogger.InfoArgs, 2)
		// we only want to check the audit log args
		args := fakeLogger.InfoArgs[1]
		require.Contains(t, args, "decrypter_identity")
		for i, arg := range args {
			if arg == "decrypter_identity" {
				require.Equal(t, svcIdentity, args[i+1].(string))
			}
		}
	})

	t.Run("when the context is cancelled, it returns an error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())

		svcIdentity := "svc"

		// Create auth context with proper permissions that match the decrypters
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues:decrypt"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = "sv-test"
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		// Cancel immediately!
		cancel()

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", "sv-test")
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, exposed)
	})

	t.Run("when happy path with valid auth and permissions, it returns decrypted value", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svcIdentity := "svc"

		// Create auth context with proper permissions that match the decrypters
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues:decrypt"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = "sv-test"
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", "sv-test")
		require.NoError(t, err)
		require.NotEmpty(t, exposed)
		require.Equal(t, "value", exposed.DangerouslyExposeAndConsumeValue())
	})

	t.Run("with permissions for a specific secure value but trying to decrypt another one, it returns unauthorized error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svName := "sv-test"
		svcIdentity := "svc"

		// Create auth context with proper permissions that match the decrypters
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues/sv-test2:decrypt"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = svName
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", svName)
		require.Equal(t, err.Error(), contracts.ErrDecryptNotAuthorized.Error()) // make sure we are stripping the error details
		require.Empty(t, exposed)
	})

	t.Run("when permission format is malformed (no verb), it returns unauthorized error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svcIdentity := "svc"

		// Create auth context with malformed permission (no verb)
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = "sv-test"
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", "sv-test")
		require.Equal(t, err.Error(), contracts.ErrDecryptNotAuthorized.Error()) // make sure we are stripping the error details
		require.Empty(t, exposed)
	})

	t.Run("when permission verb is not 'decrypt', it returns unauthorized error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svName := "sv-test"
		svcIdentity := "svc"

		// Create auth context with wrong verb
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues/" + svName + ":read"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = svName
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", svName)
		require.Equal(t, err.Error(), contracts.ErrDecryptNotAuthorized.Error()) // make sure we are stripping the error details)
		require.Empty(t, exposed)
	})

	t.Run("when permission has incorrect number of parts, it returns unauthorized error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svcIdentity := "svc"

		// Create auth context with incorrect number of parts
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues/:decrypt"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = "sv-test"
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", "sv-test")
		require.Equal(t, err.Error(), contracts.ErrDecryptNotAuthorized.Error()) // make sure we are stripping the error details
		require.Empty(t, exposed)
	})

	t.Run("when permission has incorrect group or resource, it returns unauthorized error", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svName := "sv-test"
		svcIdentity := "svc"

		// Create auth context with incorrect group
		authCtx := createAuthContext(ctx, "default", []string{"wrong.group/securevalues/" + svName + ":decrypt"}, svcIdentity, types.TypeUser)

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{svcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = svName
		sv.Namespace = "default"

		_, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", svName)
		require.Equal(t, err.Error(), contracts.ErrDecryptNotAuthorized.Error()) // make sure we are stripping the error details
		require.Empty(t, exposed)
	})

	t.Run("happy path with grpc metadata in request, also record the metadata as part of the service identity", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		tokenSvcIdentity := "svc"
		stSvcIdentity := "st-svc"

		// Create auth context with proper permissions that match the decrypters
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues:decrypt"}, tokenSvcIdentity, types.TypeUser)

		// Needs to be incoming because we are pretending we received the metadata from a gRPC request
		ctx = grpcmetadata.NewIncomingContext(authCtx, grpcmetadata.New(map[string]string{
			contracts.HeaderGrafanaServiceIdentityName: stSvcIdentity,
		}))

		// Setup service
		sut := testutils.Setup(t)

		// Create a secure value
		spec := secretv1beta1.SecureValueSpec{
			Description: "description",
			Decrypters:  []string{tokenSvcIdentity},
			Value:       new(secretv1beta1.NewExposedSecureValue("value")),
		}
		sv := &secretv1beta1.SecureValue{Spec: spec}
		sv.Name = "sv-test"
		sv.Namespace = "default"

		_, err := sut.CreateSv(ctx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		fakeLogger := &mockLogger{}

		loggerCtx := logging.Context(ctx, fakeLogger)

		exposed, err := sut.DecryptStorage.Decrypt(loggerCtx, "default", "sv-test")
		require.NoError(t, err)
		require.NotEmpty(t, exposed)
		require.Equal(t, "value", exposed.DangerouslyExposeAndConsumeValue())

		require.Len(t, fakeLogger.InfoMsgs, 3)
		require.Equal(t, fakeLogger.InfoMsgs[0], "SecureValueMetadataStorage.Read")
		require.Equal(t, fakeLogger.InfoMsgs[1], "KeeperMetadataStorage.GetKeeperConfig")
		require.Equal(t, fakeLogger.InfoMsgs[2], "Secrets Audit Log")

		require.Len(t, fakeLogger.InfoArgs, 3)
		// we only want to check the audit log args
		args := fakeLogger.InfoArgs[2]
		require.Contains(t, args, "grafana_decrypter_identity")
		require.Contains(t, args, "decrypter_identity")
		for i, arg := range args {
			if arg == "grafana_decrypter_identity" {
				require.Equal(t, stSvcIdentity, args[i+1].(string))
			}

			if arg == "decrypter_identity" {
				require.Equal(t, tokenSvcIdentity, args[i+1].(string))
			}
		}
	})

	t.Run("happy path, referencing a secret in a 3rd party store", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		tokenSvcIdentity := "svc"
		stSvcIdentity := "st-svc"

		// Create auth context with proper permissions that match the decrypters
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues:decrypt"}, tokenSvcIdentity, types.TypeUser)

		// Needs to be incoming because we are pretending we received the metadata from a gRPC request
		ctx = grpcmetadata.NewIncomingContext(authCtx, grpcmetadata.New(map[string]string{
			contracts.HeaderGrafanaServiceIdentityName: stSvcIdentity,
		}))

		// Setup service
		sut := testutils.Setup(t)

		// Create a secret on the 3rd party secret store
		sut.ModelSecretsManager.Create("ref1", "value")

		// Create a 3rd party keeper
		keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), &secretv1beta1.Keeper{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
				Name:      "k1",
			},
			Spec: secretv1beta1.KeeperSpec{
				Aws: &secretv1beta1.KeeperAWSConfig{},
			},
		}, "actor-uid")
		require.NoError(t, err)
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))

		// Create a secure value
		sv := &secretv1beta1.SecureValue{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
				Name:      "sv-test",
			},
			Spec: secretv1beta1.SecureValueSpec{
				Description: "description",
				Decrypters:  []string{tokenSvcIdentity},
				Ref:         new("ref1"),
			}}

		_, err = sut.CreateSv(ctx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)

		fakeLogger := &mockLogger{}

		loggerCtx := logging.Context(ctx, fakeLogger)

		exposed, err := sut.DecryptStorage.Decrypt(loggerCtx, "default", "sv-test")
		require.NoError(t, err)
		require.Equal(t, "value", exposed.DangerouslyExposeAndConsumeValue())
	})

	t.Run("happy path, inline secure value uses the system keeper and can be decrypted even when a 3rd party keeper is active", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		svcIdentity := "svc"
		authCtx := createAuthContext(ctx, "default", []string{"secret.grafana.app/securevalues:decrypt"}, svcIdentity, types.TypeUser)

		sut := testutils.Setup(t)

		// Activate a 3rd party keeper
		keeper, err := sut.KeeperMetadataStorage.Create(t.Context(), &secretv1beta1.Keeper{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
				Name:      "k1",
			},
			Spec: secretv1beta1.KeeperSpec{
				Aws: &secretv1beta1.KeeperAWSConfig{},
			},
		}, "actor-uid")
		require.NoError(t, err)
		require.NoError(t, sut.KeeperMetadataStorage.SetAsActive(t.Context(), xkube.Namespace(keeper.Namespace), keeper.Name))

		// Inline secure values are identified by having OwnerReferences
		sv := &secretv1beta1.SecureValue{
			ObjectMeta: v1.ObjectMeta{
				Namespace: "default",
				Name:      "sv-inline",
				OwnerReferences: []v1.OwnerReference{{
					APIVersion: "prometheus.datasource.grafana.app/v0alpha1",
					Kind:       "DataSource",
					Name:       "test-ds",
				}},
			},
			Spec: secretv1beta1.SecureValueSpec{
				Description: "description",
				Decrypters:  []string{svcIdentity},
				Value:       new(secretv1beta1.NewExposedSecureValue("inline-value")),
			},
		}
		created, err := sut.CreateSv(authCtx, testutils.CreateSvWithSv(sv))
		require.NoError(t, err)
		require.Equal(t, contracts.SystemKeeperName, created.Status.Keeper)

		// Can still decrypt it
		exposed, err := sut.DecryptStorage.Decrypt(authCtx, "default", "sv-inline")
		require.NoError(t, err)
		require.Equal(t, "inline-value", exposed.DangerouslyExposeAndConsumeValue())
	})
}

func TestIntegrationDecryptManyAcrossKeepers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	const namespace = xkube.Namespace("ns1")
	ctx := identity.WithServiceIdentityContext(t.Context(), 1, identity.WithServiceIdentityName("decrypter1"))
	sut := testutils.Setup(t)

	createSQLValue := func(name string) *secretv1beta1.SecureValue {
		t.Helper()
		sv, err := sut.CreateSv(ctx, func(cfg *testutils.CreateSvConfig) {
			cfg.Sv.Name = name
		})
		require.NoError(t, err)
		require.Equal(t, contracts.SystemKeeperName, sv.Status.Keeper)
		return sv
	}
	sqlValue := createSQLValue("sql-value")
	missingPayload := createSQLValue("missing-payload")
	require.NoError(t, sut.EncryptedValueStorage.Delete(ctx, namespace, missingPayload.Name, missingPayload.Status.Version))
	invalidPayload := createSQLValue("invalid-payload")
	require.NoError(t, sut.EncryptedValueStorage.Update(ctx, namespace, invalidPayload.Name, invalidPayload.Status.Version, contracts.EncryptedPayload{
		EncryptedData: []byte("invalid"),
	}))
	denied, err := sut.CreateSv(ctx, func(cfg *testutils.CreateSvConfig) {
		cfg.Sv.Name = "denied"
		cfg.Sv.Spec.Decrypters = []string{"another-decrypter"}
	})
	require.NoError(t, err)

	createReference := func(name, keeper string) *secretv1beta1.SecureValue {
		t.Helper()
		sv, err := sut.SecureValueMetadataStorage.Create(ctx, keeper, &secretv1beta1.SecureValue{
			ObjectMeta: v1.ObjectMeta{Name: name, Namespace: namespace.String()},
			Spec: secretv1beta1.SecureValueSpec{
				Decrypters: []string{"decrypter1"},
				Ref:        new("external-ref"),
			},
		}, "actor-uid")
		require.NoError(t, err)
		require.NoError(t, sut.SecureValueMetadataStorage.SetVersionToActive(ctx, namespace, sv.Name, sv.Status.Version, 0))
		return sv
	}
	const fallbackName = "single-value-keeper"
	fallbackValue := createReference("fallback-ref", fallbackName)
	orphanedValue := createReference("orphaned-ref", "missing-keeper")

	var fallbackConfigReads atomic.Int64
	keepers := decryptManyTestKeepers{
		KeeperMetadataStorage: sut.KeeperMetadataStorage,
		sqlKeeper:             sut.SystemKeeper,
		fallbackName:          fallbackName,
		fallbackConfigReads:   &fallbackConfigReads,
	}
	tracer := noop.NewTracerProvider().Tracer("test")
	store, err := metadata.ProvideDecryptStorage(tracer, keepers, keepers, sut.SecureValueMetadataStorage, decrypt.ProvideDecryptAuthorizer(tracer, nil), nil)
	require.NoError(t, err)

	names := []string{sqlValue.Name, fallbackValue.Name, missingPayload.Name, invalidPayload.Name, denied.Name, orphanedValue.Name, "missing-metadata"}
	logger := &mockLogger{}
	results, err := store.DecryptMany(logging.Context(ctx, logger), namespace, names)
	require.NoError(t, err)
	require.NotNil(t, results)
	require.Equal(t, len(names), results.Size())
	require.Equal(t, int64(1), fallbackConfigReads.Load(), "fallback keeper config reads")

	for name, want := range map[string]string{sqlValue.Name: "v1", fallbackValue.Name: "value-for-external-ref"} {
		result, ok := results.Load(name)
		require.True(t, ok, "missing result for %s", name)
		require.NoError(t, result.Error(), "decrypt %s", name)
		require.NotNil(t, result.Value())
		require.Equal(t, want, result.Value().DangerouslyExposeAndConsumeValue())
	}
	for name, want := range map[string]error{
		missingPayload.Name: contracts.ErrDecryptFailed,
		invalidPayload.Name: contracts.ErrDecryptFailed,
		denied.Name:         contracts.ErrDecryptNotAuthorized,
		orphanedValue.Name:  contracts.ErrDecryptFailed,
		"missing-metadata":  contracts.ErrDecryptNotFound,
	} {
		result, ok := results.Load(name)
		require.True(t, ok, "missing result for %s", name)
		require.EqualError(t, result.Error(), want.Error(), "decrypt %s", name)
	}

	requireDecryptAuditOutcomes(t, logger, map[string]string{
		sqlValue.Name:       "success",
		fallbackValue.Name:  "success",
		missingPayload.Name: "error_generic_failure",
		invalidPayload.Name: "error_generic_failure",
		denied.Name:         "error_unauthorized",
		orphanedValue.Name:  "error_generic_failure",
		"missing-metadata":  "error_not_found",
	})
}

func TestIntegrationDecryptManyAuditsEarlyReturns(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	const namespace = xkube.Namespace("ns1")
	ctx := identity.WithServiceIdentityContext(t.Context(), 1, identity.WithServiceIdentityName("decrypter1"))
	sut := testutils.Setup(t)
	allowed, err := sut.CreateSv(ctx)
	require.NoError(t, err)
	denied, err := sut.CreateSv(ctx, func(cfg *testutils.CreateSvConfig) {
		cfg.Sv.Name = "denied"
		cfg.Sv.Spec.Decrypters = []string{"another-decrypter"}
	})
	require.NoError(t, err)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	for _, tc := range []struct {
		name    string
		ctx     context.Context
		names   []string
		err     error
		outcome string
	}{
		{"authentication failure", t.Context(), []string{allowed.Name, denied.Name}, contracts.ErrDecryptNotAuthorized, "error_unauthorized"},
		{"canceled metadata read", canceledCtx, []string{allowed.Name, denied.Name}, context.Canceled, "error_context_canceled"},
		{"missing names", ctx, []string{"missing-a", "missing-b", "missing-a"}, nil, "error_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := &mockLogger{}
			_, err := sut.DecryptStorage.DecryptMany(logging.Context(tc.ctx, logger), namespace, tc.names)
			require.ErrorIs(t, err, tc.err)
			want := make(map[string]string, len(tc.names))
			for _, name := range tc.names {
				want[name] = tc.outcome
			}
			requireDecryptAuditOutcomes(t, logger, want)
		})
	}
}

func requireDecryptAuditOutcomes(t *testing.T, logger *mockLogger, want map[string]string) {
	t.Helper()
	got := make(map[string]string, len(want))
	for i, msg := range logger.InfoMsgs {
		if msg != "Secrets Audit Log" {
			continue
		}
		fields := map[string]any{}
		args := logger.InfoArgs[i]
		for j := 0; j < len(args); j += 2 {
			fields[args[j].(string)] = args[j+1]
		}
		name := fields["secret_name"].(string)
		require.NotContains(t, got, name, "duplicate audit event")
		switch fields["operation"] {
		case "decrypt_secret_success":
			got[name] = "success"
		case "decrypt_secret_error":
			got[name] = fields["result"].(string)
		default:
			t.Fatalf("unexpected audit operation %v", fields["operation"])
		}
	}
	require.Equal(t, want, got)
}

type decryptManyTestKeepers struct {
	contracts.KeeperMetadataStorage
	sqlKeeper           contracts.Keeper
	fallbackName        string
	fallbackConfigReads *atomic.Int64
}

func (k decryptManyTestKeepers) GetKeeperConfig(ctx context.Context, namespace string, name string, opts contracts.ReadOpts) (secretv1beta1.KeeperConfig, error) {
	if name == k.fallbackName {
		k.fallbackConfigReads.Add(1)
		return secretv1beta1.NewNamedKeeperConfig(name, &secretv1beta1.SystemKeeperConfig{}), nil
	}
	return k.KeeperMetadataStorage.GetKeeperConfig(ctx, namespace, name, opts)
}

func (k decryptManyTestKeepers) KeeperForConfig(cfg secretv1beta1.KeeperConfig) (contracts.Keeper, error) {
	switch cfg.GetName() {
	case contracts.SystemKeeperName:
		return k.sqlKeeper, nil
	case k.fallbackName:
		return singleValueDecryptKeeper{}, nil
	default:
		return nil, contracts.ErrKeeperNotFound
	}
}

type singleValueDecryptKeeper struct {
	contracts.Keeper
}

func (singleValueDecryptKeeper) Expose(context.Context, secretv1beta1.KeeperConfig, xkube.Namespace, string, int64) (secretv1beta1.ExposedSecureValue, error) {
	return "", contracts.ErrEncryptedValueNotFound
}

func (singleValueDecryptKeeper) RetrieveReference(_ context.Context, _ secretv1beta1.KeeperConfig, _ xkube.Namespace, ref string) (secretv1beta1.ExposedSecureValue, error) {
	return secretv1beta1.NewExposedSecureValue("value-for-" + ref), nil
}

func createAuthContext(ctx context.Context, namespace string, permissions []string, svc string, identityType types.IdentityType) context.Context {
	ctx = logging.Context(ctx, logging.DefaultLogger)

	requester := &identity.StaticRequester{
		Type:      identityType,
		Namespace: namespace,
		AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{
			Rest: authn.AccessTokenClaims{
				Permissions:     permissions,
				ServiceIdentity: svc,
			},
		},
	}

	if identityType == types.TypeUser {
		requester.UserID = 1
	}

	return types.WithAuthInfo(ctx, requester)
}

type mockLogger struct {
	logging.Logger
	InfoMsgs []string
	InfoArgs [][]any
}

func (m *mockLogger) Info(msg string, args ...any) {
	m.InfoMsgs = append(m.InfoMsgs, msg)
	m.InfoArgs = append(m.InfoArgs, args)
}

func (m *mockLogger) WithContext(ctx context.Context) logging.Logger {
	return m
}
