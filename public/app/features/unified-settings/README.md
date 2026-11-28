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

A plugin whose settings are not a form (several pages of its own, a product backend) can still be listed with no
code and no core release: ship a schema with `"form": false` and `pages`, and the hub lists those pages as links.

```jsonc
"x-grafana-settings": {
  "group": "cost",
  "form": false,
  "pages": [
    { "id": "drop-rules", "title": "Drop rules", "description": "...", "url": "/a/grafana-adaptivelogs-app/drop-rules", "weight": 20 }
  ]
}
```

A page URL must stay inside the plugin's own routes (`/a/<pluginId>...` or `/plugins/<pluginId>...`); anything else is
ignored. The nav lists a plugin once, by its first destination; the other pages are in the overview and in search.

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
| `x-grafana-managed`         | field | `cloud` or `cloud-optional`                                                                      | Pushed by Grafana Cloud. On Cloud, `cloud` is locked and `cloud-optional` shows a badge; elsewhere an ordinary field  |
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

## Security model

A schema is plugin-supplied text, and it is read by every admin. Treat everything in it as untrusted.

- **Server** (`pkg/services/pluginsintegration/settingsschema`): reads only `schema/v0alpha1.json`, a regular file
  inside the plugin directory (symlinks out are refused), at most 1 MiB, nesting depth 32, 1000 properties, 50 pages.
  A schema that fails any rule is skipped with one log line and never affects another plugin. The summary list
  (fetched at every admin boot) is built from a whitelist with length caps, not copied from the file.
- **Writes** are validated against the schema by `POST /api/plugins/:id/settings` when it carries settings
  (`[plugins] settings_schema_validation = off|warn|enforce`, default `warn`). Messages name paths, never values. A
  secret sent in `jsonData`, or an undeclared secret key, is an error. `x-grafana-requires`, `readOnly` and
  `x-grafana-managed` are UI hints and are not enforced by the server.
- **Client** (`safe.ts`, `schema/`): page URLs must stay inside `/a/<pluginId>` or `/plugins/<pluginId>`, with no dot
  segments, percent-encoding, backslashes or control characters; icon names come from an allow-list; actions can only
  call `/api/plugins/<pluginId>/resources/...` (checked again after URL resolution); `pattern` runs in the browser only
  when it cannot backtrack (the server decides otherwise); property names such as `__proto__` are ordinary keys.
- **Secrets** are write-only: never in form state, the DOM, URLs, logs or export files.

## Linting your schema

`scripts/unified-settings/lint-schema.mjs` checks `schema/v0alpha1.json` files against the vocabulary above. It bundles
the renderer's own `parseSettingsSchema` (`schema/model.ts`, no React, no `@grafana/ui`) so what the linter accepts is
what renders, then adds checks the parser does not do. Run it from a Grafana checkout:

```sh
node scripts/unified-settings/lint-schema.mjs path/to/plugin          # a file, or a directory (finds schema/v0alpha1.json)
node scripts/unified-settings/lint-schema.mjs --strict plugin/src     # warnings fail too
node scripts/unified-settings/lint-schema.mjs --json plugin/src       # machine readable
```

Output is one `file:json-pointer severity code message` line per finding (colour only on a TTY). Exit code: `1` if
there is any error (or any warning with `--strict`), `0` otherwise, `2` for bad usage. The plugin id comes from the
`plugin.json` next to or above `schema/`. Run its tests with `node --test scripts/unified-settings/lint-schema.test.mjs`.

