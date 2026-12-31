package resource

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/instrument"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/storage/unified/search/rerank"
	"github.com/grafana/grafana/pkg/storage/unified/search/vector"
)

const coreMetricName = "grafana_vector_storage_hybrid_search_core_duration_seconds"

func singleHistogramMetric(t *testing.T, registry *prometheus.Registry, name string) *dto.Metric {
	t.Helper()
	families, err := registry.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() == name {
			require.Len(t, family.Metric, 1)
			require.Equal(t, uint64(1), family.Metric[0].GetHistogram().GetSampleCount())
			return family.Metric[0]
		}
	}
	t.Fatalf("histogram %q was not collected", name)
	return nil
}

func requireCoreObservation(t *testing.T, registry *prometheus.Registry, group, resource, code, source, outcome string) *dto.Metric {
	t.Helper()
	metric := singleHistogramMetric(t, registry, coreMetricName)
	labels := make(map[string]string, len(metric.Label))
	for _, label := range metric.Label {
		labels[label.GetName()] = label.GetValue()
	}
	require.Equal(t, map[string]string{
		"group": group, "resource": resource, "status_code": code, "source": source, "outcome": outcome,
	}, labels)
	return metric
}

func TestHybridSearchCoreObservesFailedInvocation(t *testing.T) {
	registry := prometheus.NewPedanticRegistry()
	s := &searchServer{vectorMetrics: ProvideVectorMetrics(registry)}
	_, err := s.HybridSearch(t.Context(), &resourcepb.HybridSearchRequest{Key: &resourcepb.ResourceKey{Group: "g", Resource: "r"}})
	require.Equal(t, codes.Unimplemented, status.Code(err))

	requireCoreObservation(t, registry, "g", "r", "Unimplemented", "unknown", "failed")
}

func TestHybridSearchCoreOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, outcome string
		lexicalRows   [][3]string
		configure     func(*searchServer, *hybridFakeIndex, *fakeTextEmbedder)
		code          codes.Code
		wantHits      int
	}{
		{name: "full with hits", lexicalRows: [][3]string{{"a", "A", ""}}, outcome: "full", wantHits: 1},
		{name: "full without hits", outcome: "full"},
		{name: "unconfigured embedder", outcome: "degraded", configure: func(s *searchServer, _ *hybridFakeIndex, _ *fakeTextEmbedder) {
			s.embedder = nil
		}},
		{name: "unconfigured vector backend", outcome: "degraded", configure: func(s *searchServer, _ *hybridFakeIndex, _ *fakeTextEmbedder) {
			s.vectorBackend = nil
		}},
		{name: "lexical failure", configure: func(_ *searchServer, idx *hybridFakeIndex, _ *fakeTextEmbedder) {
			idx.err = errors.New("lexical failure")
		}, code: codes.Internal, outcome: "failed"},
		{name: "embedding failure", configure: func(_ *searchServer, _ *hybridFakeIndex, emb *fakeTextEmbedder) {
			emb.wantErr = errors.New("embedding failure")
		}, code: codes.Internal, outcome: "failed"},
		{name: "semantic failure", configure: func(s *searchServer, _ *hybridFakeIndex, _ *fakeTextEmbedder) {
			s.vectorBackend = &fakeVectorBackend{err: errors.New("semantic failure")}
		}, code: codes.Internal, outcome: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := prometheus.NewPedanticRegistry()
			s, idx, emb := newHybridTestServer(lexFieldValueResponse(tc.lexicalRows...), &fakeVectorBackend{})
			s.vectorMetrics = ProvideVectorMetrics(registry)
			if tc.configure != nil {
				tc.configure(s, idx, emb)
			}
			resp, err := s.HybridSearch(authedCtx(), &resourcepb.HybridSearchRequest{Key: validKey(), Query: "query"})
			require.Equal(t, tc.code, status.Code(err))
			if err == nil {
				require.Len(t, resp.Results, tc.wantHits)
			} else {
				require.Nil(t, resp)
			}
			requireCoreObservation(t, registry, "g", "r", tc.code.String(), "unknown", tc.outcome)
		})
	}
}

