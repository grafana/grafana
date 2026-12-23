package kindstore

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/warning"

	pluginproto "github.com/grafana/grafana-plugin-sdk-go/v3/genproto/v3/plugin"
	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	clientv3 "github.com/grafana/grafana-plugin-sdk-go/v3/plugin/grpcplugin"
)

var testAdmissionGVK = schema.GroupVersionKind{Group: "test-app", Version: "v0alpha1", Kind: "TestKind"}
var testAdmissionGVR = testAdmissionGVK.GroupVersion().WithResource("testkinds")

// reviewClient answers AdmissionReview with a canned response and records the request.
type reviewClient struct {
	pluginproto.AdmissionServiceClient
	req  *pluginproto.AdmissionReviewRequest
	rsp  *pluginproto.AdmissionReviewResponse
	err  error
	call int
}

func (c *reviewClient) AdmissionReview(_ context.Context, req *pluginproto.AdmissionReviewRequest) (*pluginproto.AdmissionReviewResponse, error) {
	c.call++
	c.req = req
	return c.rsp, c.err
}

func allowed(objectBytes []byte, warnings ...string) *pluginproto.AdmissionReviewResponse {
	rsp := &pluginproto.AdmissionReviewResponse{}
	rsp.SetAllowed(true)
	if objectBytes != nil {
		rsp.SetObjectBytes(objectBytes)
	}
	if len(warnings) > 0 {
		rsp.SetWarnings(warnings)
	}
	return rsp
}

func admissionTestStore(client clientv3.AdmissionClient, mutation, validation []manifest.AdmissionOperation) *Store {
	return &Store{
		gvk:        testAdmissionGVK,
		admission:  client,
		mutation:   newAdmissionOps(mutation),
		validation: newAdmissionOps(validation),
	}
}

func testObject() *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"title": "before"},
	}}
	u.SetGroupVersionKind(testAdmissionGVK)
	u.SetName("thing-1")
	u.SetNamespace("default")
	u.SetResourceVersion("42")
	u.SetUID("abc-123")
	return u
}

func attributes(obj, old *unstructured.Unstructured, op admission.Operation, subresource string) admission.Attributes {
	// A typed nil pointer is not a nil runtime.Object, so leave the interface unset
	// instead of handing admission a non-nil object with nothing in it.
	var newObj, oldObj runtime.Object
	if obj != nil {
		newObj = obj
	}
	if old != nil {
		oldObj = old
	}
	return admission.NewAttributesRecord(newObj, oldObj, testAdmissionGVK, "default", "thing-1",
		testAdmissionGVR, subresource, op, nil, false, nil)
}

func TestNewAdmissionOps(t *testing.T) {
	require.Nil(t, newAdmissionOps(nil))

	// CONNECT cannot be reviewed, so a kind declaring only it declares nothing.
	require.Nil(t, newAdmissionOps([]manifest.AdmissionOperation{manifest.AdmissionOperationConnect}))

	// ANY is the three operations the v3 request can express; CONNECT has to be
	// declared on its own.
	require.Equal(t, admissionOps{
		admission.Create: true,
		admission.Update: true,
		admission.Delete: true,
	}, newAdmissionOps([]manifest.AdmissionOperation{manifest.AdmissionOperationAny}))

	require.Equal(t, admissionOps{admission.Create: true},
		newAdmissionOps([]manifest.AdmissionOperation{manifest.AdmissionOperationCreate}))
}

// A kind that declares no admission capability must never reach the plugin.
func TestAdmissionNotDeclared(t *testing.T) {
	client := &reviewClient{rsp: allowed(nil)}
	s := admissionTestStore(client, nil, nil)

	obj := testObject()
	require.NoError(t, s.MutateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))
	require.NoError(t, s.ValidateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))
	require.Zero(t, client.call)
}

// Capabilities are per operation: an UPDATE-only hook must not fire on create.
func TestAdmissionOnlyDeclaredOperations(t *testing.T) {
	client := &reviewClient{rsp: allowed(nil)}
	s := admissionTestStore(client,
		[]manifest.AdmissionOperation{manifest.AdmissionOperationUpdate},
		[]manifest.AdmissionOperation{manifest.AdmissionOperationDelete})

	obj := testObject()
	require.NoError(t, s.MutateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))
	require.NoError(t, s.ValidateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))
	require.Zero(t, client.call)

	require.NoError(t, s.MutateAdmission(t.Context(), attributes(obj, testObject(), admission.Update, "")))
	require.Equal(t, 1, client.call)
	require.Equal(t, pluginproto.AdmissionReviewRequest_OPERATION_UPDATE, client.req.GetOperation())

	require.NoError(t, s.ValidateAdmission(t.Context(), attributes(nil, testObject(), admission.Delete, "")))
	require.Equal(t, 2, client.call)
	require.Equal(t, pluginproto.AdmissionReviewRequest_OPERATION_DELETE, client.req.GetOperation())
}

