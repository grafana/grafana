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

/** Writes a mutated copy of the valid fixture to a temp dir and lints it. */
async function lintMutation(mutate) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-'));
  try {
    fs.mkdirSync(path.join(dir, 'schema'));
    fs.copyFileSync(path.join(fixtures, 'valid/plugin.json'), path.join(dir, 'plugin.json'));
    const doc = structuredClone(valid);
    mutate(doc);
    fs.writeFileSync(path.join(dir, 'schema/v0alpha1.json'), JSON.stringify(doc));
    return (await lintPaths([dir])).findings;
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

const placement = (d) => d.settings.spec['x-grafana-settings'];
const page = (over = {}) => ({ id: 'home', title: 'Home', url: '/a/acme-demo-app/home', ...over });

const props = (doc) => doc.settings.spec.properties;

test('the valid fixture is clean', async () => {
  const { findings, errors } = await lintPaths([path.join(fixtures, 'valid')]);
  assert.deepEqual(findings, []);
  assert.equal(errors, 0);
});

const mutations = {
  'api-version': (d) => (d.targetApiVersion = 'v1'),
  'missing-spec': (d) => delete d.settings.spec,
  'missing-placement': (d) => delete d.settings.spec['x-grafana-settings'],
  'unknown-group': (d) => (d.settings.spec['x-grafana-settings'].group = 'misc'),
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
  'escape-component': (d) => (props(d).editor['x-grafana-escape'].component = 'editor'),
  'duration-type': (d) => (props(d).rate.format = 'duration'),
  'pattern-re2': (d) => (props(d).url.pattern = '^(?!http)'),
  'pattern-invalid': (d) => (props(d).url.pattern = '[a-'),
  'placement-sections': (d) => (placement(d).sections = [{ id: 'Bad', title: 'x' }]),
  'placement-section-duplicate': (d) =>
    (placement(d).sections = [
      { id: 'a', title: 'A' },
      { id: 'a', title: 'B' },
    ]),
  'page-section-unknown': (d) => (placement(d).pages = [page({ section: 'nope' })]),
  'page-requires': (d) => (placement(d).pages = [page({ requires: 'has space' })]),
  'page-paths': (d) => (placement(d).pages = [page({ paths: 'x' })]),
  'page-env': (d) => (placement(d).pages = [page({ env: 'both' })]),
  'form-type': (d) => (placement(d).form = 'no'),
  'pages-type': (d) => (placement(d).pages = {}),
  'page-id': (d) => (placement(d).pages = [page({ id: 'Bad Id' })]),
  'page-duplicate': (d) => (placement(d).pages = [page(), page()]),
  'page-title': (d) => (placement(d).pages = [page({ title: '' })]),
  'page-url': (d) => (placement(d).pages = [page({ url: '/a/acme-demo-app-evil' })]),
  'form-ignored-properties': (d) => (placement(d).form = false),
  'empty-form': (d) => (d.settings.spec.properties = {}),
  'too-many-pages': (d) => (placement(d).pages = Array.from({ length: 101 }, (_, i) => page({ id: `p${i}` }))),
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

for (const [code, mutate] of Object.entries(mutations)) {
  test(`reports ${code}`, async () => {
    const findings = await lintMutation(mutate);
    assert.ok(
      findings.some((f) => f.code === code),
      `expected ${code}, got ${JSON.stringify(findings.map((f) => f.code))}`
    );
  });
}

test('the planted-error fixtures report every code, with JSON pointers', async () => {
  const { findings } = await lintPaths([path.join(fixtures, 'invalid')]);
  const codes = new Set(findings.map((f) => f.code));
  for (const code of [
    'api-version',
    'unknown-group',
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
  assert.match(findings.find((f) => f.code === 'unknown-annotation').message, /did you mean x-grafana-sections/);
});

test('reports json-parse for malformed JSON', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-bad-'));
  try {
    fs.mkdirSync(path.join(dir, 'schema'));
    fs.writeFileSync(path.join(dir, 'schema/v0alpha1.json'), '{ "settings": { "spec": {}, }');
    const { findings, errors } = await lintPaths([dir]);
    assert.deepEqual(
      findings.map((f) => f.code),
      ['json-parse']
    );
    assert.equal(errors, 1);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('parser issues are surfaced', async () => {
  const findings = await lintMutation((d) => (props(d).rate.default = 'many'));
  assert.ok(findings.some((f) => f.code === 'parser' && f.pointer.endsWith('/properties/rate')));
});

test('pages: own routes are accepted, urls are unchecked without plugin.json', async () => {
  const ok = await lintMutation((d) => {
    d.settings.spec.properties = {};
    d.settings.secureValues = [];
    Object.assign(placement(d), {
      form: false,
      pages: [
        page(),
        page({ id: 'a_2', url: '/plugins/acme-demo-app' }),
        page({ id: 'q', url: '/a/acme-demo-app?x=1' }),
        page({ id: 'h', url: '/a/acme-demo-app#top' }),
      ],
    });
  });
  assert.deepEqual(ok, []);

  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-pages-'));
  try {
    fs.mkdirSync(path.join(dir, 'schema'));
    const doc = structuredClone(valid);
    placement(doc).pages = [page({ url: '/anywhere' })];
    fs.writeFileSync(path.join(dir, 'schema/v0alpha1.json'), JSON.stringify(doc));
    const { findings } = await lintPaths([dir]);
    assert.deepEqual(
      findings.map((f) => [f.code, f.severity]),
      [['page-url-unchecked', 'warning']]
    );
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('a secureValues key whose property is missing entirely is an error', async () => {
  const findings = await lintMutation((d) => delete props(d).apiKey);
  const f = findings.find((x) => x.code === 'secure-not-writeonly');
  assert.equal(f?.severity, 'error');
  assert.match(f.message, /no property/);
});

test('page urls reject traversal, encoding, separators, control chars and long urls', async () => {
  for (const url of [
    '/a/acme-demo-app/../../admin',
    '/a/acme-demo-app/%2e%2e/x',
    '/a/acme-demo-app\\x',
    '/a/acme-demo-app;x',
    '/a/acme-demo-app/\u0007',
    `/a/acme-demo-app/${'x'.repeat(512)}`,
  ]) {
    const findings = await lintMutation((d) => (placement(d).pages = [page({ url })]));
    assert.ok(
      findings.some((f) => f.code === 'page-url'),
      JSON.stringify(url)
    );
  }
});

test('action paths reject ; % and long paths', async () => {
  for (const p of ['/a;b', '/a%2e', `/${'x'.repeat(512)}`]) {
    const findings = await lintMutation((d) => (props(d).url['x-grafana-action'].request.path = p));
    assert.ok(
      findings.some((f) => f.code === 'action-path'),
      p
    );
  }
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

test('placement sections: limits, titles and page references', async () => {
  const codes = async (mutate) => (await lintMutation(mutate)).map((f) => f.code);
  const sections = (n) => Array.from({ length: n }, (_, i) => ({ id: `s${i}`, title: `S${i}` }));
  assert.ok((await codes((d) => (placement(d).sections = sections(11)))).includes('placement-sections'));
  assert.ok(
    (await codes((d) => (placement(d).sections = [{ id: 'a', title: 'x'.repeat(101) }]))).includes('placement-sections')
  );
  assert.ok((await codes((d) => (placement(d).sections = [{ id: 'a', title: ' ' }]))).includes('placement-sections'));
  assert.ok((await codes((d) => (placement(d).sections = 'x'))).includes('placement-sections'));
  // A page section with no sections declared at all is unknown.
  assert.ok((await codes((d) => (placement(d).pages = [page({ section: 'a' })]))).includes('page-section-unknown'));
  // Valid combination, and exactly 100 pages / 10 sections are fine.
  const ok = await lintMutation((d) => {
    Object.assign(placement(d), {
      sections: sections(10),
      pages: Array.from({ length: 100 }, (_, i) =>
        page({ id: `p${i}`, section: 's3', requires: 'plugins:write', env: i % 2 ? 'cloud' : 'onprem' })
      ),
    });
  });
  assert.deepEqual(ok, []);
});

test('page requires: string or any-of array of up to 5', async () => {
  const requiresCodes = async (requires) =>
    (await lintMutation((d) => (placement(d).pages = [page({ requires })]))).map((f) => f.code);
  assert.deepEqual(await requiresCodes('plugins:write'), []);
  assert.deepEqual(await requiresCodes(['plugins:write', 'a.b:c-d']), []);
  assert.deepEqual(await requiresCodes(['a', 'b', 'c', 'd', 'e']), []);
  for (const bad of [['a', 'b', 'c', 'd', 'e', 'f'], [], ['ok', 'has space'], ['ok', 3], 5, {}, 'x'.repeat(101)]) {
    assert.ok((await requiresCodes(bad)).includes('page-requires'), JSON.stringify(bad));
  }
});

test('page paths: up to 5 own-plugin urls', async () => {
  const pathCodes = async (paths) =>
    (await lintMutation((d) => (placement(d).pages = [page({ paths })]))).map((f) => f.code);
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
  assert.doesNotMatch(bad.stdout, /\u001b\[/);

  const good = run(path.join(fixtures, 'valid'));
  assert.equal(good.status, 0);

  const warnDir = fs.mkdtempSync(path.join(os.tmpdir(), 'lint-schema-warn-'));
  try {
    fs.mkdirSync(path.join(warnDir, 'schema'));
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
