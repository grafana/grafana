import { PanelOptionsEditorBuilder, standardEditorsRegistry, standardFieldConfigEditorRegistry } from '@grafana/data';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';

import { plugin } from './module';
import { defaultOptions, type Options } from './panelcfg.gen';

standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

// The ids the options editor gives the gauge panel's options: panel option ids, and field option paths with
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

describe('gauge quick edits', () => {
  it('offers the quick edits in the order the built-in panels share', () => {
    expect(plugin.getQuickEdits().map((edit) => edit.id)).toEqual([
      'presets',
      'thresholds',
      'unit',
      'range',
      'calculation',
      'gauge',
    ]);
  });

  it('names only options the gauge panel registers', () => {
    const ids = getOptionIds();
    const named = plugin.getQuickEdits().flatMap((edit) => edit.optionIds);

    expect(named.filter((id) => !ids.includes(id))).toEqual([]);
  });

  it('relabels only options it names', () => {
    for (const edit of plugin.getQuickEdits()) {
      expect(Object.keys(edit.labels ?? {}).filter((id) => !edit.optionIds.includes(id))).toEqual([]);
    }
  });

  it.each([
    { shape: 'gauge' as const, text: 'Arc' },
    { shape: 'circle' as const, text: 'Circle' },
  ])('summarizes the $shape shape as $text', ({ shape, text }) => {
    const summary = getQuickEdit('gauge').summary?.({
      options: { ...defaultOptions, shape } as Options,
      fieldConfig: { defaults: {}, overrides: [] },
    });

    expect(summary).toEqual({ text });
  });
});
