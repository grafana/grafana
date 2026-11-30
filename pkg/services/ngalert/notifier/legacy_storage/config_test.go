package legacy_storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
		require.Equal(t, []byte(defaultConfig), revision.stored)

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
		require.NoError(t, ValidateConfigSize(t.Context(), provider, sizer, nil, 1, serialized, nil))
		require.Zero(t, provider.calls)
		require.Empty(t, sizer.inputs)
	})

	t.Run("rejects a configuration over the limit when the flag is on", func(t *testing.T) {
		enableConfigSizeLimit(t)
		err := ValidateConfigSize(t.Context(), provider, sizer, nil, 1, serialized, nil)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.Equal(t, 1, provider.calls)
	})
}

func TestValidateConfigSize(t *testing.T) {
	enableConfigSizeLimit(t)
	serialized := []byte(`{"some":"configuration"}`)
	stored := []byte(`{"stored":"configuration"}`)
	size := len(serialized)
	limit := size * 2
	limits := &fakeLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: limit}}}

	t.Run("rejects a payload over the limit that grows the configuration", func(t *testing.T) {
		sizer := &fakePayloadSizer{sizes: map[string]int{string(serialized): limit + 2, string(stored): limit + 1}}
		err := ValidateConfigSize(t.Context(), limits, sizer, nil, 3, serialized, stored)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.Equal(t, int64(3), sizer.orgID)
	})

	t.Run("allows a payload over the limit that shrinks the configuration", func(t *testing.T) {
		sizer := &fakePayloadSizer{sizes: map[string]int{string(serialized): limit + 1, string(stored): limit + 2}}
		require.NoError(t, ValidateConfigSize(t.Context(), limits, sizer, nil, 1, serialized, stored))
	})

	t.Run("rejects a payload over the limit when the stored configuration is unknown", func(t *testing.T) {
		sizer := &fakePayloadSizer{size: limit + 1}
		err := ValidateConfigSize(t.Context(), limits, sizer, nil, 1, serialized, nil)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.Len(t, sizer.inputs, 1)
	})

	t.Run("skips the check with the no-op limits provider", func(t *testing.T) {
		sizer := &fakePayloadSizer{size: limit * 10}
		require.NoError(t, ValidateConfigSize(t.Context(), NoopLimitsProvider{}, sizer, nil, 1, serialized, nil))
		require.Empty(t, sizer.inputs)
	})

	t.Run("measures the stored size with the stored size sizer", func(t *testing.T) {
		require.NoError(t, ValidateConfigSize(t.Context(), limits, StoredSizeSizer{}, nil, 1, serialized, nil))

		small := &fakeLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: size - 1}}}
		err := ValidateConfigSize(t.Context(), small, StoredSizeSizer{}, nil, 1, serialized, nil)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.ErrorContains(t, err, fmt.Sprintf("estimated %d bytes", size))
	})
}

func TestAlertmanagerConfigStoreDefaults(t *testing.T) {
	sut := NewAlertmanagerConfigStore(&MockAMConfigStore{}, newFakeCrypto(), featuremgmt.WithFeatures())
	require.Equal(t, NoopLimitsProvider{}, sut.limits, "a store without a limits provider must not validate size")
	require.Equal(t, StoredSizeSizer{}, sut.sizer, "a store without a payload sizer must measure the stored configuration")
}

