#!/usr/bin/env node
// Lints unified settings declarations: the `settings` block of an app's plugin.json (where it shows up in the
// settings hub) and its `schema/v0alpha1.json` (the jsonData form) against the frozen vocabulary.
// Usage: node scripts/unified-settings/lint-schema.mjs [--json] [--strict] <file-or-dir>...
// Docs: public/app/features/unified-settings/README.md ("Linting your schema").
import { build } from 'esbuild';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const SETTINGS_DIR = path.join(REPO_ROOT, 'public/app/features/unified-settings');

const ROOT_ANNOTATIONS = ['x-grafana-sections', 'x-grafana-save'];
// Placement moved to plugin.json; the schema describes jsonData only
const PLACEMENT_ANNOTATION = 'x-grafana-settings';
const FIELD_ANNOTATIONS = [
  'x-grafana-section',
  'x-grafana-order',
  'x-grafana-widget',
  'x-grafana-when',
  'x-grafana-managed',
  'x-grafana-requires',
  'x-grafana-reload',
  'x-grafana-keywords',
  'x-grafana-tags',
  'x-grafana-datasource-type',
  'x-grafana-action',
  'x-grafana-escape',
  'x-grafana-scope',
  'x-grafana-options-from',
];
const ALL_ANNOTATIONS = [...ROOT_ANNOTATIONS, ...FIELD_ANNOTATIONS];