func TestHybridSearchCoreEarlyFailuresAndLabels(t *testing.T) {
	for _, tc := range []struct {
		name, group, resource, code, source, outcome string
		request                                      *resourcepb.HybridSearchRequest
		context                                      func() context.Context
		configure                                    func(*searchServer)
	}{
		{name: "missing key", group: "unknown", resource: "unknown", code: "InvalidArgument", request: &resourcepb.HybridSearchRequest{Query: "q"}},
		{name: "invalid query", group: "g", resource: "r", code: "InvalidArgument", request: &resourcepb.HybridSearchRequest{Key: validKey()}},
		{name: "unauthorized", group: "g", resource: "r", code: "Unauthenticated", request: &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"}},
		{name: "service authorization", group: "g", resource: "r", code: "PermissionDenied", context: authedCtx,
			request:   &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"},
			configure: func(s *searchServer) { s.allowedReadServices = map[string][]string{"g/r": {"assistant"}} }},
		{name: "quota", group: "g", resource: "r", code: "ResourceExhausted", context: authedCtx, request: &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"}, configure: func(s *searchServer) {
			s.rateLimiter = &fakeRateLimiter{allow: false, count: 1}
			s.rateLimitPerTenant = 1
		}},
		{name: "pages enrollment", group: "assistant.ext.grafana.app", resource: "pages", code: "NotFound", source: "pages", context: func() context.Context {
			return metadata.NewIncomingContext(authedCtx(), metadata.Pairs(hybridSearchCallerIDKey, "pages"))
		}, request: &resourcepb.HybridSearchRequest{
			Key: &resourcepb.ResourceKey{Namespace: "ns", Group: "assistant.ext.grafana.app", Resource: "pages"}, Query: "q",
		}, configure: func(s *searchServer) { s.vectorBackend = &fakeVectorBackend{resolveNotFound: true} }},
		{name: "global multiple resources", group: GlobalSearchGroup, resource: GlobalSearchResource, code: "OK", outcome: "degraded",
			context: authedCtx, request: hybridResourcesTestRequest(), configure: func(s *searchServer) {
				s.embedder, s.vectorBackend = nil, nil
			}},
		{name: "cluster", group: GlobalSearchGroup, resource: "cluster_search", code: "Unauthenticated", request: &resourcepb.HybridSearchRequest{Resources: []*resourcepb.HybridSearchRequest_Resource{{Group: "g", Resource: "r"}}, Query: "q"}, configure: func(s *searchServer) {
			s.collectionAllowlist = vector.NewCollectionAllowlist([]string{"g/r"}, nil)
			s.hybridSearchConfig = hybridSearchConfigLookupFunc(func(string, string) hybridSearchConfig { return hybridSearchConfig{cluster: true} })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := prometheus.NewPedanticRegistry()
			s, _, _ := newHybridTestServer(lexFieldValueResponse(), &fakeVectorBackend{})
			s.vectorMetrics = ProvideVectorMetrics(registry)
			if tc.configure != nil {
				tc.configure(s)
			}
			ctx := t.Context()
			if tc.context != nil {
				ctx = tc.context()
			}
			_, err := s.HybridSearch(ctx, tc.request)
			require.Equal(t, tc.code, status.Code(err).String())
			outcome := tc.outcome
			if outcome == "" {
				outcome = "failed"
			}
			source := tc.source
			if source == "" {
				source = "unknown"
			}
			requireCoreObservation(t, registry, tc.group, tc.resource, tc.code, source, outcome)
		})
	}
}

type timedCoreIndex struct {
	ResourceIndex
	queryDelay, enrichmentDelay time.Duration
}

func (i *timedCoreIndex) Search(ctx context.Context, access authlib.AccessClient, req *resourcepb.ResourceSearchRequest, indexes *SearchIndexes, stats *SearchStats) (*resourcepb.ResourceSearchResponse, error) {
	if req.Query != "" {
		time.Sleep(i.queryDelay)
	} else if req.Options.GetKey().GetResource() == "folders" {
		time.Sleep(i.enrichmentDelay)
	}
	return i.ResourceIndex.Search(ctx, access, req, indexes, stats)
}

type timedCoreScorer struct {
	delay      time.Duration
	err        error
	cancel     context.CancelFunc
	wrongCount bool
}

