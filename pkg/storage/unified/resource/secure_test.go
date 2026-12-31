package resource

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	claims "github.com/grafana/authlib/types"

	"github.com/grafana/grafana-app-sdk/resource"
	common "github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

type fakeSecureValueSupport struct {
	canReferenceErr error
	onCanReference  func()
}

func (f *fakeSecureValueSupport) CanReference(_ context.Context, _ common.ObjectReference, _ ...string) error {
	if f.onCanReference != nil {
		f.onCanReference()
	}
	return f.canReferenceErr
}

func (f *fakeSecureValueSupport) CreateInline(_ context.Context, _ common.ObjectReference, _ resource.RawSecureValue, _ *string) (string, error) {
	return "", fmt.Errorf("not expected")
}

func (f *fakeSecureValueSupport) DeleteWhenOwnedByResource(_ context.Context, _ common.ObjectReference, _ ...string) error {
	return fmt.Errorf("not expected")
}

func TestSecureValues(t *testing.T) {
	checkReferences := func(ctx context.Context, obj, old utils.GrafanaMetaAccessor, secure contracts.InlineSecureValueSupport) *resourcepb.ErrorResult {
		return canReferenceSecureValues(ctx, &WriteEvent{Object: obj, ObjectOld: old}, 0, secure, nil)
	}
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
		pberr := checkReferences(t.Context(), obj, nil, nil)
		require.Equal(t, http.StatusServiceUnavailable, int(pberr.Code), "missing store")

		t.Run("create", func(t *testing.T) {
			raw.Object["secure"] = map[string]any{
				"A": resource.InlineSecureValue{
					Create: resource.NewSecretValue("XXX"),
				},
			}
			pberr = checkReferences(t.Context(), obj, nil, fake)
			require.Equal(t, http.StatusUnprocessableEntity, int(pberr.Code))
			require.Equal(t, "secure.A.create", pberr.Details.Causes[0].Field)
		})

		t.Run("remove", func(t *testing.T) {
			raw.Object["secure"] = map[string]any{
				"A": resource.InlineSecureValue{
					Remove: true,
				},
			}
			pberr = checkReferences(t.Context(), obj, nil, fake)
			require.Equal(t, http.StatusUnprocessableEntity, int(pberr.Code))
			require.Equal(t, "secure.A.remove", pberr.Details.Causes[0].Field)
		})

		t.Run("missing name", func(t *testing.T) {
			raw.Object["secure"] = map[string]any{
				"A": resource.InlineSecureValue{
					Name: "", // EMPTY
				},
			}
			pberr = checkReferences(t.Context(), obj, nil, fake)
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

		pberr := checkReferences(t.Context(), obj, nil, &fakeSecureValueSupport{})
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

		pberr := checkReferences(t.Context(), obj, old, &fakeSecureValueSupport{})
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

		pberr := checkReferences(t.Context(), obj, old, &fakeSecureValueSupport{})
		require.Nil(t, pberr)
	})

	t.Run("Update without changes should skip CanReference", func(t *testing.T) {
		raw.Object["secure"] = map[string]any{
			"A": resource.InlineSecureValue{
				Name: "111",
			},
		}

		// CanReference should not be called; if it were, the error would surface.
		pberr := checkReferences(t.Context(), obj, obj, &fakeSecureValueSupport{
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

		pberr := checkReferences(t.Context(), obj, nil, &fakeSecureValueSupport{
			canReferenceErr: fmt.Errorf("nope"),
		})
		require.NotNil(t, pberr)

		// Check CanReference when the old value is invalid
		old, _ := utils.MetaAccessor(&unstructured.Unstructured{
			Object: map[string]any{"secure": t}})

		pberr = checkReferences(t.Context(), obj, old, &fakeSecureValueSupport{})
		require.Nil(t, pberr)
	})
}

func TestUpdateConflictsAfterSecureValueRotation(t *testing.T) {
	srv, access, _ := newBlobAuthzTestServer(t, nil)
	secure := &fakeSecureValueSupport{}
	srv.secure = secure
	ctx := ctxWithUserInNs("default")
	key := &resourcepb.ResourceKey{Group: "provisioning.grafana.app", Resource: "repositories", Namespace: "default", Name: "repo"}
	body := func(token, deletionMetadata string) []byte {
		return fmt.Appendf(nil, `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"Repository","metadata":{"name":"repo","namespace":"default","uid":"resource-uid","finalizers":["cleanup"]%s},"secure":{"token":{"name":%q}}}`, deletionMetadata, token)
	}

	created, err := srv.Create(ctx, &resourcepb.CreateRequest{Key: key, Value: body("initial-token", "")})
	require.NoError(t, err)

	// The client prepared a deletion update before the controller rotated the token.
	const deletionMetadata = `,"deletionTimestamp":"2026-01-01T00:00:00Z","deletionGracePeriodSeconds":0`
	stale := &resourcepb.UpdateRequest{Key: key, Value: body("initial-token", deletionMetadata), ResourceVersion: created.ResourceVersion}
	rotated, err := srv.Update(ctx, &resourcepb.UpdateRequest{
		Key: key, Value: body("rotated-token", ""), ResourceVersion: created.ResourceVersion,
	})
	require.NoError(t, err)
	secure.canReferenceErr = contracts.ErrInlineSecureValueNotFound
	referenceChecks := 0
	secure.onCanReference = func() { referenceChecks++ }

	_, err = srv.Update(ctx, stale)
	result := rpcErrorResult(t, err)
	require.EqualValues(t, http.StatusConflict, result.Code, result.Message)
	require.Equal(t, string(metav1.StatusReasonConflict), result.Reason)
	require.Zero(t, referenceChecks, "stale updates should fail before checking the removed secret")
	secure.onCanReference = nil

	access.fn = func(claims.CheckRequest, string) (claims.CheckResponse, error) { return deny() }
	_, err = srv.Update(ctx, stale)
	require.EqualValues(t, http.StatusForbidden, rpcErrorResult(t, err).Code)
	access.fn = func(claims.CheckRequest, string) (claims.CheckResponse, error) { return allow() }

	_, err = srv.Update(ctx, &resourcepb.UpdateRequest{
		Key: key, Value: stale.Value, ResourceVersion: rotated.ResourceVersion,
	})
	require.Equal(t, contracts.ErrInlineSecureValueNotFound.Error(), rpcErrorResult(t, err).Message)

	_, err = srv.Update(ctx, &resourcepb.UpdateRequest{
		Key: key, Value: body("rotated-token", deletionMetadata), ResourceVersion: rotated.ResourceVersion,
	})
	require.NoError(t, err)
}

func TestUpdateConflictsWhenTokenRotatesDuringReferenceCheck(t *testing.T) {
	for _, tc := range []struct {
		name      string
		writeType resourcepb.WatchEvent_Type
	}{
		{"rotated", resourcepb.WatchEvent_MODIFIED},
		{"deleted", resourcepb.WatchEvent_DELETED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _ := newBlobAuthzTestServer(t, nil)
			secure := &fakeSecureValueSupport{}
			srv.secure = secure
			ctx := ctxWithUserInNs("default")
			key := &resourcepb.ResourceKey{Group: "provisioning.grafana.app", Resource: "repositories", Namespace: "default", Name: "repo"}
			body := func(token, title string) []byte {
				return fmt.Appendf(nil, `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"Repository","metadata":{"name":"repo","namespace":"default","uid":"resource-uid"},"spec":{"title":%q},"secure":{"token":{"name":%q}}}`, title, token)
			}

			created, err := srv.Create(ctx, &resourcepb.CreateRequest{Key: key, Value: body("old-token", "original")})
			require.NoError(t, err)
			secure.canReferenceErr = contracts.ErrInlineSecureValueNotFound
			secure.onCanReference = func() {
				secure.onCanReference = nil
				rotatedBody := body("new-token", "original")
				rotated := &unstructured.Unstructured{}
				require.NoError(t, rotated.UnmarshalJSON(rotatedBody))
				obj, err := utils.MetaAccessor(rotated)
				require.NoError(t, err)
				_, err = srv.backend.WriteEvent(ctx, WriteEvent{
					Type: tc.writeType, Key: key, PreviousRV: created.ResourceVersion,
					Value: rotatedBody, Object: obj, ObjectOld: obj,
				})
				require.NoError(t, err)
			}

			_, err = srv.Update(ctx, &resourcepb.UpdateRequest{
				Key: key, Value: body("requested-token", "updated"), ResourceVersion: created.ResourceVersion,
			})
			require.EqualValues(t, http.StatusConflict, rpcErrorResult(t, err).Code)
		})
	}
}
