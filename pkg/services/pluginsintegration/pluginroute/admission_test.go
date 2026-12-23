package pluginroute

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/storage/storagebackend"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/grafana/grafana/pkg/services/apiserver/builder"
	"github.com/grafana/grafana/pkg/services/apiserver/kindstore"
	"github.com/grafana/grafana/pkg/storage/unified/apistore"
)

var testAdmissionGVK = schema.GroupVersionKind{Group: "test-app", Version: "v0alpha1", Kind: "TestKind"}
var testAdmissionGVR = testAdmissionGVK.GroupVersion().WithResource("testkinds")

// countingReviewClient allows every review and counts the calls, which is what
// dispatch is measured in.
type countingReviewClient struct {
	pluginproto.AdmissionServiceClient
	call int
}

func (c *countingReviewClient) AdmissionReview(context.Context, *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	c.call++
	rsp := &pluginproto.AdmissionReviewResponse{}
	rsp.SetAllowed(true)
	return rsp, nil
}

func admissionObject() *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"title": "before"}}}
	u.SetGroupVersionKind(testAdmissionGVK)
	u.SetName("thing-1")
	u.SetNamespace("default")
	return u
}

func admissionAttributes(op admission.Operation, subresource string) admission.Attributes {
	var obj runtime.Object = admissionObject()
	return admission.NewAttributesRecord(obj, nil, testAdmissionGVK, "default", "thing-1",
		testAdmissionGVR, subresource, op, nil, false, nil)
}

// The builder routes admission to the kind a request targets, or to nothing.
// What each kind then does with the review is the kind store's own business.
func TestBuilderAdmissionDispatch(t *testing.T) {
	client := &countingReviewClient{}

	scheme := runtime.NewScheme()
	scheme.AddKnownTypeWithName(testAdmissionGVK, &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(testAdmissionGVK.GroupVersion().WithKind("TestKindList"), &unstructured.UnstructuredList{})
	mutation := pluginHook(sdkmanifest.AdmissionOperationAny)
	store, err := kindstore.NewForKindDefinition(testAdmissionGVK, sdkmanifest.KindDefinition{
		Resource: "testkinds", Plural: "testkinds",
		Versions: inVersions(sdkmanifest.VersionedKindDefinition{}, testAdmissionGVK.Version),
		Hooks: sdkmanifest.KindHooks{
			Mutation:   &mutation,
			Validation: []sdkmanifest.AdmissionHook{pluginHook(sdkmanifest.AdmissionOperationAny)},
		},
	}, client, nil, kindstore.Options{
		StorageOptsGetter: builder.APIGroupOptions{
			Scheme:     scheme,
			OptsGetter: apistore.NewRESTOptionsGetterForClient(nil, nil, storagebackend.Config{}, nil, nil),
		}.StorageOptsGetter,
	}, nil)
	require.NoError(t, err)

	b := &manifestBuilder{kinds: map[schema.GroupVersionResource]*kindstore.Store{
		testAdmissionGVR: store,
	}}
	ctx := t.Context()

	// One AdmissionReview answers both halves, so declaring both capabilities must
	// not double the plugin traffic on every write.
	require.NoError(t, b.Mutate(ctx, admissionAttributes(admission.Create, ""), nil))
	require.NoError(t, b.Validate(ctx, admissionAttributes(admission.Create, ""), nil))
	require.Equal(t, 1, client.call)

	// The v3 request cannot say which subresource was written, so a status write
	// would look to the plugin like a write to the main resource.
	require.NoError(t, b.Mutate(ctx, admissionAttributes(admission.Update, "status"), nil))
	require.NoError(t, b.Validate(ctx, admissionAttributes(admission.Update, "status"), nil))
	require.Equal(t, 1, client.call)

	// Resources of this group that are not manifest kinds (the settings resource)
	// have no hook to call.
	other := admission.NewAttributesRecord(admissionObject(), nil, testAdmissionGVK, "default", "thing-1",
		testAdmissionGVK.GroupVersion().WithResource("app"), "", admission.Create, nil, false, nil)
	require.NoError(t, b.Mutate(ctx, other, nil))
	require.NoError(t, b.Validate(ctx, other, nil))
	require.Equal(t, 1, client.call)
}
