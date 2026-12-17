# Router: Serving custom.grafana.app runtime groups

Status: in progress in grafana/grafana#139564, 2026-12-03.

- Built, in middleware mode: steps 1 (shared parse), 3 (router backend), 5 (discovery) and 6 (end
  to end), with RBAC by basic role in the router (see Authorization).
- Built, in the standalone router (2026-12-04): the same backend, wired into the cloud loader (see
  Standalone router).
- Not built yet: storage enforcement and roles for runtime groups (steps 2 and 4).

Packages: `pkg/router`, `apps/custom`, and later `pkg/storage/unified/resource` and
`pkg/apimachinery/identity`

## Context

`apps/custom` stores `CustomAPI` and `CustomKind` objects (see `2026-12-03-runtime-kinds.md`). Each
`CustomAPI` named `<name>` in namespace `<namespace>` declares the runtime API group
`<name>.<namespace>.x.grafana.app`. That namespace is the Grafana namespace: `default` or
`org-<id>` in OSS, `stacks-<id>` in Cloud. `manifests.Build` turns the stored objects into the
group's `app.ManifestData`.

This plan is for the router side: serving those groups, and listing them in discovery for the
namespaces they belong to. Discovery matters as much as serving: gcx and other Kubernetes-style
clients find kinds through aggregated discovery and OpenAPI. It's a new backend in `pkg/router`,
built on the existing engine: `handleAPIs`, the per-namespace views in `visibility.go`, the retire
path, and trusted manifest backends (`coreAppsLoader`).

## Decisions

- **One backend claims the whole `*.x.grafana.app` suffix.**
  - A group of exactly `<name>.<namespace>.x.grafana.app`, with both labels DNS labels, goes to the
    x backend.
  - `custom.grafana.app` itself, the definitions app, is an ordinary core app group and isn't affected.
  - Any other group under the suffix, such as `a.b.c.x.grafana.app`, is a 404.
  - No other source can serve a group under the suffix, and the single-tenant fallback never sees
    one.
- **Access is always tied to the group's namespace.**
  - Resource requests must name that namespace in the path.
  - The caller must be in that namespace, or be a `*` service identity. Unlike path namespaces,
    Grafana admins get no exemption: an admin in another namespace gets a 404.
  - Everything else is a 404, exactly like an unknown group, so a group's existence is never
    revealed to another namespace. That covers cluster-scoped paths, all-namespaces lists, and
    another namespace.
- **The groups are looked up per namespace, not polled.** The router reads a namespace's
  `CustomAPI`s and `CustomKind`s from unified storage, and builds their manifests with
  `manifests.Build`. Nothing holds every namespace's groups.
- **Root discovery lists them for the requester's namespace.** `/apis` (both forms), the
  `/openapi/v3` index, and the `/apis/discovery` manifests list and index include the runtime
  groups of the namespace the router's existing per-namespace view picks. No other namespace's
  groups are ever listed.
  - A `*` caller, or one with no namespace, sees none, since listing every namespace's groups
    doesn't scale.
  - The status page shows counts only.
- **Handlers are built on demand and bounded.** A group's in-process API server is built on its
  first request, cached by manifest, and evicted when idle, with a cap on how many are live.

## Design

### Parsing and dispatch

`customAPIGroup(group) (name, namespace string, ok bool)` lives in `apps/custom/pkg/manifests` next to
`GroupName`, so the app and the router share one definition. It returns ok only for exactly two DNS
labels before `.x.grafana.app`.

In `handleAPIs` (`router.go`), after `authenticate`:

1. When the group parses as a runtime group, the x backend handles the request: `customAPIs.serve`.
   - The check runs before the exact `handlers[group]` lookup, and the request never reaches
     `serveUnregisteredGroup`.
   - The view's namespace filter (`NamespaceGroups.Allowed`) still applies, so a group it hides is a
     404 here too. The guard adds the namespace rule.
