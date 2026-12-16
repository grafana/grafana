package provisioning

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apiserver/pkg/endpoints/request"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// manageChecker answers the repositories:write check the connector makes for repository "repo".
func manageChecker(t *testing.T, result error) auth.AccessChecker {
	checker := auth.NewMockAccessChecker(t)
	checker.EXPECT().Check(mock.Anything, authlib.CheckRequest{
		Verb:      utils.VerbUpdate,
		Group:     provisioning.GROUP,
		Resource:  provisioning.RepositoryResourceInfo.GetName(),
		Name:      "repo",
		Namespace: "default",
	}, "").Return(result).Once()
	return checker
}

type visibleFunc func(ctx context.Context, namespace, repository string, opts resources.ListOptions) (*provisioning.ResourceList, error)

func (f visibleFunc) ListVisible(ctx context.Context, namespace, repository string, opts resources.ListOptions) (*provisioning.ResourceList, error) {
	return f(ctx, namespace, repository, opts)
}

func TestListConnector_PagingParameters(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  resources.ListOptions
	}{
		{name: "no parameters lists everything", query: "/"},
		{name: "limit only", query: "/?limit=10", want: resources.ListOptions{Limit: 10}},
		{name: "continue only", query: "/?continue=abc", want: resources.ListOptions{Continue: "abc"}},
		{name: "both", query: "/?limit=10&continue=abc", want: resources.ListOptions{Limit: 10, Continue: "abc"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lister := resources.NewMockResourceLister(t)
			lister.EXPECT().List(mock.Anything, "default", "repo", tt.want).
				Return(&provisioning.ResourceList{}, nil).Once()

			responder := &testResponder{}
			ctx := request.WithNamespace(t.Context(), "default")
			handler, err := NewListConnector(nil, lister, nil, manageChecker(t, nil)).Connect(ctx, "repo", nil, responder)
			require.NoError(t, err)

			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.query, nil).WithContext(ctx))
			require.NoError(t, responder.err)
			require.Equal(t, 200, responder.statusCode)
		})
	}
}

func TestListConnector_RejectsAnInvalidLimit(t *testing.T) {
	for _, limit := range []string{"ten", "-1", "1.5"} {
		t.Run(limit, func(t *testing.T) {
			// No expectation on the lister: a rejected limit must not reach storage.
			lister := resources.NewMockResourceLister(t)
			responder := &testResponder{}
			ctx := request.WithNamespace(t.Context(), "default")
			// Mocks without expectations: a rejected limit must not reach authorization either.
			handler, err := NewListConnector(nil, lister, nil, auth.NewMockAccessChecker(t)).Connect(ctx, "repo", nil, responder)
			require.NoError(t, err)

			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?limit="+limit, nil).WithContext(ctx))
			require.True(t, apierrors.IsBadRequest(responder.err), "got %v", responder.err)
		})
	}
}

