package app

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resourcebus"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/example/pkg/apis/manifestdata"
)

// The reconciler's informer takes its deltas from the bus when the host injects one, so constructing with one is
// what holds the wiring to a bus the app never learns the shape of.
func TestNewRunsOnTheBus(t *testing.T) {
	instance, err := New(app.Config{
		KubeConfig:   rest.Config{Host: "http://localhost:3000"},
		ManifestData: *manifestdata.LocalManifest().ManifestData,
		SpecificConfig: &ExampleConfig{
			EnableReconciler: true,
			ResourceBus:      resourcebus.NewFake(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if instance == nil {
		t.Fatal("nil app")
	}
}