// Mirrors WIDGETS / WIDGETS_BY_TYPE in schema/model.ts (not exported there).
const WIDGETS = [
  'text',
  'textarea',
  'code',
  'secret',
  'radio',
  'select',
  'switch',
  'slider',
  'duration',
  'number',
  'kv-list',
  'datasource-picker',
  'dashboard-picker',
  'timezone',
  'status',
];
const WIDGETS_BY_TYPE = {
  string: [
    'text',
    'textarea',
    'code',
    'select',
    'radio',
    'duration',
    'datasource-picker',
    'dashboard-picker',
    'timezone',
    'status',
    'secret',
  ],
  number: ['number', 'slider', 'select', 'radio', 'status'],
  integer: ['number', 'slider', 'select', 'radio', 'status'],
  boolean: ['switch', 'status'],
  array: [],
  object: ['kv-list'],
};
// Exposed component ids are `<pluginId>/<name>[/<version>]`, e.g. grafana-foo-app/editor/v1.
const MAX_DEPTH = 32;
const MAX_PROPERTIES = 1000;
const MAX_PAGES = 100;
const MAX_SETTINGS_SECTIONS = 10;
const MAX_SECTION_TITLE = 100;
const MAX_ACTIONS = 5;
const MAX_PAGE_PATHS = 5;
const RBAC_ACTION = /^[A-Za-z0-9._:-]{1,100}$/;
const ROLES = ['Admin', 'Editor', 'Viewer'];
const MAX_URL = 512;
const MAX_TITLE = 200;
const MAX_DESCRIPTION = 2000;
// eslint-disable-next-line no-control-regex
const CONTROL_CHARS = /[\u0000-\u001f\u007f]/;
const PAGE_ID = /^[a-z0-9][a-z0-9_-]*$/;
const ESCAPE_COMPONENT = /^[a-z0-9][a-z0-9-]*(\/[A-Za-z0-9][A-Za-z0-9_.-]*)+$/;
// Mirror isSafeResourcePath and the x-grafana-options-from limits in schema/model.ts
const RESOURCE_PATH = /^\/[A-Za-z0-9._~!$&'()*+,=:@/-]*$/;
const OPTIONS_KEY = /^[A-Za-z0-9_.-]{1,64}$/;
const MAX_OPTIONS_PARAMS = 10;

/** Codes: [severity, fix hint]. Keep in sync with the README table. */
export const CODES = {
  'json-parse': ['error', 'Fix the JSON syntax.'],
  'api-version': ['error', 'Set "targetApiVersion": "v0alpha1".'],
  'missing-spec': ['error', 'Provide an object at settings.spec.'],
  parser: ['error', 'The renderer would skip or ignore this; follow the message.'],
  ref: ['error', 'Inline the definition; $ref is not supported.'],
  'multi-type': ['error', 'Use one "type" string; model optional values with required instead.'],
  'oneof-entry': ['error', 'Every oneOf entry needs a string/number "const" and a "title".'],
  'oneof-extra': ['error', 'Remove "default"/"type" from oneOf entries; put them on the property.'],
  'secret-undeclared': ['error', 'Add the key to settings.secureValues or drop writeOnly.'],
  'secure-not-writeonly': ['error', 'Add a string property with the same name and "writeOnly": true.'],
  'unknown-annotation': ['error', 'Use a key from the vocabulary (README), on the right node.'],
  'unknown-section': ['error', 'Declare the section in x-grafana-sections or fix the id.'],
  'when-unknown-property': [
    'warning',
    'x-grafana-when reads the root jsonData; declare the property (hidden jsonData flags are only set out of band).',
  ],
  'widget-unknown': ['error', 'Use one of the widgets in the vocabulary.'],
  'widget-type': ['error', 'Pick a widget that fits the type, or add the enum/oneOf/minimum/maximum it needs.'],
  'action-path': ['error', 'request.path must start with "/" and not contain "..".'],
  'options-from-path': [
    'error',
    'x-grafana-options-from.path follows the action path rules: starts with "/", no "..", "%", ";", query or fragment.',
  ],
  'options-from-param': [
    'error',
    'x-grafana-options-from.params maps query parameter names to declared root properties: strings, numbers or booleans, not secrets.',
  ],
  'options-from-widget': [
    'error',
    'x-grafana-options-from fits a string, number or integer (select widget) or an array of them (multi-select), without enum/oneOf, escape or writeOnly.',
  ],
  'escape-component': ['error', 'Use "<pluginId>/<exposedComponentId>[/<version>]".'],
  'duration-type': ['error', 'format "duration" needs "type": "string".'],
  'pattern-invalid': ['error', 'Fix the regular expression.'],
  'pattern-re2': ['error', 'The server validates with RE2: no lookahead, lookbehind or backreferences.'],
  'schema-too-deep': ['error', `Nest at most ${MAX_DEPTH} levels of objects/arrays; flatten the schema.`],
  'too-many-properties': ['error', `Declare at most ${MAX_PROPERTIES} properties in total.`],
  'placement-in-schema': [
    'error',
    'Move x-grafana-settings to the "settings" block of plugin.json (pages[].url is "path", requires is "actions"); the schema only describes jsonData.',
  ],
  'additional-properties-unset': [
    'warning',
    'Set "additionalProperties" on settings.spec: false rejects unknown jsonData keys, true documents that they are expected.',
  ],
  'schema-without-placement': [
    'warning',
    'Add a "settings" block with "form": true to plugin.json so the hub lists the form.',
  ],
  'settings-type': ['error', '"settings" is an object in the plugin.json of an app plugin with an id.'],
  'settings-field-type': ['error', 'title and description are strings, weight a number, keywords an array of strings.'],
  'missing-group': ['error', 'Set "settings.group"; without it the hub lists the plugin under Other apps.'],
  'unknown-group': [
    'error',
    'Use a group id from SETTINGS_GROUPS in types.ts; the hub lists unknown groups under Other apps.',
  ],
  'icon-unknown': ['warning', 'Use a Grafana icon name; the hub shows no icon otherwise.'],
  'form-type': ['error', '"form" must be true or false.'],
  'form-without-schema': [
    'error',
    'Ship schema/v0alpha1.json next to plugin.json with properties for jsonData, or drop "form": true.',
  ],
  'too-many-pages': ['error', `List at most ${MAX_PAGES} pages.`],
  'pages-type': ['error', '"pages" is an array of {id, title, path | resource} objects.'],
  'page-id': ['error', 'Page id: lowercase letters, digits, "_" and "-", starting with a letter or digit.'],
  'page-duplicate': ['error', 'Page ids are unique within the plugin.'],
  'page-title': ['error', 'Give every page a "title".'],
  'page-renamed-field': ['error', 'Rename "url" to "path" and "requires" to "actions" (always an array).'],
  'page-source': ['error', 'Give a page exactly one of "path" (a page of the plugin) and "resource" (an object).'],
  'page-path': ['error', 'Page path is /a/<pluginId> or /plugins/<pluginId>, optionally followed by / ? or #.'],
  'page-resource': [
    'error',
    'A page "resource" is {group, version, resource, name} in Kubernetes name syntax, e.g. version "v0alpha1".',
  ],
  'page-resource-group': [
    'error',
    'A page "resource" names the plugin\'s own API group: the plugin id, or a group ending in ".ext.grafana.app".',
  ],
  'page-resource-form': [
    'warning',
    'A page naming the plugin\'s own settings object ({group: <pluginId>, resource: "app"}) is the schema form: set "form": true, or the hub drops the page.',
  ],
  'settings-sections': [
    'error',
    `settings.sections: an array of at most ${MAX_SETTINGS_SECTIONS} {id, title} objects; id like a page id, title 1-${MAX_SECTION_TITLE} characters.`,
  ],
  'settings-section-duplicate': ['error', 'Section ids in settings.sections are unique.'],
  'page-section-unknown': ['error', 'A page "section" names an id declared in settings.sections.'],
  'page-actions': [
    'error',
    `A page "actions" is an array of 1-${MAX_ACTIONS} RBAC actions (any-of), each matching ^[A-Za-z0-9._:-]{1,100}$.`,
  ],
  'page-role': ['error', 'A page "role" is "Admin", "Editor" or "Viewer".'],
  'page-env': ['error', 'A page "env" is "cloud" or "onprem".'],
  'page-paths': [
    'error',
    `A page "paths" is an array of at most ${MAX_PAGE_PATHS} own-plugin paths, same rules as "path".`,
  ],
  'long-title': ['warning', `Keep titles under ${MAX_TITLE} characters.`],
  'long-description': ['warning', `Keep descriptions under ${MAX_DESCRIPTION} characters.`],
  'missing-title': ['warning', 'Add a "title"; the label otherwise is the humanised key.'],
  'missing-description': ['warning', 'Add a "description" (help text under the field).'],
};

// ---------------------------------------------------------------------------------------------
// Real model: bundle schema/model.ts in memory (pure modules only)
// ---------------------------------------------------------------------------------------------

let modelPromise;

function loadModel() {
  modelPromise ??= bundleModel();
  return modelPromise;
}

async function bundleModel() {
  const result = await build({
    stdin: {
      // The hub's own checks of plugin.json placement, so the linter and the UI agree on what is dropped
      contents: [
        `export { parseSettingsSchema } from './schema/model';`,
        `export { SETTINGS_GROUPS } from './types';`,
        `export { isSafeIconName, isSafeResourceRef } from './safe';`,
      ].join('\n'),
      resolveDir: SETTINGS_DIR,
      sourcefile: 'lint-entry.ts',
      loader: 'ts',
    },
    bundle: true,
    write: false,
    metafile: true,
    platform: 'node',
    format: 'cjs',
    logLevel: 'silent',
    plugins: [
      {
        name: 'lint-shims',
        setup(b) {
          // model.ts only needs isIconName; take the real one from icon.ts instead of all of @grafana/data.
          b.onResolve({ filter: /^@grafana\/data$/ }, () => ({ path: 'grafana-data-shim', namespace: 'shim' }));
          b.onLoad({ filter: /.*/, namespace: 'shim' }, () => ({
            contents: `export { isIconName } from './types/icon';`,
            resolveDir: path.join(REPO_ROOT, 'packages/grafana-data/src'),
            loader: 'ts',
          }));
          b.onResolve({ filter: /^app\/core\/utils\/isRecord$/ }, () => ({
            path: path.join(REPO_ROOT, 'public/app/core/utils/isRecord.ts'),
          }));
        },
      },
    ],
  });
  const heavy = Object.keys(result.metafile.inputs).filter((p) =>
    /(^|\/)(react|react-dom|@grafana\/ui|packages\/grafana-ui|@grafana\/i18n)(\/|$)/.test(p)
  );
  if (heavy.length > 0) {
    throw new Error(`model bundle pulled UI dependencies: ${heavy.slice(0, 3).join(', ')}`);
  }
  const mod = { exports: {} };
  new Function('module', 'exports', 'require', result.outputFiles[0].text)(mod, mod.exports, () => {
    throw new Error('unexpected require in model bundle');
  });
  return mod.exports;
}

// ---------------------------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------------------------

const isObject = (v) => typeof v === 'object' && v !== null && !Array.isArray(v);
const esc = (seg) => String(seg).replace(/~/g, '~0').replace(/\//g, '~1');
const ptr = (...segs) => segs.map((s) => `/${esc(s)}`).join('');

function distance(a, b) {
  const row = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) {
    let prev = row[0];
    row[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const tmp = row[j];
      row[j] = Math.min(row[j] + 1, row[j - 1] + 1, prev + (a[i - 1] === b[j - 1] ? 0 : 1));
      prev = tmp;
    }
  }
  return row[b.length];
}

function closest(name, candidates) {
  let best;
  let bestDistance = Infinity;
  for (const c of candidates) {
    const d = distance(name, c);
    if (d < bestDistance) {
      best = c;
      bestDistance = d;
    }
  }
  return bestDistance <= Math.max(3, Math.floor(name.length / 3)) ? best : undefined;
}

/** Detects constructs RE2 (Go regexp, used by the server) rejects. Returns a description or undefined. */
export function findNonRe2(pattern) {
  let inClass = false;
  for (let i = 0; i < pattern.length; i++) {
    const c = pattern[i];
    if (c === '\\') {
      const next = pattern[i + 1];
      if (!inClass && next !== undefined && /[1-9]/.test(next)) {
        return `backreference \\${next}`;
      }
      if (!inClass && next === 'k' && pattern[i + 2] === '<') {
        return 'named backreference \\k<...>';
      }
      i++;
    } else if (inClass) {
      if (c === ']') {
        inClass = false;
      }
    } else if (c === '[') {
      inClass = true;
      if (pattern[i + 1] === '^') {
        i++;
      }
      if (pattern[i + 1] === ']') {
        i++;
      }
    } else if (c === '(' && pattern[i + 1] === '?') {
      const rest = pattern.slice(i + 2, i + 4);
      if (rest.startsWith('=') || rest.startsWith('!')) {
        return 'lookahead (?=...) / (?!...)';
      }
      if (rest === '<=' || rest === '<!') {
        return 'lookbehind (?<=...) / (?<!...)';
      }
      if (rest.startsWith('>')) {
        return 'atomic group (?>...)';
      }
    }
  }
  return undefined;
}

function modelPathToPointer(p) {
  if (p === '' || p === undefined) {
    return ptr('settings', 'spec');
  }
  if (p === 'secureValues') {
    return ptr('settings', 'secureValues');
  }
  if (p.startsWith('x-grafana-')) {
    return ptr('settings', 'spec', p);
  }
  return (
    ptr('settings', 'spec') +
    p
      .split('.')
      .map((k) => `/properties/${esc(k)}`)
      .join('')
  );
}

// ---------------------------------------------------------------------------------------------
// Checks
// ---------------------------------------------------------------------------------------------

/** Title, description, icon, weight and keywords of the settings block or of one page. */
function lintDisplay(node, at, add, isSafeIconName) {
  for (const key of ['title', 'description']) {
    if (node[key] !== undefined && typeof node[key] !== 'string') {
      add(`${at}/${key}`, 'settings-field-type', `${key} must be a string, got ${JSON.stringify(node[key])}`);
    }
  }
  if (typeof node.title === 'string' && node.title.length > MAX_TITLE) {
    add(`${at}/title`, 'long-title', `title has ${node.title.length} characters; keep it under ${MAX_TITLE}`);
  }
  if (typeof node.description === 'string' && node.description.length > MAX_DESCRIPTION) {
    add(
      `${at}/description`,
      'long-description',
      `description has ${node.description.length} characters; keep it under ${MAX_DESCRIPTION}`
    );
  }
  if (node.icon !== undefined && !isSafeIconName(node.icon)) {
    add(`${at}/icon`, 'icon-unknown', `Unknown icon ${JSON.stringify(node.icon)}`);
  }
  if (node.weight !== undefined && (typeof node.weight !== 'number' || !Number.isFinite(node.weight))) {
    add(`${at}/weight`, 'settings-field-type', `weight must be a number, got ${JSON.stringify(node.weight)}`);
  }
  if (
    node.keywords !== undefined &&
    !(Array.isArray(node.keywords) && node.keywords.every((k) => typeof k === 'string'))
  ) {
    add(`${at}/keywords`, 'settings-field-type', 'keywords must be an array of strings');
  }
}

/** `settings.sections`. Returns the valid declared ids. */
function lintSettingsSections(settings, at, add) {
  const ids = new Set();
  if (settings.sections === undefined) {
    return ids;
  }
  if (!Array.isArray(settings.sections)) {
    add(`${at}/sections`, 'settings-sections', '"sections" must be an array of {id, title}');
    return ids;
  }
  if (settings.sections.length > MAX_SETTINGS_SECTIONS) {
    add(
      `${at}/sections`,
      'settings-sections',
      `${settings.sections.length} sections; at most ${MAX_SETTINGS_SECTIONS} are allowed`
    );
  }
  settings.sections.forEach((section, i) => {
    const p = `${at}/sections/${i}`;
    if (!isObject(section)) {
      add(p, 'settings-sections', 'A section must be an object {id, title}');
      return;
    }
    if (typeof section.id !== 'string' || !PAGE_ID.test(section.id)) {
      add(`${p}/id`, 'settings-sections', `Section id must match ${PAGE_ID}, got ${JSON.stringify(section.id)}`);
    } else if (ids.has(section.id)) {
      add(`${p}/id`, 'settings-section-duplicate', `Duplicate section id "${section.id}"`);
    } else {
      ids.add(section.id);
    }
    if (typeof section.title !== 'string' || section.title.trim() === '' || section.title.length > MAX_SECTION_TITLE) {
      add(`${p}/title`, 'settings-sections', `Section title must be 1-${MAX_SECTION_TITLE} characters`);
    }
  });
  return ids;
}

function validActions(value) {
  return (
    Array.isArray(value) &&
    value.length >= 1 &&
    value.length <= MAX_ACTIONS &&
    value.every((action) => typeof action === 'string' && RBAC_ACTION.test(action))
  );
}

/** Returns a problem description, or undefined when the path is one of the plugin's own pages. */
function pathProblem(value, pluginId) {
  if (typeof value !== 'string') {
    return "must be a string inside the plugin's own routes";
  }
  if (value.length > MAX_URL || /\.\.|[%\\;]/.test(value) || CONTROL_CHARS.test(value)) {
    return `must be at most ${MAX_URL} characters without "..", "%", "\\", ";" or control characters`;
  }
  const own = [`/a/${pluginId}`, `/plugins/${pluginId}`].some(
    (prefix) => value.startsWith(prefix) && (value.length === prefix.length || '/?#'.includes(value[prefix.length]))
  );
  return own
    ? undefined
    : `must be /a/${pluginId} or /plugins/${pluginId} (then end, /, ? or #), got ${JSON.stringify(value)}`;
}

function lintPage(page, p, ctx) {
  const { add, pluginId, sectionIds, seen, isSafeIconName, isSafeResourceRef } = ctx;
  if (!isObject(page)) {
    add(p, 'pages-type', 'A page must be an object {id, title, path | resource}');
    return;
  }
  if (typeof page.id !== 'string' || !PAGE_ID.test(page.id)) {
    add(`${p}/id`, 'page-id', `Page id must match ${PAGE_ID}, got ${JSON.stringify(page.id)}`);
  } else if (seen.has(page.id)) {
    add(`${p}/id`, 'page-duplicate', `Duplicate page id "${page.id}"`);
  } else {
    seen.add(page.id);
  }
  if (typeof page.title !== 'string' || page.title.trim() === '') {
    add(`${p}/title`, 'page-title', 'A page needs a "title"');
  }
  lintDisplay(page, p, add, isSafeIconName);
  for (const [old, now] of [
    ['url', 'path'],
    ['requires', 'actions'],
  ]) {
    if (page[old] !== undefined) {
      add(`${p}/${old}`, 'page-renamed-field', `"${old}" is now "${now}"; the hub ignores "${old}"`);
    }
  }
  if ((page.path === undefined) === (page.resource === undefined)) {
    add(p, 'page-source', 'A page names exactly one of "path" and "resource"');
  } else if (page.path !== undefined) {
    const problem = pathProblem(page.path, pluginId);
    if (problem) {
      add(`${p}/path`, 'page-path', `path ${problem}`);
    }
  } else if (!isSafeResourceRef(page.resource)) {
    add(
      `${p}/resource`,
      'page-resource',
      `resource must be {group, version, resource, name} in Kubernetes name syntax, got ${JSON.stringify(page.resource)?.slice(0, 120)}`
    );
  } else if (page.resource.group !== pluginId && !page.resource.group.endsWith('.ext.grafana.app')) {
    add(
      `${p}/resource/group`,
      'page-resource-group',
      `group ${JSON.stringify(page.resource.group)} is not the plugin's own; the hub ignores the page (only core lists core groups)`
    );
  } else if (page.resource.group === pluginId && page.resource.resource === 'app' && !ctx.hasForm) {
    add(
      `${p}/resource`,
      'page-resource-form',
      'the page names the plugin\'s own settings object, which is the schema form; without "form": true the hub drops it'
    );
  }
  if (page.section !== undefined && (typeof page.section !== 'string' || !sectionIds.has(page.section))) {
    add(
      `${p}/section`,
      'page-section-unknown',
      `Section ${JSON.stringify(page.section)} is not declared in settings.sections`
    );
  }
  if (page.actions !== undefined && !validActions(page.actions)) {
    add(
      `${p}/actions`,
      'page-actions',
      `actions must be an array of 1-${MAX_ACTIONS} strings (any-of), matching ${RBAC_ACTION}; got ${JSON.stringify(page.actions)?.slice(0, 80)}`
    );
  }
  if (page.role !== undefined && !ROLES.includes(page.role)) {
    add(`${p}/role`, 'page-role', `role must be one of ${ROLES.join(', ')}, got ${JSON.stringify(page.role)}`);
  }
  if (page.env !== undefined && page.env !== 'cloud' && page.env !== 'onprem') {
    add(`${p}/env`, 'page-env', `env must be "cloud" or "onprem", got ${JSON.stringify(page.env)}`);
  }
  if (page.paths !== undefined) {
    if (!Array.isArray(page.paths)) {
      add(`${p}/paths`, 'page-paths', '"paths" must be an array of own-plugin paths');
    } else {
      if (page.paths.length > MAX_PAGE_PATHS) {
        add(`${p}/paths`, 'page-paths', `${page.paths.length} paths; at most ${MAX_PAGE_PATHS} are allowed`);
      }
      page.paths.forEach((entry, j) => {
        const problem = pathProblem(entry, pluginId);
        if (problem) {
          add(`${p}/paths/${j}`, 'page-paths', `path ${problem}`);
        }
      });
    }
  }
}

/**
 * The `settings` block of a plugin.json: where the app shows up in the settings hub. `schemaDoc` is the parsed
 * schema/v0alpha1.json next to it, undefined when there is none.
 */
function lintPluginSettings(json, schemaDoc, model) {
  const out = [];
  const add = (pointer, code, message) => out.push({ pointer, code, severity: CODES[code][0], message });
  const at = ptr('settings');
  const settings = json.settings;
  if (!isObject(settings) || json.type !== 'app' || typeof json.id !== 'string') {
    add(
      at,
      'settings-type',
      `"settings" must be an object in the plugin.json of an app plugin with an id (type ${JSON.stringify(json.type)})`
    );
    return out;
  }
  const groups = model.SETTINGS_GROUPS.map((g) => g.id);
  if (settings.group === undefined) {
    add(`${at}/group`, 'missing-group', 'settings.group is missing; the hub lists the plugin under Other apps');
  } else if (!groups.includes(settings.group)) {
    add(`${at}/group`, 'unknown-group', `Unknown group ${JSON.stringify(settings.group)}; known: ${groups.join(', ')}`);
  }
  lintDisplay(settings, at, add, model.isSafeIconName);
  if (settings.form !== undefined && typeof settings.form !== 'boolean') {
    add(`${at}/form`, 'form-type', `"form" must be a boolean, got ${JSON.stringify(settings.form)}`);
  }
  if (settings.form === true) {
    const properties = schemaDoc?.settings?.spec?.properties;
    if (!isObject(properties) || Object.keys(properties).length === 0) {
      add(
        `${at}/form`,
        'form-without-schema',
        schemaDoc === undefined
          ? '"form": true but there is no readable schema/v0alpha1.json next to plugin.json'
          : '"form": true but schema/v0alpha1.json declares no properties; there is nothing to render'
      );
    }
  }
  const sectionIds = lintSettingsSections(settings, at, add);
  if (settings.pages === undefined) {
    return out;
  }
  if (!Array.isArray(settings.pages)) {
    add(`${at}/pages`, 'pages-type', '"pages" must be an array');
    return out;
  }
  if (settings.pages.length > MAX_PAGES) {
    add(`${at}/pages`, 'too-many-pages', `${settings.pages.length} pages; at most ${MAX_PAGES} are allowed`);
  }
  const ctx = {
    hasForm: settings.form === true,
    add,
    pluginId: json.id,
    sectionIds,
    seen: new Set(),
    isSafeIconName: model.isSafeIconName,
    isSafeResourceRef: model.isSafeResourceRef,
  };
  settings.pages.forEach((page, i) => lintPage(page, `${at}/pages/${i}`, ctx));
  return out;
}

function lintDocument(doc, plugin) {
  const out = [];
  const add = (pointer, code, message) => out.push({ pointer, code, severity: CODES[code][0], message });

  if (!isObject(doc)) {
    add('', 'missing-spec', 'File must be a JSON object');
    return out;
  }
  if (doc.targetApiVersion !== 'v0alpha1') {
    add(
      ptr('targetApiVersion'),
      'api-version',
      `targetApiVersion must be "v0alpha1", got ${JSON.stringify(doc.targetApiVersion)}`
    );
  }
  const spec = doc.settings?.spec;
  if (!isObject(spec)) {
    add(ptr('settings', 'spec'), 'missing-spec', 'settings.spec must be an object (JSON Schema of jsonData)');
    return out;
  }

  const base = ptr('settings', 'spec');
  const secureValues = Array.isArray(doc.settings.secureValues) ? doc.settings.secureValues : [];
  const secureKeys = new Set(secureValues.map((s) => s?.key).filter((k) => typeof k === 'string'));
  const rootProps = isObject(spec.properties) ? spec.properties : {};
  const sectionIds = new Set(
    Array.isArray(spec['x-grafana-sections']) ? spec['x-grafana-sections'].map((s) => s?.id).filter(Boolean) : []
  );

  // Root annotations
  if (spec[PLACEMENT_ANNOTATION] !== undefined) {
    add(
      `${base}/${PLACEMENT_ANNOTATION}`,
      'placement-in-schema',
      `${PLACEMENT_ANNOTATION} is no longer read from the schema; placement lives in the "settings" block of plugin.json`
    );
  }
  if (spec.additionalProperties === undefined) {
    add(
      base,
      'additional-properties-unset',
      'additionalProperties is unset: the settings API keeps unknown jsonData keys without checking them'
    );
  }
  if (plugin !== undefined && plugin.json.type === 'app' && plugin.json.settings === undefined) {
    add(
      base,
      'schema-without-placement',
      `${path.relative(process.cwd(), plugin.file)} declares no "settings"; the hub does not list this form`
    );
  }

  // secureValues <-> writeOnly
  secureValues.forEach((entry, i) => {
    const key = entry?.key;
    if (typeof key !== 'string') {
      return;
    }
    const prop = rootProps[key];
    if (!isObject(prop)) {
      add(
        ptr('settings', 'secureValues', i, 'key'),
        'secure-not-writeonly',
        `secureValues key "${key}" has no property of that name`
      );
    } else if (prop.writeOnly !== true) {
      add(
        `${base}/properties/${esc(key)}`,
        'secure-not-writeonly',
        `"${key}" is in secureValues but the property is not writeOnly`
      );
    }
  });

  const checkAnnotations = (node, p, isRoot) => {
    for (const key of Object.keys(node)) {
      if (!key.startsWith('x-grafana-')) {
        continue;
      }
      const allowed = isRoot ? ROOT_ANNOTATIONS : FIELD_ANNOTATIONS;
      // A root placement annotation has its own finding with the way out
      if (allowed.includes(key) || (isRoot && key === PLACEMENT_ANNOTATION)) {
        continue;
      }
      if (ALL_ANNOTATIONS.includes(key)) {
        add(`${p}/${esc(key)}`, 'unknown-annotation', `${key} is only valid on the ${isRoot ? 'field' : 'root'} node`);
      } else {
        const hint = closest(key, allowed);
        add(
          `${p}/${esc(key)}`,
          'unknown-annotation',
          `Unknown annotation ${key}${hint ? `; did you mean ${hint}?` : ''}`
        );
      }
    }
  };

  const checkWhen = (fragment, p) => {
    if (!isObject(fragment)) {
      return;
    }
    const refs = new Map();
    if (Array.isArray(fragment.required)) {
      fragment.required.forEach((name) => typeof name === 'string' && refs.set(name, `${p}/required`));
    }
    if (isObject(fragment.properties)) {
      Object.keys(fragment.properties).forEach((name) => refs.set(name, `${p}/properties/${esc(name)}`));
    }
    for (const [name, at] of refs) {
      if (!(name in rootProps)) {
        add(at, 'when-unknown-property', `x-grafana-when references "${name}", which is not a root property`);
      }
    }
    checkWhen(fragment.not, `${p}/not`);
    for (const k of ['anyOf', 'allOf']) {
      if (Array.isArray(fragment[k])) {
        fragment[k].forEach((f, i) => checkWhen(f, `${p}/${k}/${i}`));
      }
    }
  };

  const checkOptionsFrom = (node, p) => {
    const source = node['x-grafana-options-from'];
    const sourcePath = isObject(source) ? source.path : undefined;
    if (
      typeof sourcePath !== 'string' ||
      sourcePath.length > MAX_URL ||
      !RESOURCE_PATH.test(sourcePath) ||
      sourcePath.startsWith('//') ||
      sourcePath.split('/').some((segment) => segment === '.' || segment === '..')
    ) {
      add(
        `${p}/path`,
        'options-from-path',
        `path must be a plain resource path such as "/clusters", got ${JSON.stringify(sourcePath)?.slice(0, 80)}`
      );
    }

    const type = typeof node.type === 'string' ? node.type : undefined;
    const items = type === 'array' && isObject(node.items) ? node.items : undefined;
    const choiceType = type === 'array' ? items?.type : type;
    const staticNode = items ?? node;
    const widget = node['x-grafana-widget'];
    let problem;
    if (node['x-grafana-escape'] !== undefined || node.writeOnly === true) {
      problem = 'does not apply to escape or secret fields';
    } else if (!['string', 'number', 'integer'].includes(choiceType)) {
      problem = `applies to strings, numbers and arrays of them, not ${type === 'array' ? `arrays of ${choiceType}` : type}`;
    } else if (staticNode.enum !== undefined || staticNode.oneOf !== undefined) {
      problem = 'replaces enum/oneOf; drop them (the server checks the type only)';
    } else if (type !== 'array' && widget !== undefined && widget !== 'select') {
      problem = `needs the select widget, got ${JSON.stringify(widget)}`;
    }
    if (problem) {
      add(p, 'options-from-widget', `x-grafana-options-from ${problem}`);
    }

    const params = isObject(source) ? source.params : undefined;
    if (params === undefined) {
      return;
    }
    if (!isObject(params) || Object.keys(params).length > MAX_OPTIONS_PARAMS) {
      add(`${p}/params`, 'options-from-param', `params must be an object of at most ${MAX_OPTIONS_PARAMS} entries`);
      return;
    }
    for (const [name, from] of Object.entries(params)) {
      const at = `${p}/params/${esc(name)}`;
      const prop = typeof from === 'string' && Object.hasOwn(rootProps, from) ? rootProps[from] : undefined;
      if (!OPTIONS_KEY.test(name)) {
        add(at, 'options-from-param', `Query parameter name ${JSON.stringify(name)} must match ${OPTIONS_KEY}`);
      } else if (!isObject(prop)) {
        add(at, 'options-from-param', `${JSON.stringify(from)} is not a root property`);
      } else if (prop.writeOnly === true || secureKeys.has(from)) {
        add(at, 'options-from-param', `"${from}" is a secret; secrets are never sent as query parameters`);
      } else if (typeof prop.type === 'string' && !['string', 'number', 'integer', 'boolean'].includes(prop.type)) {
        add(at, 'options-from-param', `"${from}" is of type ${prop.type}; only strings, numbers and booleans are sent`);
      }
    }
  };

  let propertyCount = 0;
  const checkNode = (node, p, { isRoot, isField, key, depthKey, inItems }) => {
    if (!isObject(node)) {
      return;
    }
    checkAnnotations(node, p, isRoot);
    if ('$ref' in node) {
      add(`${p}/$ref`, 'ref', '$ref is not supported');
    }
    if (Array.isArray(node.type)) {
      add(`${p}/type`, 'multi-type', `type must be a single string, got ${JSON.stringify(node.type)}`);
    }
    if (node.format === 'duration' && typeof node.type === 'string' && node.type !== 'string') {
      add(`${p}/format`, 'duration-type', `format "duration" on a ${node.type}`);
    }
    if (typeof node.pattern === 'string') {
      const re2 = findNonRe2(node.pattern);
      try {
        new RegExp(node.pattern, 'u');
      } catch (e) {
        add(`${p}/pattern`, 'pattern-invalid', `pattern does not compile: ${e.message}`);
      }
      if (re2) {
        add(`${p}/pattern`, 'pattern-re2', `pattern uses ${re2}, which RE2 does not support`);
      }
    }
    if (Array.isArray(node.oneOf)) {
      node.oneOf.forEach((entry, i) => {
        const ep = `${p}/oneOf/${i}`;
        if (!isObject(entry)) {
          add(ep, 'oneof-entry', 'oneOf entry must be an object {const, title}');
          return;
        }
        if (!['string', 'number'].includes(typeof entry.const)) {
          add(ep, 'oneof-entry', 'oneOf entry lacks a string/number "const"');
        }
        if (typeof entry.title !== 'string' || entry.title.trim() === '') {
          add(ep, 'oneof-entry', 'oneOf entry lacks a "title"');
        }
        for (const bad of ['default', 'type']) {
          if (bad in entry) {
            add(`${ep}/${bad}`, 'oneof-extra', `"${bad}" inside a oneOf entry`);
          }
        }
        if ('$ref' in entry) {
          add(`${ep}/$ref`, 'ref', '$ref is not supported');
        }
      });
    }

    if (typeof node.title === 'string' && node.title.length > MAX_TITLE) {
      add(`${p}/title`, 'long-title', `title has ${node.title.length} characters; keep it under ${MAX_TITLE}`);
    }
    if (typeof node.description === 'string' && node.description.length > MAX_DESCRIPTION) {
      add(
        `${p}/description`,
        'long-description',
        `description has ${node.description.length} characters; keep it under ${MAX_DESCRIPTION}`
      );
    }
    if (isField) {
      propertyCount++;
      if (node.writeOnly === true && !(depthKey !== undefined && secureKeys.has(key))) {
        add(`${p}/writeOnly`, 'secret-undeclared', `"${key}" is writeOnly but not listed in settings.secureValues`);
      }
      if (!inItems && (!isObject(node.properties) || node.type !== 'object')) {
        if (typeof node.title !== 'string' || node.title.trim() === '') {
          add(p, 'missing-title', `Field "${key}" has no title`);
        }
        const secureDescription = depthKey !== undefined && secureValues.find((s) => s?.key === key)?.description;
        if ((typeof node.description !== 'string' || node.description.trim() === '') && !secureDescription) {
          add(p, 'missing-description', `Field "${key}" has no description`);
        }
      }
      if ('x-grafana-section' in node && !sectionIds.has(node['x-grafana-section'])) {
        add(
          `${p}/x-grafana-section`,
          'unknown-section',
          `Section ${JSON.stringify(node['x-grafana-section'])} is not declared in x-grafana-sections`
        );
      }
      if (isObject(node['x-grafana-when'])) {
        checkWhen(node['x-grafana-when'].visible, `${p}/x-grafana-when/visible`);
      }
      if ('x-grafana-widget' in node) {
        const w = node['x-grafana-widget'];
        const type = typeof node.type === 'string' ? node.type : undefined;
        const hasOptions =
          Array.isArray(node.enum) ||
          Array.isArray(node.oneOf) ||
          Array.isArray(node.items?.enum) ||
          Array.isArray(node.items?.oneOf) ||
          (w === 'select' && node['x-grafana-options-from'] !== undefined);
        if (!WIDGETS.includes(w)) {
          const hint = typeof w === 'string' ? closest(w, WIDGETS) : undefined;
          add(
            `${p}/x-grafana-widget`,
            'widget-unknown',
            `Unknown widget ${JSON.stringify(w)}${hint ? `; did you mean ${hint}?` : ''}`
          );
        } else if (type && WIDGETS_BY_TYPE[type] && !WIDGETS_BY_TYPE[type].includes(w)) {
          add(
            `${p}/x-grafana-widget`,
            'widget-type',
            `Widget ${w} does not apply to a ${type}; use one of: ${WIDGETS_BY_TYPE[type].join(', ') || 'none (arrays pick their widget from items)'}`
          );
        } else if ((w === 'select' || w === 'radio') && !hasOptions) {
          add(
            `${p}/x-grafana-widget`,
            'widget-type',
            `Widget ${w} needs enum or oneOf${w === 'select' ? ' or x-grafana-options-from' : ''}`
          );
        } else if (w === 'slider' && (typeof node.minimum !== 'number' || typeof node.maximum !== 'number')) {
          add(`${p}/x-grafana-widget`, 'widget-type', 'Widget slider needs minimum and maximum');
        } else if (w === 'secret' && node.writeOnly !== true) {
          add(`${p}/x-grafana-widget`, 'widget-type', 'Widget secret needs writeOnly: true and a secureValues entry');
        }
      }
      const action = node['x-grafana-action'];
      if (action !== undefined) {
        const reqPath = isObject(action) && isObject(action.request) ? action.request.path : undefined;
        if (
          typeof reqPath !== 'string' ||
          !reqPath.startsWith('/') ||
          reqPath.length > MAX_URL ||
          /\.\.|[%;]/.test(reqPath)
        ) {
          add(
            `${p}/x-grafana-action/request/path`,
            'action-path',
            `request.path must start with "/", have at most ${MAX_URL} characters and no "..", "%" or ";", got ${JSON.stringify(reqPath)?.slice(0, 80)}`
          );
        }
      }
      if (node['x-grafana-options-from'] !== undefined) {
        checkOptionsFrom(node, `${p}/x-grafana-options-from`);
      }
      const escape = node['x-grafana-escape'];
      if (escape !== undefined) {
        const component = isObject(escape) ? escape.component : undefined;
        if (typeof component !== 'string' || !ESCAPE_COMPONENT.test(component)) {
          add(
            `${p}/x-grafana-escape/component`,
            'escape-component',
            `component must look like "<pluginId>/<id>", got ${JSON.stringify(component)}`
          );
        }
      }
    }

    // Children
    if (isObject(node.properties)) {
      for (const [name, child] of Object.entries(node.properties)) {
        checkNode(child, `${p}/properties/${esc(name)}`, {
          isRoot: false,
          isField: true,
          key: name,
          depthKey: isRoot ? name : undefined,
          inItems,
        });
      }
    }
    for (const sub of ['items', 'additionalProperties']) {
      if (isObject(node[sub])) {
        checkNode(node[sub], `${p}/${sub}`, {
          isRoot: false,
          isField: false,
          key,
          inItems: inItems || sub === 'items',
        });
      }
    }
  };

  checkNode(spec, base, { isRoot: true, isField: false });
  if (propertyCount > MAX_PROPERTIES) {
    add(base, 'too-many-properties', `${propertyCount} properties; at most ${MAX_PROPERTIES} are allowed`);
  }
  return out;
}

// ---------------------------------------------------------------------------------------------
// Files
// ---------------------------------------------------------------------------------------------

/** The plugin.json next to or up to two levels above `file`, parsed; undefined when there is none or it is broken. */
function readPlugin(file) {
  let dir = path.dirname(path.resolve(file));
  for (let i = 0; i < 3; i++) {
    const candidate = path.join(dir, 'plugin.json');
    if (fs.existsSync(candidate)) {
      try {
        const json = JSON.parse(fs.readFileSync(candidate, 'utf8'));
        if (isObject(json) && typeof json.id === 'string') {
          return { file: candidate, json };
        }
      } catch {
        // A broken plugin.json is reported when it is linted itself
      }
    }
    dir = path.dirname(dir);
  }
  return undefined;
}

const isSchemaFile = (p) => path.basename(p) === 'v0alpha1.json' && path.basename(path.dirname(p)) === 'schema';

export function collectFiles(inputs) {
  const files = [];
  const walk = (p) => {
    const stat = fs.statSync(p);
    if (stat.isDirectory()) {
      for (const entry of fs.readdirSync(p).sort()) {
        if (entry !== 'node_modules' && entry !== '.git') {
          walk(path.join(p, entry));
        }
      }
    } else if (isSchemaFile(p) || path.basename(p) === 'plugin.json') {
      files.push(p);
    }
  };
  for (const input of inputs) {
    if (fs.statSync(input).isDirectory()) {
      walk(input);
    } else {
      files.push(input);
    }
  }
  return files;
}

/** Iterative on purpose: the input may be deep enough to overflow the stack. */
function exceedsDepth(root, max) {
  const stack = [[root, 1]];
  while (stack.length > 0) {
    const [value, depth] = stack.pop();
    if (typeof value !== 'object' || value === null) {
      continue;
    }
    if (depth > max) {
      return true;
    }
    for (const child of Object.values(value)) {
      stack.push([child, depth + 1]);
    }
  }
  return false;
}

export async function lintFile(file) {
  try {
    return await (path.basename(file) === 'plugin.json' ? lintPluginFile(file) : lintSchemaFile(file));
  } catch (e) {
    const code = e instanceof RangeError ? 'schema-too-deep' : 'parser';
    return [{ file, pointer: '', severity: 'error', code, message: `linter failed: ${e.message}` }];
  }
}

function readJson(file) {
  try {
    return { doc: JSON.parse(fs.readFileSync(file, 'utf8')) };
  } catch (e) {
    const code = e instanceof RangeError ? 'schema-too-deep' : 'json-parse';
    return { findings: [{ file, pointer: '', severity: 'error', code, message: e.message }] };
  }
}

async function lintPluginFile(file) {
  const { doc, findings } = readJson(file);
  if (findings) {
    return findings;
  }
  // Plugins that do not take part in the hub have nothing to lint
  if (!isObject(doc) || doc.settings === undefined) {
    return [];
  }
  const schemaFile = path.join(path.dirname(file), 'schema', 'v0alpha1.json');
  const schemaDoc = fs.existsSync(schemaFile) ? readJson(schemaFile).doc : undefined;
  const own = lintPluginSettings(doc, schemaDoc, await loadModel());
  return own.map((f) => ({ file, ...f }));
}

async function lintSchemaFile(file) {
  const { parseSettingsSchema } = await loadModel();
  const read = readJson(file);
  if (read.findings) {
    return read.findings;
  }
  const doc = read.doc;
  if (exceedsDepth(doc, MAX_DEPTH)) {
    return [
      { file, pointer: '', severity: 'error', code: 'schema-too-deep', message: `Nesting exceeds ${MAX_DEPTH} levels` },
    ];
  }
  const plugin = readPlugin(file);
  const own = lintDocument(doc, plugin);
  const findings = [...own];

  if (isObject(doc?.settings?.spec)) {
    const pluginId = plugin?.json.id ?? 'lint-plugin';
    try {
      const model = parseSettingsSchema({
        kind: 'SettingsSchema',
        metadata: { name: pluginId },
        spec: { pluginId, settings: doc.settings },
      });
      for (const issue of model.issues) {
        const pointer = modelPathToPointer(issue.path);
        // The model repeats what a dedicated check already reported at the same place.
        if (own.some((f) => f.severity === 'error' && (f.pointer === pointer || f.pointer.startsWith(`${pointer}/`)))) {
          continue;
        }
        findings.push({ pointer, code: 'parser', severity: CODES.parser[0], message: issue.message });
      }
    } catch (e) {
      findings.push({
        pointer: '',
        code: 'parser',
        severity: 'error',
        message: `parseSettingsSchema threw: ${e.message}`,
      });
    }
  }
  return findings.map((f) => ({ file, ...f }));
}

export async function lintPaths(inputs, { strict = false } = {}) {
  const files = collectFiles(inputs);
  const findings = [];
  for (const file of files) {
    findings.push(...(await lintFile(file)));
  }
  if (strict) {
    for (const f of findings) {
      f.severity = 'error';
    }
  }
  return { files, findings, errors: findings.filter((f) => f.severity === 'error').length };
}

function format(findings, color) {
  const paint = (code, s) => (color ? `\u001b[${code}m${s}\u001b[0m` : s);
  return findings
    .map((f) => {
      const sev = f.severity === 'error' ? paint('31', 'error') : paint('33', 'warning');
      return `${f.file}:${f.pointer || '/'} ${sev} ${paint('2', f.code)} ${f.message}`;
    })
    .join('\n');
}

export async function run(argv, stdout = process.stdout, stderr = process.stderr) {
  const flags = argv.filter((a) => a.startsWith('--'));
  const inputs = argv.filter((a) => !a.startsWith('--'));
  const unknown = flags.filter((f) => !['--json', '--strict', '--help'].includes(f));
  if (flags.includes('--help') || inputs.length === 0 || unknown.length > 0) {
    stderr.write(
      `${unknown.length ? `Unknown flag ${unknown[0]}\n` : ''}Usage: lint-schema.mjs [--json] [--strict] <file-or-dir>...\n` +
        '  Directories are searched for schema/v0alpha1.json. --strict turns warnings into errors.\n'
    );
    return flags.includes('--help') && unknown.length === 0 ? 0 : 2;
  }
  for (const input of inputs) {
    if (!fs.existsSync(input)) {
      stderr.write(`No such file or directory: ${input}\n`);
      return 2;
    }
  }
  const { files, findings, errors } = await lintPaths(inputs, { strict: flags.includes('--strict') });
  if (flags.includes('--json')) {
    stdout.write(`${JSON.stringify(findings, null, 2)}\n`);
  } else {
    const color = Boolean(stdout.isTTY) && !process.env.NO_COLOR;
    if (findings.length > 0) {
      stdout.write(`${format(findings, color)}\n`);
    }
    stdout.write(`${files.length} file(s), ${errors} error(s), ${findings.length - errors} warning(s)\n`);
  }
  return errors > 0 ? 1 : 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  run(process.argv.slice(2)).then(
    (code) => process.exit(code),
    (e) => {
      console.error(e);
      process.exit(2);
    }
  );
}
