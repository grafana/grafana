# Unified settings

Behind the frontend flag `grafana.unifiedSettings` (needs `grafana.navigationAdminSubNav`). Plugin settings that
used to live on a dozen differently shaped pages are listed in one place, the Administration section nav, grouped
by topic, and settings that are simple enough are declared as a schema and rendered by one form. Everything runs on
App Platform: discovery, storage, validation, provenance and locks are kinds, admission and annotations.

```
plugin repo                      Grafana backend (App Platform)                        browser
plugin.json  "settings"  ──────► plugins.grafana.app Meta (spec.pluginJson.settings) ─► app metas (boot) ─► hub registry
                                                                                            │  section nav, overview
core manifest (hub/manifest.ts) ───────────────────────────────────────────────────────────►┘  (link, configPage, resource)
schema/v0alpha1.json  ─────────► plugins.grafana.app SettingsSchema (get, list) ───────► schema renderer, field search
                                                                                            (lazily, never at boot)
                                 /apis/<pluginId>/v0alpha1/namespaces/<ns>/app/instance ◄─► @grafana/runtime pluginSettings
                                   admission: validate against the SettingsSchema,           (form reads and saves)
                                   locks from the object's annotations
                                   storage: unified storage (plugins.grafana.app/app)
                                 /apis/<group>/<version>/.../<resource>/<name> ◄──────────► resource form (from the kind's
                                                                                              OpenAPI, `spec` only)
```

Nothing here loads plugin code or makes a request of its own to build the nav: destinations come from the app
plugin metas, which boot loads anyway, and from `hub/manifest.ts`. A plugin's code loads only when its page is opened,
a schema only when its form opens or someone searches.

The legacy endpoints (`GET`/`POST /api/plugins/:id/settings`) keep working as a facade over the settings API.

## Reference plugin playground

With `grafana-pocsettings-app` installed, open **Administration → Settings reference → Edit schema** to
experiment with its settings definition. Save or discard pending settings changes before entering the playground.

The editor changes `settings.spec` in page memory and renders the form with sample values. It provides bracket
highlighting, formatting, an inline diff against the installed definition, copy, reset, and undo reset. Invalid
JSON or unsupported declarations leave the last valid preview visible. Drafts survive switching back to settings
within the page, but are discarded on navigation or reload. Formatting preserves sample inputs; changing the
rendered form resets them. Copy works for unfinished drafts, and Format works for any syntactically valid JSON.

The playground cannot save plugin settings or run backend actions. Live choices and custom plugin components
appear as read-only text; managed-setting locks are not exercised. Secret declarations remain those of the
installed plugin. The preview checks the renderer's supported subset, not the complete backend contract.
To adopt a definition, copy it into `settings.spec` in the plugin's `schema/v0alpha1.json`, run the schema linter,
and rebuild and reload the plugin.

The editors use Monaco's native bracket matching and syntax highlighting. Nested bracket colors are enabled,
but the pinned Monaco 0.34.1 has a JSON tokenization bug that prevents those colors from appearing. This known
limitation is left to a future Monaco upgrade; the playground does not patch the dependency or add a custom scanner.

## How a plugin adopts

1. Add a `settings` block to `plugin.json` (type `app`). It says where the plugin shows up in the hub; it is served in
   the plugin's `Meta`, so no `module.js` change and no core release is needed.
2. For a core-rendered form, set `"form": true` and ship `schema/v0alpha1.json` next to `plugin.json`, describing
   `jsonData`. Core serves it as the plugin's `SettingsSchema` and validates every write against it.
3. That is all. The plugin appears in the nav under `settings.group`; the form is at `/admin/plugin-settings/<id>`.

```jsonc
// plugin.json
"settings": {
  "group": "ai",                      // ai, observability, cost, incident, security or apps; otherwise listed under apps
  "title": "LLM",                     // defaults to the plugin name
  "description": "...",
  "icon": "ai-sparkle",
  "weight": 10,                       // lower first in the group
  "keywords": ["openai"],
  "form": true,                       // list the schema form (default false)
  "sections": [{ "id": "customize", "title": "Customize" }],   // at most 10
  "pages": [                          // at most 100
    { "id": "drop-rules", "title": "Drop rules", "path": "/a/grafana-adaptivelogs-app/drop-rules", "weight": 20 },
    {
      "id": "behavior",
      "title": "Behavior",
      "section": "customize",
      "resource": { "group": "rules.grafana-assistant-app.ext.grafana.app", "version": "v1alpha1", "resource": "behaviors", "name": "default" },
      "actions": ["grafana-assistant-app.rules.user:read"],   // any of; without one the page is not listed
      "role": "Admin",                // Admin, Editor or Viewer, like includes[].role
      "env": "cloud",                 // cloud or onprem
      "paths": ["/a/grafana-assistant-app/settings/agent-skills"]   // at most 5 more own-plugin prefixes
    }
  ]
}
```

