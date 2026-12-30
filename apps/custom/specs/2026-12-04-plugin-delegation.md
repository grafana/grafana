# Custom APIs delegated to a plugin

Status: built in middleware mode. The standalone router and Grafana Cloud are follow-ups.

## Context

`[router] custom_apis_enabled` makes the router serve two things:

- `custom.grafana.app`, which holds the definitions;
- the runtime groups those definitions declare, named `<api>.<namespace>.x.grafana.app`.

A runtime group was storage-only. Every group was built with no plugin client, so its kinds had no admission hooks and the group had no routes beyond CRUD.

A plugin can now own a CustomAPI. The router then sends the API's admission hooks and routes to that plugin. Its kinds stay in unified storage, and the router serves them as before.

## Model

| Object         | Fields                                                                    | Meaning                                                                                                                                                 |
| -------------- | ------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CustomAPI`    | `spec.plugin`                                                             | The ID of the plugin that owns the API. Fixed once created.                                                                                             |
| `CustomKind`   | `spec.admission.create`, `spec.admission.update`, `spec.admission.delete` | The hook the plugin runs on each operation on the kind's objects: `validate` or `mutate`. An unset operation isn't sent to the plugin.                  |
| `CustomRoutes` | `spec.api`, `spec.version`, `spec.paths`, `spec.components`               | All the routes of one API version, in the shape of an app manifest version's `openapi` section (`app.ManifestVersionOpenAPI`). Named `<api>.<version>`. |

Every hook is the same call, one `AdmissionReview`, whose answer both accepts or refuses the write and
can carry a changed object:

- `validate` sends it once the object is final, after schema validation, and ignores any object the plugin
  returns.
- `mutate` sends it earlier, before schema validation, applies the object the plugin returns and enforces its
  decision. That one call is also the validation, so a mutated write isn't reviewed twice.
- A delete review carries only the stored object, so `delete` can only be `validate`.

A version has one CustomRoutes, so the router and admission read an API's routes by name rather than
by listing. `spec.api` and `spec.version` are fixed once created; the paths and components can be
updated. Only `v0alpha1`, the runtime version CustomKind serves, is accepted.

`spec.paths` maps each path, relative to the version root, to an OpenAPI 3.0 Path Item with all of
its methods. Every path must start with `/namespaces/{namespace}/`; `<resource>/{name}/<subresource>`
under it is a subresource of one of the API's kinds. `spec.components` holds the reusable schemas,
responses and examples the paths reference.

For example, this publishes two methods and reusable response data:

```yaml
apiVersion: custom.grafana.app/v0alpha1
kind: CustomRoutes
metadata:
  name: inventory.v0alpha1
spec:
  api: inventory
  version: v0alpha1
  paths:
    /namespaces/{namespace}/widgets/{name}/count:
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
  components:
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
```

CustomRoutes replaces the earlier CustomRoute, and the CustomPath and CustomComponents kinds that
followed it. Request bodies, responses, parameters, and operation extensions use the SDK's OpenAPI
representation.

- TRACE, OPTIONS and proxy operations are refused, because the runtime API does not serve them.
- Long-running operation extensions are supported.
- Declared access checks (`x-grafana-declared-authz-*`) are refused: a runtime group has no RBAC
  roles yet, so a check would refuse every caller. Requests are authorized by basic role instead.
- Component references aren't resolved at admission; authors must keep them valid.

`manifests.BuildAPIs` builds each runtime group's manifest from the stored definitions, along with the API's plugin ID:

- Kind admission becomes the kind's `Admission` capabilities: every hooked operation is a `Validation`
  operation, and a `mutate` one is a `Mutation` operation too, as kindstore expects.
- The CustomRoutes named for the version becomes the version's `openapi` section, preserving each Path Item.
- Paths are checked by the same app-sdk `routes` rules the router serves them by. Admission refuses the
  whole object if any path can't be served; `BuildAPIs` leaves out only that path, so the API's other
  routes still serve.

## Ownership

The definitions app's admission enforces the following rules.

**Who owns an API.** Only the owning plugin may write a CustomAPI with a `spec.plugin`, or its CustomKinds and CustomRoutes. That covers create, update and delete. Anyone else gets a 403, whatever their role.

**Who counts as the plugin.** A caller is the plugin when it calls as its own access policy, with a token whose service identity is `plugin:<id>`. That is the identity the plugin token exchange gives a plugin (`v3.LocalServiceIdentity`). A plugin acting on behalf of a user is that user, so it is not the owner. Grafana's own service identity may write any definition, for cleanup.

**`spec.plugin` can't change.** It can't be added, removed or changed after creation. So an API can't lose the plugin its hooks and routes depend on.

**An API without a plugin has nowhere to send hooks or routes.** For such an API, a CustomRoutes is refused for every caller, and so is a CustomKind with admission. If one is stored anyway, `BuildAPIs` skips it, so the router never serves a kind without its hooks.

**Delete order.** A CustomAPI can't be deleted while kinds or a CustomRoutes name it. A CustomKind can't be deleted while a route is one of its subresources.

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
