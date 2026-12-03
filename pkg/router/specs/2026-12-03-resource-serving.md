# Resource serving without a GenericAPIServer per group

Status: independent exploration, 2026-12-03. Based on Grafana main at
`c96581795c1`, on branch `explore/shared-api-server`. No dependency on the
custom-API PR. All implementation changes are test-only; production still uses
`NewHandler` and its existing server path.

## Recommendation

Build immutable resource handlers directly with Kubernetes' `APIGroupVersion.InstallREST`,
retaining Grafana's existing stores, admission, conversion, request filters, custom routes, and
OpenAPI generators. Keep one isolated scheme and storage lifetime per group. The router already
provides shared dispatch and retirement; it does not need a second global group registry.

Avoid a single mutable `GenericAPIServer` containing every plugin. Runtime group replacement and
removal would require coordinated mutation of schemes, REST containers, discovery, field managers,
and OpenAPI. Rebuilding that server would also couple unrelated plugins and watches. A lightweight
handler per immutable group revision preserves the current replacement boundary.

Removing the server object is feasible, but **is not the largest performance win by itself**.
The prototype shows that eagerly generating OpenAPI v2 is a larger construction cost. Preserve
the endpoint and generate its document when requested. This optimization should be evaluated as
a separate production change; it need not wait for the endpoint installer project.

## Scope: regular plugins first

The prototype builds ordinary plugin manifests with `*.ext.grafana.app` groups. It exercises plugin
access checks, custom routes, admission callbacks, conversion callbacks, storage-backed resources,
and long-running route classification. A separate fixture serves a namespace-qualified runtime
group with no plugin client, using the same installer and no imports from `apps/custom`.

Plugin settings (`NewAppSettingsHandler`), embedded core installers, and production router wiring
have not been switched. Tests under `appsettings` still use the existing implementation. They are
follow-up compatibility work, not evidence that the new installer already replaces those paths.

## Prototype

The comparison harness lives in `pkg/services/pluginsintegration/pluginroute/`.
`resource_engine_test.go` contains two constructors:

- `newEndpointPrototype`: replaces `GenericAPIServer.New`, `InstallAPIGroup`, and `PrepareRun` with
  direct endpoint installation. OpenAPI v2 and v3 are still eager.
- `newLazyEndpointPrototype`: the same handler, with lazy OpenAPI v2. A `sync.OnceValues` initializer
  builds a private document mux; the published mux is never mutated. Authorization still runs
  before document generation. V3 and the field-management type converter remain eager.

Both retain `genericapiserver.Config`, `APIServerHandler`, and the default request chain. They do
not construct a `GenericAPIServer`, register its readiness hooks, or prepare its server lifecycle.
The first experiment deliberately keeps those lower-level pieces to isolate the effect of removing
the full server. It does not yet implement a globally shared filter chain or metadata cache.

The prototype duplicates part of the existing builder setup to keep production unchanged. Before
promotion, extract shared preparation code and isolate the small Kubernetes endpoint adapter. Do
not maintain two independent implementations of admission, authorization, or field management.

### Ownership

| Shared by the host | Owned by an immutable group revision |
| --- | --- |
| Router dispatch and visibility | Scheme, codecs, and GVK registration |
| Plugin connection pools and token infrastructure | Group-specific authz, admission, and conversion bindings |
| Storage clients | REST stores and their destroy callbacks |
| Metrics infrastructure and tracing provider | Endpoint request scopes and structural type converter |
| Potential immutable common OpenAPI metadata | Group discovery and generated schema documents |

The host builds a replacement off the request path, publishes it atomically, ends retired watches,
drains ordinary requests, then calls `Destroy` once. A failed build destroys partial stores and leaves
publication to the host's existing policy. One group's retirement must not destroy shared clients or
another group's stores. Avoid global mutable schemes even when two plugins declare the same kind name.

## Measurements

Apple M5 Pro, darwin/arm64; three local runs, approximate medians. Construction includes immediate
destruction, simple manifest schemas, and fake storage. This fixture differs from the custom-API
audit, so compare variants within this table, not their absolute values against that earlier audit.

| Construction | Existing server | Direct endpoints | Direct endpoints, lazy v2 |
| --- | --- | --- | --- |
| One kind | 2.94 ms / 5.41 MB allocated | 2.18 ms / 4.97 MB | 1.27 ms / 2.68 MB |
| Ten kinds | 11.12 ms / 24.47 MB allocated | 10.44 ms / 24.03 MB | 4.18 ms / 10.21 MB |

For twenty simultaneously retained one-kind groups, after warming and garbage collection, the
existing server retains about 1.65 MB/group and direct endpoints about 1.49 MB/group. This is only
about a 10% reduction. The retained-heap benchmark keeps all handlers alive through GC and runs
variants in separate processes. It measures this fixture, not an enforceable deployment limit.

Lazy v2 retains about **0.83 MB/group before v2 is requested**, rising to **1.58 MB/group after
requesting its JSON document**. The latter also includes the document service's response cache.
The existing-server and eager-endpoint figures above do not include requesting v2, so they are not
an equivalent warm-document comparison. The important result is that much of the lazy variant's
initial memory reduction is deferred work, not permanent elimination.

