// Package settingsschema finds the settings schema an installed app plugin
// ships (schema/v0alpha1.json), for the SettingsSchema kind.
package settingsschema

import (
	"context"
	"errors"
	"fmt"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
)

// ErrNotFound means a provider has no schema for the plugin: the plugin is not
// one it can read, or it ships none. The next provider is tried.
var ErrNotFound = errors.New("settings schema not found")

// ErrNoSchema means a provider holds the plugin's files and they contain no
// schema, so no other provider is asked. It matches ErrNotFound.
var ErrNoSchema = fmt.Errorf("%w: the plugin ships none", ErrNotFound)

// PluginRef identifies the installed plugin whose schema is requested.
type PluginRef struct {
	ID      string
	Version string
	// BaseURL is the plugin's Meta.spec.baseURL, where its files are served from.
	BaseURL string
}

// Provider reads a plugin's settings schema from one source.
type Provider interface {
	Name() string
	// GetSettingsSchema returns the `settings` of the plugin's schema file,
	// ErrNoSchema, or ErrNotFound.
	GetSettingsSchema(ctx context.Context, ref PluginRef) (*pluginschema.Settings, error)
}

// ProviderManager asks providers in order until one has the schema.
type ProviderManager struct {
	providers []Provider
}

func NewProviderManager(providers ...Provider) *ProviderManager {
	if len(providers) == 0 {
		panic("settingsschema.ProviderManager requires at least one provider")
	}
	return &ProviderManager{providers: providers}
}

// GetSettingsSchema returns ErrNotFound only when every provider does;
// otherwise the last other error, when no provider has the schema.
func (pm *ProviderManager) GetSettingsSchema(ctx context.Context, ref PluginRef) (*pluginschema.Settings, error) {
	var lastErr error
	for _, p := range pm.providers {
		s, err := p.GetSettingsSchema(ctx, ref)
		if err == nil {
			return s, nil
		}
		if errors.Is(err, ErrNoSchema) {
			return nil, ErrNoSchema
		}
		if errors.Is(err, ErrNotFound) {
			continue
		}
		lastErr = fmt.Errorf("%s: %w", p.Name(), err)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrNotFound
}
