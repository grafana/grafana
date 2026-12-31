package resources

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestIsManagedByRepository(t *testing.T) {
	for _, tt := range []struct {
		name    string
		manager utils.ManagerProperties
		want    bool
	}{
		{
			name:    "matching repository",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "repo-1"},
			want:    true,
		},
		{
			name:    "matching repository allows edits",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "repo-1", AllowsEdits: true},
			want:    true,
		},
		{
			name:    "different repository",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "repo-2"},
		},
		{
			name:    "different repository allows edits",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "repo-2", AllowsEdits: true},
		},
		{
			name:    "matching identity with a different manager kind",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindPlugin, Identity: "repo-1"},
		},
		{
			name:    "different manager kind allows edits",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindPlugin, Identity: "repo-1", AllowsEdits: true},
		},
		{
			name:    "missing manager kind",
			manager: utils.ManagerProperties{Identity: "repo-1"},
		},
		{
			name:    "missing manager identity",
			manager: utils.ManagerProperties{Kind: utils.ManagerKindRepo},
		},
		{name: "unmanaged resource"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, isManagedByRepository(tt.manager, "repo-1"))
		})
	}
}

func TestCheckResourceOwnership(t *testing.T) {
	tests := []struct {
		name              string
		existingResource  *unstructured.Unstructured
		requestingManager utils.ManagerProperties
		expectError       bool
		expectedMessage   string
	}{
		{
			name:             "no existing resource - allow operation",
			existingResource: nil, // Explicitly nil to represent non-existing resource
			requestingManager: utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			expectError: false,
		},
		{
			name: "existing resource with no manager - deny operation",
			existingResource: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"name": "test-resource",
					},
				},
			},
			requestingManager: utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			expectError:     true,
			expectedMessage: "resource 'test-resource' already exists and is not managed",
		},
		{
			name: "same manager - allow operation",
			existingResource: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"name": "test-resource",
						"annotations": map[string]interface{}{
							utils.AnnoKeyManagerKind:     "repo",
							utils.AnnoKeyManagerIdentity: "repo-1",
						},
					},
				},
			},
			requestingManager: utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			expectError: false,
		},
		{
			name: "different manager but allows edits - allow operation",
			existingResource: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"name": "test-resource",
						"annotations": map[string]interface{}{
							utils.AnnoKeyManagerKind:        "repo",
							utils.AnnoKeyManagerIdentity:    "repo-1",
							utils.AnnoKeyManagerAllowsEdits: "true",
						},
					},
				},
			},
			requestingManager: utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-2",
			},
			expectError: false,
		},
		{
			name: "different manager and doesn't allow edits - deny operation",
			existingResource: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"name": "test-resource",
						"annotations": map[string]interface{}{
							utils.AnnoKeyManagerKind:     "repo",
							utils.AnnoKeyManagerIdentity: "repo-1",
						},
					},
				},
			},
			requestingManager: utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-2",
			},
			expectError:     true,
			expectedMessage: "resource 'test-resource' is managed by repo 'repo-1' and cannot be modified by repo 'repo-2'",
		},
		{
			name: "different manager types - deny operation",
			existingResource: &unstructured.Unstructured{
				Object: map[string]interface{}{
					"metadata": map[string]interface{}{
						"name": "test-resource",
						"annotations": map[string]interface{}{
							utils.AnnoKeyManagerKind:     "terraform",
							utils.AnnoKeyManagerIdentity: "tf-stacks-1",
						},
					},
				},
			},
			requestingManager: utils.ManagerProperties{
				Kind:     utils.ManagerKindRepo,
				Identity: "repo-1",
			},
			expectError:     true,
			expectedMessage: "resource 'test-resource' is managed by terraform 'tf-stacks-1' and cannot be modified by repo 'repo-1'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckResourceOwnership(t.Context(), tt.existingResource, "test-resource", RepoRef{Name: tt.requestingManager.Identity})

			if tt.expectError {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.expectedMessage)
				assert.True(t, apierrors.IsBadRequest(err))
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestCheckResourceOwnership_TakeoverAllowlist(t *testing.T) {
	requestingRepo := RepoRef{Name: "repo-1"}

	unmanagedResource := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "dashboard.grafana.app/v1",
			"kind":       "Dashboard",
			"metadata": map[string]interface{}{
				"name": "dash-abc",
			},
		},
	}

	t.Run("unmanaged resource rejected without allowlist", func(t *testing.T) {
		ctx := t.Context()
		err := CheckResourceOwnership(ctx, unmanagedResource, "dash-abc", requestingRepo)
		require.Error(t, err)

		var unmanagedErr *ResourceUnmanagedConflictError
		assert.True(t, errors.As(err, &unmanagedErr))
	})

	t.Run("unmanaged resource allowed when in allowlist", func(t *testing.T) {
		allowlist := NewTakeoverAllowlist(map[ResourceIdentifier]struct{}{
			{Name: "dash-abc", Group: "dashboard.grafana.app", Kind: "Dashboard"}: {},
		})
		ctx := WithTakeoverAllowlist(t.Context(), allowlist)

		err := CheckResourceOwnership(ctx, unmanagedResource, "dash-abc", requestingRepo)
		require.NoError(t, err)
	})

	t.Run("unmanaged resource rejected when not in allowlist", func(t *testing.T) {
		allowlist := NewTakeoverAllowlist(map[ResourceIdentifier]struct{}{
			{Name: "other-dash", Group: "dashboard.grafana.app", Kind: "Dashboard"}: {},
		})
		ctx := WithTakeoverAllowlist(t.Context(), allowlist)

		err := CheckResourceOwnership(ctx, unmanagedResource, "dash-abc", requestingRepo)
		require.Error(t, err)

		var unmanagedErr *ResourceUnmanagedConflictError
		assert.True(t, errors.As(err, &unmanagedErr))
	})

	t.Run("empty allowlist still rejects unmanaged resource", func(t *testing.T) {
		allowlist := NewTakeoverAllowlist(map[ResourceIdentifier]struct{}{})
		ctx := WithTakeoverAllowlist(t.Context(), allowlist)

		err := CheckResourceOwnership(ctx, unmanagedResource, "dash-abc", requestingRepo)
		require.Error(t, err)
	})

	t.Run("nil existing resource always allowed regardless of allowlist", func(t *testing.T) {
		ctx := t.Context()
		err := CheckResourceOwnership(ctx, nil, "dash-abc", requestingRepo)
		require.NoError(t, err)
	})
}

