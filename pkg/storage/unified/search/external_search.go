package search

import (
	"context"
	"errors"
	"fmt"
	"io"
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
		engine:        enginepb.NewSearchEngineClient(searchEngineConn{conn}),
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

type searchEngineConn struct{ grpc.ClientConnInterface }

func (c searchEngineConn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	stream, err := c.ClientConnInterface.NewStream(ctx, desc, method, opts...)
	if err != nil || method != enginepb.SearchEngine_ListDocumentRefs_FullMethodName {
		return stream, err
	}
	return documentRefsClientStream{stream}, nil
}

// A send-side EOF is not the final RPC status. Keep the stream open so Recv
// can see Unimplemented on older adapters and report other failures normally.
type documentRefsClientStream struct{ grpc.ClientStream }

func (s documentRefsClientStream) SendMsg(msg any) error {
	return deferDocumentRefsStatus(s.ClientStream.SendMsg(msg))
}

func (s documentRefsClientStream) CloseSend() error {
	return deferDocumentRefsStatus(s.ClientStream.CloseSend())
}

func deferDocumentRefsStatus(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
