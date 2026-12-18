package appadapter

import (
	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-app-sdk/resource"
	sdkapp "github.com/grafana/grafana-plugin-sdk-go/v3/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"
)

// V3App is an app written with grafana-plugin-sdk-go/v3 handlers.
type V3App struct {
	// Manifest is the app's manifest, as grafana-plugin-sdk-go/v3 generates it.
	Manifest sdkapp.Manifest

	// Handlers returns the app's handlers, which call Grafana's API with api.
	// api is nil when the app has no API to call. A nil Handlers serves the
	// app from its manifest alone.
	Handlers func(api resourceclient.APIClient) (plugin.Handlers, error)
}

// V3Installer is an app installer whose app is a V3App. The router serves its
// handlers over the v3 protocol, with a client that calls Grafana's API as the
// caller, and does not initialize the installer's app-sdk App.
type V3Installer interface {
	V3App() V3App
}

// NewProvider returns the app-sdk provider for a V3App, which the installer
// gives the embedded API server. The app calls Grafana's API with the
// configuration the installer initializes it with. kinds are the app-sdk kinds
// of the app's objects, in every version.
func NewProvider(manifest app.Manifest, specificConfig app.SpecificConfig, a V3App, kinds []resource.Kind) app.Provider {
	return &provider{manifest: manifest, specificConfig: specificConfig, v3: a, kinds: kinds}
}

type provider struct {
	manifest       app.Manifest
	specificConfig app.SpecificConfig
	v3             V3App
	kinds          []resource.Kind
}

func (p *provider) Manifest() app.Manifest { return p.manifest }

func (p *provider) SpecificConfig() app.SpecificConfig { return p.specificConfig }

func (p *provider) NewApp(cfg app.Config) (app.App, error) {
	if p.v3.Handlers == nil {
		return NewApp(plugin.Handlers{}, p.kinds), nil
	}
	var api resourceclient.APIClient
	if cfg.KubeConfig.Host != "" {
		var err error
		if api, err = APIClientFor(cfg.KubeConfig); err != nil {
			return nil, err
		}
	}
	handlers, err := p.v3.Handlers(api)
	if err != nil {
		return nil, err
	}
	return NewApp(handlers, p.kinds), nil
}