func TestCheckResourceOwnership_TakeoverBy(t *testing.T) {
	resourceWith := func(annotations map[string]interface{}) *unstructured.Unstructured {
		return &unstructured.Unstructured{
			Object: map[string]interface{}{
				"apiVersion": "dashboard.grafana.app/v1",
				"kind":       "Dashboard",
				"metadata": map[string]interface{}{
					"name":        "dash-abc",
					"annotations": annotations,
				},
			},
		}
	}

	t.Run("unmanaged resource allowed when marked for the requesting repository", func(t *testing.T) {
		resource := resourceWith(map[string]interface{}{utils.AnnoKeyTakeoverBy: "repo:repo-1@uid-1"})
		require.NoError(t, CheckResourceOwnership(t.Context(), resource, "dash-abc", RepoRef{Name: "repo-1", UID: "uid-1"}))
	})

	t.Run("unmanaged resource rejected when marked for another repository", func(t *testing.T) {
		resource := resourceWith(map[string]interface{}{utils.AnnoKeyTakeoverBy: "repo:repo-2@uid-2"})
		err := CheckResourceOwnership(t.Context(), resource, "dash-abc", RepoRef{Name: "repo-1", UID: "uid-1"})

		var unmanagedErr *ResourceUnmanagedConflictError
		require.True(t, errors.As(err, &unmanagedErr))
	})

	t.Run("unmanaged resource rejected when a repository with the same name has another UID", func(t *testing.T) {
		resource := resourceWith(map[string]interface{}{utils.AnnoKeyTakeoverBy: "repo:repo-1@uid-1"})
		err := CheckResourceOwnership(t.Context(), resource, "dash-abc", RepoRef{Name: "repo-1", UID: "uid-new"})

		var unmanagedErr *ResourceUnmanagedConflictError
		require.True(t, errors.As(err, &unmanagedErr))
	})

	t.Run("managed resource is still rejected when marked for the requesting repository", func(t *testing.T) {
		resource := resourceWith(map[string]interface{}{
			utils.AnnoKeyTakeoverBy:      "repo:repo-1@uid-1",
			utils.AnnoKeyManagerKind:     string(utils.ManagerKindTerraform),
			utils.AnnoKeyManagerIdentity: "terraform-1",
		})
		err := CheckResourceOwnership(t.Context(), resource, "dash-abc", RepoRef{Name: "repo-1", UID: "uid-1"})

		var ownershipErr *ResourceOwnershipConflictError
		require.True(t, errors.As(err, &ownershipErr))
	})
}
