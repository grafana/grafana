package folders

import (
	"context"

	"k8s.io/apimachinery/pkg/api/equality"

	authlib "github.com/grafana/authlib/types"
	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// cascadeDeleteRequesterOf returns the status record for user and service-account requesters, and nil
// for any other identity type.
func cascadeDeleteRequesterOf(user identity.Requester) *foldersv1.FolderCascadeDeleteRequester {
	if !user.IsIdentityType(authlib.TypeUser, authlib.TypeServiceAccount) {
		return nil
	}
	return &foldersv1.FolderCascadeDeleteRequester{
		Sub:        user.GetSubject(),
		Identifier: user.GetIdentifier(),
		Type:       foldersv1.FolderCascadeDeleteRequesterType(user.GetIdentityType()),
	}
}

type cascadeRequesterOnDeleteKey struct{}

// cascadeRequesterOnDelete wraps the requester so a nil one (clear any leftover) differs from no decision.
type cascadeRequesterOnDelete struct {
	requester *foldersv1.FolderCascadeDeleteRequester
}

// withCascadeRequesterOnDelete records the requester the delete stores in status.cascadeDelete, for the
// store's delete strategy to apply in the same write that marks the folder terminating. A nil requester
// clears whatever an earlier delete left.
func withCascadeRequesterOnDelete(ctx context.Context, requester *foldersv1.FolderCascadeDeleteRequester) context.Context {
	return context.WithValue(ctx, cascadeRequesterOnDeleteKey{}, cascadeRequesterOnDelete{requester: requester})
}

func cascadeRequesterFromContext(ctx context.Context) (requester *foldersv1.FolderCascadeDeleteRequester, ok bool) {
	d, ok := ctx.Value(cascadeRequesterOnDeleteKey{}).(cascadeRequesterOnDelete)
	return d.requester, ok
}

// setCascadeDeleteRequester replaces the requester on f (nil clears it). The status is absent until a
// cascade starts, so clearing the only thing in it removes it.
func setCascadeDeleteRequester(f *foldersv1.Folder, requester *foldersv1.FolderCascadeDeleteRequester) {
	if requester != nil {
		if f.Status.CascadeDelete == nil {
			f.Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{}
		}
		r := *requester
		f.Status.CascadeDelete.Requester = &r
		return
	}
	cd := f.Status.CascadeDelete
	if cd == nil {
		return
	}
	cd.Requester = nil
	if equality.Semantic.DeepEqual(*cd, foldersv1.FolderCascadeDeleteStatus{}) {
		f.Status.CascadeDelete = nil
	}
}
