package sqlkeeper_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/secretkeeper/sqlkeeper"
	"github.com/grafana/grafana/pkg/registry/apis/secret/testutils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/testsuite"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func Test_SQLKeeperSetup(t *testing.T) {
	namespace1 := xkube.Namespace("namespace1")
	name1 := "name1"
	version1 := int64(1)
	namespace2 := xkube.Namespace("namespace2")
	name2 := "name2"
	plaintext1 := "very secret string in namespace 1"
	plaintext2 := "very secret string in namespace 2"

	keeperCfg := secretv1beta1.NewNamedKeeperConfig("k1", &secretv1beta1.SystemKeeperConfig{})

	t.Run("storing an encrypted value returns no error", func(t *testing.T) {
		sut := testutils.Setup(t)

		_, err := sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
		require.NoError(t, err)

		_, err = sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace2, name2, version1, plaintext2)
		require.NoError(t, err)

		t.Run("expose the encrypted value from existing namespace", func(t *testing.T) {
			sut := testutils.Setup(t)

			_, err := sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
			require.NoError(t, err)

			exposedVal1, err := sut.SystemKeeper.Expose(t.Context(), keeperCfg, namespace1, name1, version1)
			require.NoError(t, err)
			require.NotNil(t, exposedVal1)
			assert.Equal(t, plaintext1, exposedVal1.DangerouslyExposeAndConsumeValue())

			_, err = sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace2, name2, version1, plaintext2)
			require.NoError(t, err)

			exposedVal2, err := sut.SystemKeeper.Expose(t.Context(), keeperCfg, namespace2, name2, version1)
			require.NoError(t, err)
			require.NotNil(t, exposedVal2)
			assert.Equal(t, plaintext2, exposedVal2.DangerouslyExposeAndConsumeValue())
		})

		t.Run("expose encrypted value from different namespace returns error", func(t *testing.T) {
			sut := testutils.Setup(t)

			_, err = sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
			require.NoError(t, err)

			exposedVal, err := sut.SystemKeeper.Expose(t.Context(), keeperCfg, namespace2, name1, version1)
			require.Error(t, err)
			assert.Empty(t, exposedVal)

			exposedVal, err = sut.SystemKeeper.Expose(t.Context(), keeperCfg, namespace1, name2, version1)
			require.Error(t, err)
			assert.Empty(t, exposedVal)
		})
	})

	t.Run("storing same value in same namespace returns error", func(t *testing.T) {
		sut := testutils.Setup(t)

		_, err := sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
		require.NoError(t, err)

		_, err = sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
		require.NotNil(t, err)
	})

	t.Run("storing same value in different namespace returns no error", func(t *testing.T) {
		sut := testutils.Setup(t)

		_, err := sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
		require.NoError(t, err)

		_, err = sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace2, name1, version1, plaintext1)
		require.NoError(t, err)
	})

	t.Run("exposing non existing values returns error", func(t *testing.T) {
		sut := testutils.Setup(t)

		exposedVal, err := sut.SystemKeeper.Expose(t.Context(), keeperCfg, namespace1, "non_existing_name", version1)
		require.Error(t, err)
		assert.Empty(t, exposedVal)
	})

	t.Run("deleting an existing encrypted value does not return error", func(t *testing.T) {
		sut := testutils.Setup(t)

		_, err := sut.SystemKeeper.Store(t.Context(), keeperCfg, namespace1, name1, version1, plaintext1)
		require.NoError(t, err)

		exposedVal, err := sut.SystemKeeper.Expose(t.Context(), keeperCfg, namespace1, name1, version1)
		require.NoError(t, err)
		assert.NotNil(t, exposedVal)
		assert.Equal(t, plaintext1, exposedVal.DangerouslyExposeAndConsumeValue())

		err = sut.SystemKeeper.Delete(t.Context(), keeperCfg, namespace1, name1, version1)
		require.NoError(t, err)
	})

	t.Run("deleting an non existing encrypted value does not return error", func(t *testing.T) {
		sut := testutils.Setup(t)

		err := sut.SystemKeeper.Delete(t.Context(), keeperCfg, namespace1, "non_existing_name", version1)
		require.NoError(t, err)
	})

	t.Run("data key migration only runs if both secrets db migrations are enabled", func(t *testing.T) {
		t.Parallel()

		m := &mockMigrationExecutor{}

		testutils.Setup(t, testutils.WithMutateCfg(func(cfg *testutils.SetupConfig) {
			cfg.RunSecretsDBMigrations = false
			cfg.RunDataKeyMigration = false
			cfg.DataKeyMigrationExecutor = m
		}))
		assert.False(t, m.wasExecuted)

		testutils.Setup(t, testutils.WithMutateCfg(func(cfg *testutils.SetupConfig) {
			cfg.RunSecretsDBMigrations = true
			cfg.RunDataKeyMigration = false
			cfg.DataKeyMigrationExecutor = m
		}))
		assert.False(t, m.wasExecuted)

		testutils.Setup(t, testutils.WithMutateCfg(func(cfg *testutils.SetupConfig) {
			cfg.RunSecretsDBMigrations = false
			cfg.RunDataKeyMigration = true
			cfg.DataKeyMigrationExecutor = m
		}))
		assert.False(t, m.wasExecuted)

		testutils.Setup(t, testutils.WithMutateCfg(func(cfg *testutils.SetupConfig) {
			cfg.RunSecretsDBMigrations = true
			cfg.RunDataKeyMigration = true
			cfg.DataKeyMigrationExecutor = m
		}))
		assert.True(t, m.wasExecuted)
	})
}