func TestAlertmanagerConfigStoreSaveSizeLimit(t *testing.T) {
	enableConfigSizeLimit(t)
	orgID := int64(1)

	dbCfg := store.AMConfigDB{}
	require.NoError(t, json.Unmarshal([]byte(defaultConfig), &dbCfg))
	cfg := *v1.ToModel(&dbCfg)
	serialized, err := SerializeAlertmanagerConfig(cfg)
	require.NoError(t, err)
	size := len(serialized)

	configLimit := func(maxBytes int) *client.TenantLimits {
		return &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: maxBytes}}
	}

	// Stored configurations that are smaller, equal and larger than the one being saved.
	smaller := []byte("{}")
	equal := []byte(strings.Repeat("x", size))
	larger := []byte(strings.Repeat("x", size+10))
	estimateErr := errors.New("cannot build payload")

	testCases := []struct {
		name        string
		provider    LimitsProvider
		sizer       *fakePayloadSizer
		stored      []byte
		expectErr   bool
		expectSize  int
		expectLimit int
		// expectErrIs is set when the write is rejected with an error other than the size error.
		expectErrIs error
		// expectSizerCalls is checked only when sizer is set.
		expectSizerCalls int
	}{
		{
			name:     "saves when under the limit",
			provider: &fakeLimitsProvider{limits: configLimit(size * 2)},
		},
		{
			name:     "saves when exactly at the limit",
			provider: &fakeLimitsProvider{limits: configLimit(size)},
		},
		{
			name:        "rejects when over the limit and growing",
			provider:    &fakeLimitsProvider{limits: configLimit(size - 1)},
			stored:      smaller,
			expectErr:   true,
			expectSize:  size,
			expectLimit: size - 1,
		},
		{
			name:     "saves when over the limit but not growing",
			provider: &fakeLimitsProvider{limits: configLimit(size - 1)},
			stored:   equal,
		},
		{
			name:     "saves when over the limit but shrinking",
			provider: &fakeLimitsProvider{limits: configLimit(size - 1)},
			stored:   larger,
		},
		{
			name:        "rejects when over the limit and the stored configuration is unknown",
			provider:    &fakeLimitsProvider{limits: configLimit(size - 1)},
			expectErr:   true,
			expectSize:  size,
			expectLimit: size - 1,
		},
		{
			name:     "rejects when the payload is over the limit and grows, although the stored config is not over",
			provider: &fakeLimitsProvider{limits: configLimit(size * 2)},
			sizer: &fakePayloadSizer{sizes: map[string]int{
				string(serialized): size*2 + 1,
				string(larger):     size,
			}},
			stored:           larger,
			expectErr:        true,
			expectSize:       size*2 + 1,
			expectLimit:      size * 2,
			expectSizerCalls: 2,
		},
		{
			name:             "saves when the payload is under the limit, without measuring the stored configuration",
			provider:         &fakeLimitsProvider{limits: configLimit(size * 2)},
			sizer:            &fakePayloadSizer{size: size * 2},
			stored:           smaller,
			expectSizerCalls: 1,
		},
		{
			name:     "saves when the payload is over the limit but smaller than the stored payload",
			provider: &fakeLimitsProvider{limits: configLimit(size * 2)},
			sizer: &fakePayloadSizer{sizes: map[string]int{
				string(serialized): size*2 + 1,
				string(smaller):    size * 3,
			}},
			stored:           smaller,
			expectSizerCalls: 2,
		},
		{
			name:             "saves when the payload is over the limit and equal to the stored payload",
			provider:         &fakeLimitsProvider{limits: configLimit(size * 2)},
			sizer:            &fakePayloadSizer{size: size*2 + 1},
			stored:           smaller,
			expectSizerCalls: 2,
		},
		{
			name:             "rejects when the configuration being saved cannot be estimated",
			provider:         &fakeLimitsProvider{limits: configLimit(size - 1)},
			sizer:            &fakePayloadSizer{err: estimateErr},
			stored:           smaller,
			expectErrIs:      estimateErr,
			expectSizerCalls: 1,
		},
		{
			name:     "rejects when the payload is over the limit and the stored configuration cannot be estimated",
			provider: &fakeLimitsProvider{limits: configLimit(size * 2)},
			sizer: &fakePayloadSizer{
				sizes: map[string]int{string(serialized): size * 3},
				errs:  map[string]error{string(larger): estimateErr},
			},
			stored:           larger,
			expectErrIs:      estimateErr,
			expectSizerCalls: 2,
		},
		{
			name:     "does not measure the payload without a config limit",
			provider: &fakeLimitsProvider{limits: configLimit(0)},
			sizer:    &fakePayloadSizer{size: size * 10},
		},
		{
			name:     "saves when the limit is 0",
			provider: &fakeLimitsProvider{limits: configLimit(0)},
		},
		{
			name:     "saves when config limits are missing",
			provider: &fakeLimitsProvider{limits: &client.TenantLimits{}},
		},
		{
			name:     "saves when limits are nil",
			provider: &fakeLimitsProvider{},
		},
		{
			name:     "saves when the provider fails",
			provider: &fakeLimitsProvider{err: errors.New("limits unavailable")},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			storeMock := &MockAMConfigStore{}
			sut := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures()).WithLimitsProvider(tc.provider)
			if tc.sizer != nil {
				sut = sut.WithPayloadSizer(tc.sizer)
			}
			storeMock.EXPECT().UpdateAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(nil).Maybe()

			storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, orgID).Return(&models.AlertConfiguration{AlertmanagerConfiguration: defaultConfig}, nil)
			revision, err := sut.Get(context.Background(), orgID)
			require.NoError(t, err)
			c := cfg
			revision.Config = &c
			revision.stored = tc.stored
			err = sut.Save(context.Background(), revision, orgID)

			if tc.sizer != nil {
				require.Len(t, tc.sizer.inputs, tc.expectSizerCalls)
				if tc.expectSizerCalls > 0 {
					require.Equal(t, orgID, tc.sizer.orgID)
					require.Equal(t, serialized, tc.sizer.inputs[0], "the sizer must first receive the configuration being saved")
				}
				if tc.expectSizerCalls > 1 {
					require.Equal(t, tc.stored, tc.sizer.inputs[1], "the sizer must then receive the stored configuration")
				}
			}
			if tc.expectErrIs != nil {
				require.ErrorIs(t, err, tc.expectErrIs)
				storeMock.AssertNotCalled(t, "UpdateAlertmanagerConfiguration", mock.Anything, mock.Anything)
				return
			}
			if tc.expectErr {
				require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "expected ErrAlertmanagerConfigSizeExceeded but got %v", err)
				require.ErrorContains(t, err, fmt.Sprintf("estimated %d bytes, limit %d bytes", tc.expectSize, tc.expectLimit))
				storeMock.AssertNotCalled(t, "UpdateAlertmanagerConfiguration", mock.Anything, mock.Anything)
				return
			}
			require.NoError(t, err)
			storeMock.AssertCalled(t, "UpdateAlertmanagerConfiguration", mock.Anything, mock.Anything)
		})
	}
}