func TestListConnector_ListsWhatTheCallerMaySee(t *testing.T) {
	user := &identity.StaticRequester{Type: authlib.TypeUser, Namespace: "default", UserUID: "viewer"}
	anonymous := &identity.StaticRequester{Type: authlib.TypeAnonymous, Namespace: "default"}
	operator := &identity.StaticRequester{Type: authlib.TypeAccessPolicy, Namespace: "default", UserUID: "operator"}
	automation := &identity.StaticRequester{Type: authlib.TypeServiceAccount, Namespace: "default", UserUID: "terraform"}
	everything := &provisioning.ResourceList{Items: []provisioning.ResourceListItem{{Name: "everything"}}}
	visible := &provisioning.ResourceList{Items: []provisioning.ResourceListItem{{Name: "visible"}}}
	denied := apierrors.NewForbidden(provisioning.RepositoryResourceInfo.GroupResource(), "repo", errors.New("denied"))
	unauthorized := apierrors.NewUnauthorized("no requester")

	tests := []struct {
		name    string
		caller  identity.Requester
		manage  error
		want    *provisioning.ResourceList
		wantErr error
		visible bool
	}{
		{name: "a caller who can manage the repository gets everything", caller: user, want: everything},
		{name: "a user who cannot manage it gets what they can read", caller: user, manage: denied, want: visible, visible: true},
		{name: "an anonymous viewer gets what they can read", caller: anonymous, manage: denied, want: visible, visible: true},
		// A partial list would make a sync or a cleanup act on the wrong set of resources.
		{name: "a service that cannot manage it gets the error", caller: operator, manage: denied, wantErr: denied},
		{name: "a service account that cannot manage it gets the error", caller: automation, manage: denied, wantErr: denied},
		{name: "an error other than a denial is returned", caller: user, manage: unauthorized, wantErr: unauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := request.WithNamespace(identity.WithRequester(t.Context(), tt.caller), "default")
			opts := resources.ListOptions{Limit: 10}

			lister := resources.NewMockResourceLister(t)
			if tt.manage == nil {
				lister.EXPECT().List(mock.Anything, "default", "repo", opts).Return(everything, nil).Once()
			}
			var visibleCalls int
			visibleLister := visibleFunc(func(got context.Context, namespace, repository string, gotOpts resources.ListOptions) (*provisioning.ResourceList, error) {
				visibleCalls++
				// Storage drops the rows of whoever is in ctx, so it must be the caller.
				caller, err := identity.GetRequester(got)
				require.NoError(t, err)
				require.Equal(t, tt.caller, caller)
				require.Equal(t, "default", namespace)
				require.Equal(t, "repo", repository)
				require.Equal(t, opts, gotOpts)
				return visible, nil
			})

			responder := &testResponder{}
			handler, err := NewListConnector(nil, lister, visibleLister, manageChecker(t, tt.manage)).Connect(ctx, "repo", nil, responder)
			require.NoError(t, err)
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?limit=10", nil).WithContext(ctx))

			if tt.wantErr != nil {
				require.Equal(t, apierrors.ReasonForError(tt.wantErr), apierrors.ReasonForError(responder.err), "got %v", responder.err)
			} else {
				require.NoError(t, responder.err)
				require.Equal(t, tt.want, responder.object)
			}
			require.Equal(t, tt.visible, visibleCalls == 1)
		})
	}
}

// inner answers the access checks of the production checkers.
type inner struct {
	allowed bool
	err     error
}

func (c inner) Check(context.Context, authlib.AuthInfo, authlib.CheckRequest, string) (authlib.CheckResponse, error) {
	return authlib.CheckResponse{Allowed: c.allowed}, c.err
}

func TestListConnector_ProductionCheckerFailureIsNotADenial(t *testing.T) {
	// An editor granted repositories:write in RBAC, below the Admin fallback role.
	editor := &identity.StaticRequester{Type: authlib.TypeUser, Namespace: "default", UserUID: "editor", OrgRole: authlib.RoleEditor}
	ctx := request.WithNamespace(identity.WithRequester(t.Context(), editor), "default")
	visible := &provisioning.ResourceList{Items: []provisioning.ResourceListItem{{Name: "visible"}}}

	tests := []struct {
		name        string
		check       inner
		wantVisible bool
	}{
		{name: "a failed check is returned, not answered with part of the list", check: inner{err: errors.New("authz unavailable")}},
		// A deadline must not turn the 403 into a 500: the check is not a storage call.
		{name: "a check that timed out is still a 403", check: inner{err: context.DeadlineExceeded}},
		{name: "a denial lists what the caller can see", check: inner{allowed: false}, wantVisible: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manage := auth.NewSessionAccessChecker(tt.check).WithFallbackRole(authlib.RoleAdmin)
			visibleCalls := 0
			visibleLister := visibleFunc(func(context.Context, string, string, resources.ListOptions) (*provisioning.ResourceList, error) {
				visibleCalls++
				return visible, nil
			})

			responder := &testResponder{}
			// The full lister has no expectations: neither case may read everything.
			handler, err := NewListConnector(nil, resources.NewMockResourceLister(t), visibleLister, manage).Connect(ctx, "repo", nil, responder)
			require.NoError(t, err)
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))

			if tt.wantVisible {
				require.NoError(t, responder.err)
				require.Equal(t, visible, responder.object)
				require.Equal(t, 1, visibleCalls)
				return
			}
			require.True(t, apierrors.IsForbidden(responder.err), "got %v", responder.err)
			require.Zero(t, visibleCalls)
		})
	}
}
