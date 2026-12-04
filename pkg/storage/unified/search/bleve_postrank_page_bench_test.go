package search_test

import (
	"fmt"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/search"
)

// singlePassDocs spreads docs over 100 folders, folder-00 to folder-99.
func singlePassDocs(n int) []*resource.BulkIndexItem {
	docs := make([]*resource.BulkIndexItem, n)
	for i := range docs {
		d := newDocWithTags(fmt.Sprintf("doc-%05d", i), fmt.Sprintf("folder-%02d", i%100), []string{"prod", fmt.Sprintf("svc-%d", i%7)})
		d.Doc.Description = fmt.Sprintf("dashboard number %d with a description of typical length", i)
		docs[i] = d
	}
	return docs
}

// allowedFolders allows the first n of the 100 folders, about n% of the docs.
func allowedFolders(n int) *countingAccessClient {
	folders := make(map[string]bool, n)
	for i := range n {
		folders[fmt.Sprintf("folder-%02d", i)] = true
	}
	return &countingAccessClient{allowedFolders: folders}
}

// BenchmarkBlevePostRankPage measures post-rank searches returning every
// column, for a large page and a small one, at several shares of authorized
// hits.
func BenchmarkBlevePostRankPage(b *testing.B) {
	const total = 10000
	index := newTestDashboardsIndexAuthz(b, total, search.PostRankAuthzConfig{})
	require.NoError(b, index.BulkIndex(&resource.BulkIndexRequest{Items: singlePassDocs(total)}))
	ctx := authlib.WithAuthInfo(b.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: postRankKey.Namespace})

	for _, limit := range []int64{10000, 50} {
		// Allowed share of the folders: 10% (most hits denied), 50%, 97%.
		for _, allowed := range []int{10, 50, 97} {
			b.Run(fmt.Sprintf("limit=%d/allowed=%d%%", limit, allowed), func(b *testing.B) {
				ac := allowedFolders(allowed)
				q := listQuery(limit)
				res, err := index.Search(ctx, ac, q, nil, nil)
				require.NoError(b, err)
				require.Len(b, res.Rows, min(int(limit), total*allowed/100))
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					if _, err := index.Search(ctx, ac, q, nil, nil); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
