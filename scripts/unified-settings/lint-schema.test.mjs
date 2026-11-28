import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { CODES, findNonRe2, lintPaths } from './lint-schema.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const fixtures = path.join(here, 'fixtures');
const cli = path.join(here, 'lint-schema.mjs');

const valid = JSON.parse(fs.readFileSync(path.join(fixtures, 'valid/schema/v0alpha1.json'), 'utf8'));
const validPlugin = JSON.parse(fs.readFileSync(path.join(fixtures, 'valid/plugin.json'), 'utf8'));

/**
 * Writes mutated copies of the valid fixture (plugin.json and schema/v0alpha1.json) to a temp dir and lints it.
 * `schema: null` leaves the schema file out.
 */
async function lintPlugin({ schema = () => {}, plugin = () => {} } = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-'));
  try {
    const pluginJson = structuredClone(validPlugin);
    plugin(pluginJson);
    fs.writeFileSync(path.join(dir, 'plugin.json'), JSON.stringify(pluginJson));
    if (schema !== null) {
      fs.mkdirSync(path.join(dir, 'schema'));
      const doc = structuredClone(valid);
      schema(doc);
      fs.writeFileSync(path.join(dir, 'schema/v0alpha1.json'), JSON.stringify(doc));
    }
    return (await lintPaths([dir])).findings;
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

const lintMutation = (schema) => lintPlugin({ schema });
const lintSettings = (mutate) => lintPlugin({ plugin: (p) => mutate(p.settings, p) });
const codesOf = (findings) => findings.map((f) => f.code);

const page = (over = {}) => ({ id: 'home', title: 'Home', path: '/a/acme-demo-app/home', ...over });
const resource = { group: 'acme-demo-app', version: 'v0alpha1', resource: 'app', name: 'instance' };

const props = (doc) => doc.settings.spec.properties;

test('the valid fixture is clean', async () => {
  const { findings, errors, files } = await lintPaths([path.join(fixtures, 'valid')]);
  assert.deepEqual(findings, []);
  assert.equal(errors, 0);
  assert.equal(files.length, 2);
});

const schemaMutations = {
  'api-version': (d) => (d.targetApiVersion = 'v1'),
  'missing-spec': (d) => delete d.settings.spec,
  'placement-in-schema': (d) => (d.settings.spec['x-grafana-settings'] = { group: 'apps' }),
  'additional-properties-unset': (d) => delete d.settings.spec.additionalProperties,
  ref: (d) => (props(d).url.$ref = '#/x'),
  'multi-type': (d) => (props(d).url.type = ['string', 'null']),
  'oneof-entry': (d) => delete props(d).mode.oneOf[0].title,
  'oneof-extra': (d) => (props(d).mode.oneOf[0].default = 'fast'),
  'secret-undeclared': (d) => (props(d).url.writeOnly = true),
  'secure-not-writeonly': (d) => delete props(d).apiKey.writeOnly,
  'unknown-annotation': (d) => (props(d).url['x-grafana-widgt'] = 'text'),
  'unknown-section': (d) => (props(d).url['x-grafana-section'] = 'nope'),
  'when-unknown-property': (d) => (props(d).timeout['x-grafana-when'].visible.properties.ghost = { const: 1 }),
  'widget-unknown': (d) => (props(d).url['x-grafana-widget'] = 'fancy'),
  'widget-type': (d) => (props(d).url['x-grafana-widget'] = 'slider'),
  'action-path': (d) => (props(d).url['x-grafana-action'].request.path = 'health/../x'),
  'options-from-path': (d) => (props(d).cluster['x-grafana-options-from'].path = '/a/../b'),
  'options-from-param': (d) => (props(d).cluster['x-grafana-options-from'].params = { region: 'ghost' }),
  'options-from-widget': (d) => (props(d).cluster['x-grafana-widget'] = 'radio'),
  'escape-component': (d) => (props(d).editor['x-grafana-escape'].component = 'editor'),
  'duration-type': (d) => (props(d).rate.format = 'duration'),
  'pattern-re2': (d) => (props(d).url.pattern = '^(?!http)'),
  'pattern-invalid': (d) => (props(d).url.pattern = '[a-'),
  'too-many-properties': (d) => {
    for (let i = 0; i < 1001; i++) {
      props(d)[`k${i}`] = { type: 'string', title: 'K', description: 'd' };
    }
  },
  'long-title': (d) => (props(d).url.title = 'x'.repeat(201)),
  'long-description': (d) => (props(d).url.description = 'x'.repeat(2001)),
  'missing-title': (d) => delete props(d).url.title,
  'missing-description': (d) => delete props(d).url.description,
};

for (const [code, mutate] of Object.entries(schemaMutations)) {
  test(`schema: reports ${code}`, async () => {
    const findings = await lintMutation(mutate);
    assert.ok(codesOf(findings).includes(code), `expected ${code}, got ${JSON.stringify(codesOf(findings))}`);
  });
}

const settingsMutations = {
  'settings-type': (_s, p) => (p.type = 'datasource'),
  'settings-field-type': (s) => (s.weight = 'heavy'),
  'missing-group': (s) => delete s.group,
  'unknown-group': (s) => (s.group = 'misc'),
  'icon-unknown': (s) => (s.icon = '__proto__'),
  'form-type': (s) => (s.form = 'yes'),
  'too-many-pages': (s) => (s.pages = Array.from({ length: 101 }, (_, i) => page({ id: `p${i}` }))),
  'pages-type': (s) => (s.pages = {}),
  'page-id': (s) => (s.pages = [page({ id: 'Bad Id' })]),
  'page-duplicate': (s) => (s.pages = [page(), page()]),
  'page-title': (s) => (s.pages = [page({ title: '' })]),
  'page-renamed-field': (s) => (s.pages = [page({ requires: 'x:read' })]),
  'page-source': (s) => (s.pages = [page({ resource })]),
  'page-path': (s) => (s.pages = [page({ path: '/a/acme-demo-app-evil' })]),
  'page-resource': (s) => (s.pages = [{ id: 'r', title: 'R', resource: { ...resource, name: '../x' } }]),
  'page-resource-form': (s) => {
    s.form = false;
    s.pages = [{ id: 'r', title: 'R', resource }];
  },
  'page-resource-group': (s) =>
    (s.pages = [{ id: 'r', title: 'R', resource: { ...resource, group: 'preferences.grafana.app' } }]),
  'settings-sections': (s) => (s.sections = [{ id: 'Bad', title: 'x' }]),
  'settings-section-duplicate': (s) =>
    (s.sections = [
      { id: 'a', title: 'A' },
      { id: 'a', title: 'B' },
    ]),
  'page-section-unknown': (s) => (s.pages = [page({ section: 'nope' })]),
  'page-actions': (s) => (s.pages = [page({ actions: 'x:read' })]),
  'page-role': (s) => (s.pages = [page({ role: 'Owner' })]),
  'page-env': (s) => (s.pages = [page({ env: 'both' })]),
  'page-paths': (s) => (s.pages = [page({ paths: 'x' })]),
  'long-title': (s) => (s.title = 'x'.repeat(201)),
  'long-description': (s) => (s.pages = [page({ description: 'x'.repeat(2001) })]),
};

for (const [code, mutate] of Object.entries(settingsMutations)) {
  test(`plugin.json: reports ${code}`, async () => {
    const findings = await lintSettings(mutate);
    assert.ok(codesOf(findings).includes(code), `expected ${code}, got ${JSON.stringify(codesOf(findings))}`);
    assert.ok(findings.filter((f) => f.code === code).every((f) => f.file.endsWith('plugin.json')));
  });
}

test('every code is exercised by a test above', () => {
  const covered = new Set([
    ...Object.keys(schemaMutations),
    ...Object.keys(settingsMutations),
    'json-parse',
    'parser',
    'schema-too-deep',
    'form-without-schema',
    'schema-without-placement',
  ]);
  assert.deepEqual(
    Object.keys(CODES).filter((code) => !covered.has(code)),
    []
  );
});

test('form: true needs a schema with properties next to plugin.json', async () => {
  const missing = await lintPlugin({ schema: null });
  assert.deepEqual(
    missing.map((f) => [f.code, f.pointer]),
    [['form-without-schema', '/settings/form']]
  );
  const empty = await lintMutation((d) => (d.settings.spec.properties = {}));
  assert.ok(codesOf(empty).includes('form-without-schema'));
  // A plugin that lists only pages needs no schema (its own settings object is the form's, so it lists that no more)
  assert.deepEqual(
    await lintPlugin({
      schema: null,
      plugin: (p) => {
        p.settings.form = false;
        p.settings.pages = p.settings.pages.filter((page) => page.resource?.resource !== 'app');
      },
    }),
    []
  );
});

test('a schema whose plugin.json declares no settings is not listed, and says so', async () => {
  const findings = await lintPlugin({ plugin: (p) => delete p.settings });
  assert.deepEqual(
    findings.map((f) => [f.code, f.severity, f.pointer]),
    [['schema-without-placement', 'warning', '/settings/spec']]
  );
});

test('the placement annotation in the schema points to plugin.json', async () => {
  const findings = await lintMutation((d) => (d.settings.spec['x-grafana-settings'] = { group: 'apps', pages: [] }));
  const finding = findings.find((f) => f.code === 'placement-in-schema');
  assert.equal(finding.pointer, '/settings/spec/x-grafana-settings');
  assert.equal(finding.severity, 'error');
  assert.match(CODES['placement-in-schema'][1], /plugin\.json/);
  // Reported once, not again as an unknown annotation
  assert.equal(findings.filter((f) => f.pointer === finding.pointer).length, 1);
});

test('the planted-error fixtures report every code, with JSON pointers', async () => {
  const { findings } = await lintPaths([path.join(fixtures, 'invalid')]);
  const codes = new Set(codesOf(findings));
  for (const code of [
    'api-version',
    'placement-in-schema',
    'unknown-group',
    'page-renamed-field',
    'page-source',
    'page-path',
    'page-resource',
    'page-resource-group',
    'secure-not-writeonly',
    'unknown-annotation',
    'ref',
    'multi-type',
    'oneof-entry',
    'oneof-extra',
    'secret-undeclared',
    'unknown-section',
    'when-unknown-property',
    'widget-type',
    'widget-unknown',
    'action-path',
    'escape-component',
    'duration-type',
    'pattern-re2',
    'pattern-invalid',
    'missing-title',
    'missing-description',
  ]) {
    assert.ok(codes.has(code), `missing ${code}`);
  }
  const ref = findings.find((f) => f.code === 'ref');
  assert.equal(ref.pointer, '/settings/spec/properties/ref/$ref');
  assert.equal(findings.find((f) => f.code === 'unknown-group').pointer, '/settings/group');
  assert.match(findings.find((f) => f.code === 'unknown-annotation').message, /did you mean x-grafana-sections/);
});

test('reports json-parse for malformed JSON', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-bad-'));
  try {
    fs.mkdirSync(path.join(dir, 'schema'));
    fs.writeFileSync(path.join(dir, 'schema/v0alpha1.json'), '{ "settings": { "spec": {}, }');
    fs.writeFileSync(path.join(dir, 'plugin.json'), '{ "id": ');
    const { findings, errors } = await lintPaths([dir]);
    assert.deepEqual(codesOf(findings), ['json-parse', 'json-parse']);
    assert.equal(errors, 2);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('parser issues are surfaced', async () => {
  const findings = await lintMutation((d) => (props(d).rate.default = 'many'));
  assert.ok(findings.some((f) => f.code === 'parser' && f.pointer.endsWith('/properties/rate')));
});

test('pages: own routes and well-formed resources are accepted', async () => {
  const ok = await lintSettings((s) => {
    s.pages = [
      page(),
      page({ id: 'a_2', path: '/plugins/acme-demo-app' }),
      page({ id: 'q', path: '/a/acme-demo-app?x=1' }),
      page({ id: 'h', path: '/a/acme-demo-app#top' }),
      { id: 'own', title: 'Own', resource },
      { id: 'ext', title: 'Ext', resource: { ...resource, group: 'demo.ext.grafana.app', resource: 'rules' } },
    ];
  });
  assert.deepEqual(ok, []);
});

test('a page without path or resource, or with both, is an error', async () => {
  for (const bad of [{ id: 'x', title: 'X' }, page({ resource })]) {
    assert.ok(codesOf(await lintSettings((s) => (s.pages = [bad]))).includes('page-source'), JSON.stringify(bad));
  }
});

test('page resources name the plugin settings API group or an extension group, never a core or foreign one', async () => {
  const groupCodes = async (group) =>
    codesOf(await lintSettings((s) => (s.pages = [{ id: 'r', title: 'R', resource: { ...resource, group } }])));
  assert.deepEqual(await groupCodes('acme-demo-app'), []);
  assert.deepEqual(await groupCodes('demo.ext.grafana.app'), []);
  for (const bad of ['preferences.grafana.app', 'iam.grafana.app', 'acme-other-app', 'ext.grafana.app']) {
    assert.deepEqual(await groupCodes(bad), ['page-resource-group'], bad);
  }
});

test('page resources reject anything outside Kubernetes name syntax', async () => {
  for (const bad of [
    { ...resource, group: 'Acme' },
    { ...resource, version: '1' },
    { ...resource, resource: 'app/instance' },
    { ...resource, name: '..' },
    { ...resource, name: 'a%2f' },
    { group: 'g', version: 'v1' },
    'acme-demo-app/app/instance',
  ]) {
    const findings = await lintSettings((s) => (s.pages = [{ id: 'r', title: 'R', resource: bad }]));
    assert.ok(codesOf(findings).includes('page-resource'), JSON.stringify(bad));
  }
});

test('a secureValues key whose property is missing entirely is an error', async () => {
  const findings = await lintMutation((d) => delete props(d).apiKey);
  const f = findings.find((x) => x.code === 'secure-not-writeonly');
  assert.equal(f?.severity, 'error');
  assert.match(f.message, /no property/);
});

test('page paths reject traversal, encoding, separators, control chars and long paths', async () => {
  for (const p of [
    '/a/acme-demo-app/../../admin',
    '/a/acme-demo-app/%2e%2e/x',
    '/a/acme-demo-app\\x',
    '/a/acme-demo-app;x',
    '/a/acme-demo-app/\u0007',
    `/a/acme-demo-app/${'x'.repeat(512)}`,
  ]) {
    const findings = await lintSettings((s) => (s.pages = [page({ path: p })]));
    assert.ok(codesOf(findings).includes('page-path'), JSON.stringify(p));
  }
});

test('action paths reject ; % and long paths', async () => {
  for (const p of ['/a;b', '/a%2e', `/${'x'.repeat(512)}`]) {
    const findings = await lintMutation((d) => (props(d).url['x-grafana-action'].request.path = p));
    assert.ok(codesOf(findings).includes('action-path'), p);
  }
});

test('options-from: paths follow the action rules', async () => {
  for (const p of ['clusters', '/a/../b', '/a?x=1', '/a#top', '/a%2e', '//evil.example', `/${'x'.repeat(512)}`]) {
    const findings = await lintMutation((d) => (props(d).cluster['x-grafana-options-from'].path = p));
    assert.ok(codesOf(findings).includes('options-from-path'), p);
  }
});

test('options-from: params read declared, non-secret, scalar root properties', async () => {
  const paramCodes = async (params) =>
    codesOf(await lintMutation((d) => (props(d).cluster['x-grafana-options-from'].params = params)));
  assert.deepEqual(await paramCodes({ mode: 'mode', rate: 'rate' }), []);
  for (const params of [
    { region: 'ghost' },
    { key: 'apiKey' },
    { tags: 'tags' },
    { 'bad name': 'mode' },
    { m: 'constructor' },
    { m: 1 },
    ['mode'],
    Object.fromEntries(Array.from({ length: 11 }, (_, i) => [`p${i}`, 'mode'])),
  ]) {
    assert.ok((await paramCodes(params)).includes('options-from-param'), JSON.stringify(params));
  }
});

test('options-from: fits selects and multi-selects without static choices', async () => {
  const widgetCodes = async (mutate) =>
    codesOf(
      await lintMutation((d) => {
        props(d).choice = {
          type: 'string',
          title: 'Choice',
          description: 'A choice',
          'x-grafana-options-from': { path: '/choices' },
        };
        mutate(props(d).choice);
      })
    );
  // No widget, the select widget (no enum needed), numbers and arrays of numbers are fine
  assert.deepEqual(await widgetCodes(() => {}), []);
  assert.deepEqual(await widgetCodes((c) => (c['x-grafana-widget'] = 'select')), []);
  assert.deepEqual(await widgetCodes((c) => (c.type = 'integer')), []);
  assert.deepEqual(
    await widgetCodes((c) => {
      c.type = 'array';
      c.items = { type: 'number' };
    }),
    []
  );
  for (const mutate of [
    (c) => (c['x-grafana-widget'] = 'text'),
    (c) => (c.type = 'boolean'),
    (c) => (c.enum = ['a']),
    (c) => {
      c.type = 'array';
      c.items = { type: 'string', enum: ['a'] };
    },
    (c) => {
      c.type = 'object';
      c['x-grafana-escape'] = { component: 'acme-demo-app/editor' };
    },
  ]) {
    assert.ok((await widgetCodes(mutate)).includes('options-from-widget'), String(mutate));
  }
});

test('options-from: the parser does not repeat what the linter reported', async () => {
  const findings = await lintMutation((d) => (props(d).cluster['x-grafana-options-from'].path = '/a?x'));
  assert.deepEqual(
    findings.filter((f) => f.pointer.includes('/properties/cluster')).map((f) => f.code),
    ['options-from-path']
  );
  // Item keys are only checked by the parser
  const keys = await lintMutation((d) => (props(d).cluster['x-grafana-options-from'].label = ''));
  assert.ok(keys.some((f) => f.code === 'parser' && /label must name a key/.test(f.message)));
});

test('deep nesting is reported, not thrown, and does not stop the run', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-deep-'));
  try {
    for (const [name, depth] of [
      ['deep', 5000],
      ['deeper', 200000],
    ]) {
      fs.mkdirSync(path.join(dir, name, 'schema'), { recursive: true });
      const nested = '{"properties":'.repeat(depth) + '{}' + '}'.repeat(depth);
      fs.writeFileSync(
        path.join(dir, name, 'schema/v0alpha1.json'),
        `{"targetApiVersion":"v0alpha1","settings":{"spec":${nested}}}`
      );
    }
    fs.mkdirSync(path.join(dir, 'z', 'schema'), { recursive: true });
    fs.copyFileSync(path.join(fixtures, 'valid/schema/v0alpha1.json'), path.join(dir, 'z/schema/v0alpha1.json'));
    const { findings, files } = await lintPaths([dir]);
    assert.equal(files.length, 3);
    assert.equal(findings.filter((f) => f.code === 'schema-too-deep').length, 2);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('the README code table matches CODES', () => {
  const readme = fs.readFileSync(path.join(here, '../../public/app/features/unified-settings/README.md'), 'utf8');
  const section = readme.slice(readme.indexOf('## Linting your schema'));
  const documented = new Map(
    [...section.matchAll(/^\|\s*`([a-z0-9-]+)`\s*\|\s*(error|warning)\s*\|/gm)].map((m) => [m[1], m[2]])
  );
  const declared = new Map(Object.entries(CODES).map(([code, [severity]]) => [code, severity]));
  assert.deepEqual([...documented].sort(), [...declared].sort());
});

test('settings sections: limits, titles and page references', async () => {
  const codes = async (mutate) => codesOf(await lintSettings(mutate));
  const sections = (n) => Array.from({ length: n }, (_, i) => ({ id: `s${i}`, title: `S${i}` }));
  assert.ok((await codes((s) => (s.sections = sections(11)))).includes('settings-sections'));
  assert.ok((await codes((s) => (s.sections = [{ id: 'a', title: 'x'.repeat(101) }]))).includes('settings-sections'));
  assert.ok((await codes((s) => (s.sections = [{ id: 'a', title: ' ' }]))).includes('settings-sections'));
  assert.ok((await codes((s) => (s.sections = 'x'))).includes('settings-sections'));
  // A page section with no sections declared at all is unknown.
  assert.ok(
    (
      await codes((s) => {
        delete s.sections;
        s.pages = [page({ section: 'a' })];
      })
    ).includes('page-section-unknown')
  );
  // Valid combination, and exactly 100 pages / 10 sections are fine.
  const ok = await lintSettings((s) => {
    Object.assign(s, {
      sections: sections(10),
      pages: Array.from({ length: 100 }, (_, i) =>
        page({
          id: `p${i}`,
          section: 's3',
          actions: ['plugins:write'],
          role: 'Editor',
          env: i % 2 ? 'cloud' : 'onprem',
        })
      ),
    });
  });
  assert.deepEqual(ok, []);
});

test('page actions: an any-of array of up to 5', async () => {
  const actionCodes = async (actions) => codesOf(await lintSettings((s) => (s.pages = [page({ actions })])));
  assert.deepEqual(await actionCodes(['plugins:write']), []);
  assert.deepEqual(await actionCodes(['plugins:write', 'a.b:c-d']), []);
  assert.deepEqual(await actionCodes(['a', 'b', 'c', 'd', 'e']), []);
  for (const bad of [
    ['a', 'b', 'c', 'd', 'e', 'f'],
    [],
    ['ok', 'has space'],
    ['ok', 3],
    'plugins:write',
    5,
    {},
    ['x'.repeat(101)],
  ]) {
    assert.ok((await actionCodes(bad)).includes('page-actions'), JSON.stringify(bad));
  }
});

test('page paths: up to 5 own-plugin paths', async () => {
  const pathCodes = async (paths) => codesOf(await lintSettings((s) => (s.pages = [page({ paths })])));
  assert.deepEqual(await pathCodes(['/a/acme-demo-app/x', '/plugins/acme-demo-app?y=1']), []);
  assert.deepEqual(await pathCodes(Array.from({ length: 5 }, () => '/a/acme-demo-app')), []);
  for (const bad of [
    'nope',
    Array.from({ length: 6 }, () => '/a/acme-demo-app'),
    ['/a/other-app/x'],
    ['/a/acme-demo-app/../x'],
    [5],
  ]) {
    assert.ok((await pathCodes(bad)).includes('page-paths'), JSON.stringify(bad));
  }
});

test('plugin.json files that declare no settings are skipped', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-nosettings-'));
  try {
    fs.writeFileSync(path.join(dir, 'plugin.json'), JSON.stringify({ type: 'datasource', id: 'acme-datasource' }));
    const { findings } = await lintPaths([dir]);
    assert.deepEqual(findings, []);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('findNonRe2', () => {
  assert.equal(findNonRe2('^[a-z]+(?:x|y)\\d$'), undefined);
  assert.equal(findNonRe2('[(?=]'), undefined);
  assert.equal(findNonRe2('\\\\1'), undefined);
  assert.match(findNonRe2('(?<=a)b'), /lookbehind/);
  assert.match(findNonRe2('(a)\\1'), /backreference/);
});

test('cli: exit codes, --strict and --json', () => {
  const run = (...args) => spawnSync(process.execPath, [cli, ...args], { encoding: 'utf8' });

  const bad = run(path.join(fixtures, 'invalid'));
  assert.equal(bad.status, 1);
  assert.match(bad.stdout, /schema\/v0alpha1\.json:\/settings\/spec\/properties\/ref\/\$ref error ref /);
  assert.match(bad.stdout, /plugin\.json:\/settings\/group error unknown-group /);
  assert.doesNotMatch(bad.stdout, /\u001b\[/);

  const good = run(path.join(fixtures, 'valid'));
  assert.equal(good.status, 0);

  const warnDir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-warn-'));
  try {
    fs.mkdirSync(path.join(warnDir, 'schema'));
    fs.copyFileSync(path.join(fixtures, 'valid/plugin.json'), path.join(warnDir, 'plugin.json'));
    const doc = structuredClone(valid);
    delete doc.settings.spec.properties.url.description;
    fs.writeFileSync(path.join(warnDir, 'schema/v0alpha1.json'), JSON.stringify(doc));
    assert.equal(run(warnDir).status, 0);
    assert.equal(run('--strict', warnDir).status, 1);
    const json = JSON.parse(run('--json', warnDir).stdout);
    assert.equal(json[0].code, 'missing-description');
    assert.equal(json[0].severity, 'warning');
  } finally {
    fs.rmSync(warnDir, { recursive: true, force: true });
  }

  assert.equal(run().status, 2);
});
