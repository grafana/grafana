package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	sdkdata "github.com/grafana/grafana-plugin-sdk-go/data"
	data "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
	"github.com/grafana/grafana-plugin-sdk-go/genproto/pluginv2"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	dsV0 "github.com/grafana/grafana/pkg/apis/datasource/v0alpha1"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/backendplugin/chunked"
	"github.com/grafana/grafana/pkg/registry/apis/query/clientapi"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/datasources"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/adapters"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/plugincontext"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tsdb/grafanads"
	"github.com/open-feature/go-sdk/openfeature"
)

type pluginClient struct {
	pluginClient plugins.Client
	pCtxProvider *plugincontext.Provider
	ac           accesscontrol.AccessControl
}

type pluginRegistry struct {
	pluginsMu     sync.Mutex
	plugins       *dsV0.DataSourceApiServerList
	apis          map[string]schema.GroupVersion
	groupToPlugin map[string]string
	pluginStore   pluginstore.Store

	// called on demand
	dataSourcesService datasources.DataSourceService
}

var _ clientapi.QueryDataClient = (*pluginClient)(nil)
var _ dsV0.DataSourceApiServerRegistry = (*pluginRegistry)(nil)

var k8sForbiddenError error = &apierrors.StatusError{
	ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    http.StatusForbidden,
		Message: "Access denied to the data source",
	},
}

var k8sNotFoundError error = &apierrors.StatusError{
	ErrStatus: metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    http.StatusNotFound,
		Message: "Data source not found",
	},
}

// NewQueryClientForPluginClient creates a client that delegates to the internal plugins.Client stack
func newQueryClientForPluginClient(p plugins.Client, ctx *plugincontext.Provider, accessControl accesscontrol.AccessControl) clientapi.QueryDataClient {
	return &pluginClient{
		pluginClient: p,
		pCtxProvider: ctx,
		ac:           accessControl,
	}
}

func NewDataSourceRegistryFromStore(pluginStore pluginstore.Store,
	dataSourcesService datasources.DataSourceService,
) dsV0.DataSourceApiServerRegistry {
	return &pluginRegistry{
		pluginStore:        pluginStore,
		dataSourcesService: dataSourcesService,
	}
}

func (d *pluginClient) CanQueryDataSource(ctx context.Context, uid string) (bool, error) {
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return false, err
	}

	requiredScope := "datasources:uid:" + uid
	evaluate := accesscontrol.EvalPermission(datasources.ActionQuery, requiredScope)
	return d.ac.Evaluate(ctx, user, evaluate)
}

// this handles the special `--grafana--` data source
func getGrafanaDataSourceSettings(ctx context.Context) (*backend.DataSourceInstanceSettings, error) {
	user, err := identity.GetRequester(ctx)
	if err != nil {
		return nil, err
	}

	ds := grafanads.DataSourceModel(user.GetOrgID())

	decryptFunc := func(ds *datasources.DataSource) (map[string]string, error) {
		// we do not need to handle any secrets
		return nil, nil
	}

	return adapters.ModelToInstanceSettings(ds, decryptFunc)
}

// pluginRequest checks that the user can query the data source, and builds the plugin request for the queries.
func (d *pluginClient) pluginRequest(ctx context.Context, req data.QueryDataRequest) (backend.PluginContext, []backend.DataQuery, error) {
	queries, dsRef, err := data.ToDataSourceQueries(req)
	if err != nil {
		return backend.PluginContext{}, nil, err
	}
	if dsRef == nil {
		return backend.PluginContext{}, nil, fmt.Errorf("expected single datasource request")
	}

	canQuery, err := d.CanQueryDataSource(ctx, dsRef.UID)
	if err != nil {
		return backend.PluginContext{}, nil, err
	}

	if !canQuery {
		return backend.PluginContext{}, nil, k8sForbiddenError
	}

	var settings *backend.DataSourceInstanceSettings

	// we need to special-case the "--grafana--" data source
	if dsRef.UID == grafanads.DatasourceUID {
		settings, err = getGrafanaDataSourceSettings(ctx)
	} else {
		// NOTE: this depends on uid unique across datasources
		settings, err = d.pCtxProvider.GetDataSourceInstanceSettings(ctx, dsRef.UID)
	}

	if err != nil {
		// there is no better way to differentiate between plugin-not-found and other-error
		if errors.Is(err, datasources.ErrDataSourceNotFound) {
			return backend.PluginContext{}, nil, k8sNotFoundError
		}
		return backend.PluginContext{}, nil, err
	}

	pCtx, err := d.pCtxProvider.PluginContextForDataSource(ctx, settings)
	if err != nil {
		return backend.PluginContext{}, nil, err
	}
	return pCtx, queries, nil
}

func (d *pluginClient) QueryData(ctx context.Context, req data.QueryDataRequest) (*backend.QueryDataResponse, error) {
	pCtx, queries, err := d.pluginRequest(ctx, req)
	if err != nil {
		return nil, err
	}

	return d.pluginClient.QueryData(ctx, &backend.QueryDataRequest{
		PluginContext: pCtx,
		Queries:       queries,
		// Incoming HTTP headers, copied by the plugin middlewares, win over these.
		Headers: clientapi.RequestHeaders(ctx),
	})
}

