import { PanelOptionsEditorBuilder, standardEditorsRegistry } from '@grafana/data';
import { BigValueTextMode } from '@grafana/schema';
import { getAllOptionEditors } from 'app/core/components/OptionsUI/registry';

import { plugin } from './module';
import { type StatV2Options } from './types';

standardEditorsRegistry.setInit(getAllOptionEditors);

function getOfferedOptions(options: Partial<StatV2Options>) {
  const builder = new PanelOptionsEditorBuilder<StatV2Options>();
  plugin.getPanelOptionsSupplier()(builder, { data: [] });
  const saved = { ...plugin.defaults, ...options } as StatV2Options;
  return builder
    .getItems()
    .filter((item) => !item.showIf || item.showIf(saved, [], []))
    .map((item) => item.path);
}

describe('stat v2 options', () => {
  it('offers Show value in place of the size and layout while a saved panel shows only the name', () => {
    const offered = getOfferedOptions({ textMode: BigValueTextMode.Name, size: 'medium' });

    expect(offered).toEqual(expect.arrayContaining(['showLabel', 'labelText', 'showValue']));
    expect(offered).not.toContain('size');
    expect(offered).not.toContain('layout');
  });

  it('offers the size and layout again once the value is shown', () => {
    const offered = getOfferedOptions({ textMode: BigValueTextMode.Name, showValue: true, size: 'medium' });

    expect(offered).toEqual(expect.arrayContaining(['showValue', 'size', 'layout']));
  });

  it.each<Partial<StatV2Options>>([
    { size: 'medium' },
    { size: 'medium', textMode: BigValueTextMode.Value },
    { size: 'medium', textMode: BigValueTextMode.Name, showLabel: false },
  ])('does not offer Show value for %j, where the value is always shown', (options) => {
    const offered = getOfferedOptions(options);

    expect(offered).toEqual(expect.arrayContaining(['size', 'layout']));
    expect(offered).not.toContain('showValue');
  });
});
