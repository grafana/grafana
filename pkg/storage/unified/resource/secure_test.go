package resource

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

type fakeSecureValueSupport struct {
	canReferenceErr error
}

func (f *fakeSecureValueSupport) CanReference(_ context.Context, _ common.ObjectReference, _ ...string) error {
	return f.canReferenceErr
}

func (f *fakeSecureValueSupport) CreateInline(_ context.Context, _ common.ObjectReference, _ resource.RawSecureValue, _ *string) (string, error) {
	return "", fmt.Errorf("not expected")
}

func (f *fakeSecureValueSupport) DeleteWhenOwnedByResource(_ context.Context, _ common.ObjectReference, _ ...string) error {
	return fmt.Errorf("not expected")
}

func TestSecureValues(t *testing.T) {
	raw := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "playlist.grafana.app/v0alpha1",
			"kind":       "Playlist",
			"metadata": map[string]any{
				"name":      "nn",
				"namespace": "ns",
			},
			"spec": map[string]any{
				"title": "hello",
			},
			"secure": map[string]any{}, // empty
		},
	}
	obj, err := utils.MetaAccessor(raw)
	require.NoError(t, err)

	t.Run("Invalid input", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Create: resource.NewSecretValue("XXX"),
			},
		}
		fake := &fakeSecureValueSupport{}
		pberr := canReferenceSecureValues(t.Context(), obj, nil, nil)
		require.Equal(t, http.StatusServiceUnavailable, int(pberr.Code), "missing store")

		t.Run("create", func(t *testing.T) {
			raw.Object["secure"] = map[string]any{
				"A": resource.InlineSecureValue{
					Create: resource.NewSecretValue("XXX"),
				},
			}
			pberr = canReferenceSecureValues(t.Context(), obj, nil, fake)
			require.Equal(t, http.StatusUnprocessableEntity, int(pberr.Code))
			require.Equal(t, "secure.A.create", pberr.Details.Causes[0].Field)
		})

		t.Run("remove", func(t *testing.T) {
			raw.Object["secure"] = map[string]any{
				"A": resource.InlineSecureValue{
					Remove: true,
				},
			}
			pberr = canReferenceSecureValues(t.Context(), obj, nil, fake)
			require.Equal(t, http.StatusUnprocessableEntity, int(pberr.Code))
			require.Equal(t, "secure.A.remove", pberr.Details.Causes[0].Field)
		})

		t.Run("missing name", func(t *testing.T) {
			raw.Object["secure"] = map[string]any{
				"A": resource.InlineSecureValue{
					Name: "", // EMPTY
				},
			}
			pberr = canReferenceSecureValues(t.Context(), obj, nil, fake)
			require.Equal(t, http.StatusUnprocessableEntity, int(pberr.Code))
			require.Equal(t, "secure.A.name", pberr.Details.Causes[0].Field)
		})
	})

	t.Run("OnCreate", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Name: "111",
			},
			"B": resource.InlineSecureValue{
				Name: "111", // duplicate reference, but only checked once
			},
		}

		pberr := canReferenceSecureValues(t.Context(), obj, nil, &fakeSecureValueSupport{})
		require.Nil(t, pberr)
	})

	t.Run("OnUpdate", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Name: "111",
			},
			"B": resource.InlineSecureValue{
				Name: "222",
			},
		}

		old, _ := utils.MetaAccessor(&unstructured.Unstructured{})

		pberr := canReferenceSecureValues(t.Context(), obj, old, &fakeSecureValueSupport{})
		require.Nil(t, pberr)
	})

	t.Run("OnUpdate with same keys", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Name: "111",
			},
			"B": resource.InlineSecureValue{
				Name: "222",
			},
		}

		old, _ := utils.MetaAccessor(&unstructured.Unstructured{
			Object: map[string]any{
				"secure": map[string]any{
					"A": resource.InlineSecureValue{
						Name: "111", // same
					},
					"B": resource.InlineSecureValue{
						Name: "Not222",
					},
				}}})

		pberr := canReferenceSecureValues(t.Context(), obj, old, &fakeSecureValueSupport{})
		require.Nil(t, pberr)
	})

	t.Run("Update without changes should skip CanReference", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Name: "111",
			},
		}

		// CanReference should not be called; if it were, the error would surface.
		pberr := canReferenceSecureValues(t.Context(), obj, obj, &fakeSecureValueSupport{
			canReferenceErr: fmt.Errorf("should not be called"),
		})
		require.Nil(t, pberr)
	})

	t.Run("upstream errors", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Name: "111",
			},
		}

		pberr := canReferenceSecureValues(t.Context(), obj, nil, &fakeSecureValueSupport{
			canReferenceErr: fmt.Errorf("nope"),
		})
		require.NotNil(t, pberr)

		// Check CanReference when the old value is invalid
		old, _ := utils.MetaAccessor(&unstructured.Unstructured{
			Object: map[string]any{"secure": t}})

		pberr = canReferenceSecureValues(t.Context(), obj, old, &fakeSecureValueSupport{})
		require.Nil(t, pberr)
	})
}
