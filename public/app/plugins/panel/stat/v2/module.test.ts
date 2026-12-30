import { PanelOptionsEditorBuilder, standardEditorsRegistry } from '@grafana/data';
import { BigValueTextMode } from '@grafana/schema';
import { getAllOptionEditors } from 'app/core/components/OptionsUI/registry';

import { plugin } from './module';
import { type StatV2Options } from './types';

standardEditorsRegistry.setInit(getAllOptionEditors);

describe('stat v2 options', () => {
  const { Name, None, Value } = BigValueTextMode;

  it.each<{ options: Partial<StatV2Options>; offered: string[] }>([
    { options: { textMode: None, showLabel: false, size: 'medium' }, offered: ['showValue'] },
    {
      options: { textMode: None, showLabel: false, size: 'medium', showValue: true },
      offered: ['showValue', 'size', 'layout'],
    },
    { options: { textMode: None, showLabel: true, size: 'medium' }, offered: ['size', 'layout'] },
    { options: { textMode: Value, showLabel: false, size: 'medium' }, offered: ['size', 'layout'] },
    { options: { textMode: Name, showLabel: true, size: 'medium' }, offered: ['showValue'] },
    {
      options: { textMode: Name, showLabel: true, size: 'medium', showValue: true },
      offered: ['showValue', 'size', 'layout'],
    },
    { options: { textMode: Name, showLabel: false, size: 'medium' }, offered: ['size', 'layout'] },
  ])('offers $offered for $options', ({ options, offered }) => {
    const builder = new PanelOptionsEditorBuilder<StatV2Options>();
    plugin.getPanelOptionsSupplier()(builder, { data: [] });
    const items = builder.getItems().filter((item) => ['showValue', 'size', 'layout'].includes(item.id));

    expect(items.filter((item) => item.showIf?.(options as StatV2Options) ?? true).map((item) => item.id)).toEqual(
      offered
    );
  });
});
