package appsettings_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	claims "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/storage/storagebackend"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/definition"
	"github.com/grafana/grafana/pkg/services/accesscontrol/actest"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute"
	"github.com/grafana/grafana/pkg/services/pluginsintegration/pluginroute/appsettings"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
)

// Settings are never deleted, as legacy settings could not be: a delete
// would drop managed secrets past every lock admission holds.
func TestSettingsAreNotDeleted(t *testing.T) {
	opts := pluginroute.Options{
		BuildVersion: "12.3.4",
		PluginClient: struct{ appsettings.PluginClient }{},
		ContextProvider: struct {
			appsettings.PluginContextWrapper
		}{},
		AccessChecker: func(context.Context, identity.Requester, string) (authorizer.Decision, string, error) {
			return authorizer.DecisionAllow, "", nil
		},
		Storage: func(_ *runtime.Scheme, codecs serializer.CodecFactory, gvs []schema.GroupVersion) (generic.RESTOptionsGetter, error) {
			return apistore.NewRESTOptionsGetterForClient(nil, nil,
				storagebackend.Config{Codec: codecs.LegacyCodec(gvs...)}, nil, nil), nil
		},
	}
	opts.Settings.AccessControl = actest.FakeAccessControl{ExpectedEvaluate: true}
	handler, err := pluginroute.NewAppSettingsHandler(definition.PluginDefinition{
		JSONData: plugins.JSONData{ID: "example-app", Type: plugins.TypeApp},
	}, opts)
	require.NoError(t, err)
	t.Cleanup(handler.Destroy)

	serve := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(identity.WithRequester(req.Context(), &identity.StaticRequester{
			Type: claims.TypeUser, UserID: 1, OrgID: 1, Namespace: "default", Login: "tester",
		}))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}

	for _, path := range []string{
		"/apis/example-app/v0alpha1/namespaces/default/app/instance",
		"/apis/example-app/v0alpha1/namespaces/default/app",
	} {
		res := serve(http.MethodDelete, path)
		require.Equal(t, http.StatusMethodNotAllowed, res.Code, "%s: %s", path, res.Body.String())
	}

	res := serve(http.MethodGet, "/apis/example-app/v0alpha1")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var resources metav1.APIResourceList
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &resources))
	var verbs []string
	for _, r := range resources.APIResources {
		if r.Name == "app" {
			verbs = r.Verbs
		}
	}
	require.Contains(t, verbs, "update")
	require.Contains(t, verbs, "patch")
	require.NotContains(t, verbs, "delete")
	require.NotContains(t, verbs, "deletecollection")
}