func TestAdmissionRequestPayload(t *testing.T) {
	t.Run("create sends only the incoming object", func(t *testing.T) {
		client := &reviewClient{rsp: allowed(nil)}
		s := admissionTestStore(client, []manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		require.NoError(t, s.MutateAdmission(t.Context(),
			attributes(testObject(), nil, admission.Create, "")))

		require.Equal(t, pluginproto.AdmissionReviewRequest_OPERATION_CREATE, client.req.GetOperation())
		require.Equal(t, testAdmissionGVK.Group, client.req.GetKind().GetGroup())
		require.Equal(t, testAdmissionGVK.Version, client.req.GetKind().GetVersion())
		require.Equal(t, testAdmissionGVK.Kind, client.req.GetKind().GetKind())
		require.NotEmpty(t, client.req.GetObjectBytes())
		require.Empty(t, client.req.GetOldObjectBytes())

		// The plugin needs the full metadata envelope, not just the spec.
		sent := map[string]any{}
		require.NoError(t, json.Unmarshal(client.req.GetObjectBytes(), &sent))
		require.Equal(t, "TestKind", sent["kind"])
		require.Equal(t, "thing-1", sent["metadata"].(map[string]any)["name"])
	})

	// Delete carries no incoming object; without the stored one the hook has nothing to judge.
	t.Run("delete sends only the stored object", func(t *testing.T) {
		client := &reviewClient{rsp: allowed(nil)}
		s := admissionTestStore(client, nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})

		require.NoError(t, s.ValidateAdmission(t.Context(),
			attributes(nil, testObject(), admission.Delete, "")))

		require.Empty(t, client.req.GetObjectBytes())
		require.NotEmpty(t, client.req.GetOldObjectBytes())
	})
}

func TestMutatingAdmission(t *testing.T) {
	t.Run("an empty response leaves the object alone", func(t *testing.T) {
		s := admissionTestStore(&reviewClient{rsp: allowed(nil)},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		obj := testObject()
		require.NoError(t, s.MutateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))
		require.Equal(t, testObject(), obj)
	})

	t.Run("the mutated object replaces the request body", func(t *testing.T) {
		mutated := testObject()
		mutated.Object["spec"] = map[string]any{"title": "after", "added": "yes"}
		raw, err := json.Marshal(mutated)
		require.NoError(t, err)

		s := admissionTestStore(&reviewClient{rsp: allowed(raw)},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		obj := testObject()
		require.NoError(t, s.MutateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))
		require.Equal(t, map[string]any{"title": "after", "added": "yes"}, obj.Object["spec"])
	})

	// The request path and storage key are already fixed, so a hook that renames or
	// re-kinds the object would write it under a key that no longer matches.
	t.Run("identity survives a hook that rewrites it", func(t *testing.T) {
		mutated := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": "after"},
		}}
		mutated.SetGroupVersionKind(schema.GroupVersionKind{Group: "other", Version: "v1", Kind: "Other"})
		mutated.SetName("hijacked")
		mutated.SetNamespace("other-ns")
		mutated.SetUID("999")
		mutated.SetResourceVersion("1")
		raw, err := json.Marshal(mutated)
		require.NoError(t, err)

		s := admissionTestStore(&reviewClient{rsp: allowed(raw)},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		obj := testObject()
		require.NoError(t, s.MutateAdmission(t.Context(), attributes(obj, nil, admission.Create, "")))

		require.Equal(t, testAdmissionGVK, obj.GroupVersionKind())
		require.Equal(t, "thing-1", obj.GetName())
		require.Equal(t, "default", obj.GetNamespace())
		require.EqualValues(t, "abc-123", obj.GetUID())
		require.Equal(t, "42", obj.GetResourceVersion())
		require.Equal(t, map[string]any{"title": "after"}, obj.Object["spec"])
	})

	// On an update the generic handler writes managedFields before mutating
	// admission runs, so a hook that returns a rebuilt object rather than an
	// edited one would drop the ownership the request just recorded -- and
	// nothing downstream puts it back.
	t.Run("managedFields survive a hook that drops them", func(t *testing.T) {
		mutated := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": "after"},
		}}
		raw, err := json.Marshal(mutated)
		require.NoError(t, err)

		s := admissionTestStore(&reviewClient{rsp: allowed(raw)},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		obj := testObject()
		entries := []metav1.ManagedFieldsEntry{{
			Manager:    "kubectl",
			Operation:  metav1.ManagedFieldsOperationUpdate,
			APIVersion: testAdmissionGVK.GroupVersion().String(),
			FieldsType: "FieldsV1",
			FieldsV1:   metav1.NewFieldsV1(`{"f:spec":{}}`),
		}}
		obj.SetManagedFields(entries)

		require.NoError(t, s.MutateAdmission(t.Context(),
			attributes(obj, testObject(), admission.Update, "")))
		require.Equal(t, entries, obj.GetManagedFields())
	})

	// A hook that does return managedFields does not get to invent ownership.
	t.Run("managedFields cannot be rewritten by a hook", func(t *testing.T) {
		mutated := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"title": "after"},
		}}
		mutated.SetManagedFields([]metav1.ManagedFieldsEntry{{
			Manager:    "the-plugin",
			Operation:  metav1.ManagedFieldsOperationApply,
			APIVersion: testAdmissionGVK.GroupVersion().String(),
		}})
		raw, err := json.Marshal(mutated)
		require.NoError(t, err)

		s := admissionTestStore(&reviewClient{rsp: allowed(raw)},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		obj := testObject()
		require.NoError(t, s.MutateAdmission(t.Context(),
			attributes(obj, testObject(), admission.Update, "")))
		require.Empty(t, obj.GetManagedFields())
	})

	t.Run("an unparsable response fails the request", func(t *testing.T) {
		s := admissionTestStore(&reviewClient{rsp: allowed([]byte("not json"))},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

		err := s.MutateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))
		require.True(t, apierrors.IsInternalError(err), "got %v", err)
	})
}

