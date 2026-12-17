import { catalogFirst, labelOptions } from './labelSources';

describe('catalogFirst', () => {
  it("lists Label management's labels first, then the ones only other rules use, each once", () => {
    const catalog = ['severity', 'team', 'cluster'];
    const inUse = ['team', 'environment', 'severity', 'environment'];

    expect(catalogFirst(catalog, inUse)).toEqual([
      { value: 'severity', fromCatalog: true },
      { value: 'team', fromCatalog: true },
      { value: 'cluster', fromCatalog: true },
      { value: 'environment', fromCatalog: false },
    ]);
  });

  it('keeps the labels rules use when there is no catalog', () => {
    expect(catalogFirst([], ['team', 'team', 'env'])).toEqual([
      { value: 'team', fromCatalog: false },
      { value: 'env', fromCatalog: false },
    ]);
  });
});

describe('labelOptions', () => {
  const suggestions = catalogFirst(['severity'], ['team']);

  it('says where each label comes from when Label management is installed', () => {
    expect(labelOptions(suggestions, { describe: true })).toEqual([
      { label: 'severity', value: 'severity', disabled: false, description: 'From Label management' },
      { label: 'team', value: 'team', disabled: false, description: 'Used by other alert rules' },
    ]);
  });

  it('adds no source without Label management, and disables keys already on the rule', () => {
    expect(labelOptions(suggestions, { describe: false, taken: new Set(['team']) })).toEqual([
      { label: 'severity', value: 'severity', disabled: false },
      { label: 'team', value: 'team', disabled: true },
    ]);
  });
});
