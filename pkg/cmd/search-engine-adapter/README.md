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
2. To build a generation, the writer claims ownership in KV and subscribes to that namespace’s dashboard notifications before listing dashboards. Grafana builds the documents, and the adapter writes them to a new concrete Elasticsearch index. The writer applies notifications buffered during the build before publishing.
3. Replicas query the published generation. The writer rereads changed dashboards from storage on each notification and updates that same index. If a dashboard document still cannot be built after retries, the writer removes its stale hit rather than authorize it against an old folder. The writer schedules another read of that dashboard without waiting for a new notification. The next writer can reuse the active generation after a clean handoff, if the schema matches and the adapter supports reconciliation. Otherwise, it builds a fresh generation while readers keep using the old one.

A healthy writer renews its one-minute lease every 20 seconds. On shutdown it can release the lease if it owns the published generation and no write outcome is uncertain. After an expired lease, the next writer builds a separate generation so a delayed write from the previous owner cannot overwrite documents in the replacement. Restarting a reader does not trigger a rebuild while the writer is healthy.

This requires the NATS notifier, a KV store that supports `search/external-index`, and an adapter that supports `index-generations`. With an adapter that supports `ListDocumentRefs`, the writer compares the index with storage after reusing a generation, hourly, and after reported notification loss. It rereads only changed resources. Older adapters continue to use NATS updates without reconciliation. Lease records are not compacted yet. Selector-based dashboard lists stay on Bleve until the shared index can report a current collection version.

Without shared KV, each process builds its own index. Use a single Grafana writer. To recover from a failed or interrupted build, disable the flag and restart the writer before re-enabling it. The next eligible search builds a fresh generation instead of adopting the previous index.

Dashboard imports do not trigger external index rebuilds. If a writer taking over cannot reuse the published Elasticsearch index because it is missing, it builds a replacement.

Old generations still use Elasticsearch disk space and shards. Cleanup is manual: confirm an index is no longer used before deleting it.
