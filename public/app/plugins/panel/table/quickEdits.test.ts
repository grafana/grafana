import {
  type FieldConfigSource,
  PanelOptionsEditorBuilder,
  standardEditorsRegistry,
  standardFieldConfigEditorRegistry,
} from '@grafana/data';
import { TableCellDisplayMode } from '@grafana/schema';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';

import { plugin } from './module';
import { defaultOptions, type FieldConfig, type Options } from './panelcfg.gen';

standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

// The ids the options editor gives the table panel's options: panel option ids, and field option paths with
// `custom.` in front of the plugin's own.
function getOptionIds() {
  const builder = new PanelOptionsEditorBuilder<Options>();
  plugin.getPanelOptionsSupplier()(builder, { data: [] });
  const fieldIds = plugin.fieldConfigRegistry.list().map((item) => (item.isCustom ? `custom.${item.path}` : item.path));
  return [...builder.getItems().map((item) => item.id), ...fieldIds];
}

function getQuickEdit(id: string) {
  const quickEdit = plugin.getQuickEdits().find((edit) => edit.id === id);
  if (!quickEdit) {
    throw new Error(`no quick edit "${id}"`);
  }
  return quickEdit;
}

function summarize(id: string, custom: Partial<FieldConfig>) {
  const fieldConfig: FieldConfigSource<FieldConfig> = { defaults: { custom: custom as FieldConfig }, overrides: [] };
  return getQuickEdit(id).summary?.({ options: defaultOptions as Options, fieldConfig });
}

describe('table quick edits', () => {
  it('offers the quick edits in the order the built-in panels share', () => {
    expect(plugin.getQuickEdits().map((edit) => edit.id)).toEqual([
      'thresholds',
      'table',
      'columns',
      'cell-type',
      'footer',
    ]);
  });

  it('names only options the table panel registers', () => {
    const ids = getOptionIds();
    const named = plugin.getQuickEdits().flatMap((edit) => edit.optionIds);

    expect(named.filter((id) => !ids.includes(id))).toEqual([]);
  });

  it.each<{ id: string; custom: Partial<FieldConfig>; text: string }>([
    { id: 'footer', custom: {}, text: 'None' },
    { id: 'footer', custom: { footer: { reducers: ['sum', 'mean'] } }, text: 'Total, Mean' },
    { id: 'cell-type', custom: {}, text: 'Auto' },
    { id: 'cell-type', custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } }, text: 'Sparkline' },
  ])('summarizes $id as $text', ({ id, custom, text }) => {
    expect(summarize(id, custom)).toEqual({ text });
  });
});
