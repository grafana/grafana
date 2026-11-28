import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { findNonRe2, lintPaths } from './lint-schema.mjs';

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
  'form-type': (d) => (placement(d).form = 'no'),
  'pages-type': (d) => (placement(d).pages = {}),
  'page-id': (d) => (placement(d).pages = [page({ id: 'Bad Id' })]),
  'page-duplicate': (d) => (placement(d).pages = [page(), page()]),
  'page-title': (d) => (placement(d).pages = [page({ title: '' })]),
  'page-url': (d) => (placement(d).pages = [page({ url: '/a/acme-demo-app-evil' })]),
  'form-ignored-properties': (d) => (placement(d).form = false),
  'empty-form': (d) => (d.settings.spec.properties = {}),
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
