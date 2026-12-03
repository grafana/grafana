package provisioning

import (
	"testing"

	"github.com/grafana/dskit/services"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	client "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// The tests that run operators through pkg/operators/standalone live in
// provisioning_test: standalone imports pkg/server, whose Enterprise Wire
// imports this package through pkg/registry/operators.

var NewProvisioningRunner = newProvisioningRunner

// SetRegisteredRunnerOptions replaces the hooks of [RegisterRunnerOptions]
// for the duration of the test.
func SetRegisteredRunnerOptions(t testing.TB, opts ...RunnerOption) {
	original := registeredRunnerOptions
	t.Cleanup(func() { registeredRunnerOptions = original })
	registeredRunnerOptions = opts
}

type TestDeps struct {
	ProvisioningClient *client.Clientset
	ProvisioningREST   *rest.Config
	Clients            resources.ClientFactory
	ManifestWatcher    services.Service
	RepositoryFactory  repository.Factory
	ConnectionFactory  connection.Factory
}

func (c *ProvisioningRunner) SetTestDeps(deps TestDeps) {
	c.provisioningClient = deps.ProvisioningClient
	c.provisioningRESTCfg = deps.ProvisioningREST
	c.clients = deps.Clients
	c.manifestWatcher = deps.ManifestWatcher
	c.repositoryFactory = deps.RepositoryFactory
	c.connectionFactory = deps.ConnectionFactory
}