| Code                          | Severity | Fix                                                                                                                             |
| ----------------------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `json-parse`                  | error    | Fix the JSON syntax                                                                                                             |
| `api-version`                 | error    | `"targetApiVersion": "v0alpha1"`                                                                                                |
| `missing-spec`                | error    | Provide an object at `settings.spec`                                                                                            |
| `parser`                      | error    | The renderer would skip or ignore this node; follow the message                                                                 |
| `ref`                         | error    | Inline the definition, `$ref` is unsupported                                                                                    |
| `multi-type`                  | error    | One `type` string; optional is `required`, not `["string","null"]`                                                              |
| `oneof-entry`                 | error    | Every `oneOf` entry needs `const` and `title`                                                                                   |
| `oneof-extra`                 | error    | Move `default`/`type` from the entry to the property                                                                            |
| `secret-undeclared`           | error    | `writeOnly` property missing from `secureValues`: add it, or drop `writeOnly`                                                   |
| `secure-not-writeonly`        | error    | `secureValues` key without a `writeOnly` property of the same name                                                              |
| `unknown-annotation`          | error    | Unknown or misplaced `x-grafana-*` key; the message suggests the closest one                                                    |
| `unknown-section`             | error    | Declare the id in `x-grafana-sections`                                                                                          |
| `when-unknown-property`       | warning  | `x-grafana-when` reads root `jsonData`; declare the property it names                                                           |
| `widget-unknown`              | error    | Use a widget from the vocabulary table                                                                                          |
| `widget-type`                 | error    | Widget does not fit the type, or lacks `enum`/`oneOf` (select, radio), `minimum`/`maximum` (slider), `writeOnly` (secret)       |
| `action-path`                 | error    | `x-grafana-action.request.path` starts with `/` and has no `..`                                                                 |
| `escape-component`            | error    | `x-grafana-escape.component` is `<pluginId>/<id>[/<version>]`                                                                   |
| `unknown-group`               | error    | `x-grafana-settings.group` is one of `SETTINGS_GROUPS` in `types.ts`                                                            |
| `duration-type`               | error    | `format: duration` needs `type: string`                                                                                         |
| `pattern-invalid`             | error    | The pattern does not compile                                                                                                    |
| `pattern-re2`                 | error    | The server validates with RE2: no lookahead, lookbehind, backreferences                                                         |
| `form-type`                   | error    | `form` is `true` or `false`                                                                                                     |
| `pages-type`                  | error    | `pages` is an array of `{id, title, url}` objects                                                                               |
| `page-id`                     | error    | Page `id` matches `^[a-z0-9][a-z0-9_-]*$`                                                                                       |
| `page-duplicate`              | error    | Page ids are unique within the plugin                                                                                           |
| `placement-sections`          | error    | `x-grafana-settings.sections`: an array of at most 10 `{id, title}`; id matches `^[a-z0-9][a-z0-9_-]*$`, title 1-100 characters |
| `placement-section-duplicate` | error    | Section ids are unique                                                                                                          |
| `page-section-unknown`        | error    | A page `section` names an id declared in `x-grafana-settings.sections`                                                          |
| `page-requires`               | error    | A page `requires` is an RBAC action, or an array of 1-5 (any-of), each matching `^[A-Za-z0-9._:-]{1,100}$`                      |
| `page-env`                    | error    | A page `env` is `cloud` or `onprem`                                                                                             |
| `page-title`                  | error    | Give every page a `title`                                                                                                       |
| `page-url`                    | error    | Page `url` is `/a/<pluginId>` or `/plugins/<pluginId>`, then end, `/`, `?` or `#`                                               |
| `page-paths`                  | error    | A page `paths` is an array of at most 5 own-plugin urls, each following the `page-url` rules                                    |
| `page-url-unchecked`          | warning  | No `plugin.json` next to or above `schema/`, so page urls were not checked                                                      |
| `form-ignored-properties`     | warning  | `form: false` but `properties` is not empty                                                                                     |
| `empty-form`                  | warning  | No `properties` and `form` is not `false`: nothing to render                                                                    |
| `schema-too-deep`             | error    | Nest at most 32 levels of objects and arrays                                                                                    |
| `too-many-properties`         | error    | Declare at most 1000 properties in total                                                                                        |
| `too-many-pages`              | error    | List at most 100 `pages`                                                                                                        |
| `long-title`                  | warning  | Keep titles under 200 characters                                                                                                |
| `long-description`            | warning  | Keep descriptions under 2000 characters                                                                                         |
| `missing-placement`           | warning  | Add `x-grafana-settings` with a `group`                                                                                         |
| `missing-title`               | warning  | Add `title` to the field                                                                                                        |
| `missing-description`         | warning  | Add `description` to the field (a `secureValues` description counts for secrets)                                                |

CI for a plugin repo (sparse checkout keeps it to a few seconds; pin `ref` to the Grafana version you target):

```yaml
- uses: actions/checkout@v4
  with:
    repository: grafana/grafana
    path: grafana
    sparse-checkout: |
      scripts/unified-settings
      public/app/features/unified-settings
      public/app/core/utils/isRecord.ts
      packages/grafana-data/src/types/icon.ts
    sparse-checkout-cone-mode: false
- run: npm install --no-save esbuild lodash
  working-directory: grafana
- run: node grafana/scripts/unified-settings/lint-schema.mjs --strict src/schema
```
