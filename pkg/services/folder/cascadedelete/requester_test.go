package cascadedelete

import (
	"context"
	"errors"
	"testing"
	"time"

	authnlib "github.com/grafana/authlib/authn"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	foldersv1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
)

type actorKey struct{}

// taggingActAs acts as the subject by tagging the delete context with its Sub, and counts how often
// it was asked to.
type taggingActAs struct {
	calls int
	err   error
}

func (a *taggingActAs) actAs(_ context.Context, subject *authnlib.TokenExchangeSubject) (func(context.Context) context.Context, error) {
	a.calls++
	if a.err != nil {
		return nil, a.err
	}
	return func(ctx context.Context) context.Context { return context.WithValue(ctx, actorKey{}, subject.Sub) }, nil
}

func actorOf(ctx context.Context) string {
	sub, _ := ctx.Value(actorKey{}).(string)
	return sub
}

func TestRequesterFrom(t *testing.T) {
	requester := func(sub, identifier string, typ foldersv1.FolderCascadeDeleteRequesterType) *foldersv1.FolderCascadeDeleteRequester {
		return &foldersv1.FolderCascadeDeleteRequester{Sub: sub, Identifier: identifier, Type: typ}
	}
	folder := func(mutate func(f *foldersv1.Folder)) *foldersv1.Folder {
		now := metav1.NewTime(time.Now())
		f := &foldersv1.Folder{ObjectMeta: metav1.ObjectMeta{
			Namespace: "stacks-1", DeletionTimestamp: &now, Finalizers: []string{foldersv1.CascadeDeleteFinalizer},
		}}
		f.Status.CascadeDelete = &foldersv1.FolderCascadeDeleteStatus{Requester: requester("user:42", "user-uid", foldersv1.FolderCascadeDeleteRequesterTypeUser)}
		if mutate != nil {
			mutate(f)
		}
		return f
	}
	set := func(r *foldersv1.FolderCascadeDeleteRequester) func(f *foldersv1.Folder) {
		return func(f *foldersv1.Folder) { f.Status.CascadeDelete.Requester = r }
	}

	t.Run("a user in the folder's namespace", func(t *testing.T) {
		got, ok := RequesterFrom(folder(nil))
		require.True(t, ok)
		require.Equal(t, &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: "stacks-1"}, got)
	})

	t.Run("a service account", func(t *testing.T) {
		got, ok := RequesterFrom(folder(set(requester("service-account:7", "sa-1", foldersv1.FolderCascadeDeleteRequesterTypeServiceAccount))))
		require.True(t, ok)
		require.Equal(t, "service-account:7", got.Sub)
	})

	for name, mutate := range map[string]func(f *foldersv1.Folder){
		"a folder that is not terminating":    func(f *foldersv1.Folder) { f.DeletionTimestamp = nil },
		"another controller's finalizer only": func(f *foldersv1.Folder) { f.Finalizers = []string{otherFinalizer} },
		"no namespace":                        func(f *foldersv1.Folder) { f.Namespace = "" },
		"no cascade status":                   func(f *foldersv1.Folder) { f.Status.CascadeDelete = nil },
		"no requester":                        set(nil),
		"an empty identifier":                 set(requester("user:42", "", foldersv1.FolderCascadeDeleteRequesterTypeUser)),
		"an unsupported type":                 set(requester("access-policy:1", "x", "access-policy")),
		"a subject of another type":           set(requester("service-account:42", "x", foldersv1.FolderCascadeDeleteRequesterTypeUser)),
		"a subject without a numeric ID":      set(requester("user:uid", "x", foldersv1.FolderCascadeDeleteRequesterTypeUser)),
		"a non-positive ID":                   set(requester("user:0", "x", foldersv1.FolderCascadeDeleteRequesterTypeUser)),
	} {
		t.Run(name, func(t *testing.T) {
			_, ok := RequesterFrom(folder(mutate))
			require.False(t, ok)
		})
	}

	t.Run("a nil folder", func(t *testing.T) {
		_, ok := RequesterFrom(nil)
		require.False(t, ok)
	})
}

func TestAsRequester(t *testing.T) {
	subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Namespace: testNamespace}

	t.Run("acts as the requester, resolving it once per pass", func(t *testing.T) {
		a := &taggingActAs{}
		pass := withRequester(t.Context(), subject, a.actAs)

		for range 2 {
			ctx, err := asRequester(pass)
			require.NoError(t, err)
			require.Equal(t, "user:42", actorOf(ctx))
		}
		require.Equal(t, 1, a.calls)
	})

	t.Run("a failure to act as the requester fails the delete", func(t *testing.T) {
		boom := errors.New("user not found")
		_, err := asRequester(withRequester(t.Context(), subject, (&taggingActAs{err: boom}).actAs))
		require.ErrorIs(t, err, boom)
	})

	t.Run("without a requester the context is the service's own", func(t *testing.T) {
		ctx, err := asRequester(t.Context())
		require.NoError(t, err)
		require.Empty(t, actorOf(ctx))
	})
}