The ten-kind endpoint allocation profile places substantial cost in OpenAPI v2 generation,
including parameter deduplication and serialization. Rebuilding common Kubernetes GVK metadata also
allocates heavily. Removing the server leaves most of those costs intact.

Lazy v2 moves generation cost to the first v2 request. Its construction/heap figures must not be
presented as savings after every group has requested v2. First-request latency, concurrent requests,
initialization failure, and memory after warming documents are required rollout measurements.
The router currently exposes v3; it does not forward per-group v2 requests. The prototype nevertheless
preserves the handler's v2 endpoint and checks its response against the reference.

## Compatibility evidence and remaining gates

The test-only `GRAFANA_TEST_PLUGINROUTE_ENGINE` switch selects the constructor used by existing
manifest-handler tests. It is not an application configuration option. The existing suite covers
plugin access/namespace checks, admission rejection, conversion, resource creation and reads,
type-meta defaulting, validation errors, custom-route authorization and long-running classification.

Additional differential tests compare statuses, relevant headers, and bodies for ordinary and
aggregated discovery, multi-version groups, v2/v3 OpenAPI, route errors, and a plugin-free runtime
group. They also exercise simultaneous first v2 requests and two plugins declaring the same kind
with incompatible schemas; destroying one handler leaves the other usable.

This evidence is **not a complete compatibility proof**. Required before replacing production:

1. Run the same HTTP suite against both engines with real unified storage. Cover create/get/list/
   update/delete, collection deletion, JSON/merge/strategic patch, server-side apply conflicts and
   field ownership, dry run, strict validation, selectors, pagination, and resource-version rules.
   Using the same structural type converter is essential; a deduced converter is not equivalent.
2. Exercise real resource watches and watch-list, bookmarks, reconnects, cancellations, and streaming
   flush behavior. Keep long-lived requests alive during unrelated group replacement; terminate only
   the affected watches. Existing long-running custom-route tests do not replace these tests.
3. Compare ordinary and conditional OpenAPI responses, redirects, protobuf/YAML negotiation where
   supported, compression, HEAD, unknown methods/paths, and error objects. Preserve discovery version
   preference and private-cache behavior for callers who lose plugin access.
4. Define lazy initialization failure handling and readiness. The current experiment remembers a
   v2 generation error and returns it on requests; this differs from discovering an invalid spec
   during startup. Valid-schema response parity alone does not settle that contract. No permanent
   production switch until error handling is agreed and tested.
5. Verify cleanup after partial installation failures, conversion/admission errors, concurrent build/
   replace/delete, and shutdown. Compare per-group concurrency limits and timeout behavior before
   attempting to share request-chain state across groups.
6. Extend coverage to app settings and dual-write storage, secure values, search/keys/trash routes,
   service-account identities, delegated credentials, and supported feature-gate combinations.
   Test through the router as well as through the direct handler.
7. Recheck the adapter on every Kubernetes upgrade. The prototype wires fields normally supplied by
   `GenericAPIServer.newAPIGroupVersion` and `getOpenAPIModels`; new upstream defaults must not silently
   diverge. Differential tests should fail for an omitted behavior.
8. Profile realistic group counts and schemas, retained heap after OpenAPI warming, active watches,
   p95/p99 latency, metrics cardinality, and handler churn. Static cache sizes must be bounded.

## Independent delivery plan

1. Keep this worktree as the comparison harness and design record. Keep the custom-API PR independent.
2. Prototype lazy v2 in the existing server path separately; settle failure/readiness semantics and
   measure the cold/warm tradeoff before changing its default.
3. Extract shared group preparation, then promote direct endpoint installation behind an internal
   selection mechanism. Preserve `NewHandler` and `Handler.Destroy` at the router boundary.
4. Complete the compatibility gates above against both engines, starting with regular plugins.
   Add settings only when their storage and subresource behavior has equivalent coverage.
5. Only then consider immutable common-schema metadata sharing or a shared request chain. Cache keys
   must account for build/schema versions and feature gates; per-plugin policies remain isolated.
   Removing another small object is not sufficient justification for coupling plugin lifecycles.

## Reproduce

```sh
go test ./pkg/services/pluginsintegration/pluginroute/... -count=1
GRAFANA_TEST_PLUGINROUTE_ENGINE=endpoints go test ./pkg/services/pluginsintegration/pluginroute/... -count=1
GRAFANA_TEST_PLUGINROUTE_ENGINE=endpoints-lazy-v2 go test -race ./pkg/services/pluginsintegration/pluginroute/... -count=1
go test ./pkg/services/pluginsintegration/pluginroute -run '^$' -bench '^BenchmarkResourceEngineBuild$' -benchmem -benchtime=10x -count=3
go test ./pkg/services/pluginsintegration/pluginroute -run '^$' -bench '^BenchmarkResourceEngineRetained/server$' -benchtime=1x -count=3
go test ./pkg/services/pluginsintegration/pluginroute -run '^$' -bench '^BenchmarkResourceEngineRetained/endpoints$' -benchtime=1x -count=3
go test ./pkg/services/pluginsintegration/pluginroute -run '^$' -bench '^BenchmarkResourceEngineRetained/endpoints-lazy-v2$' -benchtime=1x -count=3
go test ./pkg/services/pluginsintegration/pluginroute -run '^$' -bench '^BenchmarkResourceEngineRetained/endpoints-lazy-v2-warmed$' -benchtime=1x -count=3
```