A plugin whose settings are not a form (several pages of its own, a product backend) lists its pages with `path` and
leaves `form` out. A page `path` must stay inside the plugin's own routes (`/a/<pluginId>...` or
`/plugins/<pluginId>...`); anything else is ignored. A page `resource` is an App Platform object of the plugin's own
API group, in the caller's namespace: its settings API group (the plugin id) or a group ending in `.ext.grafana.app`;
a page naming any other group is ignored. It is rendered by the core form from its kind's OpenAPI and saved with a
JSON merge patch of `spec` guarded by `resourceVersion`. A page naming the plugin's own settings object
(`{group: <pluginId>, resource: "app"}`) is the schema form, placed where the page says (title, section, conditions);
it is dropped when `form` is not `true`, as plugin settings are read and written only through `@grafana/runtime`.
A page has exactly one of `path` and `resource`. The nav lists
a plugin once, by its first destination, unless it declares sections; the other pages are in the overview and in
search. A missing or unknown `group` lists the plugin under Other apps.

Grafana's own App Platform settings are listed only by the core manifest, as `resource` destinations (owner
`grafana`), each shown to the users who can save it. For example the organization preferences
(`preferences.grafana.app/v1`, resource `preferences`, name `namespace`), listed for org admins.

Escape hatches, in order of preference: a field widget exposed by the plugin (`x-grafana-escape`), a page the plugin
owns (`pages[].path`), embedding the existing `addConfigPage` body (manifest `configPage`).

