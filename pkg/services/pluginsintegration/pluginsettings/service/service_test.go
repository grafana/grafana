package service

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/services/secrets/fakes"
	secretsManager "github.com/grafana/grafana/pkg/services/secrets/manager"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/storage/legacysql"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestService_DecryptedValuesCache(t *testing.T) {
	t.Run("When plugin settings hasn't been updated, decrypted JSON should be fetched from cache", func(t *testing.T) {
		ctx := t.Context()

		secretsService := secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore())
		psService := ProvideService(nil, secretsService)

		encryptedJsonData, err := secretsService.EncryptJsonData(
			ctx,
			map[string]string{
				"password": "password",
			}, secrets.WithoutScope())
		require.NoError(t, err)

		ps := pluginsettings.DTO{
			ID:             1,
			JSONData:       map[string]any{},
			SecureJSONData: encryptedJsonData,
		}

		// Populate cache
		first := psService.DecryptedValues(t.Context(), &ps)
		require.Equal(t, map[string]string{"password": "password"}, first)

		// The same map is returned, so the values were not decrypted again.
		second := psService.DecryptedValues(t.Context(), &ps)
		require.Equal(t, reflect.ValueOf(first).Pointer(), reflect.ValueOf(second).Pointer())
	})

	t.Run("Decryption uses the request context and caches per namespace", func(t *testing.T) {
		secretsService := &namespaceRecordingSecrets{Service: secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore())}
		psService := ProvideService(nil, secretsService)

		encryptedJsonData, err := secretsService.EncryptJsonData(t.Context(), map[string]string{"password": "password"}, secrets.WithoutScope())
		require.NoError(t, err)
		// Row IDs repeat across tenants' databases, so the same ID and ciphertext
		// in another namespace must not share a cache entry.
		ps := pluginsettings.DTO{ID: 1, JSONData: map[string]any{}, SecureJSONData: encryptedJsonData}

		stack1 := request.WithNamespace(t.Context(), "stacks-1")
		stack2 := request.WithNamespace(t.Context(), "stacks-2")
		first := psService.DecryptedValues(stack1, &ps)
		other := psService.DecryptedValues(stack2, &ps)
		again := psService.DecryptedValues(stack1, &ps)

		require.Equal(t, map[string]string{"password": "password"}, other)
		require.NotEqual(t, reflect.ValueOf(first).Pointer(), reflect.ValueOf(other).Pointer())
		require.Equal(t, reflect.ValueOf(first).Pointer(), reflect.ValueOf(again).Pointer())
		require.Equal(t, []string{"stacks-1", "stacks-2"}, secretsService.namespaces)
	})

	t.Run("When secure JSON changes within the same updated time, encrypted JSON should not be fetched from cache", func(t *testing.T) {
		ctx := t.Context()

		secretsService := secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore())
		psService := ProvideService(nil, secretsService)

		encryptedJsonData, err := secretsService.EncryptJsonData(
			ctx,
			map[string]string{
				"password": "password",
			}, secrets.WithoutScope())
		require.NoError(t, err)

		updated := time.Unix(100, 0)
		ps := pluginsettings.DTO{
			ID:             1,
			JSONData:       map[string]any{},
			SecureJSONData: encryptedJsonData,
			Updated:        updated,
		}

		// Populate cache
		require.Equal(t, map[string]string{"password": "password"}, psService.DecryptedValues(t.Context(), &ps))

		// The database stores updated with second precision, so a second write in the
		// same second keeps the same updated time.
		encryptedJsonData, err = secretsService.EncryptJsonData(
			ctx,
			map[string]string{
				"password": "",
				"apiKey":   "new",
			}, secrets.WithoutScope())
		require.NoError(t, err)
		ps.SecureJSONData = encryptedJsonData

		require.Equal(t, map[string]string{"password": "", "apiKey": "new"}, psService.DecryptedValues(t.Context(), &ps))
	})

	t.Run("When plugin settings is updated, encrypted JSON should not be fetched from cache", func(t *testing.T) {
		ctx := context.Background()

		secretsService := secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore())
		psService := ProvideService(nil, secretsService)

		encryptedJsonData, err := secretsService.EncryptJsonData(
			ctx,
			map[string]string{
				"password": "password",
			}, secrets.WithoutScope())
		require.NoError(t, err)

		ps := pluginsettings.DTO{
			ID:             1,
			JSONData:       map[string]any{},
			SecureJSONData: encryptedJsonData,
		}

		// Populate cache
		password, ok := psService.DecryptedValues(t.Context(), &ps)["password"]
		require.Equal(t, "password", password)
		require.True(t, ok)

		encryptedJsonData, err = secretsService.EncryptJsonData(
			ctx,
			map[string]string{
				"password": "",
			}, secrets.WithoutScope())
		require.NoError(t, err)

		ps.SecureJSONData = encryptedJsonData
		ps.Updated = time.Now()

		password, ok = psService.DecryptedValues(t.Context(), &ps)["password"]
		require.Empty(t, password)
		require.True(t, ok)
	})
}