// A delete review carries only the stored object, so there is nothing to mutate
// in place. A hook that handles every operation with one code path still echoes
// an object back, and applying it would fail every DELETE with a 500.
func TestMutatingAdmissionOnDelete(t *testing.T) {
	mutated, err := json.Marshal(map[string]any{"spec": map[string]any{"title": "after"}})
	require.NoError(t, err)

	client := &reviewClient{rsp: allowed(mutated)}
	s := admissionTestStore(client, []manifest.AdmissionOperation{manifest.AdmissionOperationAny}, nil)

	old := testObject()
	require.NoError(t, s.MutateAdmission(t.Context(),
		attributes(nil, old, admission.Delete, "")))

	require.Equal(t, 1, client.call, "the hook is still consulted")
	require.Equal(t, "before", old.Object["spec"].(map[string]any)["title"],
		"the stored object is left alone")
}

func TestAdmissionDenial(t *testing.T) {
	t.Run("a bare denial is reported as forbidden", func(t *testing.T) {
		rsp := &pluginproto.AdmissionReviewResponse{}
		rsp.SetAllowed(false)
		s := admissionTestStore(&reviewClient{rsp: rsp}, nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})

		err := s.ValidateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Contains(t, err.Error(), "TestKind")
	})

	t.Run("the plugin status drives the reported error", func(t *testing.T) {
		cause := &pluginproto.StatusCause{}
		cause.SetReason("FieldValueRequired")
		cause.SetMessage("title is required")
		cause.SetField("spec.title")

		details := &pluginproto.StatusDetails{}
		details.SetName("thing-1")
		details.SetKind("TestKind")
		details.SetCauses([]*pluginproto.StatusCause{cause})

		status := &pluginproto.StatusResult{}
		status.SetMessage("title is required")
		status.SetReason(string(metav1.StatusReasonInvalid))
		status.SetCode(422)
		status.SetDetails(details)

		rsp := &pluginproto.AdmissionReviewResponse{}
		rsp.SetAllowed(false)
		rsp.SetError(status)

		s := admissionTestStore(&reviewClient{rsp: rsp}, nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})
		err := s.ValidateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))

		require.True(t, apierrors.IsInvalid(err), "got %v", err)
		require.Contains(t, err.Error(), "title is required")

		var status2 apierrors.APIStatus
		require.True(t, errors.As(err, &status2))
		require.EqualValues(t, 422, status2.Status().Code)
		require.Len(t, status2.Status().Details.Causes, 1)
		require.Equal(t, "spec.title", status2.Status().Details.Causes[0].Field)
	})

	// Whatever the plugin says, a denied request cannot come back looking like it
	// succeeded or was redirected.
	t.Run("a sub-400 code is raised", func(t *testing.T) {
		for _, code := range []int32{200, 302, 399} {
			status := &pluginproto.StatusResult{}
			status.SetMessage("nope")
			status.SetCode(code)
			rsp := &pluginproto.AdmissionReviewResponse{}
			rsp.SetAllowed(false)
			rsp.SetError(status)

			s := admissionTestStore(&reviewClient{rsp: rsp}, nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})
			err := s.ValidateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))

			var apiStatus apierrors.APIStatus
			require.True(t, errors.As(err, &apiStatus))
			require.EqualValues(t, 400, apiStatus.Status().Code, "code %d", code)
		}
	})

	// The proto documents `error` as a failure to evaluate, so it denies even if
	// the plugin also left `allowed` set.
	t.Run("an error alongside allowed still denies", func(t *testing.T) {
		status := &pluginproto.StatusResult{}
		status.SetMessage("hook exploded")
		rsp := &pluginproto.AdmissionReviewResponse{}
		rsp.SetAllowed(true)
		rsp.SetError(status)

		s := admissionTestStore(&reviewClient{rsp: rsp}, nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})
		err := s.ValidateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))
		require.Error(t, err)
		require.Contains(t, err.Error(), "hook exploded")
	})

	// A declared hook that cannot be reached must fail closed, not admit silently.
	t.Run("a transport failure fails the request", func(t *testing.T) {
		s := admissionTestStore(&reviewClient{err: errors.New("connection refused")},
			nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})

		err := s.ValidateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))
		require.True(t, apierrors.IsInternalError(err), "got %v", err)
	})

	// clientWrapper reports a missing v3 backend as ServiceUnavailable; that reason
	// is more useful to the caller than a generic 500.
	t.Run("an API status error is passed through", func(t *testing.T) {
		s := admissionTestStore(&reviewClient{err: apierrors.NewServiceUnavailable("no v3 backend")},
			nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})

		err := s.ValidateAdmission(t.Context(), attributes(testObject(), nil, admission.Create, ""))
		require.True(t, apierrors.IsServiceUnavailable(err), "got %v", err)
	})
}

