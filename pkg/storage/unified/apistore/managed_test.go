package apistore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/storage"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/authlib/authn"
	authtypes "github.com/grafana/authlib/types"

	"github.com/grafana/grafana-app-sdk/resource"
	dashboard "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	secret "github.com/grafana/grafana/pkg/storage/unified/apistore/securevalue"
	"github.com/grafana/grafana/pkg/storage/unified/resourceclient"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestIsRepositoryNotFound(t *testing.T) {
	repoGR := provisioning.RepositoryResourceInfo.GroupResource()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"missing repository", apierrors.NewNotFound(repoGR, "my-repo"), true},
		{"missing repository, wrapped", fmt.Errorf("delete: %w", apierrors.NewNotFound(repoGR, "my-repo")), true},
		{"other repository", apierrors.NewNotFound(repoGR, "other-repo"), false},
		{"missing raw file", apierrors.NewNotFound(repoGR, "dashboards/d.json"), false},
		{"plain 404 without a status body", apierrors.NewGenericServerResponse(http.StatusNotFound, http.MethodGet, repoGR, "my-repo", "404 page not found", 0, true), false},
		{"missing file", repository.ErrFileNotFound, false},
		{"missing ref", repository.ErrRefNotFound, false},
		{"missing dashboard", apierrors.NewNotFound(schema.GroupResource{Group: "dashboard.grafana.app", Resource: "dashboards"}, "d"), false},
		{"forbidden repository", apierrors.NewForbidden(repoGR, "my-repo", errors.New("denied")), false},
		{"plain error", errors.New("boom"), false},
		{"no error", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, isRepositoryNotFound(tt.err, "my-repo"))
		})
	}
}

// repositoryServer answers a repository GET with status and records the paths it was asked for.
func repositoryServer(t *testing.T, status int) (*Storage, *[]string) {
	t.Helper()
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusNotFound {
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","code":404,` +
				`"reason":"NotFound","details":{"group":"provisioning.grafana.app","kind":"repositories","name":"my-repo"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"kind":"Repository","apiVersion":"provisioning.grafana.app/v0alpha1"}`))
	}))
	t.Cleanup(server.Close)
	return &Storage{configProvider: &fakeRestConfigProvider{host: server.URL}}, &paths
}

// managedObject builds a repo-managed object. An empty path leaves the source annotation off, as a
// repository root folder has it.
func managedObject(t *testing.T, manager utils.ManagerProperties, path string, mutate func(*dashboard.Dashboard)) utils.GrafanaMetaAccessor {
	t.Helper()
	d := &dashboard.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "my-repo", Namespace: "default"}}
	d.Spec.Object = map[string]any{"title": "a"}
	if mutate != nil {
		mutate(d)
	}
	accessor, err := utils.MetaAccessor(d)
	require.NoError(t, err)
	accessor.SetManagerProperties(manager)
	accessor.SetSourceProperties(utils.SourceProperties{Path: path})
	return accessor
}

var repoManager = utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"}

func TestIsOrphanedRepositoryRootFolder(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		manager    utils.ManagerProperties
		path       string
		want       bool
		wantLookup bool
	}{
		{name: "root folder of a deleted repository", status: http.StatusNotFound, manager: repoManager, want: true, wantLookup: true},
		{name: "root folder of a live repository", status: http.StatusOK, manager: repoManager, wantLookup: true},
		{name: "lookup fails", status: http.StatusInternalServerError, manager: repoManager, wantLookup: true},
		{name: "resource with a source path", status: http.StatusNotFound, manager: repoManager, path: "dashboards/d.json"},
		{name: "manager is not a repository", status: http.StatusNotFound, manager: utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf"}},
		{name: "not managed", status: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, paths := repositoryServer(t, tt.status)
			obj := managedObject(t, tt.manager, tt.path, nil)

			require.Equal(t, tt.want, s.isOrphanedRepositoryRootFolder(t.Context(), obj))
			require.Equal(t, tt.wantLookup, len(*paths) > 0, "repository lookups: %v", *paths)
		})
	}
}