func TestService_UpdatePluginSetting_JSONDataSize(t *testing.T) {
	// A nil store proves the size check runs before any database access.
	psService := ProvideService(nil, secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore()))

	err := psService.UpdatePluginSetting(context.Background(), &pluginsettings.UpdateArgs{
		PluginID: "test-app",
		OrgID:    1,
		JSONData: map[string]any{"k": strings.Repeat("a", maxJSONDataBytes)},
	})
	require.ErrorIs(t, err, pluginsettings.ErrPluginSettingDataTooLarge)

	require.NoError(t, validateStoredSize("jsonData", map[string]any{"k": strings.Repeat("a", maxJSONDataBytes-len(`{"k":""}`))}))
}

func TestIntegrationUpdatePluginSetting_SecureJSONDataSize(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	psService := ProvideService(store, secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore()))
	large := map[string]string{"k": strings.Repeat("a", maxJSONDataBytes)}

	t.Run("rejects a new setting", func(t *testing.T) {
		err := psService.UpdatePluginSetting(context.Background(), &pluginsettings.UpdateArgs{PluginID: "new-app", OrgID: 1, SecureJSONData: large})
		require.ErrorIs(t, err, pluginsettings.ErrPluginSettingDataTooLarge)
		var e errutil.Error
		require.ErrorAs(t, err, &e)
		require.Equal(t, "Plugin secureJsonData is too large to store.", e.PublicMessage)
	})

	t.Run("rejects an update that is small but pushes the merged data over the limit", func(t *testing.T) {
		existing := pluginsettings.PluginSetting{
			OrgId:          1,
			PluginId:       "existing-app",
			SecureJsonData: map[string][]byte{"a": []byte(strings.Repeat("a", 40000))},
			Created:        time.Now(),
			Updated:        time.Now(),
		}
		require.NoError(t, store.WithTransactionalDbSession(context.Background(), func(sess *db.Session) error {
			_, err := sess.Insert(&existing)
			return err
		}))

		err := psService.UpdatePluginSetting(context.Background(), &pluginsettings.UpdateArgs{
			PluginID:       "existing-app",
			OrgID:          1,
			SecureJSONData: map[string]string{"b": strings.Repeat("b", 20000)},
		})
		require.ErrorIs(t, err, pluginsettings.ErrPluginSettingDataTooLarge)
	})
}