## Schema file shape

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
      "additionalProperties": false,
      "x-grafana-sections": [{ "id": "conn", "title": "Connection", "description": "...", "collapsed": false }],
      "x-grafana-save": { "postSaveCheck": "test" },
      "properties": { "url": { "type": "string", "format": "uri", "title": "URL", "x-grafana-section": "conn" } },
    },
    "secureValues": [{ "key": "apiKey", "description": "...", "required": false }],
  },
}
```

It is served verbatim (`x-grafana-*` included) as `spec.settings` of the plugin's `SettingsSchema`
(`GET /apis/plugins.grafana.app/v0alpha1/namespaces/<ns>/settingsschemas/<pluginId>`, and the list). Placement does
not belong here: `x-grafana-settings` is not read, the linter points it to `plugin.json`.

## Vocabulary v0 (closed: unknown `x-grafana-*` keys are ignored and linted)

Plain JSON Schema: `type` (`string|number|integer|boolean|array|object`), `title`, `description`, `default`, `enum`,
`oneOf: [{const, title, description?}]` (labelled choices; never parallel label arrays), `minimum`, `maximum`,
`minLength`, `maxLength`, `pattern`, `format` (`uri|email|duration`), `required`, `readOnly`, `writeOnly` (secret),
`items`, `additionalProperties: {type: string}` (key/value map), `examples[0]` (placeholder).
One `type` per node; no `$ref`.

| Annotation                  | On    | Value                                                                                                                      | Meaning                                                                                                                                                                                     |
| --------------------------- | ----- | -------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `x-grafana-sections`        | root  | `[{id, title, description?, collapsed?}]`                                                                                  | Sections, in this order                                                                                                                                                                     |
| `x-grafana-save`            | root  | `{postSaveCheck?: actionId}`                                                                                               | Run the named action after save and report the result                                                                                                                                       |
| `x-grafana-section`         | field | section id                                                                                                                 | Which section the field belongs to                                                                                                                                                          |
| `x-grafana-order`           | field | number                                                                                                                     | Order within the section                                                                                                                                                                    |
| `x-grafana-widget`          | field | `text textarea code secret radio select switch slider duration kv-list datasource-picker dashboard-picker timezone status` | Control override. Default by type. `dashboard-picker` and `timezone` take a string; on `dashboard-picker`, `oneOf`/`enum` are extra choices listed before the dashboards, not a closed list |
| `x-grafana-when`            | field | `{visible?: <schema fragment over sibling values>}`                                                                        | Conditional visibility, evaluated client side. Same fragment language as JSON Schema `properties/const/enum/required`                                                                       |
| `x-grafana-managed`         | field | `cloud` or `cloud-optional`                                                                                                | How a key a manager set is treated: `cloud` (the default) is locked, `cloud-optional` is editable and changes owner                                                                         |
| `x-grafana-requires`        | field | RBAC action (`plugins:write`)                                                                                              | Read only without it                                                                                                                                                                        |
| `x-grafana-reload`          | field | `true`                                                                                                                     | Saving needs a page reload to take effect                                                                                                                                                   |
| `x-grafana-keywords`        | field | `string[]`                                                                                                                 | Extra search terms                                                                                                                                                                          |
| `x-grafana-tags`            | field | `string[]`, up to 50 characters each                                                                                       | Tags shown on the field's search results and matched by search. Every page and field is also tagged with its plugin's name, so searching that name lists all of the plugin's settings       |
| `x-grafana-datasource-type` | field | plugin type id                                                                                                             | Filter for `datasource-picker`                                                                                                                                                              |
| `x-grafana-action`          | field | `{id, label, kind: 'test', request: {method, path}, resultTo?: 'status'}`                                                  | A button next to the field that calls a plugin resource (`<resources base><path>`, see Security)                                                                                            |
| `x-grafana-escape`          | field | `{component: '<pluginId>/<exposedComponentId>'}`                                                                           | Rendered by plugin code (exposed component), inside an error boundary. See Plugin field components                                                                                          |
| `x-grafana-options-from`    | field | `{path, params?, value?, label?, description?}`                                                                            | The choices of a select (string, number) or multi-select (array) come from a plugin resource. See Choices from the plugin                                                                   |
| `x-grafana-scope`           | field | `{layers: ['stack'] }`                                                                                                     | Reserved for per-team and per-user layers. Accepted and ignored                                                                                                                             |

Secrets: a key in `secureValues[]` **and** `writeOnly: true` on the property of the same name. The renderer
never infers secrecy from a name, never shows a value, and shows "Configured" plus Reset. Secrets are secure values
of the settings object: written inline (`secure.<key>.create`), never readable, only their names are listed.

Storage: a property `a` is `spec.jsonData.a` of the plugin's settings object (`app/instance`), in unified storage;
nested objects nest. Unset optional values are left out rather than stored as `""` or `null`.

Provenance and locks: a provisioning file or Grafana Cloud writes the object as its manager and records that in
annotations (`grafana.app/managedBy`, `grafana.app/managerId`, `settings.grafana.app/managed-keys`,
`settings.grafana.app/managed-secrets`). Keys the manager set are locked unless their schema says `cloud-optional`;
the form shows who manages them. Locks apply only where the object lives in unified storage.

Fallbacks, never failures: an invalid or unknown schema node, widget or annotation is skipped and logged; a plugin
whose whole schema is unusable is rendered through its existing config page.

### Plugin field components

A field with `x-grafana-escape` is rendered by a component the plugin exposes (`exposeComponent`, with the id named
in `component`). It gets `SettingsFieldComponentProps<T>` from `@grafana/data`:

| Prop          | Meaning                                                                                                       |
| ------------- | ------------------------------------------------------------------------------------------------------------- |
| `value`       | The field's value; `undefined` while it is not set                                                            |
| `onChange`    | Sets the value; `undefined` leaves the key out of `jsonData`                                                  |
| `disabled`    | Locked (managed, read only) or the user lacks `x-grafana-requires`. The wrapping fieldset is disabled as well |
| `values`      | All of `jsonData` with unsaved edits, never secrets. Frozen                                                   |
| `schema`      | The field's own schema node, `x-grafana-*` included. Frozen                                                   |
| `error`       | The message shown under the field: client or server validation, or the component's own                        |
| `onValidate`  | The component's own validity: a message blocks Save like a client error; `undefined` clears it                |
| `id`          | Put it on the main input: Grafana's label points at it, and Save focuses it when the field is invalid         |
| `describedBy` | Ids of the description, hints and error: put them in the main input's `aria-describedby`                      |

A message from `onValidate` shows under the field, is listed in the error summary when Save is pressed, and Save
moves focus to the input with `id`. It is cleared when the component unmounts: a condition hides the field, its
section collapses, or the user discards. Components written against `value` and `onChange` only keep working. Grafana
validates nothing else for these fields on the client; the server validates the stored value against the schema as
usual.

```tsx
import { useEffect } from 'react';
import { type SettingsFieldComponentProps } from '@grafana/data';
import { Input } from '@grafana/ui';

