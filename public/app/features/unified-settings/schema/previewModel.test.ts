import { parseSettingsSchema } from './model';
import { isolatePreview, parsePreview, resolvePreview } from './previewModel';
import { fixtures, schemaItem } from './testUtils';

it('rejects malformed, oversized and structurally invalid input', () => {
  const item = fixtures.reference();
  expect(parsePreview('{', item)).toEqual({ ok: false, reason: expect.any(String) });
  expect(parsePreview(' '.repeat(100_001), item)).toEqual({
    ok: false,
    reason: 'Keep the schema under 100,000 characters.',
  });
  expect(parsePreview('{"type":"string"}', item)).toEqual({
    ok: false,
    reason: 'Use an object schema with type "object" and a properties object.',
  });
});

it('bounds nesting in values outside the form definitions', () => {
  const nested = Array.from({ length: 33 }).reduce<unknown>((child) => [child], {});
  const draft = JSON.stringify({ type: 'object', properties: {}, default: nested });
  expect(parsePreview(draft, fixtures.reference())).toEqual({
    ok: false,
    reason: 'Keep schema nesting within 32 levels.',
  });
});

it('uses the current installed model when an invalid draft is retained across schema revisions', () => {
  const firstSpec = { type: 'object', properties: { url: { type: 'string', title: 'Older URL' } } };
  const currentSpec = { type: 'object', properties: { endpoint: { type: 'string', title: 'Current endpoint' } } };
  const firstItem = schemaItem('test-app', firstSpec);
  const currentItem = schemaItem('test-app', currentSpec);
  const previous = resolvePreview(JSON.stringify(firstSpec), firstItem);

  expect(resolvePreview('{', firstItem, previous).model).toBe(previous.model);
  const current = resolvePreview('{', currentItem, previous);
  expect(current.model.fields.map((field) => field.title)).toEqual(['Current endpoint']);
  expect(current.revision).toBe(1);
});

it('rejects unknown widget declarations instead of silently changing their meaning', () => {
  expect(
    parsePreview(
      JSON.stringify({
        type: 'object',
        properties: { name: { type: 'string', 'x-grafana-widget': 'unknown-widget' } },
      }),
      fixtures.reference()
    )
  ).toEqual({ ok: false, reason: expect.stringContaining('unknown-widget') });
});

it('removes network actions and plugin components from preview models', () => {
  const original = parseSettingsSchema(fixtures.reference());
  const preview = isolatePreview(original);
  expect(original.fields.find((field) => field.key === 'url')?.action?.request.path).toBe('/health-check');
  expect(preview.fields.find((field) => field.key === 'url')?.action).toBeUndefined();
  expect(preview.postSaveCheck).toBeUndefined();
  for (const field of preview.fields) {
    expect(field.escape).toBeUndefined();
    expect(field.optionsFrom).toBeUndefined();
    expect(['escape', 'datasource-picker', 'dashboard-picker']).not.toContain(field.kind);
  }
});