func (s timedCoreScorer) Score(ctx context.Context, _ string, texts []string) ([]float64, error) {
	time.Sleep(s.delay)
	if s.cancel != nil {
		s.cancel()
		return nil, ctx.Err()
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.wrongCount {
		return nil, nil
	}
	return make([]float64, len(texts)), nil
}

func TestHybridSearchCoreExcludesRerankingAndIncludesEnrichment(t *testing.T) {
	for _, tc := range []struct {
		name                                         string
		query, enrichment                            time.Duration
		skip, noReranker, noHits, wrongCount, cancel bool
		fallbackErr                                  error
		want                                         float64
		bucketCount                                  uint64
		code, outcome                                string
	}{
		{name: "rerank succeeds", query: 2 * time.Second, want: 2, bucketCount: 1, code: "OK", outcome: "full"},
		{name: "enrichment follows rerank", query: 2 * time.Second, enrichment: time.Second, want: 3, code: "OK", outcome: "full"},
		{name: "exact boundary", query: 2500 * time.Millisecond, want: 2.5, bucketCount: 1, code: "OK", outcome: "full"},
		{name: "skip rerank", query: 2 * time.Second, skip: true, want: 2, bucketCount: 1, code: "OK", outcome: "full"},
		{name: "unconfigured reranker", query: 2 * time.Second, noReranker: true, want: 2, bucketCount: 1, code: "OK", outcome: "full"},
		{name: "provider fallback", query: 2 * time.Second, fallbackErr: errors.New("reranker unavailable"), want: 2, bucketCount: 1, code: "OK", outcome: "degraded"},
		{name: "provider timeout", query: 2 * time.Second, fallbackErr: rerank.ErrCallTimeout, want: 2, bucketCount: 1, code: "OK", outcome: "degraded"},
		{name: "wrong score count", query: 2 * time.Second, wrongCount: true, want: 2, bucketCount: 1, code: "OK", outcome: "degraded"},
		{name: "zero candidates", query: 2 * time.Second, noHits: true, want: 2, bucketCount: 1, code: "OK", outcome: "full"},
		{name: "caller cancellation", query: 2 * time.Second, cancel: true, want: 2, bucketCount: 1, code: "Canceled", outcome: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := prometheus.NewPedanticRegistry()
				lex := lexFieldValueResponse([3]string{"a", "A", "f"})
				if tc.noHits {
					lex = lexFieldValueResponse()
				}
				s, idx, _ := newHybridTestServer(lex, &fakeVectorBackend{})
				s.search = &fakeSearchBackend{idx: &timedCoreIndex{ResourceIndex: idx, queryDelay: tc.query, enrichmentDelay: tc.enrichment}}
				s.vectorMetrics = ProvideVectorMetrics(registry)
				ctx := authedCtx()
				var cancel context.CancelFunc
				if tc.cancel {
					ctx, cancel = context.WithCancel(ctx)
					defer cancel()
				}
				if !tc.noReranker {
					scorer := timedCoreScorer{delay: 5 * time.Second, cancel: cancel, err: tc.fallbackErr, wrongCount: tc.wrongCount}
					s.reranker = rerankTestReranker(scorer, rerank.RelevanceThresholds{})
				}
				resp, err := s.HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q", SkipRerank: tc.skip})
				require.Equal(t, tc.code, status.Code(err).String())
				if err != nil {
					require.Nil(t, resp)
				} else {
					require.NotNil(t, resp)
					if tc.noHits {
						require.Empty(t, resp.Results)
					} else {
						require.Len(t, resp.Results, 1)
					}
				}
				metric := requireCoreObservation(t, registry, "g", "r", tc.code, "unknown", tc.outcome)
				require.Equal(t, tc.want, metric.GetHistogram().GetSampleSum())
				legacy := singleHistogramMetric(t, registry, "grafana_vector_storage_hybrid_search_duration_seconds")
				wantTotal := tc.want
				if !tc.skip && !tc.noReranker && !tc.noHits {
					wantTotal += 5
				}
				require.Equal(t, wantTotal, legacy.GetHistogram().GetSampleSum())
				require.Len(t, metric.GetHistogram().Bucket, len(instrument.DefBuckets))
				var found bool
				for _, bucket := range metric.GetHistogram().Bucket {
					if bucket.GetUpperBound() == 2.5 {
						found = true
						require.Equal(t, tc.bucketCount, bucket.GetCumulativeCount())
					}
				}
				require.True(t, found, "2.5-second classic bucket missing")
			})
		})
	}
}

func TestHybridSearchCoreObservedThroughGRPC(t *testing.T) {
	registry := prometheus.NewPedanticRegistry()
	s := &searchServer{vectorMetrics: ProvideVectorMetrics(registry)}
	server := grpc.NewServer()
	resourcepb.RegisterResourceIndexServer(server, s)
	listener := bufconn.Listen(1024 * 1024)
	t.Cleanup(server.Stop)
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
		return listener.Dial()
	}), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs(hybridSearchCallerIDKey, "pages"))
	_, err = resourcepb.NewResourceIndexClient(conn).HybridSearch(ctx, &resourcepb.HybridSearchRequest{Key: validKey(), Query: "q"})
	require.Equal(t, codes.Unimplemented, status.Code(err))
	requireCoreObservation(t, registry, "g", "r", "Unimplemented", "pages", "failed")
}
