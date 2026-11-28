# Unified settings

Behind the frontend flag `grafana.unifiedSettings` (needs `grafana.navigationAdminSubNav`). Plugin settings that
used to live on a dozen differently shaped pages are listed in one place, the Administration section nav, grouped
by topic, and settings that are simple enough are declared as a schema and rendered by one form.

```
plugin repo                       Grafana backend                         browser
schema/v0alpha1.json  ─────────►  GET /api/plugins/settings-schemas ───►  hub registry ─► section nav, overview, search
                                  POST /api/plugins/:id/settings           schema renderer ─► one form, one save pattern
                                  (validated against the schema)
core manifest (manifest.ts)  ───────────────────────────────────────────►  hub registry (link / configPage destinations)
```

Nothing here loads plugin code to build the nav. Schema-declared plugins are listed from the server, others from
`hub/manifest.ts`. A plugin's code loads only when its page is opened.

## How a plugin adopts

1. Ship `schema/v0alpha1.json` next to `plugin.json` (type `app`). Core already publishes it; no `module.js` change.
2. That is all. The plugin appears in the nav under `x-grafana-settings.group` and renders as a form.

Escape hatches, in order of preference: a field widget exposed by the plugin (`x-grafana-escape`), a link to a
page the plugin owns (manifest `link`), embedding the existing `addConfigPage` body (manifest `configPage`).

## File shape

```jsonc
{
  "targetApiVersion": "v0alpha1",
  "settings": {
    "spec": {
      // JSON Schema of jsonData
      "type": "object",
      "title": "LLM",
      "description": "...",
      "required": ["url"],
      "x-grafana-settings": { "group": "ai", "weight": 10, "icon": "ai-sparkle", "keywords": ["openai"] },
      "x-grafana-sections": [{ "id": "conn", "title": "Connection", "description": "...", "collapsed": false }],
      "x-grafana-save": { "postSaveCheck": "test" },
      "properties": { "url": { "type": "string", "format": "uri", "title": "URL", "x-grafana-section": "conn" } },
    },
    "secureValues": [{ "key": "apiKey", "description": "...", "required": false }],
  },
}
```

## Vocabulary v0 (closed: unknown `x-grafana-*` keys are ignored and linted)

Plain JSON Schema: `type` (`string|number|integer|boolean|array|object`), `title`, `description`, `default`, `enum`,
`oneOf: [{const, title, description?}]` (labelled choices; never parallel label arrays), `minimum`, `maximum`,
`minLength`, `maxLength`, `pattern`, `format` (`uri|email|duration`), `required`, `readOnly`, `writeOnly` (secret),
`items`, `additionalProperties: {type: string}` (key/value map), `examples[0]` (placeholder).
One `type` per node; no `$ref`.

| Annotation                  | On    | Value                                                                                            | Meaning                                                                                                               |
| --------------------------- | ----- | ------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------- |
| `x-grafana-settings`        | root  | `SettingsPlacement` (types.ts)                                                                   | Where the plugin shows up in the hub                                                                                  |
| `x-grafana-sections`        | root  | `[{id, title, description?, collapsed?}]`                                                        | Sections, in this order                                                                                               |
| `x-grafana-save`            | root  | `{postSaveCheck?: actionId}`                                                                     | Run the named action after save and report the result                                                                 |
| `x-grafana-section`         | field | section id                                                                                       | Which section the field belongs to                                                                                    |
| `x-grafana-order`           | field | number                                                                                           | Order within the section                                                                                              |
| `x-grafana-widget`          | field | `text textarea code secret radio select switch slider duration kv-list datasource-picker status` | Control override. Default by type                                                                                     |
| `x-grafana-when`            | field | `{visible?: <schema fragment over sibling values>}`                                              | Conditional visibility, evaluated client side. Same fragment language as JSON Schema `properties/const/enum/required` |
| `x-grafana-managed`         | field | `cloud` or `cloud-optional`                                                                      | Pushed by Grafana Cloud: `cloud` is locked, `cloud-optional` shows a badge                                            |
| `x-grafana-requires`        | field | RBAC action (`plugins:write`)                                                                    | Read only without it                                                                                                  |
| `x-grafana-reload`          | field | `true`                                                                                           | Saving needs a page reload to take effect                                                                             |
| `x-grafana-keywords`        | field | `string[]`                                                                                       | Extra search terms                                                                                                    |
| `x-grafana-datasource-type` | field | plugin type id                                                                                   | Filter for `datasource-picker`                                                                                        |
| `x-grafana-action`          | field | `{id, label, kind: 'test', request: {method, path}, resultTo?: 'status'}`                        | A button next to the field that calls a plugin resource (`/api/plugins/:id/resources<path>`)                          |
| `x-grafana-escape`          | field | `{component: '<pluginId>/<exposedComponentId>'}`                                                 | Rendered by plugin code (exposed component), inside an error boundary                                                 |
| `x-grafana-scope`           | field | `{layers: ['stack'] }`                                                                           | Reserved for per-team and per-user layers. Accepted and ignored                                                       |

Secrets: a key in `secureValues[]` **and** `writeOnly: true` on the property of the same name. The renderer
never infers secrecy from a name, never shows a value, and shows "Configured" plus Reset. Secrets are write-only on
the wire: `secureJsonFields[key]` says whether one is set.

Storage: a property `a` is `jsonData.a`; nested objects nest. Writable through `POST /api/plugins/:id/settings`.

Fallbacks, never failures: an invalid or unknown schema node, widget or annotation is skipped and logged; a plugin
whose whole schema is unusable is rendered through its existing config page.
