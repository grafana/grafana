//go:build enterprise

package securevalues

import (
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/compat"
)

const (
	name      = "compat-secure-value"
	decrypter = "compat.grafana.app"
	initial   = "synthetic-compat-first"
	rotated   = "synthetic-compat-second"
)

func TestMain(m *testing.M) { compat.Main(m) }

func TestCompatSetup(t *testing.T) {
	h := compat.NewHelper(t)
	version := versions(t, h)[0]
	_, err := client(h, version).Create(t.Context(), &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": resource.WithVersion(version).GroupVersion().String(), "kind": "SecureValue",
		"metadata": map[string]any{"name": name},
		"spec":     map[string]any{"description": "compat fixture", "value": initial, "decrypters": []any{decrypter}},
	}}, metav1.CreateOptions{FieldValidation: "Strict"})
	require.NoError(t, err)
}

func TestCompatUpdate(t *testing.T) {
	h := compat.NewHelper(t)
	served := versions(t, h)
	obj := checkValue(t, h, served, initial)
	require.NoError(t, unstructured.SetNestedField(obj.Object, rotated, "spec", "value"))
	_, err := client(h, served[0]).Update(t.Context(), obj, metav1.UpdateOptions{FieldValidation: "Strict"})
	require.NoError(t, err)
}

func TestCompatVerify(t *testing.T) {
	h := compat.NewHelper(t)
	served := versions(t, h)
	checkValue(t, h, served, rotated)
	c := client(h, served[0])
	require.NoError(t, c.Delete(t.Context(), name, metav1.DeleteOptions{}))
	_, err := c.Get(t.Context(), name, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "expected deleted secure value to be absent: %v", err)
}

func checkValue(t *testing.T, h *apis.K8sTestHelper, served []string, want string) *unstructured.Unstructured {
	t.Helper()
	var preferred *unstructured.Unstructured
	for _, version := range served {
		obj, err := client(h, version).Get(t.Context(), name, metav1.GetOptions{})
		require.NoError(t, err, version)
		value, _, err := unstructured.NestedString(obj.Object, "spec", "value")
		require.NoError(t, err)
		require.True(t, value == "", "GET exposed the write-only value in %s", version)
		description, _, err := unstructured.NestedString(obj.Object, "spec", "description")
		require.NoError(t, err)
		require.Equal(t, "compat fixture", description, version)
		decrypters, _, err := unstructured.NestedStringSlice(obj.Object, "spec", "decrypters")
		require.NoError(t, err)
		require.Equal(t, []string{decrypter}, decrypters, version)
		if version == served[0] {
			preferred = obj
		}
	}
	require.NotNil(t, h.GetEnv().DecryptService)
	decrypted, err := h.GetEnv().DecryptService.Decrypt(t.Context(), decrypter, preferred.GetNamespace(), name)
	require.NoError(t, err)
	result, ok := decrypted[name]
	require.True(t, ok)
	require.NoError(t, result.Error())
	require.NotNil(t, result.Value())
	require.True(t, result.Value().DangerouslyExposeAndConsumeValue() == want, "decrypted fixture differs")
	return preferred
}

var resource = schema.GroupResource{Group: "secret.grafana.app", Resource: "securevalues"}

func versions(t *testing.T, h *apis.K8sTestHelper) []string {
	t.Helper()
	served := compat.Served(t, h)[resource].Versions
	require.Contains(t, served, "v1beta1")
	return served
}

func client(h *apis.K8sTestHelper, version string) dynamic.ResourceInterface {
	return h.GetResourceClient(apis.ResourceClientArgs{User: h.Org1.Admin, Namespace: "default", GVR: resource.WithVersion(version)}).Resource
}