2. The x backend's **guard** runs before any lookup, so a request for another namespace's group never
   reaches storage:
   - Refuse a caller whose namespace doesn't match the group's (`types.NamespaceMatches`: exact,
     or `*`). There's no Grafana-admin exemption.
   - Allow:
     - `/apis/<g>` and `/apis/<g>/<v>` (group and version discovery)
     - `/openapi/v3/apis/<g>/<v>`
     - `/apis/<g>/<v>/namespaces/<groupNs>/...`, the only resource paths
   - Refuse empty, `.` and `..` segments.
   - Anything else is a 404 from `serveNotFound`.
3. The guarded request goes to the group's handler (below). Watches use the existing watch path, so
   long-lived watches and watch-list behave as on any other group.

`serveOpenAPIGroupVersion` does the same parse and guard before its cache lookup. Runtime groups'
documents are never put in the shared OpenAPI cache; the handler marks them `Cache-Control:
private`.

When the backend is disabled (see Rollout), a runtime group is a 404 in every mode.

### Namespace lookups

`customAPIs.Backends(ctx, namespace)` returns every runtime group of a namespace. Dispatch and
discovery both use it.

1. List the `CustomAPI`s and `CustomKind`s in `namespace` through the router's unified storage client
   (`PluginDependencies.Unified`), as the router's service identity, scoped to that namespace.
2. Pass them to `manifests.Build`. Log and count the errors it returns.
3. The result maps each group to its manifest and fingerprint (the SHA-256 of the manifest JSON). A
   group that isn't in the map doesn't exist; a request for it is an ordinary 404.

The cache is keyed by namespace:

- **TTL:** entries have a short TTL (default 30s). Within the TTL, requests use the cached result.
  After it, one background waiter per cached snapshot re-reads (singleflight) while other requests
  keep using the old one without allocating waiting channels or goroutines.
- **Empty namespaces are cached too**, so a namespace with no runtime groups costs one storage read
  per TTL.
- **Storage errors:** the last known result keeps being used, logged and counted.
  - A failed background refresh waits one TTL before retrying, to bound storage calls and logs
    independently of the request rate. Cold misses still return their read error without caching it.
  - With no last known result, a resource request gets a 503, never a 404 that would look like a
    deleted group.
  - Root documents leave the namespace's runtime groups out, the same fail-closed rule the
    visibility filter uses.
- **Bounds:** the cache is an LRU, default 10,000 namespaces.
- **Who reaches storage:** the guard limits callers to their own namespace, so storage reads come
  only from namespaces that have callers.

The TTL controls eligibility for a refresh, not a wall-clock propagation guarantee. A request after
expiry starts the background read; an open watch alone does not trigger another lookup. Changes take
effect when that read succeeds. Watching definitions or refreshing namespaces with active handlers
is a follow-up for bounded propagation even when no new requests arrive.

Every successful refresh publishes a complete namespace snapshot, including an empty one, and then
notifies the handler cache. Notifications are serialized per namespace. Read failures publish nothing
and preserve the last snapshot and its watches.

### Handlers

`customAPIHandlers` (`custom_api_serving.go`) maps each group to its loaded handler, by backend key:

- **Building:**
  - Build the backend with `buildPluginBackend(..., trusted=true)`, as `coreAppsLoader.backend`
    does: no plugin client, `pluginManifestAccessControl{}`, the router's unified client for
    storage and search, and the authz client.
  - Then `Load` it. Builds are singleflighted per key. Concurrency is capped (default 4) so that a
    burst of first requests can't exhaust the router.
- **Snapshot application:** applying a successful namespace snapshot retires loaded handlers whose
  groups were removed or whose fingerprints changed. Other namespaces and unchanged groups keep
  their handlers and watches. Root discovery can trigger this refresh; it does not have to be a
  request to the changed group. The next request builds a changed group's new handler.
- **Retirement:** open watches end, ordinary requests already in flight drain, and then `Destroy`
  runs. A request holding an older backend, or a slow load finishing after a newer snapshot was
  published, cannot reinstall it. Such requests receive 503 with `Retry-After: 1`.
