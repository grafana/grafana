package cascadedelete

import (
	"context"
	"slices"
	"strconv"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// RequesterFrom returns the subject to act as when deleting the contents of f, only while f is
// terminating with the cascade finalizer.
func RequesterFrom(f *foldersv1.Folder) (*authnlib.TokenExchangeSubject, bool) {
	if f == nil || f.DeletionTimestamp == nil || f.Namespace == "" || !slices.Contains(f.Finalizers, foldersv1.CascadeDeleteFinalizer) {
		return nil, false
	}
	r := f.Status.CascadeDelete
	if r == nil || r.Requester == nil || r.Requester.Identifier == "" {
		return nil, false
	}
	req := r.Requester
	typ := claims.IdentityType(req.Type)
	if !claims.IsIdentityType(typ, claims.TypeUser, claims.TypeServiceAccount) {
		return nil, false
	}
	// Sub must agree with Type and name a numeric ID, or the apiserver cannot resolve the actor.
	subType, subID, err := claims.ParseTypeID(req.Sub)
	if err != nil || subType != typ {
		return nil, false
	}
	if n, err := strconv.ParseInt(subID, 10, 64); err != nil || n <= 0 {
		return nil, false
	}
	return &authnlib.TokenExchangeSubject{Sub: req.Sub, Identifier: req.Identifier, Type: string(req.Type), Namespace: f.Namespace}, true
}

type requesterSubjectKey struct{}

// WithRequesterSubject marks ctx as a reconcile whose child deletes are made as subject. Reads, status
// and finalizer writes stay the controller's own.
func WithRequesterSubject(ctx context.Context, subject *authnlib.TokenExchangeSubject) context.Context {
	return context.WithValue(ctx, requesterSubjectKey{}, subject)
}

func requesterSubjectFrom(ctx context.Context) (*authnlib.TokenExchangeSubject, bool) {
	subject, ok := ctx.Value(requesterSubjectKey{}).(*authnlib.TokenExchangeSubject)
	return subject, ok && subject != nil
}

// attributedUser is the identity to credit for a delete the service makes: the requester when the
// reconcile carries one, so recovery copies name them, and the service otherwise.
func attributedUser(ctx context.Context, orgID int64, service identity.Requester) identity.Requester {
	subject, ok := requesterSubjectFrom(ctx)
	if !ok {
		return service
	}
	typ, id, err := claims.ParseTypeID(subject.Sub)
	if err != nil {
		return service
	}
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return service
	}
	return &identity.StaticRequester{Type: typ, UserID: userID, UserUID: subject.Identifier, OrgID: orgID}
}