// QueryChunkedData implements [clientapi.QueryDataClient]. The plugin client hands the records of the plugin
// to the sink as it receives them. A plugin that does not implement chunked queries is still answered by the SDK, which
// runs the regular query and converts its response into records.
func (d *pluginClient) QueryChunkedData(ctx context.Context, req data.QueryDataRequest, sink chunked.RawChunkReceiver) error {
	// Streaming the records of the plugin, as the datasource API server does for its own chunked responses, is behind
	// a flag. Otherwise run the regular query and convert the response into records.
	if !openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagDatasourcesChunkedQueryStreaming, false, openfeature.TransactionContext(ctx)) {
		rsp, err := d.QueryData(ctx, req)
		if err != nil {
			return err
		}
		return chunked.SendResponse(rsp, sink)
	}

	pCtx, queries, err := d.pluginRequest(ctx, req)
	if err != nil {
		return err
	}

	return d.pluginClient.QueryChunkedData(ctx, &backend.QueryChunkedDataRequest{
		PluginContext: pCtx,
		Queries:       queries,
		Headers:       clientapi.RequestHeaders(ctx),
		Format:        backend.DataFrameFormat_JSON, // encode directly in the plugin, as the data source API server does
	}, receiverWriter{sink})
}

// receiverWriter lets a [chunked.RawChunkReceiver] be the writer of a chunked plugin query. The plugin client passes
// the records of the plugin on without decoding them when its writer is a receiver. The typed methods are for
// middlewares, which can reject one query with an error.
type receiverWriter struct {
	chunked.RawChunkReceiver
}

var _ backend.ChunkedDataWriter = receiverWriter{}

// WriteError implements [backend.ChunkedDataWriter].
func (w receiverWriter) WriteError(_ context.Context, refID string, status backend.Status, err error) error {
	chunk := &pluginv2.QueryChunkedDataResponse{
		RefId:  refID,
		Status: int32(status), //nolint:gosec // HTTP status codes fit in int32
	}
	if err != nil {
		chunk.Error = err.Error()
		chunk.ErrorSource = string(backend.ErrorSourceFromError(err))
	}
	return w.OnChunk(chunk)
}

// WriteFrame implements [backend.ChunkedDataWriter]. Frames reach the receiver as records, never as typed frames.
func (w receiverWriter) WriteFrame(context.Context, string, string, *sdkdata.Frame) error {
	return errors.New("receiverWriter does not support WriteFrame")
}

// GetDatasourceAPI implements DataSourceRegistry.
func (d *pluginRegistry) GetDatasourceGroupVersion(pluginId string) (schema.GroupVersion, error) {
	d.pluginsMu.Lock()
	defer d.pluginsMu.Unlock()

	if d.plugins == nil {
		err := d.updatePlugins()
		if err != nil {
			return schema.GroupVersion{}, err
		}
	}

	var err error
	gv, ok := d.apis[pluginId]
	if !ok {
		err = fmt.Errorf("no API found for id: %s", pluginId)
	}
	return gv, err
}

// GetDatasourcePlugins no namespace? everything that is available
func (d *pluginRegistry) GetDatasourceApiServers(ctx context.Context) (*dsV0.DataSourceApiServerList, error) {
	d.pluginsMu.Lock()
	defer d.pluginsMu.Unlock()

	if d.plugins == nil {
		err := d.updatePlugins()
		if err != nil {
			return nil, err
		}
	}

	return d.plugins, nil
}

// This should be called when plugins change
func (d *pluginRegistry) updatePlugins() error {
	groupToPlugin := map[string]string{}
	apis := map[string]schema.GroupVersion{}
	result := &dsV0.DataSourceApiServerList{
		ListMeta: metav1.ListMeta{
			ResourceVersion: fmt.Sprintf("%d", time.Now().UnixMilli()),
		},
	}

	// TODO? only backend plugins
	for _, dsp := range d.pluginStore.Plugins(context.Background(), plugins.TypeDataSource) {
		ts := setting.BuildStamp * 1000
		if dsp.Info.Build.Time > 0 {
			ts = dsp.Info.Build.Time
		}

		group, err := plugins.GetDatasourceGroupNameFromPluginID(dsp.ID)
		if err != nil {
			return err
		}
		gv := schema.GroupVersion{Group: group, Version: "v0alpha1"} // default version
		apis[dsp.ID] = gv
		for _, alias := range dsp.AliasIDs {
			apis[alias] = gv
		}
		groupToPlugin[group] = dsp.ID

		ds := dsV0.DataSourceApiServer{
			ObjectMeta: metav1.ObjectMeta{
				Name:              dsp.ID,
				CreationTimestamp: metav1.NewTime(time.UnixMilli(ts)),
			},
			Title:        dsp.Name,
			AliasIDs:     dsp.AliasIDs,
			GroupVersion: gv.String(),
			Description:  dsp.Info.Description,
		}
		result.Items = append(result.Items, ds)
	}

	d.plugins = result
	d.apis = apis
	d.groupToPlugin = groupToPlugin
	return nil
}
