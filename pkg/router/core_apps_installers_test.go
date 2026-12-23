package router

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/grafana/grafana-plugin-sdk-go/v3/auth"
	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	sdkplugin "github.com/grafana/grafana-plugin-sdk-go/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/resourceclient"

	"github.com/grafana/grafana/pkg/apiserver/appsdk"
)

// recordingConversion records the target versions it is asked to convert to.
type recordingConversion struct {
	pluginproto.UnimplementedConversionServiceServer
	targets []string
}

func (c *recordingConversion) ConvertObjects(_ context.Context, req *pluginproto.ConvertObjectsRequest) (*pluginproto.ConvertObjectsResponse, error) {
	c.targets = append(c.targets, req.GetTarget().GetVersion())
	return pluginproto.ConvertObjectsResponse_builder{}.Build(), nil
}

// plainHandlers are appsdk.AppHandlers that are not grafana-plugin-sdk-go/v3 handlers.
type plainHandlers struct{}

func (plainHandlers) Admit(context.Context, *appsdk.AdmissionRequest) ([]byte, error) {
	return nil, nil
}

func (plainHandlers) Convert(_ context.Context, obj []byte, _ schema.GroupVersionKind) ([]byte, error) {
	return obj, nil
}

func (plainHandlers) CallCustomRoute(context.Context, app.CustomRouteResponseWriter, *app.CustomRouteRequest) error {
	return app.ErrCustomRouteNotFound
}

// wrappedInstaller wraps an installer by embedding the interface, as many
// app registrations do.
type wrappedInstaller struct {
	appsdk.AppInstaller
}

func v3TestManifest() sdkmanifest.GroupDefinition {
	return sdkmanifest.GroupDefinition{
		Group:            "widget.grafana.app",
		PreferredVersion: "v1",
		Versions:         []sdkmanifest.VersionDefinition{{Name: "v1", Served: true}},
	}
}

func TestCoreAppHandlers(t *testing.T) {
	conversion := &recordingConversion{}
	newV3Installer := func(t *testing.T) appsdk.AppInstaller {
		installer, err := appsdk.NewV3AppInstaller(v3TestManifest(), nil, func(resourceclient.APIClient) (sdkplugin.Handlers, error) {
			return sdkplugin.Handlers{Conversion: conversion}, nil
		})
		require.NoError(t, err)
		return installer
	}

	t.Run("v3 app", func(t *testing.T) {
		installer := newV3Installer(t)
		require.NoError(t, installer.InitializeApp(clientrest.Config{}))
		handlers, err := coreAppHandlers(installer)
		require.NoError(t, err)

		// The router serves the handlers from an in-process client.
		client, stop, err := grpcplugin.NewInProcessClient(handlers, grpcplugin.ServiceOptions{
			PluginID:       "widget",
			Authentication: auth.Settings{InsecureSkipAuthentication: true},
		})
		require.NoError(t, err)
		t.Cleanup(stop)
		_, err = client.ConvertObjects(t.Context(), pluginproto.ConvertObjectsRequest_builder{
			Target: pluginproto.GroupVersionKind_builder{Group: new("widget.grafana.app"), Version: new("v1"), Kind: new("Widget")}.Build(),
		}.Build())
		require.NoError(t, err)
		assert.Equal(t, []string{"v1"}, conversion.targets)
	})

	t.Run("v3 app not initialized", func(t *testing.T) {
		_, err := coreAppHandlers(newV3Installer(t))
		assert.ErrorIs(t, err, appsdk.ErrAppNotInitialized)
	})

	t.Run("wrapped v3 installer", func(t *testing.T) {
		installer := newV3Installer(t)
		require.NoError(t, installer.InitializeApp(clientrest.Config{}))
		_, err := coreAppHandlers(wrappedInstaller{installer})
		assert.ErrorIs(t, err, appsdk.ErrNoAppSDKApp, "embedding AppInstaller hides PluginHandlers")
	})

	t.Run("other handlers", func(t *testing.T) {
		installer, err := appsdk.NewAppInstallerFromHandlers(app.ManifestData{Group: "plain.grafana.app"}, nil, func(clientrest.Config) (appsdk.AppHandlers, error) {
			return plainHandlers{}, nil
		})
		require.NoError(t, err)
		require.NoError(t, installer.InitializeApp(clientrest.Config{}))
		_, err = coreAppHandlers(installer)
		assert.ErrorIs(t, err, appsdk.ErrNoAppSDKApp)
	})
}

func TestDirectCoreAppInstallers(t *testing.T) {
	installers := directInstallers(t.Context(), nil)
	require.Len(t, installers, 3)
	for _, installer := range installers {
		md := installer.ManifestData()
		t.Run(md.Group, func(t *testing.T) {
			require.NoError(t, installer.InitializeApp(clientrest.Config{}))
			handlers, err := coreAppHandlers(installer)
			require.NoError(t, err)
			switch md.Group {
			case "preferences.grafana.app":
				require.Nil(t, handlers.Conversion, "v1alpha1 is a rewrite of v1, so there is nothing to convert")
				permissions := withOwnAccessKinds(md).ExtraPermissions.AccessKinds
				require.Len(t, permissions, 1)
				require.Equal(t, ownAccessActions, permissions[0].Actions, "a core app gets full access to its own kinds")
			case "userstorage.grafana.app":
				require.Nil(t, handlers.CallRoute)
				return
			case "collections.grafana.app":
			default:
				t.Fatalf("unexpected direct installer %q", md.Group)
			}
			require.NotNil(t, handlers.CallRoute)
			require.NotNil(t, handlers.Admission)
		})
	}
}