- **Shutdown:** retire all loaded handlers, end their watches, and refuse to publish loads that
  finish after the handler cache closes.
- **Eviction:** handlers unused for an idle period (default 10m) are retired. The number of live
  handlers is capped (default 500, LRU), since each is a full generic API server.
- **Failures:** a build failure is cached against the fingerprint with backoff, like `loadGroup`'s
  retry, and the request gets a 503. A changed manifest retries immediately. A successful definition
  refresh retires the old schema even if building the replacement later fails; this avoids accepting
  writes against a superseded schema. This differs from ordinary reconciled groups, which retain
  their last working backend. Root discovery advertises declared custom APIs without loading them,
  so it is not a readiness guarantee. Status conditions and a deliberate last-working-version policy
  are follow-ups.
  Expired failure entries are swept on cache misses as well as hits, so workloads containing only
  failed builds do not retain old fingerprints indefinitely.

Each handler is wrapped with the guard. Storage keys are the runtime group's own name, the kind's
resource, and the namespace. Nothing rewrites the group.

A full API server per group is the simple path. The cap bounds cached handlers, not all live memory:
retired handlers remain alive until their ordinary requests drain, and concurrent builds also consume
resources. If profiling shows it's too
costly, the alternative is one shared handler that serves every runtime group from the manifest for
each request. That's a larger pluginroute change, and it's out of scope here.

### Discovery

Runtime groups appear in discovery like any other group, for the callers in their namespace. This
builds on the router's per-namespace view (`visibility.go`):

- `viewFor` picks the namespace from the path, or else from the requester.
- When visibility is scoped, the root documents are built per request and sent with
  `Cache-Control: private`. `/apis` builds only its group list (`apiGroupListFor`), and `/openapi/v3`
  builds only its index (`openAPIIndexFor`); neither serializes the other's unused document.

Today that view can only _remove_ published groups (`NamespaceGroups.Allowed`). It needs to _add_
the namespace's own groups too.

**A namespace seam.** A new interface goes in `types.go`, next to `NamespaceGroups`:

```go
// CustomAPIs supplies groups that each belong to a single namespace and are
// found per request, rather than loaded by reconcile.
type CustomAPIs interface {
	// Namespace returns the namespace group belongs to, or false. Cheap, no I/O.
	Namespace(group string) (namespace string, ok bool)
	// Backends returns the backends of the groups in namespace. A
	// DiscoveryProvider or ManifestProvider backend is listed without being
	// loaded.
	Backends(ctx context.Context, namespace string) ([]Backend, error)
	// MetricGroup is the bounded group label their requests are recorded under.
	MetricGroup() string
}
```

The engine side is `custom_api_serving.go`, and the x backend is `custom_apis.go`.

- The x backend implements it with its per-namespace cache.
- It also implements the optional, package-private `customAPISnapshots` interface: `SetOnChange` installs a callback
  before serving, and `IsCurrent` checks the published namespace snapshot without I/O. The source
  publishes before notifying; the engine uses the callback for retirement and checks currency before
  using or publishing a loaded handler. Sources without this interface apply snapshots on lookups.
- The custom loader wrapper preserves the underlying loader's service lifecycle and forwards its
  status, counters, durations, and fallback handler. Remote-service polling therefore starts and
  stops with the router even when custom APIs are enabled.
- The engine stays deployment-agnostic: it knows only that some groups come from a namespace.
- `visibilityScoped` is true whenever a `CustomAPIs` is set. The fast path for deployments without
  it is unchanged.
- **License checks plug in here later.** The view's namespace filter (`NamespaceGroups.Allowed`, or
  its successor) applies to contributed groups as well as published ones. So a license or install
  check hides a runtime group the same way it hides any other: from listings, and as a 404 at
  dispatch.

**What each document gets, for a view with a concrete namespace:**

