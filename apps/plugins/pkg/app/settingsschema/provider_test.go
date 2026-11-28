package settingsschema

import (
	"context"
	"errors"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/experimental/pluginschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubProvider struct {
	name     string
	settings *pluginschema.Settings
	err      error
	calls    int
}

func (s *stubProvider) Name() string { return s.name }

func (s *stubProvider) GetSettingsSchema(context.Context, PluginRef) (*pluginschema.Settings, error) {
	s.calls++
	return s.settings, s.err
}

func TestProviderManager(t *testing.T) {
	found := &pluginschema.Settings{SecureValues: []pluginschema.SecureValueInfo{{Key: "k"}}}
	ref := PluginRef{ID: "test-app", Version: "1.0.0"}

	t.Run("first provider with the schema wins", func(t *testing.T) {
		first := &stubProvider{name: "first", settings: found}
		second := &stubProvider{name: "second", err: errors.New("unused")}
		s, err := NewProviderManager(first, second).GetSettingsSchema(context.Background(), ref)
		require.NoError(t, err)
		assert.Same(t, found, s)
		assert.Equal(t, 0, second.calls)
	})

	t.Run("not found moves to the next provider", func(t *testing.T) {
		first := &stubProvider{name: "first", err: ErrNotFound}
		second := &stubProvider{name: "second", settings: found}
		s, err := NewProviderManager(first, second).GetSettingsSchema(context.Background(), ref)
		require.NoError(t, err)
		assert.Same(t, found, s)
	})

	t.Run("an error moves on too, and is returned when no provider has the schema", func(t *testing.T) {
		boom := errors.New("boom")
		first := &stubProvider{name: "first", err: boom}
		second := &stubProvider{name: "second", err: ErrNotFound}
		_, err := NewProviderManager(first, second).GetSettingsSchema(context.Background(), ref)
		require.ErrorIs(t, err, boom)
		assert.Equal(t, 1, second.calls)
	})

	t.Run("not found when no provider has it", func(t *testing.T) {
		_, err := NewProviderManager(&stubProvider{name: "only", err: ErrNotFound}).GetSettingsSchema(context.Background(), ref)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("no schema is final", func(t *testing.T) {
		first := &stubProvider{name: "first", err: ErrNoSchema}
		second := &stubProvider{name: "second", settings: found}
		_, err := NewProviderManager(first, second).GetSettingsSchema(context.Background(), ref)
		require.ErrorIs(t, err, ErrNoSchema)
		require.ErrorIs(t, err, ErrNotFound)
		assert.Equal(t, 0, second.calls)
	})
}
