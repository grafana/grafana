# App plugin settings API

`Builder` serves the `v0alpha1` settings resource and its health,
resource, and proxy subresources. The health and resource handlers call the plugin
through `pluginBackend`, which takes the settings object. `v2Backend` translates the
object to a v2 plugin context. `v3Backend` sends the object itself, with its decrypted
secure values, as the parent resource of `CheckHealth` and `CallRoute`.

The router selects v3 for plugins with a backend that were published with a
`plugin.api.json`, and v2 for all others. A v3 plugin that has no v3 client, or that
answers a call as `Unimplemented`, is called over v2 instead. That is logged once for
each endpoint and counted in `grafana_app_apiserver_subresource_v2_fallbacks_total`.
Any other v3 error is returned, because the plugin may have handled the request.

When v3 is selected, writes are also validated against the `spec` schema the plugin
declares, and refused with `422 Invalid` when they do not match. The `fieldValidation`
query parameter relaxes this: `Warn` saves the settings and returns the violations as
`Warning` headers, and `Ignore` saves them silently. The values are case-sensitive.
An empty `spec` is always accepted, because creating settings is how an app is enabled
before it is configured. So is an update that does not change the `spec`, so secure
values can be replaced while older settings do not match a newer schema.

The builder supports legacy
settings storage, unified storage, and the configured dual-write migration policy.
It does not install manifest kinds, custom v3 routes, or plugin admission hooks.

Only `app` is an API server resource. `SubresourceHandler` serves `health`,
`resources` and `proxy` as plain HTTP handlers mounted inside the API server's
handler chain, so they are authenticated and authorized like `app`, and dispatch
on the request info the chain adds. They are not listed in discovery;
`PostProcessOpenAPI` passes the compiled routes and settings kind to
`grafana-plugin-sdk-go/v3/openapi.Build`. Grafana loads the settings group from
the decoded `plugin.json` with `plugin.DeriveSettingsFromPluginJSON`. Explicit
app manifest paths and legacy resource schemas take precedence over defaults.
Grafana includes proxy paths only when enabled and removes writes to the
instance in read-only mode.

The object's `spec` is the plugin's settings (its `jsonData`), with no enabled flag:
settings that exist are enabled. Creating them installs the plugin and deleting
them removes it, which both need the `plugins:install` permission, while updating
them needs `plugins:write` on the plugin. Updating settings that do not exist creates them. The settings of an `autoEnabled` plugin always
exist, even when none are saved, and deleting them is an error. Legacy storage
keeps its enabled flag, which `create` sets and `delete` clears with the
`jsonData` and secure values kept.

The shared legacy settings POST adapter checks the caller's scoped `plugins:write`
permission before accessing settings with a service-authenticated upstream. This
also works across HTTP from a standalone gateway. The settings API does not need
an in-process legacy context marker, and direct API permissions remain unchanged.

While the API is alpha, unified storage objects saved with the earlier wrapped spec
(`enabled` next to `jsonData`) are not migrated or converted on read. They are served as
settings that contain those keys, so one saved with `enabled: false` is listed as an
enabled object. The optional legacy migration copies enabled `plugin_setting` rows
and saved settings for auto-enabled plugins into unified storage, recreating their
secure values. It fails if stored secrets cannot be decrypted. Before migration,
writes can be mirrored by the dual writer.

Unified storage saves all app settings in the `plugins.grafana.app` group and
`app` resource, with the plugin ID as the object name. The settings API continues
to serve each plugin's group with the name `instance`; storage translates the
group and name for reads, writes, and inline secure value ownership.

[`pluginroute.NewAppSettingsHandler`](../README.md) serves this builder as its own
API server. The router's local plugin loader builds one for every local app plugin
when `appplugins.registerAPIServer` is enabled, with or without a manifest, and serves
it under the plugin ID. In single-tenant Grafana, `appplugins.registerAPIServer`
also turns on the router middleware, since only the router serves settings. The embedded API server
no longer registers it.

To set the dual writer mode for all app plugins, use the shared storage resource in `custom.ini`:

```ini
[unified_storage.app.plugins.grafana.app]
dualWriterMode = 2
```

The shared section overrides both plugin-specific sections and the legacy
`[unified_storage.app.*-app]` wildcard, even when the shared mode is `0`.
It also covers plugins loaded after startup with IDs such as `grafana-example`.

Without the shared section, a plugin-specific section takes precedence over
the wildcard. For plugins loaded after startup, the wildcard matches only IDs
ending in `-app`. The wildcard supports only `dualWriterMode`. Grafana ignores
`enableMigration` in that section. Changing the writer mode does not migrate
existing data.

The router resolves the shared settings storage configuration (`[unified_storage.app.plugins.grafana.app]`) at startup, before the
shared dual-write service starts serving requests.

The namespaced MT store preserves its lifecycle restrictions: it can create missing
settings enabled and update existing enabled settings, but cannot enable disabled
settings or delete settings. Auto-enabled plugins keep their stored legacy flag on
updates. The cloud loader supplies a write checker for MT authorization.