| Document                                      | Runtime groups                                                                                                                                                                                                                                                                             |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `/apis` `APIGroupList`                        | Added from each manifest: name, versions, preferred version.                                                                                                                                                                                                                               |
| `/apis` aggregated (`apidiscovery.k8s.io/v2`) | Added. Each group's `APIGroupDiscovery` is synthesized from its manifest (resources, kinds, verbs, `Namespaced` scope, singular and plural names), so listing a group never builds its handler. A test checks the synthesized document matches what the handler serves at `/apis/<g>/<v>`. |
| `/openapi/v3` index                           | Added: `apis/<g>/<v>?hash=<fingerprint>`. The document itself comes from the handler when fetched, marked private and kept out of the shared OpenAPI cache.                                                                                                                                |
| `/apis/discovery` manifests list and index    | Added: the manifests themselves.                                                                                                                                                                                                                                                           |
| Status page                                   | Counts only (namespaces cached, live handlers, build and lookup errors), no group names.                                                                                                                                                                                                   |

**What the requester sees:**

- A user or service account sees its own namespace's runtime groups at root.
- `*` callers and callers without a namespace see none at root.
- Wherever a path names a namespace, `viewFor` uses it, so the same contribution applies to any
  namespaced discovery path the router serves.

**gcx** builds its REST mapping from aggregated discovery, and reads kind schemas from OpenAPI. So
both must list the runtime groups for the caller's namespace. The end-to-end test covers it.

**Group and version discovery** (`/apis/<g>`, `/apis/<g>/<v>`) and the group's OpenAPI document come
from its handler, after the guard.

### Authorization

This round, requests to a runtime group are authorized in two layers, both in the router:

