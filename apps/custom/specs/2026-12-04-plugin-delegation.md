# Custom APIs delegated to a plugin

Status: built in middleware mode. The standalone router and Grafana Cloud are follow-ups.

## Context

`[router] custom_apis_enabled` makes the router serve two things:

- `custom.grafana.app`, which holds the definitions;
- the runtime groups those definitions declare, named `<api>.<namespace>.x.grafana.app`.

A runtime group was storage-only. Every group was built with no plugin client, so its kinds had no admission hooks and the group had no routes beyond CRUD.

A plugin can now own a CustomAPI. The router then sends the API's admission hooks and routes to that plugin. Its kinds stay in unified storage, and the router serves them as before.

## Model

| Object             | Fields                                                                        | Meaning                                                                                                                 |
| ------------------ | ----------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| `CustomAPI`        | `spec.plugin`                                                                 | The ID of the plugin that owns the API. Fixed once created.                                                             |
| `CustomKind`       | `spec.admission.validation`, `spec.admission.mutation`                        | The operations (`CREATE`, `UPDATE`, `DELETE`) the plugin validates or mutates for the kind's objects.                   |
| `CustomPath`       | `spec.api`, `spec.version`, `spec.path`, `spec.openapi`                       | One version-relative path with an OpenAPI Path Item containing all of its methods. Named `<api>.<version>.<path-name>`. |
| `CustomComponents` | `spec.api`, `spec.version`, `spec.schemas`, `spec.responses`, `spec.examples` | One bundle of reusable OpenAPI components per API version. Named `<api>.<version>`.                                     |

`path-name` is a DNS label of at most 31 characters, such as `widget-count`. It is a stable
identifier, not an encoding of the URL. `spec.path` holds the actual URL template, relative
to the version root, and must start with `/namespaces/{namespace}/`. Only one CustomPath
may declare a given URL in an API version; declare multiple HTTP methods together under
`spec.openapi`. The API, version and URL are immutable, while the Path Item can be updated.
Both CustomPath and CustomComponents currently accept only `v0alpha1`, the runtime version
served by CustomKind.

For example, these definitions publish two methods and reusable response data:

```yaml
apiVersion: custom.grafana.app/v0alpha1
kind: CustomComponents
metadata:
  name: inventory.v0alpha1
spec:
  api: inventory
  version: v0alpha1
  schemas:
    Count:
      type: object
      properties:
        count:
          type: integer
  responses:
    CountResponse:
      description: The widget count
      content:
        application/json:
          schema:
            $ref: '#/components/schemas/Count'
          examples:
            sample:
              $ref: '#/components/examples/CountExample'
  examples:
    CountExample:
      value:
        count: 3
---
apiVersion: custom.grafana.app/v0alpha1
kind: CustomPath
metadata:
  name: inventory.v0alpha1.widget-count
spec:
  api: inventory
  version: v0alpha1
  path: /namespaces/{namespace}/widgets/{name}/count
  openapi:
    get:
      operationId: getWidgetCount
      responses:
        '200':
          $ref: '#/components/responses/CountResponse'
    post:
      operationId: setWidgetCount
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/Count'
      responses:
        '200':
          $ref: '#/components/responses/CountResponse'
```

CustomPath replaces the earlier CustomRoute model. Request bodies, responses, parameters,
and operation extensions use the SDK's OpenAPI representation. TRACE, OPTIONS and proxy
operations are refused because the runtime API does not serve them. Long-running operation
extensions are supported. Declared access checks (`x-grafana-declared-authz-*`) are refused:
a runtime group has no RBAC roles yet, so a check would refuse every caller. Requests are
authorized by basic role instead. Components may also be attached to an API
without a plugin. Component references are preserved without resolving them during admission,
so paths and components can be written in either order; authors must keep references valid.

`manifests.BuildAPIs` builds each runtime group's manifest from the stored definitions, along with the API's plugin ID:

- Kind admission becomes the kind's `Admission` capabilities.
- Each CustomPath becomes a path in the version's `openapi.paths`, preserving its Path Item.
- Each CustomComponents supplies that version's `openapi.components` schemas, responses and examples.
- Routes are checked by the same app-sdk `routes` rules the router serves them by.

## Ownership

The definitions app's admission enforces the following rules.

**Who owns an API.** Only the owning plugin may write a CustomAPI with a `spec.plugin`, or its CustomKinds, CustomPaths and CustomComponents. That covers create, update and delete. Anyone else gets a 403, whatever their role.

**Who counts as the plugin.** A caller is the plugin when it calls as its own access policy, with a token whose service identity is `plugin:<id>`. That is the identity the plugin token exchange gives a plugin (`v3.LocalServiceIdentity`). A plugin acting on behalf of a user is that user, so it is not the owner. Grafana's own service identity may write any definition, for cleanup.

**`spec.plugin` can't change.** It can't be added, removed or changed after creation. So an API can't lose the plugin its hooks and routes depend on.

**An API without a plugin has nowhere to send hooks or routes.** For such an API, a CustomPath is refused for every caller, and so is a CustomKind with admission. If one is stored anyway, `BuildAPIs` skips it, so the router never serves a kind without its hooks.

**Delete order.** A CustomAPI can't be deleted while kinds, paths or component bundles name it. A CustomKind can't be deleted while one of its subresource routes exists.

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
- **Route access checks.** Accept declared access checks once runtime groups declare roles.
- **Conversion.** Delegated kinds still serve a single version, so nothing is converted.
