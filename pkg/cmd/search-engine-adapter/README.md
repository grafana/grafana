# Elasticsearch search adapter prototype

With a disposable Elasticsearch instance listening at `127.0.0.1:9200`, run from the Grafana repository root:

```bash
go run ./pkg/cmd/search-engine-adapter -index grafana-search-local
```

The adapter listens on `127.0.0.1:9098` and serves the `SearchEngine` gRPC API for dashboards in the `default` namespace. It creates the configured index when a client calls `EnsureIndex`, not at startup. Use a fresh Elasticsearch index name for each initial build. Grafana generates the build ID and the adapter records it in the index metadata.

The prototype loads search field declarations from Grafana’s built-in manifests at startup. It does not load custom or updated manifests at runtime. The adapter needs the field types and search capabilities to build its Elasticsearch mapping, not the full manifests. A future version could receive those declarations from Grafana at index creation and use the schema revision on later requests to check that the index matches.

Use `-listen` with `-allow-insecure-listen` to bind beyond loopback. This connection uses unauthenticated plaintext gRPC. In dev, use network policies to restrict access to the adapter and Elasticsearch; do not expose either publicly.

Partial search matches actual substrings. Result order may differ from Bleve.

Starting the adapter does not enable Grafana's remote search backend. Set `external_search_adapter_address` in `[unified_storage]` (or `GF_UNIFIED_STORAGE_EXTERNAL_SEARCH_ADAPTER_ADDRESS`) in the Grafana process that owns the dashboard search index. Enable the default-off `search.elasticsearchPilot` feature flag only for the stack passed as the adapter's `-namespace`. Grafana routes flagged stacks' dashboards to the adapter, which rejects any other namespace. Turning the flag off routes dashboards back to Bleve, subject to the configured OFREP cache TTL.

Use a single Grafana index writer. After a restart or a failed build, configure a fresh Elasticsearch index name rather than adopting the old index.
