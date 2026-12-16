package appadapter

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer/json"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

// Make sure ConversionAdapter implements the service interface. This is important to
// do since otherwise we will only get a not implemented error response from
// the plugin at runtime.
var _ pluginproto.ConversionServiceServer = (*ConversionAdapter)(nil)

// ConversionAdapter implements the v3 conversion service in terms of an
// app-sdk App.
//
// Experimental: Plugin protocol v3 is a work in progress and may change or be
// removed without notice.
type ConversionAdapter struct {
	pluginproto.UnimplementedConversionServiceServer

	app app.App
}

// NewConversionAdapter returns a [pluginproto.ConversionServiceServer] backed by a.
func NewConversionAdapter(a app.App) *ConversionAdapter {
	return &ConversionAdapter{app: a}
}

// ConvertObjects implements [pluginproto.ConversionServiceServer] by translating
// each object into an app.ConversionRequest and delegating to the app-sdk
// App's Convert. Conversion stops at the first object that fails to convert.
func (a *ConversionAdapter) ConvertObjects(ctx context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	rsp := &pluginproto.ConvertObjectsResponse{}
	rsp.SetUid(req.GetUid())

	target := req.GetTarget()
	gvk := schema.GroupVersionKind{
		Group:   target.GetGroup(),
		Version: target.GetVersion(),
		Kind:    target.GetKind(),
	}
	converted := make([]*pluginproto.ConvertObjectsResponse_Object, 0, len(req.GetObjects()))
	for _, obj := range req.GetObjects() {
		sourceGVK, err := json.DefaultMetaFactory.Interpret(obj)
		if err != nil {
			rsp.SetError(toStatusResult(err))
			rsp.SetConverted(nil)
			return rsp, nil
		}

		convReq := app.ConversionRequest{
			SourceGVK: *sourceGVK,
			TargetGVK: gvk,
			Raw: app.RawObject{
				Raw:      obj,
				Encoding: resource.KindEncodingJSON,
			},
		}

		result, err := a.app.Convert(ctx, convReq)
		if err != nil {
			rsp.SetError(toStatusResult(err))
			rsp.SetConverted(nil)
			return rsp, nil
		}

		item := &pluginproto.ConvertObjectsResponse_Object{}
		item.SetRaw(result.Raw)
		converted = append(converted, item)
	}

	rsp.SetConverted(converted)
	return rsp, nil
}
