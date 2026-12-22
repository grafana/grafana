// Package testbackend selects the OSS graph for integration tests.
package testbackend

import (
	"github.com/grafana/grafana/pkg/server"
	"github.com/grafana/grafana/pkg/server/bootstrap/wire"
)

const IsEnterprise = false

var InitializeForTest = wire.InitializeForTest
var InitializeModuleServer = server.InitializeModuleServer
var ProvideModuleInitializers = server.ProvideModuleInitializers
var Initialize = wire.Initialize
var InitializeForCLI = wire.InitializeForCLI
var InitializeAPIServerFactory = wire.InitializeAPIServerFactory