func TestAlertmanagerConfigStoreFetchesLimitsOnSave(t *testing.T) {
	enableConfigSizeLimit(t)
	orgID := int64(1)
	dbCfg := store.AMConfigDB{}
	require.NoError(t, json.Unmarshal([]byte(defaultConfig), &dbCfg))
	cfg := *v1.ToModel(&dbCfg)

	provider := &fakeLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: 1}}}
	storeMock := &MockAMConfigStore{}
	storeMock.EXPECT().GetLatestAlertmanagerConfiguration(mock.Anything, orgID).Return(&models.AlertConfiguration{AlertmanagerConfiguration: defaultConfig}, nil)
	storeMock.EXPECT().UpdateAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(nil).Maybe()
	sut := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures()).WithLimitsProvider(provider)

	revision, err := sut.Get(context.Background(), orgID)
	require.NoError(t, err)
	require.Zero(t, provider.calls, "Get must not look up limits, since reads do not need them")

	t.Run("each Save looks up limits", func(t *testing.T) {
		c := cfg
		revision.Config = &c
		revision.stored = []byte("{}")
		err := sut.Save(context.Background(), revision, orgID)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.Equal(t, 1, provider.calls)

		err = sut.Save(context.Background(), revision, orgID)
		require.Truef(t, ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "got %v", err)
		require.Equal(t, 2, provider.calls)
	})

	t.Run("Save does not validate size with the default limits provider", func(t *testing.T) {
		storeMock := &MockAMConfigStore{}
		storeMock.EXPECT().UpdateAlertmanagerConfiguration(mock.Anything, mock.Anything).Return(nil)
		sut := NewAlertmanagerConfigStore(storeMock, newFakeCrypto(), featuremgmt.WithFeatures())
		c := cfg
		require.NoError(t, sut.Save(context.Background(), &ConfigRevision{Config: &c}, orgID))
	})
}