func TestIntegrationPluginSettings(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	secretsService := secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore())
	psService := ProvideService(store, secretsService)

	t.Run("Existing plugin settings", func(t *testing.T) {
		secureJsonData, err := secretsService.EncryptJsonData(context.Background(), map[string]string{"secureKey": "secureValue"}, secrets.WithoutScope())
		require.NoError(t, err)

		existing := pluginsettings.PluginSetting{
			OrgId:    1,
			PluginId: "existing",
			Enabled:  false,
			Pinned:   false,
			JsonData: map[string]any{
				"key": "value",
			},
			SecureJsonData: secureJsonData,
			PluginVersion:  "1.0.0",
			Created:        time.Now(),
			Updated:        time.Now(),
		}

		err = store.WithTransactionalDbSession(context.Background(), func(sess *db.Session) error {
			affectedRows, innerErr := sess.Insert(&existing)
			require.Equal(t, int64(1), affectedRows)
			return innerErr
		})

		require.NoError(t, err)
		require.Greater(t, existing.Id, int64(0))

		t.Run("GetPluginSettings with orgID=0 should return all existing plugin settings", func(t *testing.T) {
			pluginSettings, err := psService.GetPluginSettings(context.Background(), &pluginsettings.GetArgs{OrgID: 0})
			require.NoError(t, err)
			require.Len(t, pluginSettings, 1)
			ps := pluginSettings[0]
			require.Equal(t, existing.OrgId, ps.OrgID)
			require.Equal(t, existing.PluginId, ps.PluginID)
			require.False(t, ps.Enabled)
		})

		t.Run("GetPluginSettings with orgID=1 should return all existing plugin settings", func(t *testing.T) {
			pluginSettings, err := psService.GetPluginSettings(context.Background(), &pluginsettings.GetArgs{OrgID: 1})
			require.NoError(t, err)
			require.Len(t, pluginSettings, 1)
			ps := pluginSettings[0]
			require.Equal(t, existing.OrgId, ps.OrgID)
			require.Equal(t, existing.PluginId, ps.PluginID)
			require.False(t, ps.Enabled)
		})

		t.Run("GetPluginSettingById should return existing plugin settings", func(t *testing.T) {
			query := &pluginsettings.GetByPluginIDArgs{
				OrgID:    existing.OrgId,
				PluginID: existing.PluginId,
			}
			ps, err := psService.GetPluginSettingByPluginID(context.Background(), query)
			require.NoError(t, err)
			require.NotNil(t, ps)
			require.Equal(t, existing.OrgId, ps.OrgID)
			require.Equal(t, existing.PluginId, ps.PluginID)
			require.False(t, ps.Enabled)
			require.NotNil(t, ps.JSONData)
			require.Equal(t, existing.JsonData, ps.JSONData)
			require.NotNil(t, ps.SecureJSONData)
			require.Equal(t, existing.SecureJsonData, ps.SecureJSONData)
		})

		t.Run("UpdatePluginSetting should update existing plugin settings and publish PluginStateChangedEvent", func(t *testing.T) {
			var pluginStateChangedEvent *pluginsettings.PluginStateChangedEvent
			store.Bus().AddEventListener(func(_ context.Context, evt *pluginsettings.PluginStateChangedEvent) error {
				pluginStateChangedEvent = evt
				return nil
			})

			cmd := &pluginsettings.UpdateArgs{
				OrgID:         existing.OrgId,
				PluginID:      existing.PluginId,
				Enabled:       true,
				PluginVersion: "1.0.1",
				JSONData: map[string]any{
					"key2": "value2",
				},
				SecureJSONData: map[string]string{
					"secureKey":  "secureValue",
					"secureKey2": "secureValue2",
				},
			}
			err := psService.UpdatePluginSetting(context.Background(), cmd)

			require.NoError(t, err)
			require.NotNil(t, pluginStateChangedEvent)
			require.Equal(t, existing.OrgId, pluginStateChangedEvent.OrgId)
			require.Equal(t, existing.PluginId, pluginStateChangedEvent.PluginId)
			require.True(t, pluginStateChangedEvent.Enabled)

			err = psService.UpdatePluginSettingPluginVersion(context.Background(), &pluginsettings.UpdatePluginVersionArgs{
				OrgID:         cmd.OrgID,
				PluginID:      cmd.PluginID,
				PluginVersion: "1.0.2",
			})
			require.NoError(t, err)

			t.Run("GetPluginSettingById should return updated plugin settings", func(t *testing.T) {
				query := &pluginsettings.GetByPluginIDArgs{
					OrgID:    existing.OrgId,
					PluginID: existing.PluginId,
				}
				ps, err := psService.GetPluginSettingByPluginID(context.Background(), query)
				require.NoError(t, err)
				require.NotNil(t, ps)
				require.Equal(t, existing.OrgId, ps.OrgID)
				require.Equal(t, existing.PluginId, ps.PluginID)
				require.True(t, ps.Enabled)
				require.NotNil(t, ps.JSONData)
				require.Equal(t, cmd.JSONData, ps.JSONData)
				require.NotNil(t, ps.SecureJSONData)
				require.Equal(t, cmd.SecureJSONData, psService.DecryptedValues(t.Context(), ps))
				require.Equal(t, "1.0.2", ps.PluginVersion)
			})
		})
	})

	t.Run("UpdatePluginSetting removes secure keys set to an empty value", func(t *testing.T) {
		ctx := t.Context()
		storedKeys := func(t *testing.T, pluginID string) []string {
			t.Helper()
			ps, err := psService.GetPluginSettingByPluginID(ctx, &pluginsettings.GetByPluginIDArgs{OrgID: 1, PluginID: pluginID})
			require.NoError(t, err)
			keys := slices.Collect(maps.Keys(ps.SecureJSONData))
			slices.Sort(keys)
			return keys
		}

		// A new row leaves out keys with an empty value.
		require.NoError(t, psService.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{
			OrgID: 1, PluginID: "removal-app", Enabled: true,
			SecureJSONData: map[string]string{"a": "x", "b": "y", "c": ""},
		}))
		require.Equal(t, []string{"a", "b"}, storedKeys(t, "removal-app"))

		require.NoError(t, psService.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{
			OrgID: 1, PluginID: "removal-app", Enabled: true,
			SecureJSONData: map[string]string{"a": ""},
		}))
		require.Equal(t, []string{"b"}, storedKeys(t, "removal-app"))

		// Removing the last key must still write the column.
		require.NoError(t, psService.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{
			OrgID: 1, PluginID: "removal-app", Enabled: true,
			SecureJSONData: map[string]string{"b": ""},
		}))
		require.Empty(t, storedKeys(t, "removal-app"))
	})

	t.Run("UpdatePluginSetting without secure changes does not write secure_json_data", func(t *testing.T) {
		if store.GetDialect().DriverName() != migrator.SQLite {
			t.Skip("uses a SQLite trigger")
		}
		ctx := t.Context()
		require.NoError(t, psService.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{
			OrgID: 1, PluginID: "concurrent-app", Enabled: true,
			SecureJSONData: map[string]string{"a": "x"},
		}))

		// A save that writes the secure map it read could overwrite a secure value that
		// another request committed in the meantime. The trigger fails any such write.
		exec := func(ctx context.Context, sql string) {
			require.NoError(t, store.WithDbSession(ctx, func(sess *db.Session) error {
				_, err := sess.Exec(sql)
				return err
			}))
		}
		exec(ctx, `CREATE TRIGGER block_secure_write BEFORE UPDATE OF secure_json_data ON plugin_setting BEGIN SELECT RAISE(ABORT, 'secure_json_data written'); END`)
		// t.Context() is canceled before cleanups run.
		t.Cleanup(func() { exec(context.WithoutCancel(ctx), `DROP TRIGGER block_secure_write`) })

		require.NoError(t, psService.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{
			OrgID: 1, PluginID: "concurrent-app", Enabled: false, JSONData: map[string]any{"key": "value"},
		}))
		require.ErrorContains(t, psService.UpdatePluginSetting(ctx, &pluginsettings.UpdateArgs{
			OrgID: 1, PluginID: "concurrent-app", Enabled: false,
			SecureJSONData: map[string]string{"a": "y"},
		}), "secure_json_data written")
	})

	t.Run("Non-existing plugin settings", func(t *testing.T) {
		t.Run("UpdatePluginSetting should insert plugin settings and publish PluginStateChangedEvent", func(t *testing.T) {
			var pluginStateChangedEvent *pluginsettings.PluginStateChangedEvent
			store.Bus().AddEventListener(func(_ context.Context, evt *pluginsettings.PluginStateChangedEvent) error {
				pluginStateChangedEvent = evt
				return nil
			})

			cmd := &pluginsettings.UpdateArgs{
				PluginID:      "test",
				Enabled:       true,
				OrgID:         1,
				PluginVersion: "1.0.0",
				JSONData: map[string]any{
					"key": "value",
				},
				SecureJSONData: map[string]string{
					"secureKey": "secureValue",
				},
			}
			err := psService.UpdatePluginSetting(context.Background(), cmd)

			require.NoError(t, err)
			require.NotNil(t, pluginStateChangedEvent)
			require.Equal(t, cmd.OrgID, pluginStateChangedEvent.OrgId)
			require.Equal(t, cmd.PluginID, pluginStateChangedEvent.PluginId)
			require.True(t, pluginStateChangedEvent.Enabled)

			t.Run("GetPluginSettingById should return inserted plugin settings", func(t *testing.T) {
				query := &pluginsettings.GetByPluginIDArgs{
					OrgID:    cmd.OrgID,
					PluginID: cmd.PluginID,
				}
				ps, err := psService.GetPluginSettingByPluginID(context.Background(), query)
				require.NoError(t, err)
				require.NotNil(t, ps)
				require.Equal(t, cmd.OrgID, ps.OrgID)
				require.Equal(t, cmd.PluginID, ps.PluginID)
				require.True(t, ps.Enabled)
				require.NotNil(t, ps.JSONData)
				require.Equal(t, cmd.JSONData, ps.JSONData)
				require.NotNil(t, ps.SecureJSONData)
				require.Equal(t, cmd.PluginVersion, ps.PluginVersion)
			})
		})
	})
}

