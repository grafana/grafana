import { DragDropContext } from '@hello-pangea/dnd';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { FieldType, toDataFrame } from '@grafana/data';
import { type ConvertFieldTypeOptions, type ConvertFieldTypeTransformerOptions } from '@grafana/data/internal';

import { EnumMappingEditor } from './EnumMappingEditor';

jest.mock('@hello-pangea/dnd', () => {
  const dnd = jest.requireActual<typeof import('@hello-pangea/dnd')>('@hello-pangea/dnd');
  return { ...dnd, DragDropContext: jest.fn(dnd.DragDropContext) };
});

describe('EnumMappingEditor', () => {
  const input = [toDataFrame({ fields: [{ name: 'status', values: ['new'] }] })];
  const refreshed = [toDataFrame({ fields: [{ name: 'status', values: ['down', 'pending'] }] })];
  const conversion: ConvertFieldTypeOptions = { targetField: 'status', destinationType: FieldType.enum };
  const saved: ConvertFieldTypeOptions = {
    ...conversion,
    enumConfig: {
      text: ['up', 'down'],
      color: ['green', 'red'],
      icon: ['arrow-up', 'arrow-down'],
      description: ['Online', 'Offline'],
    },
  };
  const manualOptions: ConvertFieldTypeTransformerOptions = { conversions: [saved] };
  const label = /automatically generate enum values from data/i;

  it('preserves saved mappings across toggles and refreshes', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    const props = { input, transformIndex: 0, onChange, options: manualOptions };
    const { rerender } = render(<EnumMappingEditor {...props} />);
    expect(onChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole('checkbox', { name: label }));
    const options: ConvertFieldTypeTransformerOptions = { conversions: [{ ...saved, autoGenerateEnum: true }] };
    expect(onChange).toHaveBeenCalledWith(options);

    rerender(<EnumMappingEditor {...props} options={options} />);
    rerender(<EnumMappingEditor {...props} options={options} input={refreshed} />);
    expect(screen.queryByRole('button', { name: /add enum value/i })).not.toBeInTheDocument();
    expect(onChange).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole('checkbox', { name: label }));
    expect(onChange).toHaveBeenLastCalledWith({ conversions: [{ ...saved, autoGenerateEnum: false }] });
  });

  it('never seeds a saved mapping during automatic refreshes', () => {
    const onChange = jest.fn();
    const options: ConvertFieldTypeTransformerOptions = { conversions: [{ ...conversion, autoGenerateEnum: true }] };
    const props = { options, transformIndex: 0, onChange };
    const { rerender } = render(<EnumMappingEditor {...props} input={input} />);
    rerender(<EnumMappingEditor {...props} input={refreshed} />);
    expect(onChange).not.toHaveBeenCalled();
  });

  it.each([
    { action: /^delete( enum row)?$/i, text: ['up'] },
    { action: /add enum value/i, text: ['', 'up', 'down'] },
    { action: /generate enum values from data/i, text: ['new'] },
  ])('replaces indexed metadata on $action', async ({ action, text }) => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    const confirm = jest.spyOn(window, 'confirm').mockReturnValue(true);
    try {
      render(<EnumMappingEditor input={input} options={manualOptions} transformIndex={0} onChange={onChange} />);
      await user.click(screen.getAllByRole('button', { name: action })[0]);
      expect(onChange).toHaveBeenCalledWith({ conversions: [{ ...conversion, enumConfig: { text } }] });
    } finally {
      confirm.mockRestore();
    }
  });

  it.each([0, 1])('updates indexed metadata only on a real move to index %i', (index) => {
    const onChange = jest.fn();
    render(<EnumMappingEditor input={input} options={manualOptions} transformIndex={0} onChange={onChange} />);
    const calls = jest.mocked(DragDropContext).mock.calls;
    const [{ onDragEnd }] = calls[calls.length - 1];
    const droppableId = 'sortable-enum-config-mappings';
    onDragEnd(
      {
        draggableId: '0/down',
        type: 'DEFAULT',
        mode: 'FLUID',
        reason: 'DROP',
        source: { droppableId, index: 0 },
        destination: { droppableId, index },
        combine: null,
      },
      { announce: jest.fn() }
    );
    if (index === 0) {
      expect(onChange).not.toHaveBeenCalled();
      return;
    }
    expect(onChange).toHaveBeenCalledWith({ conversions: [{ ...conversion, enumConfig: { text: ['down', 'up'] } }] });
  });

  it('seeds an empty saved manual mapping when data arrives', () => {
    const onChange = jest.fn();
    const options: ConvertFieldTypeTransformerOptions = { conversions: [{ ...conversion, enumConfig: { text: [] } }] };
    render(<EnumMappingEditor input={input} options={options} transformIndex={0} onChange={onChange} />);
    expect(onChange).toHaveBeenCalledWith({ conversions: [{ ...conversion, enumConfig: { text: ['new'] } }] });
  });
});
