package checks

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMongoDBVersionGetterImpl(t *testing.T) {
	ctx := identity.WithRequester(t.Context(), &user.SignedInUser{})
	ds := &datasources.DataSource{UID: "mongo-uid", Type: "grafana-mongodb-datasource"}
	version := "6.0.14"
	responseWith := func(dr backend.DataResponse) *backend.QueryDataResponse {
		return &backend.QueryDataResponse{Responses: backend.Responses{MongoDBBuildInfoRefID: dr}}
	}

	t.Run("sends a buildInfo query of type query", func(t *testing.T) {
		client := &mockQueryDataClient{res: responseWith(backend.DataResponse{
			Frames: data.Frames{data.NewFrame("", data.NewField("version", nil, []*string{&version}))},
		})}
		g := &MongoDBVersionGetterImpl{PluginContextProvider: &mockPluginContextProvider{}, PluginClient: client}

		got, err := g.GetMongoDBVersion(ctx, ds)
		require.NoError(t, err)
		assert.Equal(t, "6.0.14", got)
		require.Len(t, client.req.Queries, 1)
		assert.Equal(t, MongoDBBuildInfoRefID, client.req.Queries[0].RefID)
		assert.Equal(t, "query", client.req.Queries[0].QueryType)
		assert.JSONEq(t, `{"query":"db.buildInfo()"}`, string(client.req.Queries[0].JSON))
	})

	t.Run("reads a non-nullable version field", func(t *testing.T) {
		client := &mockQueryDataClient{res: responseWith(backend.DataResponse{
			Frames: data.Frames{data.NewFrame("", data.NewField("version", nil, []string{"7.0.5"}))},
		})}
		g := &MongoDBVersionGetterImpl{PluginContextProvider: &mockPluginContextProvider{}, PluginClient: client}

		got, err := g.GetMongoDBVersion(ctx, ds)
		require.NoError(t, err)
		assert.Equal(t, "7.0.5", got)
	})

	errorCases := map[string]*mockQueryDataClient{
		"client error":        {err: errors.New("boom")},
		"nil response":        {},
		"missing ref id":      {res: &backend.QueryDataResponse{Responses: backend.Responses{}}},
		"data response error": {res: responseWith(backend.DataResponse{Error: errors.New("bad query")})},
		"no version field": {res: responseWith(backend.DataResponse{
			Frames: data.Frames{data.NewFrame("", data.NewField("gitVersion", nil, []string{"abc"}))},
		})},
		"empty version": {res: responseWith(backend.DataResponse{
			Frames: data.Frames{data.NewFrame("", data.NewField("version", nil, []*string{nil}))},
		})},
	}
	for name, client := range errorCases {
		t.Run("returns an error on "+name, func(t *testing.T) {
			g := &MongoDBVersionGetterImpl{PluginContextProvider: &mockPluginContextProvider{}, PluginClient: client}
			_, err := g.GetMongoDBVersion(ctx, ds)
			assert.Error(t, err)
			assert.NotErrorIs(t, err, ErrMongoDBVersionCheckSkipped)
		})
	}

	t.Run("skips when the plugin is not registered", func(t *testing.T) {
		for name, g := range map[string]*MongoDBVersionGetterImpl{
			"plugin context": {
				PluginContextProvider: &mockPluginContextProvider{err: plugins.ErrPluginNotRegistered},
				PluginClient:          &mockQueryDataClient{},
			},
			"plugin client": {
				PluginContextProvider: &mockPluginContextProvider{},
				PluginClient:          &mockQueryDataClient{err: plugins.ErrPluginNotRegistered},
			},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := g.GetMongoDBVersion(ctx, ds)
				assert.ErrorIs(t, err, ErrMongoDBVersionCheckSkipped)
				assert.ErrorIs(t, err, plugins.ErrPluginNotRegistered)
			})
		}
	})

	t.Run("returns an error when the plugin context can't be built", func(t *testing.T) {
		g := &MongoDBVersionGetterImpl{
			PluginContextProvider: &mockPluginContextProvider{err: errors.New("no plugin")},
			PluginClient:          &mockQueryDataClient{},
		}
		_, err := g.GetMongoDBVersion(ctx, ds)
		assert.Error(t, err)
	})
}

type mockPluginContextProvider struct {
	err error
}

func (m *mockPluginContextProvider) GetWithDataSource(context.Context, string, identity.Requester, *datasources.DataSource) (backend.PluginContext, error) {
	return backend.PluginContext{}, m.err
}

type mockQueryDataClient struct {
	plugins.Client

	req *backend.QueryDataRequest
	res *backend.QueryDataResponse
	err error
}

func (m *mockQueryDataClient) QueryData(_ context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	m.req = req
	return m.res, m.err
}
