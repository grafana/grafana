package search_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search"

	"github.com/stretchr/testify/require"
)

func setupIndex(b testing.TB) resource.ResourceIndex {
	// size := 1000000  // TODO: 200k documents standard size?
	size := 200000
	// batchSize := 1000 slower 8s (for 200k documents) - 34s (for 1M documents)
	// batchSize := 10000 // faster 5s  (for 200k documents) - 27s (for 1M documents)
	batchSize := 100000 // fasterer 3.5s  (for 200k documents) - 27s  (for 1M documents)
	writer := newTestWriter(size, batchSize)
	return newTestDashboardsIndex(b, 1, int64(size), writer)
}

const maxAllowedTime = 20 * time.Millisecond // Reasonable (can vary per env) performance threshold per query (e.g., 20ms)
const maxAllowedAllocMB = 1                  // 1MB memory per operation
const maxAllowedAlloc = maxAllowedAllocMB * 1024 * 1024
const verbose = false

// BenchmarkBleveQuery measures the time, mem, cpu to execute a search query
// changes the the indexer settings can cause unforeseen performance issues ( for example: using wildcard queries )
// this will fail if the stats exceed the "normal" thresholds
func BenchmarkBleveQuery(b *testing.B) {
	testIndex := setupIndex(b)
	runBenchmark(b, testIndex)
}

// BenchmarkBleveBuildIndexStorageSelection compares direct filesystem builds
// with adaptive memory-to-filesystem builds. It is intended to catch obvious
// regressions in adaptive promotion overhead, not to model end-to-end search
// server build latency.
func BenchmarkBleveBuildIndexStorageSelection(b *testing.B) {
	for _, docs := range []int{100, 1000} {
		b.Run(fmt.Sprintf("docs=%d", docs), func(b *testing.B) {
			b.Run("direct-file", func(b *testing.B) {
				benchmarkBuildIndex(b, docs, 0)
			})
			b.Run("adaptive", func(b *testing.B) {
				benchmarkBuildIndex(b, docs, 50)
			})
		})
	}
}

// This isolates search and batching overhead; the controlled access client does
// not measure real authorization service latency.
func BenchmarkBlevePostRankExactCount(b *testing.B) {
	for _, total := range []int{1000, 5000, 10000} {
		limits := []int64{10, 50}
		if total == 1000 {
			// The default overfetch makes the first window cover every match.
			limits = append(limits, 200)
		}
		for _, visible := range []int{0, 10, 50, 100} {
			for _, limit := range limits {
				for _, exact := range []bool{false, true} {
					if visible == 0 && exact {
						continue // Both modes already exhaust every match when all access is denied.
					}
					b.Run(fmt.Sprintf("matches=%d/visible=%d/page=%d/exact=%t", total, visible, limit, exact), func(b *testing.B) {
						benchmarkPostRankExactCount(b, total, visible, limit, exact)
					})
				}
			}
		}
	}
}

func benchmarkPostRankExactCount(b *testing.B, total, visible int, limit int64, exact bool) {
	var threshold int
	if exact {
		threshold = total
	}
	index := newTestGlobalIndexPostRankWithConfig(b, int64(total), search.PostRankAuthzConfig{ExactCountThreshold: threshold})
	docs := make([]*resource.BulkIndexItem, total)
	for i := range docs {
		folder := "denied"
		if i%100 < visible {
			folder = "allowed"
		}
		docs[i] = newDoc(fmt.Sprintf("doc-%05d", i), folder)
	}
	require.NoError(b, index.BulkIndex(&resource.BulkIndexRequest{Items: docs}))
	ac := &countingAccessClient{allowedFolders: map[string]bool{"allowed": true}}
	ctx := authlib.WithAuthInfo(b.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: postRankKey.Namespace})
	q := listQuery(limit)
	res, err := index.Search(ctx, ac, q, nil, nil)
	require.NoError(b, err)
	require.Len(b, res.Rows, min(int(limit), total*visible/100))
	// A scan that cannot fill the page exhausts every match.
	if exact || total*visible/100 < int(limit) {
		require.True(b, res.TotalHitsExact)
		require.Equal(b, int64(total*visible/100), res.TotalHits)
	} else {
		require.False(b, res.TotalHitsExact)
		require.Equal(b, int64(total), res.TotalHits)
	}
	ac.checked, ac.batchChecks = 0, 0
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := index.Search(ctx, ac, q, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(ac.checked)/float64(b.N), "candidates/op")
	b.ReportMetric(float64(ac.batchChecks)/float64(b.N), "auth-batches/op")
}

