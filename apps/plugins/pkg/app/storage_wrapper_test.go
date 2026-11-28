package app

import (
	"testing"

	"github.com/emicklei/go-restful/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/rest"
	genericserver "k8s.io/apiserver/pkg/server"

	pluginsv0alpha1 "github.com/grafana/grafana/apps/plugins/pkg/apis/plugins/v0alpha1"
)

type recordingAPIServer struct {
	installed *genericserver.APIGroupInfo
}

func (r *recordingAPIServer) InstallAPIGroup(info *genericserver.APIGroupInfo) error {
	r.installed = info
	return nil
}

func (r *recordingAPIServer) RegisteredWebServices() []*restful.WebService { return nil }

func TestCustomStorageWrapper_ReplacesAndRemoves(t *testing.T) {
	gvr := pluginsv0alpha1.SettingsSchemaKind().GroupVersionResource()
	virtual := &SettingsSchemaStorage{}
	server := &recordingAPIServer{}
	wrapper := &customStorageWrapper{
		wrapped: server,
		replace: map[schema.GroupVersionResource]rest.Storage{gvr: virtual},
		remove:  []schema.GroupVersionResource{gvr.GroupVersion().WithResource(gvr.Resource + "/status")},
	}

	require.NoError(t, wrapper.InstallAPIGroup(&genericserver.APIGroupInfo{
		VersionedResourcesStorageMap: map[string]map[string]rest.Storage{
			gvr.Version: {
				gvr.Resource:             &SettingsSchemaStorage{},
				gvr.Resource + "/status": &SettingsSchemaStorage{},
			},
		},
	}))

	storage := server.installed.VersionedResourcesStorageMap[gvr.Version]
	assert.Same(t, virtual, storage[gvr.Resource])
	assert.NotContains(t, storage, gvr.Resource+"/status")
}