func TestRepositoryExists(t *testing.T) {
	t.Run("runs as the service identity of the namespace", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"kind":"Repository","apiVersion":"provisioning.grafana.app/v0alpha1"}`))
		}))
		t.Cleanup(server.Close)

		provider := &identityCapturingRestConfigProvider{fakeRestConfigProvider: fakeRestConfigProvider{host: server.URL}}
		s := &Storage{configProvider: provider}
		callerCtx := identity.WithRequester(t.Context(), &identity.StaticRequester{Login: "caller", OrgRole: authtypes.RoleNone})

		exists, err := s.repositoryExists(callerCtx, "org-2", "my-repo")

		require.NoError(t, err)
		require.True(t, exists)
		require.NotNil(t, provider.requester)
		require.True(t, identity.IsServiceIdentityAuth(provider.requester), "the probe must not need the caller's repository read permission")
		require.False(t, identity.IsProvisioningServiceIdentity(provider.requester), "the provisioning identity is for provisioning acting for itself")
		require.Equal(t, "org-2", provider.requester.GetNamespace())
		require.Equal(t, int64(2), provider.requester.GetOrgID())
	})

	t.Run("rejects a namespace that is not valid", func(t *testing.T) {
		provider := &identityCapturingRestConfigProvider{fakeRestConfigProvider: fakeRestConfigProvider{host: "http://unused"}}
		s := &Storage{configProvider: provider}

		exists, err := s.repositoryExists(t.Context(), "org-abc", "my-repo")

		require.ErrorContains(t, err, "invalid org id")
		require.False(t, exists)
		require.Nil(t, provider.requester, "no lookup is sent for a namespace that is not valid")
	})

	t.Run("assumes the repository exists when provisioning is not wired up", func(t *testing.T) {
		s := &Storage{}

		exists, err := s.repositoryExists(t.Context(), "default", "my-repo")

		require.NoError(t, err)
		require.True(t, exists)
	})
}

// identityCapturingRestConfigProvider records the identity that the rest config was requested as.
type identityCapturingRestConfigProvider struct {
	fakeRestConfigProvider
	requester identity.Requester
}

func (p *identityCapturingRestConfigProvider) GetRestConfig(ctx context.Context) (*clientrest.Config, error) {
	if requester, err := identity.GetRequester(ctx); err == nil {
		p.requester = requester
	}
	return p.fakeRestConfigProvider.GetRestConfig(ctx)
}

func TestAllowOrphanedUpdate(t *testing.T) {
	terminating := func(d *dashboard.Dashboard) {
		d.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
	}
	// released drops the manager and source annotations, as the release path does.
	released := func(t *testing.T, previous utils.GrafanaMetaAccessor) utils.GrafanaMetaAccessor {
		t.Helper()
		obj := managedObject(t, repoManager, "", nil)
		obj.SetManagerProperties(utils.ManagerProperties{})
		obj.SetSourceProperties(utils.SourceProperties{})
		require.Equal(t, previous.GetFolder(), obj.GetFolder())
		return obj
	}

	t.Run("release", func(t *testing.T) {
		t.Run("is allowed for an orphaned root folder", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "", nil)

			require.True(t, s.allowOrphanedUpdateBypass(t.Context(), released(t, previous), previous))
		})

		t.Run("is allowed for an orphaned resource with a source path", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "dashboards/d.json", nil)

			require.True(t, s.allowOrphanedUpdateBypass(t.Context(), released(t, previous), previous))
		})

		t.Run("stays admin-only while the repository is alive", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusOK)
			previous := managedObject(t, repoManager, "dashboards/d.json", nil)

			require.False(t, s.allowOrphanedUpdateBypass(t.Context(), released(t, previous), previous))
		})

		t.Run("covers a release that also changes the spec", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "", nil)
			obj := managedObject(t, repoManager, "", func(d *dashboard.Dashboard) {
				d.Spec.Object = map[string]any{"title": "b"}
			})
			obj.SetManagerProperties(utils.ManagerProperties{})

			require.True(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})

		t.Run("does not cover a release that also moves the resource", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "", nil)
			obj := released(t, previous)
			obj.SetFolder("other")

			require.False(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})

		t.Run("does not apply to managers other than a repository", func(t *testing.T) {
			s, paths := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf"}, "", nil)

			require.False(t, s.allowOrphanedUpdateBypass(t.Context(), released(t, previous), previous))
			require.Empty(t, *paths)
		})
	})

	t.Run("delete", func(t *testing.T) {
		t.Run("allows the terminating label on an orphaned root folder", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "", nil)
			obj := managedObject(t, repoManager, "", terminating)

			require.True(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})

		t.Run("allows the terminating label on an orphaned nested folder", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "folders/nested.json", nil)
			obj := managedObject(t, repoManager, "folders/nested.json", terminating)

			require.True(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})

		t.Run("rejects it while the repository is alive", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusOK)
			previous := managedObject(t, repoManager, "", nil)
			obj := managedObject(t, repoManager, "", terminating)

			require.False(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})

		t.Run("rejects a write that changes the spec", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "", nil)
			obj := managedObject(t, repoManager, "", func(d *dashboard.Dashboard) {
				terminating(d)
				d.Spec.Object = map[string]any{"title": "b"}
			})

			require.False(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})

		t.Run("rejects a write that moves the resource to another manager", func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			previous := managedObject(t, repoManager, "", nil)
			obj := managedObject(t, utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other"}, "", terminating)

			require.False(t, s.allowOrphanedUpdateBypass(t.Context(), obj, previous))
		})
	})
}

func TestIsManagerRelease(t *testing.T) {
	previous := managedObject(t, repoManager, "dashboards/d.json", nil)

	t.Run("manager and source dropped", func(t *testing.T) {
		obj := managedObject(t, repoManager, "", nil)
		obj.SetManagerProperties(utils.ManagerProperties{})
		obj.SetSourceProperties(utils.SourceProperties{})
		require.True(t, isManagerRelease(obj, previous))
	})

	t.Run("spec changed", func(t *testing.T) {
		obj := managedObject(t, repoManager, "", func(d *dashboard.Dashboard) {
			d.Spec.Object = map[string]any{"title": "b"}
		})
		obj.SetManagerProperties(utils.ManagerProperties{})
		require.True(t, isManagerRelease(obj, previous))
	})

	t.Run("identity dropped but kind left", func(t *testing.T) {
		obj := managedObject(t, repoManager, "", nil)
		annotations := obj.GetAnnotations()
		delete(annotations, utils.AnnoKeyManagerIdentity)
		obj.SetAnnotations(annotations)

		_, managed := obj.GetManagerProperties()
		require.False(t, managed)
		require.Equal(t, string(utils.ManagerKindRepo), annotations[utils.AnnoKeyManagerKind])
		require.False(t, isManagerRelease(obj, previous))
	})

	t.Run("still managed", func(t *testing.T) {
		require.False(t, isManagerRelease(managedObject(t, repoManager, "dashboards/d.json", nil), previous))
	})

	t.Run("was never managed", func(t *testing.T) {
		unmanaged := managedObject(t, utils.ManagerProperties{}, "", nil)
		require.False(t, isManagerRelease(unmanaged, unmanaged))
	})
}

func TestIsMarkForDeleteOnly(t *testing.T) {
	previous := managedObject(t, repoManager, "folders/f.json", nil)
	terminating := func(d *dashboard.Dashboard) {
		d.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating}
	}

	t.Run("terminating label", func(t *testing.T) {
		require.True(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", terminating), previous))
	})

	t.Run("terminating label that is already set", func(t *testing.T) {
		labeled := managedObject(t, repoManager, "folders/f.json", terminating)
		require.True(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", terminating), labeled))
	})

	t.Run("the cascade's walk token with the terminating label", func(t *testing.T) {
		obj := managedObject(t, repoManager, "folders/f.json", terminating)
		obj.SetAnnotation(utils.AnnoKeyFolderTerminatingWalk, "walk-1")
		require.True(t, isMarkForDeleteOnly(obj, previous))
	})

	t.Run("removing the terminating label after a failed delete", func(t *testing.T) {
		labeled := managedObject(t, repoManager, "folders/f.json", terminating)
		require.True(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", nil), labeled))
	})

	t.Run("deletion timestamp", func(t *testing.T) {
		now := v1.Now()
		require.True(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.DeletionTimestamp = &now
		}), previous))
	})

	t.Run("unchanged", func(t *testing.T) {
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", nil), previous))
	})

	t.Run("other labels", func(t *testing.T) {
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.Labels = map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating, "x": "y"}
		}), previous))
	})

	t.Run("source path", func(t *testing.T) {
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/other.json", terminating), previous))
	})

	t.Run("server-set annotations", func(t *testing.T) {
		obj := managedObject(t, repoManager, "folders/f.json", terminating)
		obj.SetUpdatedBy("user:other")
		obj.SetUpdatedTimestampMillis(1)
		require.True(t, isMarkForDeleteOnly(obj, previous))
	})

	t.Run("other annotations", func(t *testing.T) {
		obj := managedObject(t, repoManager, "folders/f.json", terminating)
		obj.SetAnnotation("x", "y")
		require.False(t, isMarkForDeleteOnly(obj, previous))
	})

	t.Run("other annotations on a folder that is already terminating", func(t *testing.T) {
		labeled := managedObject(t, repoManager, "folders/f.json", terminating)
		obj := managedObject(t, repoManager, "folders/f.json", terminating)
		obj.SetAnnotation("x", "y")
		require.False(t, isMarkForDeleteOnly(obj, labeled))
	})

	t.Run("finalizers", func(t *testing.T) {
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			terminating(d)
			d.Finalizers = []string{"block"}
		}), previous))
	})

	t.Run("finalizer removed while deleting", func(t *testing.T) {
		now := v1.Now()
		deleting := managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.DeletionTimestamp = &now
			d.Finalizers = []string{"a", "b"}
		})
		require.True(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.DeletionTimestamp = &now
			d.Finalizers = []string{"b"}
		}), deleting))
	})

	t.Run("finalizer added while deleting", func(t *testing.T) {
		now := v1.Now()
		deleting := managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.DeletionTimestamp = &now
			d.Finalizers = []string{"a"}
		})
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.DeletionTimestamp = &now
			d.Finalizers = []string{"a", "block"}
		}), deleting))
	})

	t.Run("finalizer removed before the delete starts", func(t *testing.T) {
		withFinalizer := managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			d.Finalizers = []string{"a"}
		})
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", terminating), withFinalizer))
	})

	t.Run("owner references", func(t *testing.T) {
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			terminating(d)
			d.OwnerReferences = []v1.OwnerReference{{Kind: "Folder", Name: "other"}}
		}), previous))
	})

	t.Run("spec", func(t *testing.T) {
		require.False(t, isMarkForDeleteOnly(managedObject(t, repoManager, "folders/f.json", func(d *dashboard.Dashboard) {
			terminating(d)
			d.Spec.Object = map[string]any{"title": "b"}
		}), previous))
	})

	t.Run("folder", func(t *testing.T) {
		moved := managedObject(t, repoManager, "folders/f.json", terminating)
		moved.SetFolder("other")
		require.False(t, isMarkForDeleteOnly(moved, previous))
	})

	t.Run("manager", func(t *testing.T) {
		other := managedObject(t, utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "other"}, "folders/f.json", terminating)
		require.False(t, isMarkForDeleteOnly(other, previous))
	})

	t.Run("secure values", func(t *testing.T) {
		secure := func(names map[string]string) map[string]any {
			values := make(map[string]any, len(names))
			for key, name := range names {
				values[key] = map[string]any{"name": name}
			}
			return map[string]any{"secure": values}
		}
		isMark := func(t *testing.T, obj, previous *unstructured.Unstructured) bool {
			t.Helper()
			return isMarkForDeleteOnly(metaOf(t, obj), metaOf(t, previous))
		}
		old := managedUnstructured(t, true, false, secure(map[string]string{"token": "sv-1"}))

		t.Run("unchanged", func(t *testing.T) {
			obj := managedUnstructured(t, true, true, secure(map[string]string{"token": "sv-1"}))
			require.True(t, isMark(t, obj, old))
		})

		t.Run("absent on both sides", func(t *testing.T) {
			obj := managedUnstructured(t, true, true, nil)
			require.True(t, isMark(t, obj, managedUnstructured(t, true, false, nil)))
		})

		t.Run("replaced", func(t *testing.T) {
			obj := managedUnstructured(t, true, true, secure(map[string]string{"token": "sv-2"}))
			require.False(t, isMark(t, obj, old))
		})

		t.Run("removed", func(t *testing.T) {
			obj := managedUnstructured(t, true, true, nil)
			require.False(t, isMark(t, obj, old))
		})

		t.Run("added", func(t *testing.T) {
			obj := managedUnstructured(t, true, true, secure(map[string]string{"token": "sv-1", "other": "sv-2"}))
			require.False(t, isMark(t, obj, old))
		})
	})
}

func metaOf(t *testing.T, obj runtime.Object) utils.GrafanaMetaAccessor {
	t.Helper()
	accessor, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	return accessor
}

// managedUnstructured builds a resource that has a spec and the given top-level fields, such as secure or blobs.
// A managed one belongs to the repository that managedObject uses.
func managedUnstructured(t *testing.T, managed, terminating bool, extra map[string]any) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "example.grafana.app/v1",
		"kind":       "Example",
		"metadata":   map[string]any{"name": "test", "namespace": "default", "uid": "u1"},
		"spec":       map[string]any{"title": "a"},
	}}
	maps.Copy(obj.Object, extra)
	if terminating {
		obj.SetLabels(map[string]string{utils.LabelKeyFolderTerminating: utils.LabelValueFolderTerminating})
	}
	if managed {
		accessor := metaOf(t, obj)
		accessor.SetManagerProperties(repoManager)
		accessor.SetSourceProperties(utils.SourceProperties{Path: "folders/f.json"})
	}
	return obj
}

// An orphaned resource may start its delete, but it must not smuggle other writes through that bypass.
func TestPrepareObjectForUpdateOrphanedDelete(t *testing.T) {
	newStorage := func(t *testing.T, secureStore secret.InlineSecureValueSupport) *Storage {
		t.Helper()
		repoStorage, _ := repositoryServer(t, http.StatusNotFound)
		s := testStorage(t, nil)
		s.configProvider = repoStorage.configProvider
		s.opts.SecureValues = secureStore
		return s
	}
	secure := func(name string) map[string]any {
		return map[string]any{"secure": map[string]any{"token": map[string]any{"name": name}}}
	}
	blobs := func(uid string) map[string]any {
		return map[string]any{"blobs": map[string]any{"file": map[string]any{"uid": uid}}}
	}

	t.Run("allows the terminating label alone", func(t *testing.T) {
		s := newStorage(t, secret.NewMockInlineSecureValueSupport(t)) // keeping a reference calls nothing
		previous := managedUnstructured(t, true, false, secure("sv-1"))
		obj := managedUnstructured(t, true, true, secure("sv-1"))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
	})

	t.Run("allows the terminating label when the write leaves out the secure values", func(t *testing.T) {
		s := newStorage(t, nil)
		previous := managedUnstructured(t, true, false, secure("sv-1"))
		obj := managedUnstructured(t, true, true, nil)

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
	})

	t.Run("rejects a replaced secure value", func(t *testing.T) {
		secureStore := secret.NewMockInlineSecureValueSupport(t)
		secureStore.On("CreateInline", mock.Anything, mock.Anything, resource.RawSecureValue("new-secret"), (*string)(nil)).
			Return("sv-2", nil).Once()
		s := newStorage(t, secureStore)
		previous := managedUnstructured(t, true, false, secure("sv-1"))
		obj := managedUnstructured(t, true, true, map[string]any{
			"secure": map[string]any{"token": map[string]any{"create": "new-secret"}},
		})

		v, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
		// The caller deletes what preparation created, so the rejected write leaves no secret behind.
		require.Equal(t, []string{"sv-2"}, v.createdSecureValues)
	})

	t.Run("rejects a renamed secure value reference", func(t *testing.T) {
		s := newStorage(t, secret.NewMockInlineSecureValueSupport(t))
		previous := managedUnstructured(t, true, false, secure("sv-1"))
		obj := managedUnstructured(t, true, true, secure("sv-2"))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
	})

	t.Run("rejects a removed secure value", func(t *testing.T) {
		s := newStorage(t, secret.NewMockInlineSecureValueSupport(t))
		previous := managedUnstructured(t, true, false, secure("sv-1"))
		obj := managedUnstructured(t, true, true, map[string]any{
			"secure": map[string]any{"token": map[string]any{"remove": true}},
		})

		v, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
		require.True(t, v.hasChanged)
	})

	// The accessor returns this form as the live map, so preparing the update must not change the previous one.
	liveSecure := func(values resource.InlineSecureValues) map[string]any {
		return map[string]any{"secure": values}
	}

	t.Run("allows the terminating label alone when the secure values are a live map", func(t *testing.T) {
		s := newStorage(t, secret.NewMockInlineSecureValueSupport(t))
		previous := managedUnstructured(t, true, false, liveSecure(resource.InlineSecureValues{"token": {Name: "sv-1"}}))
		obj := managedUnstructured(t, true, true, liveSecure(resource.InlineSecureValues{"token": {Name: "sv-1"}}))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
	})

	t.Run("rejects a removed secure value when the secure values are a live map", func(t *testing.T) {
		s := newStorage(t, secret.NewMockInlineSecureValueSupport(t))
		previous := managedUnstructured(t, true, false, liveSecure(resource.InlineSecureValues{"token": {Name: "sv-1"}}))
		obj := managedUnstructured(t, true, true, liveSecure(resource.InlineSecureValues{"token": {Remove: true}}))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
	})

	t.Run("allows unchanged blobs", func(t *testing.T) {
		s := newStorage(t, nil)
		previous := managedUnstructured(t, true, false, blobs("b-1"))
		obj := managedUnstructured(t, true, true, blobs("b-1"))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
	})

	t.Run("rejects changed blobs", func(t *testing.T) {
		s := newStorage(t, nil)
		previous := managedUnstructured(t, true, false, blobs("b-1"))
		obj := managedUnstructured(t, true, true, blobs("b-2"))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
	})

	t.Run("rejects removed blobs", func(t *testing.T) {
		s := newStorage(t, nil)
		previous := managedUnstructured(t, true, false, blobs("b-1"))
		obj := managedUnstructured(t, true, true, nil)

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.ErrorIs(t, err, errResourceIsManagedInRepository)
	})

	t.Run("allows changed blobs when the write releases the manager", func(t *testing.T) {
		s := newStorage(t, nil)
		previous := managedUnstructured(t, true, false, blobs("b-1"))
		obj := managedUnstructured(t, false, false, blobs("b-2"))

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
	})
}

// Releasing goes from the top folder down: a resource cannot become unmanaged inside a folder that the
// repository still manages, even when the repository is gone.
func TestPrepareObjectForUpdateOrphanedRelease(t *testing.T) {
	editor := func(t *testing.T) context.Context {
		return identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authtypes.TypeUser, UserID: 2, OrgRole: authtypes.RoleEditor})
	}
	storageWithParent := func(t *testing.T, parentManaged bool) *Storage {
		t.Helper()
		parent := managedUnstructured(t, parentManaged, false, nil)
		parent.SetName("parent")
		raw, err := parent.MarshalJSON()
		require.NoError(t, err)

		repoStorage, _ := repositoryServer(t, http.StatusNotFound)
		s := testStorage(t, &failingStorageClient{value: raw})
		s.configProvider = repoStorage.configProvider
		s.opts.EnableFolderSupport = true
		return s
	}
	inParent := func(t *testing.T, managed bool) *unstructured.Unstructured {
		t.Helper()
		obj := managedUnstructured(t, managed, false, nil)
		metaOf(t, obj).SetFolder("parent")
		return obj
	}

	t.Run("rejects a release inside a folder the repository still manages", func(t *testing.T) {
		s := storageWithParent(t, true)

		_, err := s.prepareObjectForUpdate(editor(t), inParent(t, false), inParent(t, true))
		require.True(t, apierrors.IsForbidden(err), "got %v", err)
		require.ErrorContains(t, err, "folder is managed by")
	})

	t.Run("allows a release inside a folder that was released first", func(t *testing.T) {
		s := storageWithParent(t, false)

		_, err := s.prepareObjectForUpdate(editor(t), inParent(t, false), inParent(t, true))
		require.NoError(t, err)
	})
}

func TestPrepareObjectForUpdateTakeoverBy(t *testing.T) {
	editor := func(t *testing.T) context.Context {
		return identity.WithRequester(t.Context(), &identity.StaticRequester{Type: authtypes.TypeUser, UserID: 2, OrgRole: authtypes.RoleEditor})
	}
	newStorage := func(t *testing.T) *Storage {
		t.Helper()
		repoStorage, _ := repositoryServer(t, http.StatusNotFound)
		s := testStorage(t, nil)
		s.configProvider = repoStorage.configProvider
		return s
	}
	withTakeover := func(t *testing.T, obj *unstructured.Unstructured, value string) *unstructured.Unstructured {
		t.Helper()
		metaOf(t, obj).SetAnnotation(utils.AnnoKeyTakeoverBy, value)
		return obj
	}

	t.Run("an orphan release cannot also set the annotation", func(t *testing.T) {
		s := newStorage(t)
		previous := managedUnstructured(t, true, false, nil)
		obj := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:other")

		_, err := s.prepareObjectForUpdate(editor(t), obj, previous)
		require.NoError(t, err)
		require.Empty(t, metaOf(t, obj).GetAnnotation(utils.AnnoKeyTakeoverBy))
	})

	t.Run("an update that leaves the annotation out keeps it", func(t *testing.T) {
		s := newStorage(t)
		previous := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:a")
		obj := managedUnstructured(t, false, false, nil)

		_, err := s.prepareObjectForUpdate(editor(t), obj, previous)
		require.NoError(t, err)
		require.Equal(t, "repo:a", metaOf(t, obj).GetAnnotation(utils.AnnoKeyTakeoverBy))
	})

	t.Run("an update that leaves the annotation out keeps it for an admin too", func(t *testing.T) {
		s := newStorage(t)
		previous := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:a")
		obj := managedUnstructured(t, false, false, nil)

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
		require.Equal(t, "repo:a", metaOf(t, obj).GetAnnotation(utils.AnnoKeyTakeoverBy))
	})

	t.Run("an admin clears the annotation with an empty value", func(t *testing.T) {
		s := newStorage(t)
		previous := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:a")
		obj := managedUnstructured(t, false, false, nil)
		obj.SetAnnotations(map[string]string{utils.AnnoKeyTakeoverBy: ""})

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
		_, present := obj.GetAnnotations()[utils.AnnoKeyTakeoverBy]
		require.False(t, present)
	})

	t.Run("an editor cannot clear the annotation", func(t *testing.T) {
		s := newStorage(t)
		previous := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:a")
		obj := managedUnstructured(t, false, false, nil)
		obj.SetAnnotations(map[string]string{utils.AnnoKeyTakeoverBy: ""})

		_, err := s.prepareObjectForUpdate(editor(t), obj, previous)
		require.NoError(t, err)
		require.Equal(t, "repo:a", metaOf(t, obj).GetAnnotation(utils.AnnoKeyTakeoverBy))
	})

	t.Run("an editor cannot change the annotation", func(t *testing.T) {
		s := newStorage(t)
		previous := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:a")
		obj := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:b")

		_, err := s.prepareObjectForUpdate(editor(t), obj, previous)
		require.NoError(t, err)
		require.Equal(t, "repo:a", metaOf(t, obj).GetAnnotation(utils.AnnoKeyTakeoverBy))
	})

	t.Run("an admin cannot change the annotation", func(t *testing.T) {
		s := newStorage(t)
		previous := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:a")
		obj := withTakeover(t, managedUnstructured(t, false, false, nil), "repo:b")

		_, err := s.prepareObjectForUpdate(testContext(t), obj, previous)
		require.NoError(t, err)
		require.Equal(t, "repo:a", metaOf(t, obj).GetAnnotation(utils.AnnoKeyTakeoverBy))
	})
}

func TestManagedAuthorizer_ManagerKindConflict(t *testing.T) {
	_, provisioner, err := identity.WithProvisioningIdentity(t.Context(), "default")
	require.NoError(t, err)
	for _, current := range []utils.ManagerProperties{
		{Kind: utils.ManagerKindTerraform, Identity: "terraform-provider", AllowsEdits: true},
		{Kind: utils.ManagerKindClassicFP}, //nolint:staticcheck
	} {
		t.Run(string(current.Kind), func(t *testing.T) {
			old, err := utils.MetaAccessor(&unstructured.Unstructured{})
			require.NoError(t, err)
			old.SetManagerProperties(current)
			obj, err := utils.MetaAccessor(&unstructured.Unstructured{})
			require.NoError(t, err)
			obj.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "dashboards"})

			err = identity.CheckManagerOnUpdate(provisioner, obj, old)
			require.Error(t, err)
			require.True(t, apierrors.IsForbidden(err))
			require.True(t, utils.IsForbiddenManagerKindChangeError(err))
			require.True(t, apierrors.HasStatusCause(err, "ResourceManagerKindConflict"))
			require.Contains(t, err.Error(), string(current.Kind))
			require.Contains(t, err.Error(), `to "repo" (identity "dashboards")`)
		})
	}
}

func TestManagedAuthorizer(t *testing.T) {
	user := &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "uuu"}
	serverAdmin := &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "server-admin-uuu", IsGrafanaAdmin: true}
	orgAdmin := &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "org-admin-uuu", OrgRole: authtypes.RoleAdmin}
	_, provisioner, err := identity.WithProvisioningIdentity(t.Context(), "default")
	require.NoError(t, err)

	tests := []struct {
		name string
		auth authtypes.AuthInfo
		obj  runtime.Object
		old  runtime.Object
		err  string
	}{
		{
			name: "user can create",
			auth: user,
			obj:  &unstructured.Unstructured{},
		},
		{
			name: "provisioning can create",
			auth: provisioner,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "user can not create provisioned resource",
			auth: user,
			err:  "this resource is managed by a repository",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "user can not update provisioned resource",
			auth: user,
			err:  "Can not remove resource manager from resource",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "provisioner can remove manager flags",
			auth: provisioner,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "provisioner can add manager flags",
			auth: provisioner,
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
				},
			},
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "changing manager identity is blocked",
			auth: provisioner,
			err:  "Cannot change resource manager",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "xyz",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			// Classic kinds have an unstable or absent identity (a file-provisioning
			// reader name, or empty for API/converted-Prometheus), so identity changes
			// within the same classic kind are allowed rather than blocked.
			name: "classic file-provisioning: identity change is allowed",
			auth: provisioner,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicFP), //nolint:staticcheck
						utils.AnnoKeyManagerIdentity: "reader-b",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicFP), //nolint:staticcheck
						utils.AnnoKeyManagerIdentity: "reader-a",
					},
				},
			},
		},
		{
			name: "classic converted-prometheus: identity change is allowed",
			auth: user,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicConvertedPrometheus), //nolint:staticcheck
						utils.AnnoKeyManagerIdentity: "b",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicConvertedPrometheus), //nolint:staticcheck
						utils.AnnoKeyManagerIdentity: "a",
					},
				},
			},
		},
		{
			// The classic exemption must not open a bypass: switching an existing
			// non-classic manager to a classic kind is still a kind change and is
			// blocked by the kind guard before the identity check is reached.
			name: "changing a repo manager to a classic kind is blocked",
			auth: provisioner,
			err:  "Cannot change resource manager kind",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicFP), //nolint:staticcheck
						utils.AnnoKeyManagerIdentity: "reader-a",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "reader-a",
					},
				},
			},
		},
		{
			// Non-classic managers keep the identity-immutability guarantee.
			name: "kubectl: identity change is still blocked",
			auth: provisioner,
			err:  "Cannot change resource manager identity",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindKubectl),
						utils.AnnoKeyManagerIdentity: "b",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindKubectl),
						utils.AnnoKeyManagerIdentity: "a",
					},
				},
			},
		},
		{
			name: "changing manager kind is blocked",
			auth: provisioner,
			err:  "Cannot change resource manager",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindKubectl),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "changing manager kind and identity is blocked",
			auth: provisioner,
			err:  "Cannot change resource manager",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "def",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "abc",
					},
				},
			},
		},
		{
			name: "terraform: legacy (User-Agent) → new (simple ID) allowed (migration)",
			auth: user,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "grafana-terraform-provider",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "Terraform/crossTF000 (+https://www.terraform.io) terraform-provider-grafana/crossplane",
					},
				},
			},
		},
		{
			name: "terraform: new (simple ID) → new (different simple ID) blocked",
			auth: user,
			err:  "Cannot change Terraform manager ID; stable custom IDs are immutable",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "my-terraform-provider-v2",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "my-terraform-provider",
					},
				},
			},
		},
		{
			name: "terraform: legacy (User-Agent) → legacy (different User-Agent) allowed",
			auth: user,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "Terraform/1.6.0 (+https://www.terraform.io) terraform-provider-grafana/v4.0.0",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "Terraform/crossTF000 (+https://www.terraform.io) terraform-provider-grafana/crossplane",
					},
				},
			},
		},
		{
			name: "terraform: new (simple ID) → legacy (User-Agent) blocked (no reverting)",
			auth: user,
			err:  "Cannot change Terraform manager ID back to User-Agent format",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "Terraform/1.5.0 (+https://www.terraform.io) terraform-provider-grafana/v3.0.0",
					},
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
						utils.AnnoKeyManagerIdentity: "grafana-terraform-provider",
					},
				},
			},
		},
		{
			name: "provisioning service identity",
			auth: &identity.StaticRequester{
				Type:              authtypes.TypeAccessPolicy,
				UserUID:           "random-uid",
				AccessTokenClaims: &authn.Claims[authn.AccessTokenClaims]{Rest: authn.AccessTokenClaims{ServiceIdentity: provisioning.GROUP}},
			},
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo),
					},
				},
			},
		},
		{
			name: "audience includes provisioning group without the service identity",
			auth: &audienceAuthInfo{
				StaticRequester: &identity.StaticRequester{Type: authtypes.TypeAccessPolicy, UserUID: "random-uid"},
				audience:        []string{provisioning.GROUP},
			},
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo),
					},
				},
			},
			err: "this resource is managed by a repository",
		},
		{
			name: "server admin can release repo-managed dashboard",
			auth: serverAdmin,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "my-repo",
					},
				},
			},
		},
		{
			name: "server admin can release repo-managed folder",
			auth: serverAdmin,
			obj: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"generation": int64(1),
					},
				},
			},
			old: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"generation": int64(2),
						"annotations": map[string]interface{}{
							utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
							utils.AnnoKeyManagerIdentity: "my-repo",
						},
					},
				},
			},
		},
		{
			name: "org admin can release repo-managed dashboard",
			auth: orgAdmin,
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "my-repo",
					},
				},
			},
		},
		{
			name: "non-admin user cannot release repo-managed resource",
			auth: user,
			err:  "Can not remove resource manager from resource",
			obj: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 1,
				},
			},
			old: &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Generation: 2,
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "my-repo",
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj, err := utils.MetaAccessor(tt.obj)
			require.NoError(t, err)

			if tt.old == nil {
				err = identity.CheckManagerOnCreate(tt.auth, obj)
			} else {
				old, _ := utils.MetaAccessor(tt.old)
				err = identity.CheckManagerOnUpdate(tt.auth, obj, old)
			}

			if tt.err != "" {
				require.ErrorContains(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestManagedResourceCommitMessage(t *testing.T) {
	tests := []struct {
		name        string
		objectName  string
		annotations map[string]string
		action      resourcepb.WatchEvent_Type
		want        string
	}{
		{
			name:       "uses grafana.app/message annotation when set (MODIFIED)",
			objectName: "dash-uid",
			annotations: map[string]string{
				utils.AnnoKeyMessage: "Custom commit message",
			},
			action: resourcepb.WatchEvent_MODIFIED,
			want:   "Custom commit message",
		},
		{
			name:       "annotation wins over action-specific fallback (DELETED)",
			objectName: "dash-uid",
			annotations: map[string]string{
				utils.AnnoKeyMessage: "Custom delete message",
			},
			action: resourcepb.WatchEvent_DELETED,
			want:   "Custom delete message",
		},
		{
			name:        "MODIFIED falls back to 'Update <name>' when annotation is absent",
			objectName:  "dash-uid",
			annotations: nil,
			action:      resourcepb.WatchEvent_MODIFIED,
			want:        "Update dash-uid",
		},
		{
			name:        "ADDED falls back to 'Create <name>' when annotation is absent",
			objectName:  "dash-uid",
			annotations: nil,
			action:      resourcepb.WatchEvent_ADDED,
			want:        "Create dash-uid",
		},
		{
			name:        "DELETED falls back to 'Delete <name>' when annotation is absent",
			objectName:  "dash-uid",
			annotations: nil,
			action:      resourcepb.WatchEvent_DELETED,
			want:        "Delete dash-uid",
		},
		{
			name:       "MODIFIED falls back to 'Update <name>' when annotation is an empty string",
			objectName: "dash-uid",
			annotations: map[string]string{
				utils.AnnoKeyMessage: "",
			},
			action: resourcepb.WatchEvent_MODIFIED,
			want:   "Update dash-uid",
		},
		{
			name:       "preserves whitespace-only annotation verbatim",
			objectName: "dash-uid",
			annotations: map[string]string{
				utils.AnnoKeyMessage: "   ",
			},
			action: resourcepb.WatchEvent_MODIFIED,
			want:   "   ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj := &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Name:        tt.objectName,
					Annotations: tt.annotations,
				},
			}
			accessor, err := utils.MetaAccessor(obj)
			require.NoError(t, err)
			require.Equal(t, tt.want, managedResourceCommitMessage(accessor, tt.action))
		})
	}
}

// audienceAuthInfo reports an access token audience, which StaticRequester does not.
type audienceAuthInfo struct {
	*identity.StaticRequester
	audience []string
}

func (a *audienceAuthInfo) GetAudience() []string { return a.audience }

// fakeRestConfigProvider returns a rest.Config pointing at an arbitrary host,
// used so tests can capture proxied REST requests with an httptest.Server.
type fakeRestConfigProvider struct {
	host string
}

func (f *fakeRestConfigProvider) GetRestConfig(_ context.Context) (*clientrest.Config, error) {
	return &clientrest.Config{Host: f.host}, nil
}

func TestHandleManagedResourceRouting_ForwardsCommitMessage(t *testing.T) {
	tests := []struct {
		name        string
		action      resourcepb.WatchEvent_Type
		annotations map[string]string
		wantMethod  string
		wantMessage string
	}{
		{
			name:   "MODIFIED uses grafana.app/message annotation",
			action: resourcepb.WatchEvent_MODIFIED,
			annotations: map[string]string{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
				utils.AnnoKeyManagerIdentity: "my-repo",
				utils.AnnoKeySourcePath:      "dashboards/dash.json",
				utils.AnnoKeyMessage:         "Custom commit message",
			},
			wantMethod:  http.MethodPut,
			wantMessage: "Custom commit message",
		},
		{
			name:   "MODIFIED falls back to 'Update <name>' when annotation is absent",
			action: resourcepb.WatchEvent_MODIFIED,
			annotations: map[string]string{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
				utils.AnnoKeyManagerIdentity: "my-repo",
				utils.AnnoKeySourcePath:      "dashboards/dash.json",
			},
			wantMethod:  http.MethodPut,
			wantMessage: "Update dash-uid",
		},
		{
			name:   "ADDED also forwards the commit message",
			action: resourcepb.WatchEvent_ADDED,
			annotations: map[string]string{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
				utils.AnnoKeyManagerIdentity: "my-repo",
				utils.AnnoKeySourcePath:      "dashboards/dash.json",
				utils.AnnoKeyMessage:         "Create dash.json",
			},
			wantMethod:  http.MethodPost,
			wantMessage: "Create dash.json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured struct {
				method string
				path   string
				query  url.Values
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				captured.method = r.Method
				captured.path = r.URL.Path
				captured.query = r.URL.Query()
				// Return a 5xx so the caller short-circuits before reaching
				// the post-write s.Get call (which would need a full store).
				http.Error(w, "intentional test failure", http.StatusInternalServerError)
			}))
			t.Cleanup(server.Close)

			s := &Storage{configProvider: &fakeRestConfigProvider{host: server.URL}}
			obj := &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Name:        "dash-uid",
					Namespace:   "default",
					Annotations: tt.annotations,
				},
			}

			cleanupSafe, err := s.handleManagedResourceRouting(
				t.Context(),
				errResourceIsManagedInRepository,
				tt.action,
				"/default/dashboards/dash-uid",
				obj,
				&dashboard.Dashboard{},
			)
			// The test server returns an error; surface that as a non-nil error.
			require.Error(t, err)
			// Once the request is sent the write may have applied, so cleanup is never safe.
			require.False(t, cleanupSafe, "a sent request must not report cleanupSafe")

			require.Equal(t, tt.wantMethod, captured.method, "HTTP method")
			require.Contains(t, captured.path, "/namespaces/default/repositories/my-repo/files/dashboards/dash.json",
				"request path should target the provisioning files endpoint")
			require.Equal(t, tt.wantMessage, captured.query.Get("message"), "message query parameter")
			require.Equal(t, "true", captured.query.Get("skipDryRun"), "skipDryRun query parameter should be forwarded")
		})
	}
}

// A write that is rerouted to a repository that no longer exists is forbidden, not a conflict, because a retry
// cannot succeed. The caller must not see the not-found of a repository it never asked for.
func TestHandleManagedResourceRouting_RepositoryGone(t *testing.T) {
	for name, action := range map[string]resourcepb.WatchEvent_Type{
		"MODIFIED": resourcepb.WatchEvent_MODIFIED,
		"ADDED":    resourcepb.WatchEvent_ADDED,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := repositoryServer(t, http.StatusNotFound)
			obj := &dashboard.Dashboard{
				ObjectMeta: v1.ObjectMeta{
					Name:      "dash-uid",
					Namespace: "default",
					Annotations: map[string]string{
						utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
						utils.AnnoKeyManagerIdentity: "my-repo",
						utils.AnnoKeySourcePath:      "dashboards/dash.json",
					},
				},
			}

			cleanupSafe, err := s.handleManagedResourceRouting(
				t.Context(), errResourceIsManagedInRepository, action, "/default/dashboards/dash-uid", obj, &dashboard.Dashboard{})

			require.True(t, apierrors.IsForbidden(err), "got %v", err)
			require.False(t, isRetryableStorageError(err), "got %v", err)
			require.ErrorContains(t, err, errManagerGone.Error())
			require.True(t, cleanupSafe, "the repository is gone, so nothing was written")
		})
	}
}

// A lookup that fails must not count as a deleted repository.
func TestManagerRepositoryGone_LookupFails(t *testing.T) {
	s, _ := repositoryServer(t, http.StatusInternalServerError)

	require.False(t, s.managerRepositoryGone(t.Context(), managedObject(t, repoManager, "dashboards/d.json", nil)))
}

// rereadClient returns a higher resource version on every read, as if the resource changed between reads.
type rereadClient struct {
	resourceclient.ResourceClient
	value          []byte
	reads          int64
	deleteVersions []int64
}

func (c *rereadClient) Read(context.Context, *resourcepb.ReadRequest, ...grpc.CallOption) (*resourcepb.ReadResponse, error) {
	c.reads++
	return &resourcepb.ReadResponse{Value: c.value, ResourceVersion: c.reads}, nil
}

func (c *rereadClient) Delete(_ context.Context, req *resourcepb.DeleteRequest, _ ...grpc.CallOption) (*resourcepb.DeleteResponse, error) {
	c.deleteVersions = append(c.deleteVersions, req.ResourceVersion)
	return &resourcepb.DeleteResponse{ResourceVersion: c.reads + 1}, nil
}

func TestDeleteOrphanedResourceKeepsValidatedResourceVersion(t *testing.T) {
	raw, err := json.Marshal(map[string]any{
		"apiVersion": "example.grafana.app/v1",
		"kind":       "Example",
		"metadata": map[string]any{
			"namespace": "default",
			"name":      "test",
			"uid":       "u1",
			"annotations": map[string]any{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindRepo),
				utils.AnnoKeyManagerIdentity: "my-repo",
				utils.AnnoKeySourcePath:      "dashboards/dash.json",
			},
		},
	})
	require.NoError(t, err)

	client := &rereadClient{value: raw}
	s := testStorage(t, client)
	// The repository is gone, so the routing re-reads the resource and then reports errManagerGone.
	repoStorage, _ := repositoryServer(t, http.StatusNotFound)
	s.configProvider = repoStorage.configProvider

	err = s.Delete(testContext(t), "example/test", &unstructured.Unstructured{}, nil, nil, nil, storage.DeleteOptions{})
	require.NoError(t, err)

	require.Equal(t, int64(2), client.reads, "the routing must re-read the resource")
	require.Equal(t, []int64{1}, client.deleteVersions, "the delete must use the version that passed the checks, not the re-read one")
}

func TestEnsureSameRepoManager(t *testing.T) {
	tests := []struct {
		name            string
		folderManager   *utils.ManagerProperties
		resourceManager *utils.ManagerProperties
		expectError     bool
	}{
		{
			name:            "unmanaged folder, unmanaged resource",
			folderManager:   nil,
			resourceManager: nil,
			expectError:     false,
		},
		{
			name:          "unmanaged folder, resource managed by repo",
			folderManager: nil,
			resourceManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			expectError: false,
		},
		{
			name: "folder and resource managed by same repo",
			folderManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			resourceManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			expectError: false,
		},
		{
			name: "folder managed by repo, resource unmanaged",
			folderManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			resourceManager: nil,
			expectError:     true,
		},
		{
			name: "folder and resource managed by different repos",
			folderManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			resourceManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-2",
			},
			expectError: true,
		},
		{
			name: "folder managed by repo, resource managed by plugin",
			folderManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			resourceManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindPlugin,
				Identity: "plugin-1",
			},
			expectError: true,
		},
		{
			name: "folder managed by terraform — skipped (non-repo)",
			folderManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindTerraform,
				Identity: "tf-1",
			},
			resourceManager: nil,
			expectError:     false,
		},
		{
			name: "folder managed by kubectl — skipped (non-repo)",
			folderManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindKubectl,
				Identity: "k-1",
			},
			resourceManager: &utils.ManagerProperties{
				Kind:     utils.ManagerKindKubectl,
				Identity: "k-2",
			},
			expectError: false,
		},
	}

	makeAccessor := func(t *testing.T, mgr *utils.ManagerProperties) utils.GrafanaMetaAccessor {
		t.Helper()
		obj := &dashboard.Dashboard{ObjectMeta: v1.ObjectMeta{Name: "test", Namespace: "default"}}
		accessor, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		if mgr != nil {
			accessor.SetManagerProperties(*mgr)
		}
		return accessor
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folder := makeAccessor(t, tt.folderManager)
			resource := makeAccessor(t, tt.resourceManager)

			err := utils.CheckSameRepoManager(folder, resource)
			if tt.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestClassicFileProvisioningAssignment covers the gate on assigning classic-file-provisioning
// provenance. It fires only where the provenance is acquired, so delete, rewrite-in-place
// (allowUiUpdates) and annotation removal must all keep working.
func TestClassicFileProvisioningAssignment(t *testing.T) {
	user := &identity.StaticRequester{Type: authtypes.TypeUser, UserUID: "uuu"}
	_, serviceIdentity := identity.WithServiceIdentity(t.Context(), 1)

	classicFP := func(mutate ...func(map[string]string)) *dashboard.Dashboard {
		annotations := map[string]string{
			utils.AnnoKeyManagerKind:     string(utils.ManagerKindClassicFP), // nolint:staticcheck
			utils.AnnoKeyManagerIdentity: "default",
			utils.AnnoKeySourcePath:      "/etc/grafana/provisioning/dashboards/x.json",
		}
		for _, m := range mutate {
			m(annotations)
		}
		return &dashboard.Dashboard{ObjectMeta: v1.ObjectMeta{Annotations: annotations}}
	}
	unmanaged := func() *dashboard.Dashboard { return &dashboard.Dashboard{} }

	const forbidden = "Can not set the classic-file-provisioning resource manager"

	tests := []struct {
		name string
		auth authtypes.AuthInfo
		obj  runtime.Object
		old  runtime.Object // nil => exercise the create path
		err  string
	}{
		{
			// The vulnerability.
			name: "user can not forge classic-file-provisioning on create",
			auth: user,
			obj:  classicFP(),
			err:  forbidden,
		},
		{
			name: "file provisioner can create classic-file-provisioning resource",
			auth: serviceIdentity,
			obj:  classicFP(),
		},
		{
			name: "user can still create an unmanaged resource",
			auth: user,
			obj:  unmanaged(),
		},
		{
			// Same forgery, via update.
			name: "user can not add classic-file-provisioning to an unmanaged resource",
			auth: user,
			obj:  classicFP(),
			old:  unmanaged(),
			err:  forbidden,
		},
		{
			name: "file provisioner can add classic-file-provisioning to an unmanaged resource",
			auth: serviceIdentity,
			obj:  classicFP(),
			old:  unmanaged(),
		},
		{
			name: "user can update a resource that already carries the manager",
			auth: user,
			obj:  classicFP(func(a map[string]string) { a[utils.AnnoKeySourcePath] = "/etc/grafana/provisioning/dashboards/y.json" }),
			old:  classicFP(),
		},
		{
			name: "user can update a resource the manager allows edits on",
			auth: user,
			obj:  classicFP(func(a map[string]string) { a[utils.AnnoKeyManagerAllowsEdits] = "true" }),
			old:  classicFP(func(a map[string]string) { a[utils.AnnoKeyManagerAllowsEdits] = "true" }),
		},
		{
			// Recovery path for anything forged before the gate shipped.
			name: "user can remove the classic-file-provisioning manager",
			auth: user,
			obj:  unmanaged(),
			old:  classicFP(),
		},
		{
			// Scoped to classic-FP: plugin provenance is set by /api/dashboards/import as
			// the signed-in user, so gating it would break plugin dashboard import.
			name: "user can still set plugin provenance",
			auth: user,
			obj: &dashboard.Dashboard{ObjectMeta: v1.ObjectMeta{Annotations: map[string]string{
				utils.AnnoKeyManagerKind:     string(utils.ManagerKindPlugin),
				utils.AnnoKeyManagerIdentity: "grafana-clock-panel",
			}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj, err := utils.MetaAccessor(tt.obj)
			require.NoError(t, err)

			if tt.old == nil {
				err = identity.CheckManagerOnCreate(tt.auth, obj)
			} else {
				old, oldErr := utils.MetaAccessor(tt.old)
				require.NoError(t, oldErr)
				err = identity.CheckManagerOnUpdate(tt.auth, obj, old)
			}

			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.err)
		})
	}

	// Delete is unchanged: gating here would break admin deletes of genuinely provisioned
	// resources, which are protected above storage.
	t.Run("delete of a classic-file-provisioning resource is unchanged", func(t *testing.T) {
		obj, err := utils.MetaAccessor(classicFP())
		require.NoError(t, err)
		require.NoError(t, identity.CheckManagerOnDelete(user, obj))
	})
}
