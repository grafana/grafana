package informer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"

	provisioningapis "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	listers "github.com/grafana/grafana/apps/provisioning/pkg/generated/listers/provisioning/v0alpha1"
)

func TestNewCachedConnectionGetter(t *testing.T) {
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	require.NoError(t, indexer.Add(&provisioningapis.Connection{ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "a"}}))
	getter := NewCachedConnectionGetter(listers.NewConnectionLister(indexer))

	got, err := getter.Get(t.Context(), testNamespace, "a")
	require.NoError(t, err)
	assert.Equal(t, "a", got.Name)

	got.Secure.Token.Create = "minted"
	again, err := getter.Get(t.Context(), testNamespace, "a")
	require.NoError(t, err)
	assert.True(t, again.Secure.Token.IsZero(), "a reconcile's write must not reach the informer cache")
}
