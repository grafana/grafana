package pluginroute

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apiserver/pkg/authorization/authorizer"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestManifestApplyCreateChecksAuthorizationAndAdmission(t *testing.T) {
	for _, tc := range []struct {
		name       string
		denyCreate bool
		mutate     bool
	}{
		{name: "create authorization", denyCreate: true},
		{name: "validating admission"},
		{name: "mutating admission", mutate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := testPlugin().Group
			editKind(&manifest, "TestKind", func(k *sdkmanifest.KindDefinition) {
				k.FolderScoped = new(false)
				hook := pluginHook(sdkmanifest.AdmissionOperationCreate)
				if tc.mutate {
					k.Hooks.Mutation = &hook
				} else {
					k.Hooks.Validation = []sdkmanifest.AdmissionHook{hook}
				}
			})
			client := &admissionClient{}
			storage := &absentResourceClient{}
			opts := allowAll(testOptions())
			opts.ClientV3 = client
			opts.Storage = UnifiedStorage(storage, nil, nil)
			b, err := newManifestBuilder("example-app", manifest, opts)
			require.NoError(t, err)
			const denied = "create is not granted"
			authz := authorizer.AuthorizerFunc(func(_ context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
				if tc.denyCreate && a.GetVerb() == "create" {
					return authorizer.DecisionDeny, denied, nil
				}
				return authorizer.DecisionAllow, "", nil
			})
			h, err := newServerHandler(b, opts, prometheus.NewRegistry(), authz, b.buildHandlerChain, b.installAPIGroup)
			require.NoError(t, err)
			t.Cleanup(h.Destroy)

			res := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPatch, "/apis/example.ext.grafana.app/v1alpha1/namespaces/default/testkinds/example?fieldManager=manager", strings.NewReader(testObjectJSON))
			req.Header.Set("Content-Type", string(types.ApplyYAMLPatchType))
			withRequester(h).ServeHTTP(res, req)
			require.Equal(t, http.StatusForbidden, res.Code, res.Body.String())
			require.Nil(t, storage.created)
			if tc.denyCreate {
				require.Contains(t, res.Body.String(), denied)
				require.Nil(t, client.review)
			} else {
				require.NotNil(t, client.review)
				require.Equal(t, pluginproto.AdmissionReviewRequest_OPERATION_CREATE, client.review.GetOperation())
				require.Empty(t, client.review.GetOldObjectBytes())
			}
		})
	}
}

type absentResourceClient struct{ resourceClient }

func (*absentResourceClient) Read(context.Context, *resourcepb.ReadRequest, ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	return nil, status.Error(codes.NotFound, "object does not exist")
}
