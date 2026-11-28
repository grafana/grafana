package migrator

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	apppluginV0 "github.com/grafana/grafana/pkg/apis/appplugin/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings"
	pluginsettingsservice "github.com/grafana/grafana/pkg/services/pluginsintegration/pluginsettings/service"
	"github.com/grafana/grafana/pkg/services/secrets/fakes"
	"github.com/grafana/grafana/pkg/storage/unified/migrations"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/testsuite"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestMain(m *testing.M) {
	testsuite.Run(m)
}

func TestIntegrationMigratePluginSettings(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	store := db.NewTestStore(t)
	secretsService := fakes.NewFakeSecretsService()
	legacy := pluginsettingsservice.ProvideService(store, secretsService)
	ctx := context.Background()
	for _, args := range []*pluginsettings.UpdateArgs{
		{OrgID: 1, PluginID: "alpha-app", Enabled: true, PluginVersion: "1.0.0",
			JSONData: map[string]any{"url": "http://x"}, SecureJSONData: map[string]string{"token": "secret", "cleared": ""}},
		{OrgID: 1, PluginID: "beta-app", Enabled: false},
		{OrgID: 1, PluginID: "grafana.legacy", Enabled: true}, // no settings API
		{OrgID: 2, PluginID: "alpha-app", Enabled: true},
	} {
		require.NoError(t, legacy.UpdatePluginSetting(ctx, args))
	}

	m := ProvidePluginSettingsMigrator(store)

	stream := &capturingStream{}
	require.NoError(t, m.MigratePluginSettings(ctx, 1, migrations.MigrateOptions{Namespace: "default", Progress: func(int, string) {}}, stream))

	require.Len(t, stream.requests, 2)

	byName := map[string]*apppluginV0.Settings{}
	for _, req := range stream.requests {
		require.Equal(t, apppluginV0.GROUP, req.Key.Group)
		require.Equal(t, apppluginV0.APP_RESOURCE_NAME, req.Key.Resource)
		require.Equal(t, "default", req.Key.Namespace)
		require.Equal(t, resourcepb.BulkRequest_ADDED, req.Action)
		obj := &apppluginV0.Settings{}
		require.NoError(t, json.Unmarshal(req.Value, obj))
		require.Equal(t, req.Key.Name, obj.Name)
		require.Equal(t, apppluginV0.GROUP+"/"+apppluginV0.VERSION, obj.APIVersion)
		require.Equal(t, "Settings", obj.Kind)
		require.NotEmpty(t, obj.UID)
		byName[obj.Name] = obj
	}

	alpha := byName["alpha-app"]
	require.True(t, alpha.Spec.Enabled)
	require.Equal(t, common.Unstructured{Object: map[string]any{"url": "http://x"}}, alpha.Spec.JsonData)
	require.Equal(t, "1.0.0", alpha.Annotations[pluginsettings.AnnoKeyPluginVersion])
	require.Nil(t, alpha.Secure, "secure values are copied after the migration")
	// Keys are listed by their stored bytes. The fake secrets service stores
	// plaintext, so the cleared value is empty here; encrypted, it is listed
	// and skipped when the values are copied.
	require.JSONEq(t, `["token"]`, alpha.Annotations[pluginsettings.AnnoKeyLegacySecrets])

	beta := byName["beta-app"]
	require.False(t, beta.Spec.Enabled)
	require.Nil(t, beta.Secure)
	require.Empty(t, beta.Annotations)

	// The count validator selects the same rows.
	var count int64
	require.NoError(t, store.WithDbSession(ctx, func(sess *db.Session) error {
		var err error
		count, err = sess.Table(Table).Where(Where, 1).Count()
		return err
	}))
	require.Equal(t, int64(len(stream.requests)), count)
}

type capturingStream struct {
	grpc.ClientStream
	requests []*resourcepb.BulkRequest
}

func (c *capturingStream) Send(req *resourcepb.BulkRequest) error {
	c.requests = append(c.requests, req)
	return nil
}

func (c *capturingStream) CloseAndRecv() (*resourcepb.BulkResponse, error) {
	return &resourcepb.BulkResponse{}, nil
}