func TestSQLKeeperExposeManyDecryptsConcurrently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{}, 2)
		release := make(chan struct{})
		manager := blockingBatchDecryptManager{started: started, release: release}
		store := batchEncryptedValueStore{values: map[string]*contracts.EncryptedValue{
			"good": {EncryptedPayload: contracts.EncryptedPayload{EncryptedData: []byte("value")}},
			"bad":  {EncryptedPayload: contracts.EncryptedPayload{EncryptedData: []byte("invalid")}},
		}}
		keeper, err := sqlkeeper.NewSQLKeeper(noop.NewTracerProvider().Tracer("test"), manager, store, nil, nil, setting.NewCfg())
		require.NoError(t, err)
		cfg := secretv1beta1.NewNamedKeeperConfig("system", &secretv1beta1.SystemKeeperConfig{})
		values := []*secretv1beta1.SecureValue{
			{ObjectMeta: metav1.ObjectMeta{Name: "good"}},
			{ObjectMeta: metav1.ObjectMeta{Name: "bad"}},
		}

		done := make(chan struct{})
		var results contracts.DecryptManyResult
		go func() {
			defer close(done)
			results, err = keeper.ExposeMany(t.Context(), cfg, "ns1", values)
		}()

		synctest.Wait()
		startedBeforeRelease := len(started)
		close(release)
		<-done

		require.Equal(t, 2, startedBeforeRelease, "both decryptions should start before either completes")
		require.NoError(t, err)
		good, ok := results.Load("good")
		require.True(t, ok)
		require.NoError(t, good.Error())
		require.Equal(t, "value", good.Value().DangerouslyExposeAndConsumeValue())
		bad, ok := results.Load("bad")
		require.True(t, ok)
		require.ErrorIs(t, bad.Error(), contracts.ErrDecryptFailed)
	})
}

type batchEncryptedValueStore struct {
	contracts.EncryptedValueStorage
	values map[string]*contracts.EncryptedValue
}

func (s batchEncryptedValueStore) GetMany(context.Context, xkube.Namespace, map[string]int64) (map[string]*contracts.EncryptedValue, error) {
	return s.values, nil
}

type blockingBatchDecryptManager struct {
	contracts.EncryptionManager
	started chan<- struct{}
	release <-chan struct{}
}

func (m blockingBatchDecryptManager) Decrypt(_ context.Context, _ xkube.Namespace, payload contracts.EncryptedPayload, _ contracts.EncryptionOption) ([]byte, error) {
	m.started <- struct{}{}
	<-m.release
	if string(payload.EncryptedData) == "invalid" {
		return nil, contracts.ErrDecryptFailed
	}
	return payload.EncryptedData, nil
}

type mockMigrationExecutor struct {
	wasExecuted bool
}

func (m *mockMigrationExecutor) Execute(ctx context.Context) (int, error) {
	m.wasExecuted = true
	return 0, nil
}