func TestNextUpdated(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	require.Equal(t, now, nextUpdated(now.Add(-time.Hour)), "a past write moves to the current second")
	require.Equal(t, now.Add(time.Second), nextUpdated(now), "a write in the same second moves past it")
	require.Equal(t, now.Add(time.Hour+time.Second), nextUpdated(now.Add(time.Hour)), "a write after a future time moves past it")
	require.Zero(t, nextUpdated(now.Add(-time.Hour)).Nanosecond(), "the column stores whole seconds")
}

func TestIntegrationUpdatePluginSetting_Conflicts(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	helper, err := legacysql.NewDatabaseProvider(store)(t.Context())
	require.NoError(t, err)
	psService := NewService(legacysql.NewDatabaseProvider(store), secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore()))

	update := func(t *testing.T, pluginID string, value string) {
		t.Helper()
		require.NoError(t, psService.UpdatePluginSetting(t.Context(), &pluginsettings.UpdateArgs{
			PluginID: pluginID,
			OrgID:    1,
			JSONData: map[string]any{"key": value},
		}))
	}
	get := func(t *testing.T, pluginID string) *pluginsettings.DTO {
		t.Helper()
		ps, err := psService.GetPluginSettingByPluginID(t.Context(), &pluginsettings.GetByPluginIDArgs{PluginID: pluginID, OrgID: 1})
		require.NoError(t, err)
		return ps
	}

	t.Run("each write in the same second advances updated", func(t *testing.T) {
		update(t, "rapid-app", "a")
		first := get(t, "rapid-app")
		update(t, "rapid-app", "b")
		update(t, "rapid-app", "c")
		last := get(t, "rapid-app")

		require.Equal(t, map[string]any{"key": "c"}, last.JSONData)
		require.True(t, last.Updated.After(first.Updated), "updated %s must be after %s", last.Updated, first.Updated)
	})

	t.Run("an update of a row changed after it was read is a conflict", func(t *testing.T) {
		update(t, "raced-app", "first")
		stored := get(t, "raced-app")
		// A second writer commits after the first one read the row.
		update(t, "raced-app", "second")

		err := store.WithTransactionalDbSession(t.Context(), func(sess *db.Session) error {
			return updateReadPluginSetting(sess, helper, &pluginsettings.PluginSetting{
				Id:       stored.ID,
				OrgId:    1,
				PluginId: "raced-app",
				JsonData: map[string]any{"key": "lost"},
			}, stored.Updated, false)
		})
		require.ErrorIs(t, err, pluginsettings.ErrPluginSettingConflict)
		require.Equal(t, map[string]any{"key": "second"}, get(t, "raced-app").JSONData, "the later write is kept")
	})

	t.Run("an insert of a setting created after the read is a conflict", func(t *testing.T) {
		update(t, "created-app", "first")

		err := store.WithTransactionalDbSession(t.Context(), func(sess *db.Session) error {
			now := time.Now()
			return insertPluginSetting(sess, helper, &pluginsettings.PluginSetting{
				OrgId:    1,
				PluginId: "created-app",
				JsonData: map[string]any{"key": "lost"},
				Created:  now,
				Updated:  now,
			})
		})
		require.ErrorIs(t, err, pluginsettings.ErrPluginSettingConflict)
		require.Equal(t, map[string]any{"key": "first"}, get(t, "created-app").JSONData)
	})

	t.Run("an update keeps enabled false and existing secure values", func(t *testing.T) {
		require.NoError(t, psService.UpdatePluginSetting(t.Context(), &pluginsettings.UpdateArgs{
			PluginID:       "toggled-app",
			OrgID:          1,
			Enabled:        true,
			SecureJSONData: map[string]string{"kept": "secret"},
		}))
		require.NoError(t, psService.UpdatePluginSetting(t.Context(), &pluginsettings.UpdateArgs{
			PluginID: "toggled-app",
			OrgID:    1,
			Enabled:  false,
			JSONData: map[string]any{"key": "value"},
		}))

		ps := get(t, "toggled-app")
		require.False(t, ps.Enabled)
		require.Equal(t, map[string]string{"kept": "secret"}, psService.DecryptedValues(t.Context(), ps))
	})

	t.Run("an update without json data or a plugin version keeps the stored ones", func(t *testing.T) {
		require.NoError(t, psService.UpdatePluginSetting(t.Context(), &pluginsettings.UpdateArgs{
			PluginID:      "versioned-app",
			OrgID:         1,
			PluginVersion: "1.2.3",
			JSONData:      map[string]any{"key": "value"},
		}))
		require.NoError(t, psService.UpdatePluginSetting(t.Context(), &pluginsettings.UpdateArgs{
			PluginID: "versioned-app",
			OrgID:    1,
			Enabled:  true,
		}))

		ps := get(t, "versioned-app")
		require.True(t, ps.Enabled)
		require.Equal(t, "1.2.3", ps.PluginVersion)
		require.Equal(t, map[string]any{"key": "value"}, ps.JSONData)
	})
}