func TestAdmissionWarnings(t *testing.T) {
	recorder := &warningRecorder{}
	ctx := warning.WithWarningRecorder(t.Context(), recorder)

	s := admissionTestStore(&reviewClient{rsp: allowed(nil, "deprecated field", "second")},
		nil, []manifest.AdmissionOperation{manifest.AdmissionOperationAny})

	require.NoError(t, s.ValidateAdmission(ctx, attributes(testObject(), nil, admission.Create, "")))
	require.Equal(t, []string{"deprecated field", "second"}, recorder.warnings)
}

type warningRecorder struct {
	warnings []string
}

func (r *warningRecorder) AddWarning(_, text string) {
	r.warnings = append(r.warnings, text)
}

// A kind declaring both capabilities is reviewed once, in the mutating phase, and
// that single response has to carry both outcomes.
func TestAdmissionSingleCallCoversBothCapabilities(t *testing.T) {
	both := []manifest.AdmissionOperation{manifest.AdmissionOperationAny}
	ctx := t.Context()

	t.Run("the one call mutates and admits", func(t *testing.T) {
		mutated := testObject()
		mutated.Object["spec"] = map[string]any{"title": "after"}
		raw, err := json.Marshal(mutated)
		require.NoError(t, err)

		client := &reviewClient{rsp: allowed(raw)}
		s := admissionTestStore(client, both, both)

		obj := testObject()
		require.NoError(t, s.MutateAdmission(ctx, attributes(obj, nil, admission.Create, "")))
		require.NoError(t, s.ValidateAdmission(ctx, attributes(obj, nil, admission.Create, "")))

		require.Equal(t, 1, client.call)
		require.Equal(t, map[string]any{"title": "after"}, obj.Object["spec"])
	})

	// A denial must surface even though it arrives during the mutating phase.
	t.Run("the one call can deny", func(t *testing.T) {
		rsp := &pluginproto.AdmissionReviewResponse{}
		rsp.SetAllowed(false)
		client := &reviewClient{rsp: rsp}
		s := admissionTestStore(client, both, both)

		err := s.MutateAdmission(ctx, attributes(testObject(), nil, admission.Create, ""))
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.Equal(t, 1, client.call)
	})

	// Capabilities are per operation: an operation only mutation covers still needs
	// the validating phase to make the call.
	t.Run("a validate-only operation still calls", func(t *testing.T) {
		client := &reviewClient{rsp: allowed(nil)}
		s := admissionTestStore(client,
			[]manifest.AdmissionOperation{manifest.AdmissionOperationCreate},
			[]manifest.AdmissionOperation{manifest.AdmissionOperationCreate, manifest.AdmissionOperationDelete})

		require.NoError(t, s.MutateAdmission(ctx, attributes(nil, testObject(), admission.Delete, "")))
		require.Zero(t, client.call)
		require.NoError(t, s.ValidateAdmission(ctx, attributes(nil, testObject(), admission.Delete, "")))
		require.Equal(t, 1, client.call)
	})
}

