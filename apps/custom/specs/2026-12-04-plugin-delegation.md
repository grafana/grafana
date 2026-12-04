# Custom APIs delegated to a plugin

Status: built in middleware mode. The standalone router and Grafana Cloud are follow-ups.

## Context

`[router] custom_apis_enabled` makes the router serve two things:

- `custom.grafana.app`, which holds the definitions;
- the runtime groups those definitions declare, named `<api>.<namespace>.x.grafana.app`.

A runtime group was storage-only. Every group was built with no plugin client, so its kinds had no admission hooks and the group had no routes beyond CRUD.

A plugin can now own a CustomAPI. The router then sends the API's admission hooks and routes to that plugin. Its kinds stay in unified storage, and the router serves them as before.

## Model

| Object                   | New fields                                              | Meaning                                                                                                                                                             |
| ------------------------ | ------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CustomAPI`              | `spec.plugin`                                           | The ID of the plugin that owns the API. Fixed once created.                                                                                                         |
| `CustomKind`             | `spec.admission.validation`, `spec.admission.mutation`  | The operations (`CREATE`, `UPDATE`, `DELETE`) the plugin validates or mutates for the kind's objects.                                                               |
| `CustomRoute` (new kind) | `spec.api`, `spec.path`, `spec.methods`, `spec.summary` | A route in the API's group, relative to `namespaces/{namespace}/`. A path of the form `<resource>/{name}/<subresource>` is a subresource of one of the API's kinds. |

`manifests.BuildAPIs` builds each runtime group's manifest from the stored definitions, along with the API's plugin ID:

- Kind admission becomes the kind's `Admission` capabilities.
- Each CustomRoute becomes a path in the version's `openapi` section, with one operation per method.
- Routes are checked by the same app-sdk `routes` rules the router serves them by.

## Ownership

The definitions app's admission enforces the following rules.

**Who owns an API.** Only the owning plugin may write a CustomAPI with a `spec.plugin`, or its CustomKinds and CustomRoutes. That covers create, update and delete. Anyone else gets a 403, whatever their role.

**Who counts as the plugin.** A caller is the plugin when it calls as its own access policy, with a token whose service identity is `plugin:<id>`. That is the identity the plugin token exchange gives a plugin (`v3.LocalServiceIdentity`). A plugin acting on behalf of a user is that user, so it is not the owner. Grafana's own service identity may write any definition, for cleanup.

**`spec.plugin` can't change.** It can't be added, removed or changed after creation. So an API can't lose the plugin its hooks and routes depend on.

**An API without a plugin has nowhere to send hooks or routes.** For such an API, a CustomRoute is refused for every caller, and so is a CustomKind with admission. If one is stored anyway, `BuildAPIs` skips it, so the router never serves a kind without its hooks.

**Delete order.** A CustomAPI can't be deleted while kinds or routes name it. A CustomKind can't be deleted while one of its subresource routes exists.

The router's `definitionsCaller` identifies the caller, and `pluginServiceIdentity` reads the plugin ID. Both stay in the router, which is in the same module as `pkg/apimachinery`, rather than in `apps/custom`.

## Serving

`storedCustomAPIs.backend` builds a delegated API's group under the plugin's ID:

- Its admission reviews and routes go to the plugin's v3 client, with tokens whose audience is the plugin ID.
- Requests are still recorded under the `custom` `plugin_id` metric label.
- Objects are still stored through `customAPIStore`.
- Requests are still authorized by basic role through `authorizeCustomAPI`. A route is a resource request: viewers call `GET`, and editors call the write methods.
- The owning plugin manages everything attached to it. As its own access policy, it may call every verb on the API's objects and routes. No token permission is needed, since a token can't name a group made at runtime. `authorizeCustomAPI` lets the owner through, and the backend sets `pluginroute.Options.OwnedBy` so the kind authorizer does too. Any other access policy is refused on runtime groups.

`PluginDependencies.CustomAPIDelegates` resolves a plugin ID to its clients:

- **Grafana:** `ProvideRoutesLoader` sets it to the plugin store's lazy v3 client, the same client local app plugins use.
- **Standalone router:** it has none yet. A delegated group's objects are still read from storage, but its hooks and routes answer 503. So no write skips a hook.

## Test

`TestIntegrationCustomAPIPluginDelegation` in `pkg/tests/apis/custom` runs the whole flow in middleware mode.

- A fake plugin is registered in the running server and served over in-process gRPC (`v3.NewInProcessClient`). It calls Grafana with access tokens signed by a test JWKS.
- The test checks the following:
  - The ownership rules above.
  - The plugin's mutation is stored on create, and its refusal reaches the caller.
  - The route is answered by the plugin and published in the group's OpenAPI.
  - The plugin creates, lists, updates and deletes the API's objects as itself, and another plugin can't.
  - The plugin can delete everything it defined.

`TestCustomAPIDelegatesHooksAndRoutesToItsPlugin` and `TestCustomAPIWithAnUnreachablePluginFailsItsHooks` in `pkg/router` cover the same serving paths without a server.

## Follow-ups

- **Standalone router and Cloud.** Resolve a plugin ID to a client from the plugin deployments, through `pluginConnections`, as `pluginManifestsTarget` does by host. Confirm that Cloud plugin tokens carry `plugin:<id>` as their service identity. The owner rule depends on it.
- **Caller identity in hooks.** The v3 admission review carries no user info. The plugin learns the caller only from the token the router exchanges for the call.
- **Conversion.** Delegated kinds still serve a single version, so nothing is converted.
- **Route declarations.** A CustomRoute can't yet declare request or response schemas, a long-running flag, or an access check of its own.