func TestIntegrationPluginSettings_ProviderTable(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	// Every query must use the provider's table name: a name with no table fails them all.
	store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	provider := func(context.Context) (*legacysql.LegacyDatabaseHelper, error) {
		return &legacysql.LegacyDatabaseHelper{DB: store, Table: func(n string) string { return "missing_" + n }}, nil
	}
	psService := NewService(provider, secretsManager.SetupTestService(t, fakes.NewFakeSecretsStore()))

	require.Error(t, psService.UpdatePluginSetting(t.Context(), &pluginsettings.UpdateArgs{PluginID: "table-app", OrgID: 1}))
	_, err := psService.GetPluginSettingByPluginID(t.Context(), &pluginsettings.GetByPluginIDArgs{PluginID: "table-app", OrgID: 1})
	require.Error(t, err)
	require.NotErrorIs(t, err, pluginsettings.ErrPluginSettingNotFound)
	_, err = psService.GetPluginSettings(t.Context(), &pluginsettings.GetArgs{OrgID: 1})
	require.Error(t, err)
	require.Error(t, psService.UpdatePluginSettingPluginVersion(t.Context(), &pluginsettings.UpdatePluginVersionArgs{PluginID: "table-app", OrgID: 1, PluginVersion: "2.0.0"}))
}

// namespaceRecordingSecrets records the namespace of each decryption.
type namespaceRecordingSecrets struct {
	secrets.Service //nolint:staticcheck // SA1019: the service under test uses legacy envelope encryption
	namespaces      []string
}

func (s *namespaceRecordingSecrets) DecryptJsonData(ctx context.Context, data map[string][]byte) (map[string]string, error) {
	s.namespaces = append(s.namespaces, request.NamespaceValue(ctx))
	return s.Service.DecryptJsonData(ctx, data)
}