func TestNewAdmissionCapabilities(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
	client := &reviewClient{}
	plugin := &manifest.HookHandler{Engine: "plugin"}

	newStore := func(t *testing.T, hooks manifest.KindHooks) (*Store, error) {
		t.Helper()
		opts, _ := newStoreOpts(t, gvk)
		return New(gvk, testKind(gvk, manifest.KindDefinition{Hooks: hooks}, manifest.VersionedKindDefinition{}), client, nil, opts, nil)
	}

	t.Run("no hooks leaves both off", func(t *testing.T) {
		s, err := newStore(t, manifest.KindHooks{})
		require.NoError(t, err)
		require.Nil(t, s.mutation)
		require.Nil(t, s.validation)
	})

	t.Run("empty operations leave the hook off", func(t *testing.T) {
		s, err := newStore(t, manifest.KindHooks{
			Mutation:   &manifest.AdmissionHook{Default: plugin},
			Validation: []manifest.AdmissionHook{{Operations: []manifest.AdmissionOperation{}, Default: plugin}},
		})
		require.NoError(t, err)
		require.Nil(t, s.mutation)
		require.Nil(t, s.validation)
	})

	t.Run("declared operations are wired per hook", func(t *testing.T) {
		s, err := newStore(t, manifest.KindHooks{
			Mutation: &manifest.AdmissionHook{Operations: []manifest.AdmissionOperation{
				manifest.AdmissionOperationCreate,
			}, Default: plugin},
			Validation: []manifest.AdmissionHook{
				{Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationCreate}, Default: plugin},
				{Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationUpdate}, Default: plugin},
			},
		})
		require.NoError(t, err)
		require.Equal(t, admissionOps{admission.Create: true}, s.mutation)
		require.Equal(t, admissionOps{admission.Create: true, admission.Update: true}, s.validation)
	})

	t.Run("a hook for other versions leaves it off", func(t *testing.T) {
		s, err := newStore(t, manifest.KindHooks{
			Validation: []manifest.AdmissionHook{{
				Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationAny},
				Versions:   map[string]manifest.HookHandler{"v2": *plugin},
			}},
		})
		require.NoError(t, err)
		require.Nil(t, s.validation)
	})

	t.Run("a scripted hook is refused", func(t *testing.T) {
		_, err := newStore(t, manifest.KindHooks{
			Validation: []manifest.AdmissionHook{{
				Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationAny},
				Default:    &manifest.HookHandler{Engine: "cel", Script: "true"},
			}},
		})
		require.ErrorContains(t, err, "admission rule requires native plugin SDK hook execution")
	})
}

// A declared hook fails closed, so a builder without a plugin client would reject
// every write to the kind. Catch it while the API group is being built.
func TestNewRequiresClientForAdmission(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example-app", Version: "v1alpha1", Kind: "TestKind"}
	plugin := &manifest.HookHandler{Engine: "plugin"}
	kind := testKind(gvk, manifest.KindDefinition{Hooks: manifest.KindHooks{
		Validation: []manifest.AdmissionHook{{
			Operations: []manifest.AdmissionOperation{manifest.AdmissionOperationCreate},
			Default:    plugin,
		}},
	}}, manifest.VersionedKindDefinition{})

	opts, _ := newStoreOpts(t, gvk)
	_, err := New(gvk, kind, nil, nil, opts, nil)
	require.ErrorContains(t, err, "no plugin client")

	// A hook that declares no operations needs no client.
	kind.Hooks.Validation = []manifest.AdmissionHook{{Default: plugin}}
	opts, _ = newStoreOpts(t, gvk)
	_, err = New(gvk, kind, nil, nil, opts, nil)
	require.NoError(t, err)
}
