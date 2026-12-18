# custom.grafana.app: runtime-defined kinds

Status: implemented in draft #139564, 2026-12-03. Middleware serving is included; follow-ups are listed below.
Packages: `apps/custom`, `pkg/router`, `pkg/tests/apis/custom`

## Context

We want users to define their own first-class, app-sdk-style kinds at runtime, much like CRDs in
Kubernetes. Two earlier pieces of work set this up:

- **Serving (grafana/grafana#139464, router POC).** An _owner_ exposes manifests, and the router serves each one as
  a real API group, `<name>.<namespace>.<owner group>`. A group is visible only to callers in its
  namespace, is stored as ordinary unified-storage rows, and has its own roles. The POC's owner is a
  demo plugin, `demo-manifest-app`, which publishes its manifests through a polled, cluster-scoped
  `_manifests` route.
- **Stored definitions (separate design).** Two kinds hold a group's definition: one object per
  manifest, and one per kind (kind, resource, schema, versions). The owner joins the two into
  manifests. That design called them `ApiGroup` and `KindDefinition`; this app names them
  `CustomAPI` and `CustomKind` (see Naming).

This app is that owner. The router serves it directly, rather than as a plugin or as an installer in
the embedded API server (see Serving).

## Naming

- App group: `custom.grafana.app` (`appName` `custom`), in `apps/custom`. It stores the definitions.
- Runtime groups use their own short suffix, `x.grafana.app`, not the app's group. The suffix is
  part of every runtime group's name and RBAC action, so it is kept short, and `x` marks the groups
  as user-defined rather than first-party. Until 2026-12-03 the app's own group was `x.grafana.app`
  too; the runtime suffix kept that name.
- Runtime groups: `<name>.<namespace>.x.grafana.app`. The group contains the Grafana namespace of
  the `CustomAPI` that declares it, whatever form that namespace takes:
  - in OSS, `default` for org 1 and `org-<id>` for other orgs, such as
    `inventory.default.x.grafana.app` or `inventory.org-4.x.grafana.app`
  - in Cloud, `stacks-<id>`, such as `inventory.stacks-1234.x.grafana.app`

  A group is only ever served in its own namespace.

- The `*.x.grafana.app` suffix belongs to this app alone. So a runtime group can never collide with a
  plugin group (`*.ext.grafana.app`) or a core app, and the parse is unambiguous: exactly
  `<name>.<namespace>` comes before `.x.grafana.app`.
- Kinds: `CustomAPI` and `CustomKind`, after Kubernetes' custom resources.
  - A `CustomAPI` named `inventory` isn't itself the API group `inventory.<namespace>.x.grafana.app`:
    the group is derived from its name. So the kind isn't called `ApiGroup`, which also avoids
    another meaning of "group" next to API groups and user groups.
  - It's also not `CustomAPIKind`: it holds kinds rather than being one.

### Alternatives considered

- **`custom.ext.grafana.app` or `kinds.ext.grafana.app`.** These work with that POC unchanged, which
  requires owners to be `<label>.ext.grafana.app`. But runtime groups would share the plugin
  namespace.
- **A bare `ext.grafana.app` owner, with groups `<name>.<namespace>.ext.grafana.app`.** The POC
  rejects it:
  - `parseNamespacedGroups` only accepts `*.ext.grafana.app` owners.
  - `namespacedgroups.Owner` would read the namespace label as the owner.
  - Runtime groups would mix with plugin groups. Telling them apart would need a label-count rule,
    plus an exception for the existing two-label group `assistant.alertrules.ext.grafana.app`.

## API (`v0alpha1`)

One setting turns on both the definitions and the groups they declare:

```ini
[router]
custom_apis_enabled = true
```

### `CustomAPI` (namespaced)

- `metadata.name`: the API's name. A DNS label of at most 15 characters.
- `spec.title`: required, not blank. Becomes the manifest's `AppDisplayName`.
- `spec.description`: optional.

Roles and role bindings are deferred. Until then, the router's default reader and writer roles
cover every kind.

### `CustomKind` (namespaced)

- `metadata.name`: must be `<api>.<resource>`, so each resource is unique within its API.
- `spec.api`: the name of a `CustomAPI` in the same namespace.
- `spec.kind`: must match `^[A-Z][a-zA-Z0-9]*$`, at most 31 characters.
- `spec.resource`: the lowercase plural name in the API path, such as `widgets`. A DNS label of at most
  31 characters.
- `spec.folderScoped`: optional, defaults to false. Admission refuses `true` for now: the router
  authorizes runtime groups by basic role, which can't apply folder permissions.
- `spec.versions`: `[{ name, schema }]`.
  - The list leaves room for more versions later. For now it must hold exactly one, named
    `v0alpha1`, because conversion is out of scope.
  - `schema` is the OpenAPI v3 schema of the kind's `spec`.
  - There are no selectable fields yet: the router serves manifest kinds through `kindstore`,
    whose field selectors cover only `metadata.name`. They can be added once it supports them.
- `spec.search`: optional `{ endpoint, trash, hybrid, global }`, the manifest kind's `search`. Only
  `endpoint` takes effect: `false` stops the router mounting the kind's `/search`. Admission refuses
  `true` for the others:
  - `trash`: storage serves trash search only for the kinds it allows, so it's never mounted.
  - `hybrid`: runtime kinds declare no embeddings.
  - `global`: storage builds the namespace-wide index from the router's published manifests,
    which leave out runtime groups, and checks its results by RBAC roles, which runtime groups
    don't have.
  There are no search fields yet, for the first of those reasons: storage wouldn't index them.
- `spec.extensions`: optional `{ provisioning: { enabled }, ui: { icon, route, createRoute, label,
  labelPlural } }`, the manifest kind's `extensions`. The UI routes must be pages of the
  CustomAPI's plugin, under `/a/<plugin>/`, because that's the only place user interfaces follow a
  kind's routes to; `route` must contain `{name}`. An API without a plugin can have the icon and
  labels but no routes.

There is no `spec.scope`: declared kinds are always namespaced.

### No custom routes

The POC's plugin owner needed a `_manifests` HTTP route, because the router can reach a plugin only
through `CallRoute`. The router hosts this app, so it imports its manifest builder and reads
the definitions from unified storage. Namespace lookups use a request-driven TTL cache; watching definitions is a
follow-up.

A CustomAPI owned by a plugin (`spec.plugin`) can have admission hooks on its kinds, and CustomRoutes,
which the router sends to that plugin. See
[`2026-12-04-plugin-delegation.md`](2026-12-04-plugin-delegation.md).

## Manifest builder (`apps/custom/pkg/manifests`)

`Build(apis []CustomAPI, kinds []CustomKind) ([]*app.ManifestData, []error)` is a pure
function with no I/O, so the router can feed it from an informer.

- APIs and kinds are joined by `(namespace, spec.api)`.
- Each API becomes one `ManifestData`:
  - `Group`: `<name>.<namespace>.x.grafana.app`
  - `AppName`: the API's name
  - `AppDisplayName`: `spec.title`, or the name when the title is empty
  - one served version, `v0alpha1`, which is also the `PreferredVersion`
- `KindManifest(def)` maps a `CustomKind` to an `app.ManifestVersionKind`:
  - `Scope` is `Namespaced`, `Resource` is `spec.resource`, and `Plural` is it capitalized.
  - The object schema is `{type: object, properties: {spec: <schema>}, required: [spec]}`, built with
    `app.VersionSchemaFromMap`.
  - The schema is deep-copied, because informer objects are shared.
  - `Search` and `Extensions` are copied from `spec.search` and `spec.extensions`, and stay nil when
    those are unset, so every manifest default applies.
- APIs with no kinds are left out.
- Some kinds are left out and returned as errors for the caller to log:
  - one whose API is missing
  - one whose kind another `CustomKind` of its API already declares. Kinds are taken in
    (namespace, name) order, so which one wins doesn't depend on input order.
  - one that fails schema conversion in `KindManifest`
  - one whose names collide with the API server's reserved types, the `app` resource, another
    resource, or another kind's generated list type
- Name validation is `manifests.ValidateKinds`, so a colliding definition never reaches the API
  server pluginroute builds for its group. grafana/grafana-app-sdk#1749 moves the generic part into
  `ManifestData.Validate`; checking plugin manifests the same way is a separate follow-up. Each
  candidate is checked against an incremental registry of accepted names and resources before being
  included. `Build` and `ValidateKinds` share these checks; rejected candidates reserve nothing.
  This avoids copying and revalidating the whole version for every kind. Conflicting definitions
  are skipped instead of preventing the whole group from loading.
- Manifests are sorted by group, and each manifest's kinds by kind name, so the router's per-manifest keys
  stay stable.

## Admission (`apps/custom/pkg/app/validate.go`)

### `CustomAPI`

- **Create and update:**
  - The name is a DNS label of at most 15 characters.
  - The full group is a valid DNS-1123 subdomain.
  - `spec.title` isn't blank.
- **Delete:** refused while any `CustomKind` in the namespace names the API, so stored kinds
  never lose their API. Delete validation reads the object from `OldObject`, because a delete's
  admission request has no `Object`.

### `CustomKind`

- **Create and update:**
  - The formats and length limits above.
  - The name is `<api>.<resource>`.
  - The named `CustomAPI` exists.
  - No other `CustomKind` in the API declares the same kind.
  - Names pass `manifests.ValidateKinds`. This rejects
    reserved kinds such as `Status`, `WatchEvent`, and `HealthCheckResult`, the resource `app`, and
    collisions such as `Widget` plus `WidgetList`. The check includes the other definitions in the
    API and replaces the old definition when validating an update.
  - Exactly one version, `v0alpha1`.
  - Vendor `x-*` keywords are opaque metadata, preserved in the stored CustomKind, discovery
    manifest and served OpenAPI, including on nested schema nodes. Their values may be any JSON
    value and do not affect Grafana's validation, defaulting, pruning or authorization. No
    declaration on the CustomAPI is needed; the definition's existing write permissions apply.
    The `x-kubernetes-*` and `x-grafana-*` namespaces remain reserved for individually supported
    platform extensions, including the existing `x-kubernetes-preserve-unknown-fields` behavior.
  - The schema uses only keywords serving keeps (`manifests.ValidateSchema`), checked first so the
    error names the keyword. The app-sdk's conversion drops the others, such as `const` and
    `exclusiveMinimum`, so they'd be accepted and then not enforced. `$ref` and `$defs` are refused
    too: the definition's schema is nested under `spec`, where a document-relative ref would point
    at the wrong place, and a CRD's structural schema can't use refs either. This runs only on
    writes.
  - The schema compiles: `AsCRDOpenAPI3` succeeds. `KindManifest`, which `Build` calls on every
    read, checks only this.
  - The kind passes `ManifestData.Validate()` in a manifest of its own, which is how the router will
    see it.
  - `spec.search` sets none of `trash`, `hybrid` and `global` to `true`.
  - `spec.extensions.ui`: `icon` is a lowercase, dash-separated name, and each label is 1 to 63
    characters. `route` and `createRoute` need the API to have a plugin, and each is a clean path of
    at most 255 characters under `/a/<plugin>/`, with no escapes, query, fragment, or parameter
    other than `route`'s required `{name}`.
- **Update:** `spec.api`, `spec.kind` and `spec.resource` can't change, because the router serves
  stored objects by API group and resource. Schema changes are allowed. Compatibility checks come later.

### Length limits and RBAC actions

The limits keep each declared kind's RBAC actions, `<group>/<resource>:<verb>`, within the
190-character `action` column. The longest is 132 characters: a 15-character name and a 63-character
namespace give a 93-character group, plus a 31-character resource and `:delete`. So no separate
action-length check is needed.

## Serving

The router serves `custom.grafana.app` itself, from `pkg/router/custom_apis.go`, whenever
`[router] custom_apis_enabled` is set. The definitions are useless without the router, which serves
the groups they declare, so one switch turns both on, and both read the same storage.

- **Backend:** a trusted plugin backend, built from the app's compiled-in manifest, sits in the
  router's snapshot and every discovery document like any other group. The embedded API server
  doesn't register the app.
- **Admission:** the app (`apps/custom/pkg/app.New`) runs in the router's process and is called
  directly, through `appadapter`, with no plugin process or tokens. Its admission lookups go through
  a `Store` the router implements over unified storage, as its service identity in the request's
  namespace. API existence checks read the named `CustomAPI` directly; uniqueness and delete checks
  list the namespace's `CustomKind`s. A missing API is distinguished from a storage failure, so an
  unavailable store does not look like a missing parent.
- **Access** is RBAC (`definitionsAuthorizedHandler`), with the actions
  `custom.grafana.app/customapis:<verb>` and `custom.grafana.app/customkinds:<verb>`:
  - The manifest declares two roles, which the router registers as fixed roles at startup:
    `custom:reader` (the viewer permission set), bound to Viewer, and `custom:writer` (the editor
    set), bound to Admin. Defining a schema adds an API to the whole namespace, so only admins
    write by default; the writer role, or any role with the actions, can be granted to anyone else.
  - Users and service accounts are checked through the authz service. authlib first requires the
    group in the caller's delegated permissions, so `custom.grafana.app:*` is in Grafana's service
    identity permissions (`pkg/apimachinery/identity`), as for the other core groups. Access
    policies need the action in their token. Grafana's own service identity is allowed.
  - Unified storage doesn't check the group yet; the router's check is the RBAC check.
  - Roles for a runtime group's own kinds, declared on its `CustomAPI`, come later. Until then,
    runtime groups are authorized by basic role (`authorizeCustomAPI`).
- **Module:** `apps/custom` stays a Go module, with the kinds, generated code, admission and
  `manifests.Build`. CODEOWNERS: `@grafana/grafana-app-platform-squad`.

## Tests

- **`apps/custom/pkg/manifests`:**
  - joining across namespaces and APIs
  - a missing API, and an API with no kinds
  - duplicate kinds, with the same winner in either input order
  - sorting, folder scoping, and the copied schema
  - the version rules
- **`apps/custom/pkg/app`:** table-driven admission tests, one case per rule, using fake stores.
- **`pkg/tests/apis/custom` (`TestIntegrationCustomApp`):** runs against a real API server with unified
  storage, with the app turned on.
  - An Editor can't write. A Viewer can list.
  - The admission rejections work: a missing API, a duplicate kind, a wrong name, and deleting an
    API that is in use.
  - The listed objects build the expected manifest, and it validates.
  - Deleting in order works.

## Router

Serving the runtime groups is described in `2026-12-03-router-plan.md`. Middleware serving and
namespaced discovery are included here; storage enforcement and standalone serving remain follow-ups.

Still open for the app:

- roles in Cloud (GlobalRoles are cluster-wide)
- telling users when a `CustomKind` can't be served (status conditions?)
- multiple versions and conversion
- roles and role bindings on `CustomAPI`

## Known limitations

- Admission's lookups use the router's namespace-scoped service identity and aren't transactional.
  Two concurrent creates could both pass the duplicate-kind check. `Build` resolves such a conflict
  deterministically. The separate API and kind lists used to build a namespace snapshot also need
  not represent the same point in time.

## Definition deletion and recreation

For this experimental version, deleting a `CustomKind` **unpublishes the API and retains its data**.
It does not delete runtime objects or attach a garbage-collection finalizer. After the router's next
successful namespace refresh, a removed group disappears from discovery, new requests get 404, and
its existing watches end. Removing a kind from a group that still has other kinds replaces that
group's handler in the same way.

Stored objects are keyed by namespace, runtime group, resource, and object name, not the definition's
UID. Recreating a definition with the same API and resource exposes the retained objects again. This
also applies if the API definition itself was deleted and recreated. A different kind name or
schema does not migrate those objects; compatible definitions are the caller's responsibility in
this experimental version. The integration test covers retention and recreation with an unchanged
definition.

To remove data now, delete its runtime objects while the kind is still served, then delete the
kind definition. A `CustomAPI` still cannot be deleted while definitions refer to it. No automatic
cleanup is added by this change.

## Follow-ups before broader availability

- **Data lifecycle policy.** Decide whether deletion should refuse nonempty kinds, require an explicit
  retain/delete policy, or use a finalizer that cleans up data before unpublishing. Include interrupted
  cleanup, retries, backups, and whether recreation may adopt data from an earlier definition UID.
  Do not silently introduce destructive cleanup for definitions that currently retain data.
- **Schema compatibility and migration.** Validate changes against existing objects, define how
  retained objects are handled on recreation, and add version conversion before supporting more
  than one version. Shared name checks do not establish schema compatibility.
- **Admission consistency.** Definition lookups are not transactional. Besides duplicate-kind races,
  a kind create can race with deletion of its API. Decide on transactional ownership or a controller
  with explicit status conditions; deterministic manifest construction is only a serving fallback.
- **Readiness status.** Report invalid definitions and handler build failures through status conditions
  so users can distinguish a stored definition from a usable API. Admission does not start a server
  and cannot prove storage or runtime initialization will succeed.
- **Portability.** Namespace-qualified group names change API URLs and client mappings when definitions
  move between organizations or stacks. Specify export/import rewriting and data migration before
  promising portable manifests.

These are requirements for broader availability, not additional guarantees of the experimental
implementation. Acceptance coverage must include:

- Concurrent conflicting kind creates and a kind create racing its parent API's deletion, across
  multiple router instances. A losing or orphaned definition must be rejected or receive an explicit
  non-ready status; it must not disappear silently from discovery.
- Schema updates and recreation against retained data, including incompatible schemas and interrupted
  cleanup. Document which writes remain valid during migration and prove that a retry cannot delete
  another definition's data.
- Readiness tied to the observed definition generation or manifest fingerprint. A successful store
  write alone must not imply the new schema is being served on every router.

Generic reserved-name validation should move to the SDK when grafana/grafana-app-sdk#1749 is
available. Adopt it for custom and plugin manifests while retaining regression coverage for reserved
types, generated list-kind collisions, and the router-specific `app` resource. Do not remove the
local checks until the SDK version in Grafana enforces the same contract.
