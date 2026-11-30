package legacy_storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1/store"
	"github.com/grafana/grafana/pkg/services/ngalert/remote/client"
	"github.com/grafana/grafana/pkg/setting"
)

var defaultConfig = setting.GetAlertmanagerDefaultConfiguration()

func TestAlertmanagerConfigStoreGet(t *testing.T) {
	orgID := int64(1)

	t.Run("should read the latest config for giving organization", func(t *testing.T) {
		cryptoMock := newFakeCrypto()
		storeMock := &MockAMConfigStore{}
		store := NewAlertmanagerConfigStore(storeMock, cryptoMock, featuremgmt.WithFeatures())

		expected := models.AlertConfiguration{
			ID:                        1,
			AlertmanagerConfiguration: defaultConfig,
			ConfigurationHash:         "config-hash-123",
			ConfigurationVersion:      "123",
			CreatedAt:                 time.Now().Unix(),
			Default:                   false,
			OrgID:                     orgID,
		}

		expectedCfg := func() v1.AMConfigV1 {
			dbmodel, err := DeserializeAlertmanagerConfig([]byte(defaultConfig))
			require.NoError(t, err)
			return *v1.ToModel(dbmodel)
		}()

		storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(&expected, nil)

		revision, err := store.Get(t.Context(), orgID)
		require.NoError(t, err)

		require.Equal(t, expected.ConfigurationVersion, revision.Version)
		require.Equal(t, expected.ConfigurationHash, revision.ConcurrencyToken)
		require.Equal(t, expectedCfg, *revision.Config)

		storeMock.AssertCalled(t, "GetLatestAlertmanagerConfiguration", mock.Anything, orgID)

		t.Run("should decrypt extra configs ", func(t *testing.T) {
			require.Len(t, cryptoMock.Calls, 1)
			require.Equal(t, "DecryptExtraConfigs", cryptoMock.Calls[0].Method)
			require.Equal(t, &expectedCfg, cryptoMock.Calls[0].Args[1])
		})
	})

	t.Run("propagate errors", func(t *testing.T) {
		t.Run("when underlying store fails", func(t *testing.T) {
			storeMock := &MockAMConfigStore{}
			store := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures())
			expectedErr := errors.New("test=err")
			storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(nil, expectedErr)

			_, err := store.Get(t.Context(), orgID)
			require.ErrorIs(t, err, expectedErr)
		})

		t.Run("return ErrNoAlertmanagerConfiguration config does not exist", func(t *testing.T) {
			storeMock := &MockAMConfigStore{}
			store := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures())
			storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(nil, nil)

			_, err := store.Get(t.Context(), orgID)
			require.Truef(t, ErrNoAlertmanagerConfiguration.Is(err), "expected ErrNoAlertmanagerConfiguration but got %s", err.Error())
		})

		t.Run("when config cannot be unmarshalled", func(t *testing.T) {
			storeMock := &MockAMConfigStore{}
			store := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures())
			storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(&models.AlertConfiguration{
				AlertmanagerConfiguration: "invalid-json",
			}, nil)

			_, err := store.Get(t.Context(), orgID)
			require.Truef(t, ErrBadAlertmanagerConfiguration.Base.Is(err), "expected ErrBadAlertmanagerConfiguration but got %s", err.Error())
		})

		t.Run("when decrypting extra configs fails", func(t *testing.T) {
			cryptoMock := newFakeCrypto()
			storeMock := &MockAMConfigStore{}
			store := NewAlertmanagerConfigStore(storeMock, cryptoMock, featuremgmt.WithFeatures())

			expectedErr := errors.New("test-err")
			cryptoMock.DecryptExtraConfigsFunc = func(ctx context.Context, config *v1.AMConfigV1) error {
				return expectedErr
			}
			storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(&models.AlertConfiguration{
				AlertmanagerConfiguration: defaultConfig,
			}, nil)

			_, err := store.Get(t.Context(), orgID)
			require.ErrorIs(t, err, expectedErr)
		})
	})
}

