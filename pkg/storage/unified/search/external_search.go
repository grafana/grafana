package search

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/search/enginepb"
)

func newExternalSearchBackend(bleve resource.SearchBackend, address string, registry *resource.SearchFieldsRegistry, postRank PostRankAuthzConfig, metrics *resource.BleveIndexMetrics) (*routedSearchBackend, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, fmt.Errorf("external_search_adapter_address must be a host:port address")
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create search adapter client: %w", err)
	}
	client := openfeature.NewDefaultClient()
	return &routedSearchBackend{
		SearchBackend: bleve,
		engine:        enginepb.NewSearchEngineClient(conn),
		registry:      registry,
		postRank:      postRank,
		metrics:       metrics,
		enabled: func(namespace string) bool {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			evalCtx := openfeature.NewEvaluationContext(namespace, map[string]any{"namespace": namespace})
			return client.Boolean(ctx, featuremgmt.FlagSearchElasticsearchPilot, false, evalCtx)
		},
		closeRemote: func() { _ = conn.Close() },
	}, nil
}
