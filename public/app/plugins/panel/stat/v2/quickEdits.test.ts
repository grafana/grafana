import { PanelOptionsEditorBuilder, standardEditorsRegistry, standardFieldConfigEditorRegistry } from '@grafana/data';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';

import { getStatQuickEdits } from '../quickEdits';

import { plugin } from './module';
import { type StatV2Options } from './types';

standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

function getOptions() {
  const builder = new PanelOptionsEditorBuilder<StatV2Options>();
  plugin.getPanelOptionsSupplier()(builder, { data: [] });
  return builder.getItems();
}

function getOptionIds() {
  const fieldIds = plugin.fieldConfigRegistry.list().map((item) => (item.isCustom ? `custom.${item.path}` : item.path));
  return [...getOptions().map((item) => item.id), ...fieldIds];
}

function getTextEdit() {
  const edit = plugin.getQuickEdits().find((e) => e.id === 'text');
  if (!edit) {
    throw new Error('no text quick edit');
  }
  return edit;
}

describe('stat v2 quick edits', () => {
  it('names only options the v2 panel registers', () => {
    const ids = getOptionIds();
    const named = plugin.getQuickEdits().flatMap((edit) => edit.optionIds);

    expect(named.filter((id) => !ids.includes(id))).toEqual([]);
  });

  it.each([
    ['small', false],
    ['medium', true],
    ['large', true],
  ] as const)('respects layout visibility in the %s text edit', (size, visible) => {
    const layout = getOptions().find((item) => item.id === 'layout');

    expect(getTextEdit().optionIds).toContain('layout');
    expect(layout?.showIf?.({ size } as StatV2Options, undefined)).toBe(visible);
  });

  it('keeps orientation in the v1 text edit', () => {
    expect(getStatQuickEdits().find((edit) => edit.id === 'text')?.optionIds).toContain('orientation');
  });

  it('offers the label options in the text edit, not the removed text mode', () => {
    const { optionIds } = getTextEdit();

    expect(optionIds).toEqual(expect.arrayContaining(['showLabel', 'labelText', 'showValue']));
    expect(optionIds).not.toContain('textMode');
  });

  it('offers the color style in the color edit, not the color mode', () => {
    const edit = plugin.getQuickEdits().find((e) => e.id === 'color');

    expect(edit?.optionIds).toEqual(['colorStyle', 'graphMode']);
  });

  it.each<{ options: StatV2Options; text: string }>([
    { options: {} as StatV2Options, text: 'Default background' },
    { options: { colorStyle: 'wash' } as StatV2Options, text: 'Text color and wash' },
    { options: { colorStyle: 'fixed' } as StatV2Options, text: 'Fixed color' },
    // A migrated panel that still has only its v1 color mode.
    { options: { colorMode: 'background' } as StatV2Options, text: 'Gradient' },
  ])('summarizes the color style for $options', ({ options, text }) => {
    const edit = plugin.getQuickEdits().find((e) => e.id === 'color');

    expect(edit?.summary?.({ options, fieldConfig: { defaults: {}, overrides: [] } })).toEqual({ text });
  });

  it('relabels only options it names', () => {
    for (const edit of plugin.getQuickEdits()) {
      expect(Object.keys(edit.labels ?? {}).filter((id) => !edit.optionIds.includes(id))).toEqual([]);
    }
  });

  it.each<{ options: StatV2Options; text: string }>([
    { options: {} as StatV2Options, text: 'Label from data' },
    { options: { showLabel: false } as StatV2Options, text: 'No label' },
    { options: { showLabel: true, labelText: 'CPU on $host' } as StatV2Options, text: 'CPU on $host' },
    { options: { showLabel: false, labelText: 'CPU' } as StatV2Options, text: 'No label' },
    // A migrated panel with a text mode that hid the name, and a custom label saved after it.
    { options: { textMode: 'value' } as StatV2Options, text: 'No label' },
    { options: { textMode: 'value', showLabel: true, labelText: 'CPU' } as StatV2Options, text: 'CPU' },
  ])('summarizes the effective label for $options', ({ options, text }) => {
    expect(getTextEdit().summary?.({ options, fieldConfig: { defaults: {}, overrides: [] } })).toEqual({ text });
  });
});