1. **Namespace:** the guard.
2. **Basic role** (`authorizeCustomAPI`, wrapped around each group's handler):
   - `get`, `list` and `watch` need Viewer or above.
   - `create`, `update`, `patch`, `delete` and `deletecollection` need Editor or above.
   - Grafana's own service identity is allowed. Other access policies are refused for now.
   - Discovery and OpenAPI need no role, beyond the namespace.

Unified storage doesn't enforce RBAC for these groups, so this is their only RBAC check. It applies
to every object in the namespace, since basic roles can't express folder permissions. So the
custom.grafana.app app refuses `folderScoped: true` until folder-aware checks exist.

**Later: roles and storage enforcement (steps 2 and 4).**

- One fixed role set for every runtime group, keyed on the owner:
  - the authz service maps `<name>.<ns>.x.grafana.app/<resource>:<verb>` to
    `custom.grafana.app/runtime:<verb>`
  - `fixed:x:runtime:reader` goes to Viewer, and `fixed:x:runtime:writer` to Editor
- Unified storage (`pkg/storage/unified/resource/access.go`):
  - always enforce RBAC for `*.x.grafana.app`
  - map runtime groups of the request's namespace to the owner `custom.grafana.app` for service and
    delegated token permissions, which can't name a group created at runtime
  - add `<group>/<resource>:<verb>` for authlib's re-check of the real group
- `pkg/apimachinery/identity`: the service identity gains `custom.grafana.app:*`.
- Then folder-scoped kinds, and later roles per `CustomAPI`.

### Metrics

Every metric with a `group` label uses `custom.grafana.app` for runtime groups:

- `requestGroup`
- breaker and discovery metrics
- the handlers' own metrics, through a new `pluginroute.Options.MetricGroup` that labels the
  in-process API server's request metrics by the owner group

New metrics for the x backend:

- `grafana_router_custom_api_lookups_total{result}`, where `result` is hit, miss, not_found or error
- `grafana_router_custom_api_handlers` (live)
- `grafana_router_custom_api_handler_builds_total{result}`
- `grafana_router_custom_api_handler_build_duration_seconds`

The generic API server's own globally registered `apiserver_*` metrics stay labelled by the real
group, since they can't be relabelled per handler. That's a known limitation: one set of series
per runtime group and kind.

## Decided (2026-12-03)

- Runtime groups are listed in root discovery for the requester's namespace, through the existing
  per-namespace view, extended to add groups as well as hide them. This replaces the earlier idea of a
  separate namespaced-only discovery endpoint.
- Strict namespaces: no Grafana-admin exemption for another namespace's runtime groups.
- This round, RBAC for runtime groups is by basic role, in the router. Fixed roles with storage
  enforcement, then roles per `CustomAPI`, come later.
- `folderScoped` kinds are refused until folder-aware checks exist.

## Rollout

The backend is off by default: `[router] custom_apis_enabled = false`. When off, runtime groups are
a 404. The same switch serves `custom.grafana.app` itself, from the router. Grafana
serves both in middleware mode, where it runs the router in-process with its local storage. The
standalone router serves both when its own `[router] custom_apis_enabled` is set.

### Standalone router

The standalone router builds the same backend over its unified storage client and AuthZ client,
next to its cloud sources. It serves the groups itself, ahead of the single-tenant fallback, and
adds them to the root discovery it merges from the stack.

- **Storage access.** Unified storage checks each group against the router's token. The token needs
  `custom.grafana.app:*` and `*.*.x.grafana.app:*`, in both its permissions and its delegated
  permissions. authlib must allow the `*.*.x.grafana.app` wildcard, which matches a two-segment
  prefix, `<name>.<namespace>`. Grafana, unified storage and the token signer each need that authlib
  version. The auth service and development signer must also use the two-label wildcard
  matcher when intersecting token permissions; upgrading authlib alone does not update their
  separate matching code.
- **Definitions.** They are still authorized by RBAC, now through the AuthZ service, which reads the
  stack's roles from Grafana's database. A Grafana with `custom_apis_enabled` therefore declares
  `custom:reader` and `custom:writer` even when it doesn't serve the groups.
- **Runtime groups.** They are still authorized by basic role. In the standalone router, the role
  comes from the access token's `role` claim on the user actor. Without it, users are refused.
  Token-authenticated requests also need the calling service's delegated permission for the
  group, resource and action before storage switches to the router's identity. The usual RBAC
  verb mapping applies: list/watch use get, patch uses update, and deletecollection uses delete.
  Session-authenticated middleware requests still use the basic-role check without a token grant.
  Cloud unified storage enforces RBAC on every group outside its exempt list, and no role grants
  the runtime groups' actions. So their API servers call storage as the router's own service
  identity, after the router's check (`customAPIStore`), and only in the caller's namespace. The
  caller is still recorded as each object's creator, updater and deleter.
- **Manifests.** The router serves `/apis/discovery` from its own manifests, which include the
  runtime groups for callers in their namespace.

The work is staged below. Steps 1, 3, 5, and 6 are implemented in this branch, except for the
additional metrics and capacity benchmarks. Steps 2 and 4 require follow-up work and independently
compatible storage-service rollout.

1. **Shared parse:** `manifests.ParseGroupName` (`customAPIGroup` above) in `apps/custom`, with tests.
2. **Storage and identity:** the `access.go` rules and the service identity permission, with tests.
3. **Router x backend:**
   - parse and dispatch in `handleAPIs` and `serveOpenAPIGroupVersion`, and the guard
   - the resolver and its cache, the handler cache, and the metrics
   - the config key, and status-page counters
   - tests: dispatch (runtime group, bad shapes, another namespace and `*` callers all 404 the same
     way), guard paths, cache TTL and error behavior, handler rebuild and eviction, and a watch that
     survives cache refreshes and ends on rebuild
   - a benchmark for the dispatch fast path, which must not regress for other groups
4. **Authz:** the owner action mapping and the fixed runtime roles.
5. **Discovery:**
   - the `CustomAPIs` seam in `visibility.go`, with the namespace filter applied to contributed
     groups
   - runtime groups in every root document, with aggregated discovery synthesized from the manifest
   - tests: the requester's namespace sees its groups, another namespace and `*` callers don't,
     `Cache-Control: private`, an unchanged fast path, and the synthesized discovery matching the
     handler's
6. **End to end:** an integration test in `pkg/tests/apis/custom` that:
   - creates a `CustomAPI` and `CustomKind`
   - CRUDs and watches objects of the declared kind through the router
   - checks that aggregated `/apis` and the `/openapi/v3` index list the group for that org's users
     only, so gcx can resolve the kind
   - checks that another org's namespace gets 404s
   - checks that deleting the `CustomKind` makes the kind disappear after a successful refresh
     triggered by a request following TTL expiry

## Open questions

- **Defaults:** the TTLs, the live-handler cap, and the idle period need numbers from a load test.
- **Deleting definitions:** current behavior is unpublish-and-retain, including re-exposure on
  recreation. See the runtime-kinds spec for the explicit contract and cleanup-policy follow-up.
- **Search:** in-process search reads search fields from the router's published manifests, which
  won't include runtime groups. Runtime kinds get no manifest-driven search fields until search can
  resolve them.

## Follow-up work

1. **Refresh without new requests.** Introduce definition watches or bounded refreshes for namespaces
   with active handlers. Preserve per-namespace ordering, last-known snapshots on read failure, and
   cancellation on shutdown. A watch-only client should observe deletion within a documented bound.
2. **Serving readiness and failed updates.** Expose per-definition readiness through the definitions
   API. If retaining the last working handler on build failure is desired, discovery must advertise
   that handler's schema until a replacement is ready. Decide explicitly which schema may authorize
   writes; do not mix new discovery with old validation.
3. **Capacity measurements and quotas.** Measure memory per handler, cold-load latency, concurrent
   builds, namespace churn, and discovery serialization with large schemas. Include retired handlers
   with slow requests and the generic apiserver metric cardinality. Set per-namespace definition and
   schema-size quotas, cache byte limits, and deployment defaults from those results. Consider a
   shared serving engine only if measurements justify its complexity.
4. **Storage authorization.** Implement storage-side enforcement and fixed roles before adding
   folder scoping or per-API roles. Respect independent
   storage-service rollout compatibility; do not move enforcement between components in one release.
5. **Search and observability.** Resolve runtime manifests for search fields, add bounded lookup/build
   metrics, and expose readiness without putting namespace-qualified groups into router metric labels.
   The dedicated custom API metrics described above are planned, not implemented in this branch.

### Required acceptance criteria before broader availability

- **Bound storage work and its lifetime.** The current refresh uses `context.WithoutCancel`, including
  on cold misses. Give shared reads their own deadline and router shutdown cancellation, and let
  each waiting request stop waiting when cancelled without cancelling another caller's shared read.
  Bound concurrent namespace reads and queued work. Test stalled storage, cancelled callers, and
  shutdown during reads; no blocked caller or refresh goroutine may survive its documented bound.
- **Prove propagation across replicas.** Test update and deletion with watch-only clients on multiple
  routers. Specify a propagation bound under healthy storage and the stale-serving policy during an
  outage. Discovery, handler validation, and readiness must agree about which fingerprint is active.
- **Enforce measured capacity limits.** Exercise large schemas, many definitions in one namespace,
  namespace-cache churn, and slow draining handlers. Validate byte limits and quotas in addition to
  entry counts. Include the generic API server's real-group metric series in the capacity budget.
- **Verify independent service upgrades.** Before standalone support or broader authorization, test
  old-router/new-storage and new-router/old-storage combinations, including service identities and
  delegated callers. Keep folder-scoped definitions rejected until both layers enforce their rules.

Search integration, multiple versions, and per-API roles can ship separately; they must remain
explicitly unsupported until their respective contracts and tests are implemented.

## Performance audit (2026-12-03)

Local Go microbenchmarks on an Apple M5 Pro, darwin/arm64. Numbers below are approximate medians
of three runs before and after this audit's changes. Schemas contain one string field. These measure
CPU time and total allocated bytes per operation, not retained heap, production latency, or storage
throughput. The snapshot benchmark looks up the last group, which is the linear scan's worst case.

| Operation                                          | Before                                              | After                                              |
| -------------------------------------------------- | --------------------------------------------------- | -------------------------------------------------- |
| Build one API with 100 kinds                       | 4.41 ms; 9.66 MB allocated                          | 3.35 ms; 6.80 MB allocated                         |
| Build one API with 1,000 kinds                     | 89.85 ms; 322.2 MB allocated                        | 28.91 ms; 68.3 MB allocated                        |
| Check current fingerprint among 1,000 groups       | 6.8 µs; no allocations                              | about 0.09 µs; no allocations                      |
| Cached request during a blocked background refresh | 4–5 allocations and a waiting goroutine per request | no allocations or additional goroutine per request |
| Serve `/apis` with 1,000 runtime groups            | 0.70 ms; 1.37 MB allocated                          | 0.40 ms; 0.65 MB allocated                         |

The fixes keep the existing architecture:

- Manifest construction registers accepted names once instead of copying the accumulated kinds and
  revalidating them on every addition. Admission and construction still share the same checks.
- Snapshot currency uses binary search over the builder's sorted groups. It neither adds another
  index nor changes the `CustomAPIs` interface.
- A cached namespace owns one background refresh waiter and waits a TTL after a failed refresh.
  Other stale requests immediately use the last snapshot.
- Root discovery builds only the requested document. Visibility is still checked per request; there
  is no new cache of caller-dependent responses.
- Handler-cache misses sweep expired failure entries, including when no handler ever loads
  successfully. This bounds retention by the sweep interval under ongoing requests, not by count.

Warm dispatch to a trivial handler remains roughly 1 µs for small namespaces and 7.5 µs at 1,000
groups, with five allocations. This excludes actual object serving, storage, network, and service
instrumentation. The remaining linear backend lookup is outside the handler lock; an indexed lookup
can wait for production evidence that namespaces this large need it.

Building and destroying a real handler costs about 3.4 ms / 6.7 MB allocated for one kind, and
14 ms / 36.7 MB for ten kinds in this fixture. These are allocation volumes, **not memory retained
per cached handler**. Do not multiply them by the 500-handler limit to estimate resident memory.

### Remaining performance work

1. Profile retained heap, goroutines, and peak memory with many simultaneously loaded groups, active
   watches, schema updates, and slow draining requests. Establish a supported capacity and quotas
   before increasing availability; the handler-count limit alone is not a memory limit.
2. Bound cold namespace reads and handler-load queues, including cancellation and retry backoff when
   there is no last-good snapshot. The stale-refresh fix does not bound concurrent distinct namespaces
   or queued cold requests. Ensure cold failures do not scale storage traffic with request rate.
3. Measure unchanged refreshes with realistic schemas. Every successful read still rebuilds and
   compiles all definitions. Consider reusing unchanged manifests by definition resource version,
   preserving the complete snapshot publication and deletion semantics.
4. Profile manifest discovery and index rendering with large schemas and frequent discovery clients.
   Consider caching immutable per-manifest serialization before caching whole view-dependent
   responses. Any broader cache must account for namespace, visibility changes, and fingerprints.
5. Repeat under concurrent mixed traffic and realistic storage latency; report throughput, p95/p99
   latency, GC cost, and metric-series growth. These serial microbenchmarks do not justify deployment
   limits or a shared serving engine on their own.

Reproduce the local measurements from the repository root:

```sh
go test ./apps/custom/pkg/manifests ./pkg/router -run '^$' -bench 'Benchmark(Build|CustomAPISnapshot|CustomAPIStaleRefresh)$' -benchmem -benchtime=100x -count=3
go test ./pkg/router -run '^$' -bench '^BenchmarkCustomAPIRouting$' -benchmem -benchtime=1000x -count=3
go test ./pkg/router -run '^$' -bench '^BenchmarkCustomAPIHandlerLoad$' -benchmem -benchtime=5x -count=3
```
