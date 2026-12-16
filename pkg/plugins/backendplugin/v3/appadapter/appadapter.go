// Package appadapter serves an app-sdk App over the grafana.plugin.v3
// services (admission, conversion and routes), and binds any data and health
// services the App implements.
//
// It is a copy of grafana-app-sdk's plugin/appadapter on the v3 protocol types
// of grafana-plugin-sdk-go/v4. Grafana uses it for core apps that are still
// written as an app-sdk App; apps written against grafana-plugin-sdk-go/v4
// handlers do not need it.
package appadapter

import (
	"github.com/grafana/grafana-app-sdk/app"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v4/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v4/plugin"
)

// Handlers returns the admission, conversion and route adapters for a, plus any
// DataServiceServer or HealthServiceServer a implements.
func Handlers(a app.App) plugin.Handlers {
	handlers := plugin.Handlers{
		RouteHandler: NewRouteAdapter(a),
		Admission:    NewAdmissionAdapter(a),
		Conversion:   NewConversionAdapter(a),
	}
	if data, ok := a.(pluginproto.DataServiceServer); ok {
		handlers.DataQuery = data
	}
	if health, ok := a.(pluginproto.HealthServiceServer); ok {
		handlers.Health = health
	}
	return handlers
}
