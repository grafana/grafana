import { parseSettingsSchema } from './model';
import { isolatePreview, parsePreview } from './previewModel';
import { fixtures } from './testUtils';

it('rejects malformed, oversized and structurally invalid input', () => {
  const item = fixtures.reference();
  expect(() => parsePreview('{', item)).toThrow();
  expect(() => parsePreview(' '.repeat(100_001), item)).toThrow('100,000');
  expect(() => parsePreview('{"type":"string"}', item)).toThrow('properties');
});

it('rejects unknown widget declarations instead of silently changing their meaning', () => {
  expect(() =>
    parsePreview(
      JSON.stringify({
        type: 'object',
        properties: { name: { type: 'string', 'x-grafana-widget': 'unknown-widget' } },
      }),
      fixtures.reference()
    )
  ).toThrow();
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
