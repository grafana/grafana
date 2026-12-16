package cascadedelete

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"

	authnlib "github.com/grafana/authlib/authn"
	claims "github.com/grafana/authlib/types"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
)

// ActAs prepares to delete as subject. The function it returns makes a child delete's context act as
// subject. It is called at most once per reconcile pass, on the first child delete.
type ActAs func(ctx context.Context, subject *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error)

// WithActAsRequester deletes a folder's contents as the user who requested the delete, so deletion
// markers name them and their permissions apply. A folder with no recorded requester is still emptied
// as the service.
func WithActAsRequester(actAs ActAs) ControllerOption {
	return func(c *Controller) {
		c.actAs = actAs
	}
}

// CascadeActions are the Grafana actions the deletes made as the requester need, which an in-process
// controller narrows the requester's permission list to. Marking a subfolder terminating is a folder
// update, hence folders:write.
var CascadeActions = []string{
	"folders:read", "folders:write", "folders:delete",
	"dashboards:read", "dashboards:delete",
	"library.panels:read", "library.panels:delete",
}

// RequesterFrom returns the subject to act as when deleting the contents of f, only while f is
// terminating with the cascade finalizer.
func RequesterFrom(f *foldersv1.Folder) (*authnlib.TokenExchangeSubject, bool) {
	if f == nil || f.DeletionTimestamp == nil || f.Namespace == "" || !slices.Contains(f.Finalizers, foldersv1.CascadeDeleteFinalizer) {
		return nil, false
	}
	status := f.Status.CascadeDelete
	if status == nil || status.Requester == nil || status.Requester.Identifier == "" {
		return nil, false
	}
	req := status.Requester
	typ := claims.IdentityType(req.Type)
	if !claims.IsIdentityType(typ, claims.TypeUser, claims.TypeServiceAccount) {
		return nil, false
	}
	// Sub must agree with Type and name a numeric ID, or the apiserver cannot resolve the actor.
	if _, ok := parseSubject(req.Sub, typ); !ok {
		return nil, false
	}
	return &authnlib.TokenExchangeSubject{Sub: req.Sub, Identifier: req.Identifier, Type: string(req.Type), Namespace: f.Namespace}, true
}

// withPassRequester marks the pass over f to delete as its recorded requester. A record that cannot be
// acted as fails every child delete rather than leaving them to the service, which would delete with
// more than the requester was allowed to; only a folder that records no requester is emptied as the
// service.
func (c *Controller) withPassRequester(ctx context.Context, f *foldersv1.Folder) context.Context {
	if subject, ok := RequesterFrom(f); ok {
		return withRequester(ctx, subject, c.actAs)
	}
	if f.DeletionTimestamp == nil || !slices.Contains(f.Finalizers, foldersv1.CascadeDeleteFinalizer) ||
		f.Status.CascadeDelete == nil || f.Status.CascadeDelete.Requester == nil {
		return ctx
	}
	recorded := f.Status.CascadeDelete.Requester
	invalid := fmt.Errorf("recorded requester %q (%s) cannot be acted as", recorded.Sub, recorded.Type)
	return withRequester(ctx, &authnlib.TokenExchangeSubject{Sub: recorded.Sub, Identifier: recorded.Identifier, Type: string(recorded.Type), Namespace: f.Namespace},
		func(context.Context, *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error) {
			return nil, invalid
		})
}

// parseSubject returns the positive numeric ID of sub, which must be of type want.
func parseSubject(sub string, want claims.IdentityType) (int64, bool) {
	typ, id, err := claims.ParseTypeID(sub)
	if err != nil || typ != want {
		return 0, false
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

type requesterKey struct{}

// requesterPass is the requester of one reconcile pass. It prepares acting as them once, so that an
// identity lookup is not repeated for every child.
type requesterPass struct {
	subject  *authnlib.TokenExchangeSubject
	actAs    ActAs
	once     sync.Once
	decorate func(context.Context) context.Context
	err      error
}

// withRequester marks ctx as a reconcile pass whose child deletes are made as subject. Reads, status
// and finalizer writes stay the controller's own.
func withRequester(ctx context.Context, subject *authnlib.TokenExchangeSubject, actAs ActAs) context.Context {
	return context.WithValue(ctx, requesterKey{}, &requesterPass{subject: subject, actAs: actAs})
}

func requesterSubjectFrom(ctx context.Context) (*authnlib.TokenExchangeSubject, bool) {
	pass, ok := ctx.Value(requesterKey{}).(*requesterPass)
	if !ok || pass.subject == nil {
		return nil, false
	}
	return pass.subject, true
}

// asRequester returns the context to make a child delete with: as the pass's requester when it has
// one, and unchanged otherwise. Failing to act as the requester fails the delete rather than falling
// back to the service.
func asRequester(ctx context.Context) (context.Context, error) {
	pass, ok := ctx.Value(requesterKey{}).(*requesterPass)
	if !ok || pass.subject == nil {
		return ctx, nil
	}
	pass.once.Do(func() {
		pass.decorate, pass.err = pass.actAs(ctx, pass.subject)
	})
	if pass.err != nil {
		return nil, pass.err
	}
	return pass.decorate(ctx), nil
}

// attributedUser is the identity to credit for a delete the service makes directly in a database: the
// requester when the pass has one, so recovery copies name them, and the service otherwise.
func attributedUser(ctx context.Context, orgID int64, namespace string, service identity.Requester) identity.Requester {
	subject, ok := requesterSubjectFrom(ctx)
	if !ok {
		return service
	}
	typ := claims.IdentityType(subject.Type)
	userID, ok := parseSubject(subject.Sub, typ)
	if !ok {
		return service
	}
	return &identity.StaticRequester{Type: typ, UserID: userID, UserUID: subject.Identifier, OrgID: orgID, Namespace: namespace}
}
