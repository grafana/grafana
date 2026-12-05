import { json } from '@codemirror/lang-json';
import { forEachDiagnostic, forceLinting, setDiagnosticsEffect } from '@codemirror/lint';
import { EditorState, type Extension } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { readdirSync, readFileSync } from 'fs';
import { Draft07 } from 'json-schema-library';
import { dirname, join } from 'path';

import { themeSchemaLinter } from './themeSchemaLinter';

const definitionsDir = join(dirname(require.resolve('@grafana/data/themes/schema.generated.json')), 'themeDefinitions');
const bundledThemes = readdirSync(definitionsDir).map((file) => ({
  file,
  text: readFileSync(join(definitionsDir, file), 'utf-8'),
}));
const theme = (overrides: object) => JSON.stringify({ name: 'Test', id: 'test', ...overrides }, null, 2);
const blue =
  'error 5:"blue" Expected given value `blue` in `/colors/mode` to be one of `["light","dark"]` [Theme schema]';

const views: EditorView[] = [];
let onLint = () => {};

function createEditor(doc: string, extensions: Extension[] = [json()]) {
  const linted = EditorView.updateListener.of(({ transactions }) => {
    if (transactions.some((tr) => tr.effects.some((effect) => effect.is(setDiagnosticsEffect)))) {
      onLint();
    }
  });
  const state = EditorState.create({ doc, extensions: [...extensions, themeSchemaLinter, linted] });
  const view = new EditorView({ state });
  views.push(view);
  return view;
}

async function lint(view: EditorView) {
  const linted = new Promise<void>((resolve) => (onLint = resolve));
  forceLinting(view);
  await linted;
  const diagnostics: string[] = [];
  forEachDiagnostic(view.state, ({ severity, message, source }, from, to) => {
    const at = `${view.state.doc.lineAt(from).number}:${view.state.sliceDoc(from, to)}`;
    diagnostics.push(`${severity} ${at} ${message}${source ? ` [${source}]` : ''}`);
  });
  return diagnostics;
}

function edit(view: EditorView, search: string, insert: string) {
  const from = view.state.doc.toString().indexOf(search);
  view.dispatch({ changes: { from, to: from + search.length, insert } });
}

function syntaxError(doc: string, at: string) {
  try {
    JSON.parse(doc);
    return '';
  } catch (error) {
    return `error ${at} ${error instanceof Error ? error.message : error}`;
  }
}

describe('themeSchemaLinter', () => {
  afterEach(() => {
    views.splice(0).forEach((view) => view.destroy());
  });

  it.each(bundledThemes)('reports nothing for the bundled $file theme', async ({ text }) => {
    expect(await lint(createEditor(text))).toEqual([]);
  });

  it.each([
    [
      'an unknown property on its key',
      theme({ colours: {} }),
      'warning 4:"colours" Additional property `colours` in `#` is not allowed',
    ],
    [
      'a fractional integer',
      theme({ shape: { borderRadius: 1.5 } }),
      'error 5:1.5 Expected `1.5` (number) in `/shape/borderRadius` to be of type `integer`',
    ],
    [
      'a font size at the exclusive minimum',
      theme({ typography: { fontSize: 0 } }),
      'error 5:0 Value in `/typography/fontSize` is `0`, but should be `0` at minimum',
    ],
    [
      'a missing property on the opening brace',
      JSON.stringify({ id: 'test' }, null, 2),
      'error 1:{ The required property `name` is missing at `#`',
    ],
    [
      'a missing property in an array item on its brace',
      theme({ visualization: { hues: [{ name: 'green', shades: [{ color: '#0f0' }] }] } }),
      'error 9:{ The required property `name` is missing at `/visualization/hues/0/shades/0`',
    ],
    [
      'a shade name against the shades of its own hue',
      theme({ visualization: { hues: [{ name: 'green', shades: [{ color: '#0f0', name: 'gren' }] }] } }),
      'error 11:"gren" Expected given value `gren` in `/visualization/hues/0/shades/0/name` to be one of `["super-light-green","light-green","green","semi-dark-green","dark-green"]`',
    ],
    [
      'an object value, shortened in the message',
      theme({ name: { a: 1 } }),
      'error 2:{\n    "a": 1\n  } Expected `{…}` (object) in `/name` to be of type `string`',
    ],
    [
      'a long string, shortened in the message',
      theme({ colors: { mode: 'x'.repeat(60) } }),
      `error 5:"${'x'.repeat(60)}" Expected given value \`${'x'.repeat(40)}…\` in \`/colors/mode\` to be one of \`["light","dark"]\``,
    ],
    [
      'a value under an escaped key',
      '{\n  "\\u006eame": 42,\n  "id": "test"\n}',
      'error 2:42 Expected `42` (number) in `/name` to be of type `string`',
    ],
  ])('flags %s', async (_, doc, expected) => {
    expect(await lint(createEditor(doc))).toEqual([`${expected} [Theme schema]`]);
  });

  it('flags the duplicate key that JSON.parse keeps', async () => {
    const doc =
      '{\n  "name": "Test",\n  "id": "test",\n  "colors": { "mode": "dark" },\n  "colors": { "mode": "blue" }\n}';
    expect(await lint(createEditor(doc))).toEqual([blue]);
  });

  it('locates diagnostics before the JSON language has loaded', async () => {
    expect(await lint(createEditor(theme({ colors: { mode: 'blue' } }), []))).toEqual([blue]);
  });

  it.each([
    ['an empty document', '', '1:'],
    ['a missing value', '{\n  "name": "Test",\n  "id": \n}', '4:'],
    ['a misspelled literal', '{\n  "name": tru,\n  "id": "test"\n}', '2:tru'],
  ])('marks %s where the parser fails', async (_, doc, at) => {
    expect(await lint(createEditor(doc))).toEqual([syntaxError(doc, at)]);
  });

  it('keeps schema diagnostics through a syntax error until their own text changes', async () => {
    const view = createEditor(theme({ colors: { mode: 'blue' } }));
    const broken = () => syntaxError(view.state.doc.toString(), '3:');
    expect(await lint(view)).toEqual([blue]);
    edit(view, '"id": "test"', '"id": ');
    expect(await lint(view)).toEqual([broken(), blue]);
    edit(view, '"name": "Test"', '"name": "Still broken"');
    expect(await lint(view)).toEqual([broken(), blue]);
    edit(view, '"id": ', '"id": "test"');
    expect(await lint(view)).toEqual([blue]);
    edit(view, '"id": "test"', '"id": ');
    edit(view, '"blue"', '"dark"');
    expect(await lint(view)).toEqual([broken()]);
  });

  it('reports a deeply nested value in the wrong place instead of overflowing the stack', async () => {
    const doc = `{"name": ${'['.repeat(20000)}${']'.repeat(20000)}, "id": "test"}`;
    expect(await lint(createEditor(doc))).toEqual([
      expect.stringMatching(/ Expected `\[…\]` \(array\) in `\/name` to be of type `string` \[Theme schema\]$/),
    ]);
  });

  it('leaves the messages of other json-schema-library validators untouched', () => {
    expect(new Draft07({ type: 'string' }).validate({ a: 1 })).toEqual([
      expect.objectContaining({ message: 'Expected `{"a":1}` (object) in `#` to be of type `string`' }),
    ]);
  });
});