// Exposed as `acme-app/endpoint-path/v1`; the schema field has `"x-grafana-escape": {"component": "acme-app/endpoint-path/v1"}`
export function EndpointPath({
  value,
  onChange,
  disabled,
  values,
  onValidate,
  id,
  describedBy,
  error,
}: SettingsFieldComponentProps<string>) {
  // Depends on another setting: re-checked whenever either changes, also before the user touched this field
  const invalid =
    values.mode === 'proxy' && !value?.startsWith('/') ? 'In proxy mode the path starts with /' : undefined;
  useEffect(() => onValidate(invalid), [invalid, onValidate]);
  return (
    <Input
      id={id}
      aria-describedby={describedBy}
      invalid={Boolean(error)}
      disabled={disabled}
      value={value ?? ''}
      onChange={(e) => onChange(e.currentTarget.value || undefined)}
    />
  );
}
```

### Choices from the plugin

`x-grafana-options-from` fills a select or multi-select from a plugin resource, for choices only the plugin's
backend knows (clusters, projects, models):

```jsonc
"cluster": {
  "type": "string",
  "title": "Cluster",
  "x-grafana-options-from": {
    "path": "/clusters",              // plugin resource, same rules as x-grafana-action request.path
    "params": { "region": "region" }, // optional: query parameter -> top-level jsonData key
    "value": "id", "label": "name", "description": "desc" // optional item keys; defaults value and label
  }
}
```

- The form sends `GET <resources base>/clusters?region=<value of region>`. The answer is a JSON array, or
  `{"items": [...]}`, of strings, numbers or objects (read with `value`, `label`, `description`); at most 1000
  items are used, and items whose value does not fit the field's type are dropped.
- A change to a value named in `params` fetches again after a short pause, and cancels the request in flight; while
  one of them is empty nothing is fetched and the field says that it waits for them.
- A stored value the list does not contain stays selected, as `<value> (not available)`. Loading and fetch errors are
  shown in the field (with Try again); an error does not block Save.
- Works on `type: string|number|integer` (no widget, or `select`) and on arrays of them (multi-select). Do not
  declare `enum`/`oneOf` as well: the server validates these fields by type only, as the list is not known to it.

## Security model

`plugin.json` and the schema are plugin-supplied text, and they are read by every admin. Treat everything in them as
untrusted.

- **Server** (`pkg/services/pluginsintegration/settingsschema`): reads only `schema/v0alpha1.json`, a regular file
  inside the plugin directory (symlinks out are refused), at most 1 MiB, nesting depth 32, 1000 properties. A schema
  that fails any rule is skipped with one log line and never affects another plugin. `settingsschemas` get and list
  need `plugins:write` on the plugin; the list returns only what the caller may get.
- **Writes** go through admission on the settings API: the write is validated against the same jsonData schema the
  API publishes (`[plugins] settings_schema_validation = off|warn|enforce`, default `warn`; enforce answers 422 with
  `details.causes[].field`). Messages name paths, never values. A secret sent in `jsonData`, an undeclared secret key,
  or a missing required secret is an error; a non-manager write to a locked key is refused (403). The legacy
  `POST /api/plugins/:id/settings` goes through the same validator. `x-grafana-requires` and `readOnly` are UI hints
  and are not enforced by the server.
- **Client** (`safe.ts`, `hub/destinations.ts`, `schema/`): `plugin.json` placement is re-checked in the browser with
  caps on page and section counts and text lengths; page paths must stay inside `/a/<pluginId>` or
  `/plugins/<pluginId>`, with no dot segments, percent-encoding, backslashes or control characters; a page `resource`
  must be in Kubernetes name syntax, since each part becomes an API path segment, and of the plugin's own API group,
  so a plugin cannot put core objects under its title; icon names come from an allow-list;
  a page whose `actions`, `role` or `env` cannot be read is not listed; actions can only call
  the plugin's resources: `/api/plugins/<pluginId>/resources/...`, or under App Platform
  `/apis/<pluginId>/<version>/namespaces/<namespace>/app/instance/resources/...` (checked again after URL resolution),
  and so can `x-grafana-options-from`, whose query only carries the encoded values of non-secret settings; plugin
  components (`x-grafana-escape`) get a frozen copy of `jsonData`, never secrets; `pattern` runs in the browser only
  when it cannot backtrack (the server decides otherwise); property names such as `__proto__` are ordinary keys.
- **Secrets** are write-only: never in form state, the DOM, URLs, logs or export files.

## Linting your schema

`scripts/unified-settings/lint-schema.mjs` checks the `settings` block of `plugin.json` and `schema/v0alpha1.json`
against the rules above. It bundles the renderer's own `parseSettingsSchema` (`schema/model.ts`) and the hub's own
checks (`safe.ts`), no React, no `@grafana/ui`, so what the linter accepts is what renders and what the hub lists,
then adds checks the parser does not do. Run it from a Grafana checkout:

```sh
node scripts/unified-settings/lint-schema.mjs path/to/plugin          # a file, or a directory (finds plugin.json and schema/v0alpha1.json)
node scripts/unified-settings/lint-schema.mjs --strict plugin/src     # warnings fail too
node scripts/unified-settings/lint-schema.mjs --json plugin/src       # machine readable
```

Output is one `file:json-pointer severity code message` line per finding (colour only on a TTY). Exit code: `1` if
there is any error (or any warning with `--strict`), `0` otherwise, `2` for bad usage. A schema is checked against the
`plugin.json` next to or above `schema/`; `form: true` is checked against the `schema/v0alpha1.json` next to
`plugin.json`. Run its tests with `node --test scripts/unified-settings/lint-schema.test.mjs`.

| Code                          | Severity | Fix                                                                                                                       |
| ----------------------------- | -------- | ------------------------------------------------------------------------------------------------------------------------- |
| `json-parse`                  | error    | Fix the JSON syntax                                                                                                       |
| `api-version`                 | error    | `"targetApiVersion": "v0alpha1"`                                                                                          |
| `missing-spec`                | error    | Provide an object at `settings.spec`                                                                                      |
| `parser`                      | error    | The renderer would skip or ignore this node; follow the message                                                           |
| `ref`                         | error    | Inline the definition, `$ref` is unsupported                                                                              |
| `multi-type`                  | error    | One `type` string; optional is `required`, not `["string","null"]`                                                        |
| `oneof-entry`                 | error    | Every `oneOf` entry needs `const` and `title`                                                                             |
| `oneof-extra`                 | error    | Move `default`/`type` from the entry to the property                                                                      |
| `secret-undeclared`           | error    | `writeOnly` property missing from `secureValues`: add it, or drop `writeOnly`                                             |
| `secure-not-writeonly`        | error    | `secureValues` key without a `writeOnly` property of the same name                                                        |
| `unknown-annotation`          | error    | Unknown or misplaced `x-grafana-*` key; the message suggests the closest one                                              |
| `unknown-section`             | error    | Declare the id in `x-grafana-sections`                                                                                    |
| `when-unknown-property`       | warning  | `x-grafana-when` reads root `jsonData`; declare the property it names                                                     |
| `widget-unknown`              | error    | Use a widget from the vocabulary table                                                                                    |
| `widget-type`                 | error    | Widget does not fit the type, or lacks `enum`/`oneOf` (select, radio), `minimum`/`maximum` (slider), `writeOnly` (secret) |
| `action-path`                 | error    | `x-grafana-action.request.path` starts with `/` and has no `..`                                                           |
| `options-from-path`           | error    | `x-grafana-options-from.path` follows the action path rules: starts with `/`, no `..`, `%`, `;`, query or fragment        |
| `options-from-param`          | error    | `x-grafana-options-from.params` maps parameter names to declared root properties: strings, numbers, booleans, no secrets  |
| `options-from-widget`         | error    | `x-grafana-options-from` fits a string or number (select) or an array of them, without `enum`/`oneOf`, escape or secret   |
| `escape-component`            | error    | `x-grafana-escape.component` is `<pluginId>/<id>[/<version>]`                                                             |
| `duration-type`               | error    | `format: duration` needs `type: string`                                                                                   |
| `pattern-invalid`             | error    | The pattern does not compile                                                                                              |
| `pattern-re2`                 | error    | The server validates with RE2: no lookahead, lookbehind, backreferences                                                   |
| `schema-too-deep`             | error    | Nest at most 32 levels of objects and arrays                                                                              |
| `too-many-properties`         | error    | Declare at most 1000 properties in total                                                                                  |
| `placement-in-schema`         | error    | Move `x-grafana-settings` to the `settings` block of `plugin.json` (`url` is `path`, `requires` is `actions`)             |
| `additional-properties-unset` | warning  | Set `additionalProperties` on `settings.spec`: `false` rejects unknown `jsonData` keys, `true` says they are expected     |
| `schema-without-placement`    | warning  | `plugin.json` has no `settings`: add one with `form: true` so the hub lists the form                                      |
| `settings-type`               | error    | `settings` is an object, in the `plugin.json` of an app plugin with an `id`                                               |
| `settings-field-type`         | error    | `title`/`description` are strings, `weight` a number, `keywords` an array of strings                                      |
| `missing-group`               | error    | Set `settings.group`; without it the hub lists the plugin under Other apps                                                |
| `unknown-group`               | error    | `settings.group` is one of `SETTINGS_GROUPS` in `types.ts`; the hub lists unknown groups under Other apps                 |
| `icon-unknown`                | warning  | Use a Grafana icon name; the hub shows no icon otherwise                                                                  |
| `form-type`                   | error    | `form` is `true` or `false`                                                                                               |
| `form-without-schema`         | error    | `form: true` needs `schema/v0alpha1.json` next to `plugin.json`, with `properties`                                        |
| `too-many-pages`              | error    | List at most 100 `pages`                                                                                                  |
| `pages-type`                  | error    | `pages` is an array of `{id, title, path \| resource}` objects                                                            |
| `page-id`                     | error    | Page `id` matches `^[a-z0-9][a-z0-9_-]*$`                                                                                 |
| `page-duplicate`              | error    | Page ids are unique within the plugin                                                                                     |
| `page-title`                  | error    | Give every page a `title`                                                                                                 |
| `page-renamed-field`          | error    | Rename `url` to `path` and `requires` to `actions` (always an array)                                                      |
| `page-source`                 | error    | A page has exactly one of `path` and `resource`                                                                           |
| `page-path`                   | error    | Page `path` is `/a/<pluginId>` or `/plugins/<pluginId>`, then end, `/`, `?` or `#`                                        |
| `page-resource`               | error    | Page `resource` is `{group, version, resource, name}` in Kubernetes name syntax                                           |
| `page-resource-group`         | error    | Page `resource.group` is the plugin id or ends in `.ext.grafana.app`; core groups are listed by core only                 |
| `page-resource-form`          | warning  | A page naming `{group: <pluginId>, resource: "app"}` is the schema form; set `"form": true` or the hub drops it           |
| `settings-sections`           | error    | `settings.sections`: an array of at most 10 `{id, title}`; id matches `^[a-z0-9][a-z0-9_-]*$`, title 1-100 characters     |
| `settings-section-duplicate`  | error    | Section ids are unique                                                                                                    |
| `page-section-unknown`        | error    | A page `section` names an id declared in `settings.sections`                                                              |
| `page-actions`                | error    | A page `actions` is an array of 1-5 RBAC actions (any-of), each matching `^[A-Za-z0-9._:-]{1,100}$`                       |
| `page-role`                   | error    | A page `role` is `Admin`, `Editor` or `Viewer`                                                                            |
| `page-env`                    | error    | A page `env` is `cloud` or `onprem`                                                                                       |
| `page-paths`                  | error    | A page `paths` is an array of at most 5 own-plugin paths, each following the `page-path` rules                            |
| `long-title`                  | warning  | Keep titles under 200 characters                                                                                          |
| `long-description`            | warning  | Keep descriptions under 2000 characters                                                                                   |
| `missing-title`               | warning  | Add `title` to the field                                                                                                  |
| `missing-description`         | warning  | Add `description` to the field (a `secureValues` description counts for secrets)                                          |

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
- run: node grafana/scripts/unified-settings/lint-schema.mjs --strict src
```
