// Package appadapter forwards to grafana-app-sdk's plugin/appadapter, which
// serves an app-sdk App over the grafana.plugin.v3 services.
//
// Deprecated: Use github.com/grafana/grafana-app-sdk/plugin/appadapter. This
// package remains until Grafana Enterprise imports it from there.
package appadapter

import (
	"github.com/grafana/grafana-app-sdk/app"
	sdkappadapter "github.com/grafana/grafana-app-sdk/plugin/appadapter"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
)

// AdmissionAdapter serves an App's admission over the v3 admission service.
//
// Deprecated: Use github.com/grafana/grafana-app-sdk/plugin/appadapter.AdmissionAdapter.
type AdmissionAdapter = sdkappadapter.AdmissionAdapter

// ConversionAdapter serves an App's conversion over the v3 conversion service.
//
// Deprecated: Use github.com/grafana/grafana-app-sdk/plugin/appadapter.ConversionAdapter.
type ConversionAdapter = sdkappadapter.ConversionAdapter

// NewAdmissionAdapter returns the admission adapter for a.
//
// Deprecated: Use github.com/grafana/grafana-app-sdk/plugin/appadapter.NewAdmissionAdapter.
//
//go:fix inline
func NewAdmissionAdapter(a app.App) *AdmissionAdapter {
	return sdkappadapter.NewAdmissionAdapter(a)
}

// NewConversionAdapter returns the conversion adapter for a.
//
// Deprecated: Use github.com/grafana/grafana-app-sdk/plugin/appadapter.NewConversionAdapter.
//
//go:fix inline
func NewConversionAdapter(a app.App) *ConversionAdapter {
	return sdkappadapter.NewConversionAdapter(a)
}

// NewRouteAdapter returns the route adapter for a.
//
// Deprecated: Use github.com/grafana/grafana-app-sdk/plugin/appadapter.NewRouteAdapter.
//
//go:fix inline
func NewRouteAdapter(a app.App) pluginproto.RouteServiceServer {
	return sdkappadapter.NewRouteAdapter(a)
}