// BenchmarkBlevePostRankPage measures post-rank searches returning every
// column, for pages that take all, part or little of the matches, at several
// shares of authorized hits.
func BenchmarkBlevePostRankPage(b *testing.B) {
	ctx := authlib.WithAuthInfo(b.Context(), &identity.StaticRequester{Type: authlib.TypeUser, UserID: 1, Namespace: postRankKey.Namespace})
	for _, tc := range []struct {
		docs   int
		limits []int64
	}{
		{docs: 10000, limits: []int64{10000, 500, 200, 50}},
		{docs: 5000, limits: []int64{1000}},
	} {
		index := newTestDashboardsIndexAuthz(b, int64(tc.docs), search.PostRankAuthzConfig{})
		require.NoError(b, index.BulkIndex(&resource.BulkIndexRequest{Items: singlePassDocs(tc.docs)}))
		for _, limit := range tc.limits {
			// Allowed share of the folders: 10% (most hits denied), 50%, 97%.
			for _, allowed := range []int{10, 50, 97} {
				b.Run(fmt.Sprintf("docs=%d/limit=%d/allowed=%d%%", tc.docs, limit, allowed), func(b *testing.B) {
					ac := allowedFolders(allowed)
					q := listQuery(limit)
					res, err := index.Search(ctx, ac, q, nil, nil)
					require.NoError(b, err)
					require.Len(b, res.Rows, min(int(limit), tc.docs*allowed/100))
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
}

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

func benchmarkBuildIndex(b *testing.B, docs int, fileThreshold int64) {
	backend, err := search.NewBleveBackend(search.BleveOptions{
		Root:          b.TempDir(),
		FileThreshold: fileThreshold,
		BuildVersion:  "12.3.45-789",
		SearchFields: resource.NewSearchFieldsRegistry(nil, nil, map[resource.LowerGroupResource]resource.SearchFieldsProvider{
			resource.NewLowerGroupResource("dashboard.grafana.app", "dashboards"): search.DashboardSearchFieldsProviderForTest(),
		}),
	}, nil)
	require.NoError(b, err)
	defer backend.Stop()

	ctx := identity.WithRequester(b.Context(), &user.SignedInUser{Namespace: "ns"})
	key := resource.NamespacedResource{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
	}
	writer := newTestWriter(docs, docs)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		idx, err := backend.BuildIndex(ctx, key, int64(docs), "benchmark", writer, nil, true, time.Time{}, 0, resource.BuildIndexOptions{})
		require.NoError(b, err)

		b.StopTimer()
		count, err := idx.DocCount(ctx, "", nil)
		require.NoError(b, err)
		require.Equal(b, int64(docs), count)
		b.StartTimer()
	}
}

func runBenchmark(b *testing.B, testIndex resource.ResourceIndex) {
	var memStatsStart runtime.MemStats
	var memStatsAfterIndex runtime.MemStats
	runtime.ReadMemStats(&memStatsStart)

	runtime.ReadMemStats(&memStatsAfterIndex)

	allocDiff := memStatsAfterIndex.Alloc - memStatsStart.Alloc

	logVerbose(fmt.Sprintf("Memory allocated for index: %d bytes", allocDiff))

	searchRequest := newQueryByTitle("name99999")

	b.ResetTimer()   // Reset timer before benchmarking
	b.ReportAllocs() // Track memory allocations

	for range b.N {
		start := time.Now() // Start timer
		var memStatsBefore, memStatsAfter runtime.MemStats
		runtime.ReadMemStats(&memStatsBefore)

		_, err := testIndex.Search(b.Context(), nil, searchRequest, nil, nil)

		elapsed := time.Since(start) // Calculate elapsed time
		runtime.ReadMemStats(&memStatsAfter)
		allocDiff := (memStatsAfter.Alloc - memStatsBefore.Alloc)
		if memStatsAfter.Alloc < memStatsBefore.Alloc {
			// This can happen due to memory being freed after the search operation
			allocDiff = 0 // don't care if it goes down
		}

		logVerbose(fmt.Sprintf("Memory allocated for query: %d bytes", allocDiff))

		require.NoError(b, err)

		// Fail if query takes longer than maxAllowedTime
		if elapsed > maxAllowedTime {
			b.Fatalf("Query too slow: %v (limit: %v)", elapsed, maxAllowedTime)
		}
		// Check memory allocation limit
		if allocDiff > maxAllowedAlloc {
			b.Fatalf("Excessive memory usage: %d mb (limit: %d mb)", allocDiff, maxAllowedAllocMB)
		}
	}
}

func newTestWriter(size int, batchSize int) resource.BuildFn {
	key := &resourcepb.ResourceKey{
		Namespace: "default",
		Group:     "dashboard.grafana.app",
		Resource:  "dashboards",
	}

	return func(index resource.ResourceIndex) (int64, error) {
		total := time.Now()
		start := time.Now()

		// Create a batch of items
		batch := make([]*resource.BulkIndexItem, 0, batchSize)

		for i := range size {
			name := fmt.Sprintf("name%d", i)
			item := &resource.BulkIndexItem{
				Action: resource.ActionIndex,
				Doc: &resource.IndexableDocument{
					RV:   int64(i),
					Name: name,
					Key: &resourcepb.ResourceKey{
						Name:      name,
						Namespace: key.Namespace,
						Group:     key.Group,
						Resource:  key.Resource,
					},
					Title: name + "-title",
				},
			}

			batch = append(batch, item)

			// When batch is full or this is the last item, process the batch
			if len(batch) == batchSize || i == size-1 {
				err := index.BulkIndex(&resource.BulkIndexRequest{
					Items: batch,
				})
				if err != nil {
					return 0, err
				}

				if verbose {
					end := time.Now()
					fmt.Printf("Indexed %d documents\n", i+1)
					fmt.Printf("Time taken for indexing batch: %s\n", end.Sub(start))
					start = time.Now()
				}

				// Reset batch for next iteration
				batch = make([]*resource.BulkIndexItem, 0, batchSize)
			}
		}

		end := time.Now()
		logVerbose(fmt.Sprintf("Indexed %d documents in %s", size, end.Sub(total)))
		return 0, nil
	}
}

func logVerbose(msg string) {
	if verbose {
		fmt.Println(msg)
	}
}