func TestAlertmanagerConfigStoreSave(t *testing.T) {
	orgID := int64(1)

	dbCfg := store.AMConfigDB{}
	require.NoError(t, json.Unmarshal([]byte(defaultConfig), &dbCfg))
	cfg := *v1.ToModel(&dbCfg)
	expectedCfg, err := SerializeAlertmanagerConfig(cfg)
	require.NoError(t, err)

	revision := ConfigRevision{
		Config:           &cfg,
		ConcurrencyToken: "config-hash-123",
		Version:          "123",
	}

	t.Run("should save the config to store", func(t *testing.T) {
		cryptoMock := newFakeCrypto()
		storeMock := &MockAMConfigStore{}
		store := NewAlertmanagerConfigStore(storeMock, cryptoMock, featuremgmt.WithFeatures())

		storeMock.EXPECT().UpdateAlertmanagerConfiguration(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, cmd *models.SaveAlertmanagerConfigurationCmd) error {
			assert.Equal(t, string(expectedCfg), cmd.AlertmanagerConfiguration)
			assert.Equal(t, orgID, cmd.OrgID)
			assert.Equal(t, revision.Version, cmd.ConfigurationVersion)
			assert.Equal(t, false, cmd.Default)
			assert.Equal(t, revision.ConcurrencyToken, cmd.FetchedConfigurationHash)
			return nil
		})

		err := store.Save(t.Context(), &revision, orgID)
		require.NoError(t, err)

		storeMock.AssertCalled(t, "UpdateAlertmanagerConfiguration", mock.Anything, mock.Anything)

		t.Run("should encrypt extra configs ", func(t *testing.T) {
			require.Len(t, cryptoMock.Calls, 1)
			require.Equal(t, "EncryptExtraConfigs", cryptoMock.Calls[0].Method)
			require.Equal(t, &cfg, cryptoMock.Calls[0].Args[1])
		})
	})

	t.Run("propagates errors", func(t *testing.T) {
		t.Run("when underlying storage returns error", func(t *testing.T) {
			storeMock := &MockAMConfigStore{}
			store := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures())

			expectedErr := errors.New("test-err")
			storeMock.EXPECT().UpdateAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(expectedErr)

			err := store.Save(t.Context(), &revision, orgID)

			require.ErrorIs(t, err, expectedErr)
		})

		t.Run("when encrypting extra configs fails", func(t *testing.T) {
			cryptoMock := newFakeCrypto()
			storeMock := &MockAMConfigStore{}
			store := NewAlertmanagerConfigStore(storeMock, cryptoMock, featuremgmt.WithFeatures())

			expectedErr := errors.New("test-err")
			cryptoMock.EncryptExtraConfigsFunc = func(ctx context.Context, config *v1.AMConfigV1) error {
				return expectedErr
			}

			err := store.Save(t.Context(), &revision, orgID)
			require.ErrorIs(t, err, expectedErr)
		})
	})
}

type fakeLimitsProvider struct {
	limits *client.TenantLimits
	err    error
	calls  int
}

func (f *fakeLimitsProvider) GetLimits(_ context.Context) (*client.TenantLimits, error) {
	f.calls++
	return f.limits, f.err
}

// fakePayloadSizer returns size and err, or the entry in sizes and errs for a specific configuration.
type fakePayloadSizer struct {
	size  int
	err   error
	sizes map[string]int
	errs  map[string]error

	orgID  int64
	inputs [][]byte
}

func (f *fakePayloadSizer) PayloadSize(_ context.Context, orgID int64, serialized []byte) (int, error) {
	f.orgID = orgID
	f.inputs = append(f.inputs, serialized)
	if err, ok := f.errs[string(serialized)]; ok {
		return 0, err
	}
	if size, ok := f.sizes[string(serialized)]; ok {
		return size, nil
	}
	return f.size, f.err
}

// enableConfigSizeLimit turns on the alerting.configSizeLimit feature flag for the rest of the test.
func enableConfigSizeLimit(t *testing.T) {
	t.Helper()
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagAlertingConfigSizeLimit: {DefaultVariant: "on", Variants: map[string]any{"on": true}},
	})))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })
}

func TestValidateConfigSizeFeatureFlag(t *testing.T) {
	serialized := []byte(`{"some":"configuration"}`)
	provider := &fakeLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: 1}}}
	sizer := &fakePayloadSizer{size: 100}

	t.Run("skips the check without looking up limits when the flag is off", func(t *testing.T) {
		require.NoError(t, ValidateConfigSize(t.Context(), provider, sizer, nil, 1, serialized))
		require.Zero(t, provider.calls)
		require.Empty(t, sizer.inputs)
	})

	t.Run("rejects a configuration over the limit when the flag is on", func(t *testing.T) {
		enableConfigSizeLimit(t)
		err := ValidateConfigSize(t.Context(), provider, sizer, nil, 1, serialized)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.Equal(t, 1, provider.calls)
	})
}

func TestValidateConfigSize(t *testing.T) {
	enableConfigSizeLimit(t)
	serialized := []byte(`{"some":"configuration"}`)
	size := len(serialized)
	limit := size * 2
	limits := &fakeLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: limit}}}

	t.Run("rejects a payload over the limit", func(t *testing.T) {
		sizer := &fakePayloadSizer{size: limit + 1}
		err := ValidateConfigSize(t.Context(), limits, sizer, nil, 3, serialized)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.ErrorContains(t, err, fmt.Sprintf("estimated %d bytes, limit %d bytes", limit+1, limit))
		require.Equal(t, int64(3), sizer.orgID)
	})

	t.Run("returns the error when the payload cannot be estimated", func(t *testing.T) {
		estimateErr := errors.New("cannot build payload")
		err := ValidateConfigSize(t.Context(), limits, &fakePayloadSizer{err: estimateErr}, nil, 1, serialized)
		require.ErrorIs(t, err, estimateErr)
	})

	t.Run("skips the check with the no-op limits provider", func(t *testing.T) {
		sizer := &fakePayloadSizer{size: limit * 10}
		require.NoError(t, ValidateConfigSize(t.Context(), NoopLimitsProvider{}, sizer, nil, 1, serialized))
		require.Empty(t, sizer.inputs)
	})
}
