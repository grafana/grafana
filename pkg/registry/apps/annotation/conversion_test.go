package annotation

import (
	"testing"

	authtypes "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"

	annotationV0 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v0alpha1"
	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	"github.com/grafana/grafana/pkg/registry/apis/dashboard/folderresolver"
)

func newConversionScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	scheme.AddKnownTypes(annotationV0.GroupVersion, &annotationV0.Annotation{}, &annotationV0.AnnotationList{})
	scheme.AddKnownTypes(annotationv1beta1.GroupVersion, &annotationv1beta1.Annotation{}, &annotationv1beta1.AnnotationList{})
	require.NoError(t, registerConversions(scheme))
	return scheme
}

func fullAnnotation(name string) annotationV0.Annotation {
	return annotationV0.Annotation{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   "default",
			Labels:      map[string]string{"l": "v"},
			Annotations: map[string]string{"grafana.app/createdBy": "user:u1"},
		},
		Spec: annotationV0.AnnotationSpec{
			Text:         "deploy",
			Time:         1700000000000,
			TimeEnd:      ptr.To(int64(1700000001000)),
			DashboardUID: ptr.To("dash"),
			PanelID:      ptr.To(int64(2)),
			Tags:         []string{"a", "b"},
			Scopes:       []string{"s"},
		},
		Status: annotationV0.AnnotationStatus{
			OperatorStates: map[string]annotationV0.AnnotationstatusOperatorState{
				"op": {LastEvaluation: "1", State: annotationV0.AnnotationStatusOperatorStateStateSuccess, DescriptiveState: ptr.To("done")},
			},
		},
	}
}

func TestRegisterConversions(t *testing.T) {
	scheme := newConversionScheme(t)

	t.Run("converts an object both ways", func(t *testing.T) {
		in := fullAnnotation("a-1")

		var out annotationv1beta1.Annotation
		require.NoError(t, scheme.Convert(&in, &out, nil))
		assert.Equal(t, in.ObjectMeta, out.ObjectMeta)
		assert.Equal(t, annotationv1beta1.AnnotationSpec(in.Spec), out.Spec)
		assert.Equal(t, annotationv1beta1.AnnotationStatusOperatorStateStateSuccess, out.Status.OperatorStates["op"].State)

		var back annotationV0.Annotation
		require.NoError(t, scheme.Convert(&out, &back, nil))
		assert.Equal(t, in, back)
	})

	t.Run("does not carry over the source version", func(t *testing.T) {
		in := fullAnnotation("a-1")
		in.SetGroupVersionKind(annotationV0.AnnotationKind().GroupVersionKind())

		var out annotationv1beta1.Annotation
		require.NoError(t, scheme.Convert(&in, &out, nil))
		assert.Empty(t, out.APIVersion)
	})

	t.Run("converts a list both ways", func(t *testing.T) {
		in := annotationV0.AnnotationList{
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items:    []annotationV0.Annotation{fullAnnotation("a-1"), fullAnnotation("a-2")},
		}

		var out annotationv1beta1.AnnotationList
		require.NoError(t, scheme.Convert(&in, &out, nil))
		assert.Equal(t, "next", out.Continue)
		require.Len(t, out.Items, 2)
		assert.Equal(t, "a-2", out.Items[1].Name)

		var back annotationV0.AnnotationList
		require.NoError(t, scheme.Convert(&out, &back, nil))
		assert.Equal(t, in, back)
	})
}

func TestAddToSchemeRegistersConversions(t *testing.T) {
	installer, err := NewAppInstaller(Config{StoreBackend: "memory"}, nil, nil, authtypes.FixedAccessClient(true),
		folderresolver.NoopResolver{}, testTracer, ProvideMetrics(nil), nil)
	require.NoError(t, err)
	scheme := runtime.NewScheme()
	require.NoError(t, installer.AddToScheme(scheme))

	in := annotationv1beta1.Annotation{
		ObjectMeta: metav1.ObjectMeta{Name: "a-1"},
		Spec:       annotationv1beta1.AnnotationSpec{Text: "deploy", Time: 1700000000000},
	}
	var out annotationV0.Annotation
	require.NoError(t, scheme.Convert(&in, &out, nil))
	assert.Equal(t, "deploy", out.Spec.Text)

	var list annotationv1beta1.AnnotationList
	require.NoError(t, scheme.Convert(&annotationV0.AnnotationList{Items: []annotationV0.Annotation{out}}, &list, nil))
	require.Len(t, list.Items, 1)
	assert.Equal(t, "deploy", list.Items[0].Spec.Text)
}

func TestGetLegacyStorageServesEveryVersion(t *testing.T) {
	installer := &AppInstaller{k8sAdapter: newTestAdapter(NewMemoryStore(), authtypes.FixedAccessClient(true))}
	for _, version := range []string{annotationV0.APIVersion, annotationv1beta1.APIVersion} {
		assert.Same(t, installer.k8sAdapter, installer.GetLegacyStorage(annotationGR.WithVersion(version)), version)
	}
	assert.Nil(t, installer.GetLegacyStorage(annotationV0.GroupVersion.WithResource("other")))
}

func TestToVersion(t *testing.T) {
	full := fullAnnotation("a-1")
	anno := toV1beta1(&full)

	t.Run("returns the object as is for v1beta1", func(t *testing.T) {
		assert.Same(t, &anno, toVersion(&anno, annotationv1beta1.APIVersion))
	})

	t.Run("converts to v0alpha1 and sets its TypeMeta", func(t *testing.T) {
		out, ok := toVersion(&anno, annotationV0.APIVersion).(*annotationV0.Annotation)
		require.True(t, ok)
		assert.Equal(t, v0alpha1GVK, out.GroupVersionKind())
		assert.Equal(t, annotationV0.AnnotationSpec(anno.Spec), out.Spec)
		assert.Empty(t, anno.APIVersion, "the source is not modified")
	})
}
