package app

import (
	"fmt"
	"sync"
	"testing"

	"github.com/emicklei/go-restful/v3"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/stretchr/testify/require"
	"k8s.io/apiserver/pkg/registry/generic"
	genericserver "k8s.io/apiserver/pkg/server"
	restclient "k8s.io/client-go/rest"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
	"github.com/grafana/grafana/apps/plugins/pkg/app/meta"
	appsdkapiserver "github.com/grafana/grafana/pkg/apiserver/appsdk"
)

// The API server starts the app from more than one goroutine: the service
// start and the post start hook both call InitializeApp. The client factory
// that InstallAPIs hands to the meta storage reads the rest config once ready
// is closed. Run with -race to check the accesses to restConfig.
func TestPluginAppInstaller_InitializeApp_Concurrent(t *testing.T) {
	const callers = 8
	const readers = 8

	installer, err := NewPluginsAppInstaller(PluginAppInstallerConfig{
		Logger:              &logging.NoOpLogger{},
		MetaProviderManager: meta.NewProviderManager(&appTestMetaProvider{}),
	})
	require.NoError(t, err)

	// Keep the default installer for InitializeApp and capture the storage
	// that InstallAPIs builds around the client factory.
	capture := &appTestCapturingInstaller{AppInstaller: installer.AppInstaller}
	installer.AppInstaller = capture
	require.NoError(t, installer.InstallAPIs(&appTestGenericAPIServer{}, nil))

	wrapper, ok := capture.server.(*customStorageWrapper)
	require.True(t, ok)
	metaStorage, ok := wrapper.replace[pluginsv0alpha1.MetaKind().GroupVersionResource()].(*MetaStorage)
	require.True(t, ok)

	start := make(chan struct{})
	var wg sync.WaitGroup

	initErrs := make([]error, callers)
	for i := range callers {
		wg.Go(func() {
			<-start
			initErrs[i] = installer.InitializeApp(restclient.Config{
				Host:    fmt.Sprintf("http://127.0.0.1:%d", 3000+i),
				APIPath: "/apis",
			})
		})
	}

	clients := make([]*pluginsv0alpha1.PluginClient, readers)
	clientErrs := make([]error, readers)
	seen := make([]*restclient.Config, readers)
	for i := range readers {
		wg.Go(func() {
			<-start
			clients[i], clientErrs[i] = metaStorage.clientFactory(t.Context())
			seen[i] = installer.restConfig
		})
	}

	close(start)
	wg.Wait()

	initialized := 0
	for _, err := range initErrs {
		if err == nil {
			initialized++
			continue
		}
		require.ErrorIs(t, err, appsdkapiserver.ErrAppAlreadyInitialized)
	}
	require.Equal(t, 1, initialized)

	require.NotNil(t, installer.restConfig)
	for i := range readers {
		require.NoError(t, clientErrs[i])
		require.NotNil(t, clients[i])
		// The config a reader sees after ready is closed is the one that stays.
		require.Same(t, installer.restConfig, seen[i])
	}
}

type appTestCapturingInstaller struct {
	appsdkapiserver.AppInstaller
	server appsdkapiserver.GenericAPIServer
}

func (i *appTestCapturingInstaller) InstallAPIs(server appsdkapiserver.GenericAPIServer, _ generic.RESTOptionsGetter) error {
	i.server = server
	return nil
}

type appTestGenericAPIServer struct{}

func (s *appTestGenericAPIServer) InstallAPIGroup(*genericserver.APIGroupInfo) error {
	return nil
}

func (s *appTestGenericAPIServer) RegisteredWebServices() []*restful.WebService {
	return nil
}
