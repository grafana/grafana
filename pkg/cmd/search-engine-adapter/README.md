# Elasticsearch search adapter prototype

To publish a Linux `amd64` image for Cloud dev, run [Publish dev Elasticsearch search adapter](../../../.github/workflows/build-search-engine-adapter-dev.yml) on `main` from GitHub Actions. Use the image reference with its digest from the run summary. The workflow publishes only to the Grafana dev registry; it does not deploy anything.

With a disposable Elasticsearch instance listening at `127.0.0.1:9200`, run from the Grafana repository root:

```bash
go run ./pkg/cmd/search-engine-adapter
```

The adapter listens on `127.0.0.1:9098` and serves the `SearchEngine` gRPC API for dashboards in the `default` namespace. It creates an index when a client calls `EnsureIndex`, not at startup. The Elasticsearch name is `grafana-<namespace>_<group>_<resource>_<generation>`, for example `grafana-default_dashboard.grafana.app_dashboards_build-1`. Generations that cannot be used literally in the name, including uppercase IDs sent by the current Grafana client, are encoded with a leading dot. Requests must match the configured `-namespace` (which defaults to `default`). The adapter verifies the scope and schema in the index metadata when serving requests. Separate adapter instances connected to the same Elasticsearch cluster resolve the same scope to the same index. The adapter does not pick or publish an active generation.

Clients that rely on separate physical indexes per generation can include `index-generations` in `IndexScope.required_features` so older adapters reject the request rather than use their fixed index. When upgrading the dev deployment, remove the old `-index` and `-generation` arguments. Existing fixed-name indexes are not adopted.

The prototype loads search field declarations from Grafana’s built-in manifests at startup. It does not load custom or updated manifests at runtime. The adapter needs the field types and search capabilities to build its Elasticsearch mapping, not the full manifests. A future version could receive those declarations from Grafana at index creation and use the schema revision on later requests to check that the index matches.

Use `-listen` with `-allow-insecure-listen` to bind beyond loopback. This connection uses unauthenticated plaintext gRPC. In dev, use network policies to restrict access to the adapter and Elasticsearch; do not expose either publicly.

Partial search matches actual substrings. Result order may differ from Bleve.

Starting the adapter does not enable Grafana's remote search backend. Set `external_search_adapter_address` in `[unified_storage]` (or `GF_UNIFIED_STORAGE_EXTERNAL_SEARCH_ADAPTER_ADDRESS`) in the Grafana process that owns the dashboard search index. Enable the default-off `search.elasticsearchPilot` feature flag only for the stack passed as the adapter's `-namespace`. Startup index maintenance, provisioning lists and counts, and unsupported searches such as mixed dashboard/folder searches stay on Bleve. The adapter rejects requests for any namespace other than its configured one. Turning the flag off routes dashboard searches back to Bleve, subject to the configured OFREP cache TTL.

With shared KV, Grafana and the adapter have separate jobs:

1. Grafana’s external search backend checks the flag and looks up the active generation in KV. With no active generation, the search server schedules a background build and returns service unavailable.
2. The external search backend claims the writer role in KV. The search server reads dashboards and builds the documents; the adapter writes them to a new concrete Elasticsearch index. Only the current writer can publish a completed generation.
3. All replicas then query the published generation without rebuilding it. The adapter returns candidates from that index; Grafana checks the caller’s permissions and returns the results.

This requires a KV store that supports `search/external-index` and an adapter that supports `index-generations`. The shared generation is a snapshot: it does not follow changes or imports. Enable this only for tests that do not need fresh dashboard search or lists.

Without shared KV, each process builds its own index. Use a single Grafana writer. To recover from a failed or interrupted build, disable the flag and restart the writer before re-enabling it. The next eligible search builds a fresh generation instead of adopting the previous index. Avoid dashboard imports: they can introduce older resource versions and do not trigger an external index rebuild.

Old generations still use Elasticsearch disk space and shards. Cleanup is manual: confirm an index is no longer used before deleting it.
