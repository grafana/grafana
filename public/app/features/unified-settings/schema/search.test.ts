import { parseSettingsSchema } from './model';
import { getSearchEntries } from './search';
import { fixtures, schemaItem } from './testUtils';

describe('getSearchEntries', () => {
  const model = parseSettingsSchema(fixtures.reference());
  const entries = getSearchEntries(model);

  it('has one entry per titled section and per field', () => {
    expect(entries).toHaveLength(model.sections.length + model.fields.length);
  });

  it('uses the dotted field path as the anchor and carries label, description, section and keywords', () => {
    expect(entries.find((e) => e.fieldKey === 'region')).toEqual({
      pluginId: 'grafana-pocsettings-app',
      label: 'Region',
      description: 'Closest region to your service. Grafana Cloud sets this for you; you can override it.',
      sectionTitle: 'Connection',
      keywords: ['location', 'zone'],
      fieldKey: 'region',
    });
  });

  it('indexes sections with their own anchor', () => {
    expect(entries.find((e) => e.fieldKey === 'section:advanced')).toMatchObject({
      label: 'Advanced',
      description: 'Rarely needed. Hidden until opened.',
    });
  });

  it('uses nested paths and skips the untitled implicit section', () => {
    const nested = getSearchEntries(parseSettingsSchema(fixtures.llmNested()));
    expect(nested.map((e) => e.fieldKey)).toContain('openAI.apiPath');
    expect(nested.some((e) => e.fieldKey === 'section:_default')).toBe(false);
    expect(nested.find((e) => e.fieldKey === 'email')?.sectionTitle).toBeUndefined();
  });

  it('never contains a secret value, only labels', () => {
    expect(JSON.stringify(entries)).not.toContain('REPLACE_ME');
    expect(entries.find((e) => e.fieldKey === 'apiKey')?.label).toBe('API key');
  });

  it('indexes a field whose choices come from the plugin like any other', () => {
    const withRemote = getSearchEntries(
      parseSettingsSchema(
        schemaItem('p', {
          properties: {
            cluster: {
              type: 'string',
              title: 'Cluster',
              description: 'Where alerts go',
              'x-grafana-keywords': ['k8s'],
              'x-grafana-options-from': { path: '/clusters' },
            },
          },
        })
      )
    );
    expect(withRemote).toEqual([
      { pluginId: 'p', label: 'Cluster', description: 'Where alerts go', keywords: ['k8s'], fieldKey: 'cluster' },
    ]);
  });
});
