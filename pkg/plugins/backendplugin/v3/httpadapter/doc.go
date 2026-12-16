// Package httpadapter adapts HTTP handlers and clients to the plugin protocol
// v3 RouteService.
//
// It is a copy of grafana-app-sdk's plugin/httpadapter on the v3 protocol types
// of grafana-plugin-sdk-go/v3. Grafana uses HandlerFunc to forward route
// requests to plugins. Plugins serve routes with the plugin SDK's
// routes.NewRouteHandler.
package httpadapter
