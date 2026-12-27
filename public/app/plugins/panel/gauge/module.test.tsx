import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { PanelOptionsEditorBuilder, standardEditorsRegistry, standardFieldConfigEditorRegistry } from '@grafana/data';
import { getAllOptionEditors, getAllStandardFieldConfigs } from 'app/core/components/OptionsUI/registry';

import { plugin } from './module';
import { type Options } from './panelcfg.gen';

standardEditorsRegistry.setInit(getAllOptionEditors);
standardFieldConfigEditorRegistry.setInit(getAllStandardFieldConfigs);

function renderNeutralEditor(value?: Options['neutral']) {
  const user = userEvent.setup();
  const builder = new PanelOptionsEditorBuilder<Options>();
  plugin.getPanelOptionsSupplier()(builder, { data: [] });
  const item = builder.getItems().find((item) => item.path === 'neutral');
  if (!item?.editor) {
    throw new Error('Missing neutral editor');
  }

  const Editor = item.editor;
  const onChange = jest.fn();
  render(<Editor item={item} context={{ data: [] }} value={value} onChange={onChange} />);

  return { user, input: screen.getByRole('textbox', { name: 'Neutral value' }), onChange };
}

describe('Gauge neutral editor', () => {
  it.each([
    { text: '$target', expected: '$target' },
    { text: '-12.5', expected: -12.5 },
    { text: '1,5', expected: 1.5 },
    { text: '0', expected: 0 },
  ])('saves $text on blur', async ({ text, expected }) => {
    const { user, input, onChange } = renderNeutralEditor();

    await user.type(input, text);
    await user.tab();

    expect(onChange).toHaveBeenCalledWith(expected);
  });

  it.each([undefined, 0, -1.5, '$target'])('does not commit unchanged %s on blur', async (value) => {
    const { user, input, onChange } = renderNeutralEditor(value);

    await user.click(input);
    await user.tab();

    expect(onChange).not.toHaveBeenCalled();
  });

  it('removes the neutral override when cleared', async () => {
    const { user, input, onChange } = renderNeutralEditor(42);

    expect(input).toHaveValue('42');
    await user.clear(input);
    await user.tab();

    expect(onChange).toHaveBeenCalledWith(undefined);
  });

  it('commits the edited value once on Enter', async () => {
    const { user, input, onChange } = renderNeutralEditor();

    await user.type(input, '$target');
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard('{Enter}');

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith('$target');
  });
});
