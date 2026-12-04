import { mockStandardFieldConfigOptions } from '../../test/helpers/fieldConfig';
import { getPanelPlugin } from '../../test/helpers/pluginMocks';
import { standardEditorsRegistry } from '../field/standardFieldConfigEditorRegistry';

import { getPanelOptionsWithDefaults } from './getPanelOptionsWithDefaults';
import { restorePanelOptions, serializePanelOptions } from './panelOptions';

standardEditorsRegistry.setInit(() => mockStandardFieldConfigOptions());

describe('panel option clearing', () => {
  const withDefaults = (currentOptions: Record<string, unknown>) =>
    getPanelOptionsWithDefaults({
      plugin: getPanelPlugin({ id: 'test' }).setPanelOptions((builder) => {
        builder.addNumberInput({ name: 'Limit', path: 'limit', defaultValue: 10 });
        builder.addNumberInput({ name: 'Lower filter', path: 'filterValues.le', defaultValue: 1e-9 });
        builder.addNumberInput({ name: 'Upper filter', path: 'filterValues.ge', defaultValue: 100 });
        builder.addNumberInput({ name: 'Axis minimum', path: 'axes[0].min', defaultValue: 0 });
      }),
      currentOptions,
      currentFieldConfig: { defaults: {}, overrides: [] },
      isAfterPluginChange: false,
    }).options;

  it('keeps explicit clears through default application and a JSON save/reload', () => {
    const options = { limit: undefined, filterValues: { le: undefined, ge: 50 } };

    const merged = withDefaults(options);
    const saved = JSON.parse(JSON.stringify(serializePanelOptions(merged)));
    const reloaded = withDefaults(saved);

    expect(merged).toMatchObject({ limit: undefined, filterValues: { le: undefined, ge: 50 } });
    expect(saved).toMatchObject({ __grafanaUnsetOptions: [['filterValues', 'le'], ['limit']] });
    expect(reloaded).toEqual(merged);
    expect(reloaded).not.toHaveProperty('__grafanaUnsetOptions');
    expect(options).toEqual({ limit: undefined, filterValues: { le: undefined, ge: 50 } });
  });

  it('applies defaults to missing options and retains explicit zero, false and null values', () => {
    expect(withDefaults({ filterValues: { le: 0 }, enabled: false, nullable: null })).toMatchObject({
      limit: 10,
      filterValues: { le: 0, ge: 100 },
      enabled: false,
      nullable: null,
    });
    expect(withDefaults({ limit: null }).limit).toBeNull();
  });

  it('restores cleared entries within arrays and keys containing dots', () => {
    const options = { axes: [{ min: undefined }], 'a.b': { '[c]': undefined } };

    const reloaded = withDefaults(JSON.parse(JSON.stringify(serializePanelOptions(options))));

    expect(reloaded).toMatchObject(options);
    expect(reloaded.axes).toEqual([{ min: undefined }]);
  });

  it('replaces cleared options with new values without keeping stale clear paths', () => {
    const options = withDefaults(JSON.parse(JSON.stringify(serializePanelOptions({ limit: undefined }))));

    const saved = serializePanelOptions({ ...options, limit: 0 });

    expect(saved.limit).toBe(0);
    expect(saved).not.toHaveProperty('__grafanaUnsetOptions');
  });

  it('preserves clear paths when serializing options that have not loaded their plugin yet', () => {
    const saved = JSON.parse(JSON.stringify(serializePanelOptions({ filterValues: { le: undefined } })));

    expect(JSON.parse(JSON.stringify(serializePanelOptions(saved)))).toEqual(saved);
    expect(restorePanelOptions(saved)).toEqual({ filterValues: { le: undefined } });
    expect(saved).toEqual({ filterValues: {}, __grafanaUnsetOptions: [['filterValues', 'le']] });
  });

  it('keeps clear paths stable when loading changes the order of option properties', () => {
    expect(serializePanelOptions({ limit: undefined, filterValues: { le: undefined } })).toEqual(
      serializePanelOptions({ filterValues: { le: undefined }, limit: undefined })
    );
  });
});
