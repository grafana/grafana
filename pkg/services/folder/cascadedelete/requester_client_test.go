package cascadedelete

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	authnlib "github.com/grafana/authlib/authn"

	"github.com/grafana/grafana/pkg/clientauth"
)

// ctxRecorder keeps the context each Get and Delete was made with, which the dynamic fake drops.
type ctxRecorder struct {
	dynamic.Interface
	getCtx, deleteCtx context.Context
}

type recordingResource struct {
	dynamic.NamespaceableResourceInterface
	rec *ctxRecorder
}

type recordingNamespaced struct {
	dynamic.ResourceInterface
	rec *ctxRecorder
}

func (r *ctxRecorder) Resource(gvr schema.GroupVersionResource) dynamic.NamespaceableResourceInterface {
	return &recordingResource{NamespaceableResourceInterface: r.Interface.Resource(gvr), rec: r}
}

func (r *recordingResource) Namespace(ns string) dynamic.ResourceInterface {
	return &recordingNamespaced{ResourceInterface: r.NamespaceableResourceInterface.Namespace(ns), rec: r.rec}
}

func (r *recordingNamespaced) Get(ctx context.Context, name string, opts metav1.GetOptions, sub ...string) (*unstructured.Unstructured, error) {
	r.rec.getCtx = ctx
	return r.ResourceInterface.Get(ctx, name, opts, sub...)
}

func (r *recordingNamespaced) Delete(ctx context.Context, name string, opts metav1.DeleteOptions, sub ...string) error {
	r.rec.deleteCtx = ctx
	return r.ResourceInterface.Delete(ctx, name, opts, sub...)
}

func TestDynamicClients_DeleteActsAsTheRequester(t *testing.T) {
	subject := &authnlib.TokenExchangeSubject{Sub: "user:42", Identifier: "user-uid", Type: "user", Namespace: testNamespace}

	t.Run("only the delete is made on behalf of the requester", func(t *testing.T) {
		rec := &ctxRecorder{Interface: newFake(unstructuredDashboard("d1", false))}
		_, err := NewDynamicClients(rec).Delete(WithRequesterSubject(context.Background(), subject), testNamespace, testParent, Child{Kind: ChildDashboard, Name: "d1"})
		require.NoError(t, err)

		require.Equal(t, subject, clientauth.OnBehalfOfFrom(rec.deleteCtx))
		require.Nil(t, clientauth.OnBehalfOfFrom(rec.getCtx), "reading the child back stays the controller's own call")
	})

	t.Run("without a requester the delete is the service's own", func(t *testing.T) {
		rec := &ctxRecorder{Interface: newFake(unstructuredDashboard("d1", false))}
		_, err := NewDynamicClients(rec).Delete(context.Background(), testNamespace, testParent, Child{Kind: ChildDashboard, Name: "d1"})
		require.NoError(t, err)

		require.Nil(t, clientauth.OnBehalfOfFrom(rec.deleteCtx))
	})
}
