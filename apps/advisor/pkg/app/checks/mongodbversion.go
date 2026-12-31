package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/services/datasources"
)

// The MongoDB plugin only frames the returned document's fields when the query type is
// "query", and it only exposes buildInfo through its diagnostic-command syntax.
// Exported so that getters reaching the plugin by other routes send the same query.
const (
	MongoDBBuildInfoRefID     = "advisor-mongodb-version"
	MongoDBBuildInfoQueryType = "query"
	MongoDBBuildInfoCommand   = "db.buildInfo()"
)

// MongoDBVersionGetterImpl implements MongoDBVersionGetter by running a buildInfo query
// through the data source plugin.
type MongoDBVersionGetterImpl struct {
	PluginContextProvider PluginContextProvider
	PluginClient          plugins.Client
}

func (g *MongoDBVersionGetterImpl) GetMongoDBVersion(ctx context.Context, ds *datasources.DataSource) (string, error) {
	requester, err := identity.GetRequester(ctx)
	if err != nil {
		return "", err
	}
	pCtx, err := g.PluginContextProvider.GetWithDataSource(ctx, ds.Type, requester, ds)
	if err != nil {
		return "", skipIfPluginNotRegistered(err)
	}
	queryJSON, err := json.Marshal(map[string]string{"query": MongoDBBuildInfoCommand})
	if err != nil {
		return "", err
	}
	resp, err := g.PluginClient.QueryData(ctx, &backend.QueryDataRequest{
		PluginContext: pCtx,
		Headers:       map[string]string{},
		Queries: []backend.DataQuery{{
			RefID:     MongoDBBuildInfoRefID,
			QueryType: MongoDBBuildInfoQueryType,
			JSON:      queryJSON,
		}},
	})
	if err != nil {
		return "", skipIfPluginNotRegistered(err)
	}
	return MongoDBVersionFromResponse(resp)
}

// A missing plugin is reported by the missing-plugin step, not as an unknown server version.
func skipIfPluginNotRegistered(err error) error {
	if errors.Is(err, plugins.ErrPluginNotRegistered) {
		return fmt.Errorf("%w: %w", ErrMongoDBVersionCheckSkipped, err)
	}
	return err
}

// MongoDBVersionFromResponse returns the server version from the response to the
// buildInfo query identified by MongoDBBuildInfoRefID.
func MongoDBVersionFromResponse(resp *backend.QueryDataResponse) (string, error) {
	if resp == nil {
		return "", errors.New("empty query response")
	}
	dr, ok := resp.Responses[MongoDBBuildInfoRefID]
	if !ok {
		return "", errors.New("query response is missing the buildInfo result")
	}
	if dr.Error != nil {
		return "", dr.Error
	}
	return versionFromFrames(dr.Frames)
}

func versionFromFrames(frames data.Frames) (string, error) {
	for _, frame := range frames {
		if frame == nil {
			continue
		}
		for _, field := range frame.Fields {
			if field.Name != "version" || field.Len() == 0 {
				continue
			}
			switch v := field.At(0).(type) {
			case string:
				if v != "" {
					return v, nil
				}
			case *string:
				if v != nil && *v != "" {
					return *v, nil
				}
			}
		}
	}
	return "", errors.New("buildInfo result has no version field")
}
