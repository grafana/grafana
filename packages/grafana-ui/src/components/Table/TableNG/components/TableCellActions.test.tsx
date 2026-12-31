import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createDataFrame, FieldType } from '@grafana/data';

import { TableCellInspectorMode } from '../../types';
import { getCellMenuOptions } from '../cellMenuOptions';
import { FILTER_FOR_OPERATOR, FILTER_OUT_OPERATOR, type TableCellActionsProps } from '../types';

import { TableCellActions } from './TableCellActions';

function setup(overrides: Partial<TableCellActionsProps> = {}) {
  const frame = createDataFrame({
    fields: [{ name: 'Field1', type: FieldType.string, values: ['a', 'hello', 'c'], config: {} }],
  });
  const base = {
    frame,
    field: frame.fields[0],
    rowIdx: 1,
    value: 'hello',
    displayName: 'Field1',
    setInspectCell: jest.fn(),
    onCellFilterAdded: jest.fn(),
  };
  const props: TableCellActionsProps = overrides.tableRefreshEnabled
    ? {
        ...base,
        ...overrides,
        tableRefreshEnabled: true,
        groups:
          overrides.groups ??
          getCellMenuOptions({
            cellInspect: true,
            showFilters: true,
            hasAssistantAction: Boolean(overrides.onAddToAssistant),
          }),
      }
    : {
        ...base,
        ...overrides,
        tableRefreshEnabled: false,
        groups: undefined,
        cellInspect: overrides.cellInspect ?? true,
        showFilters: overrides.showFilters ?? true,
      };
  render(<TableCellActions {...props} />);
  return props;
}

describe('TableCellActions', () => {
  describe('refreshed menu', () => {
    it('dismisses on ancestor scroll while allowing scrolling inside the menu', async () => {
      setup({ tableRefreshEnabled: true });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      expect(screen.getByRole('menu')).toBeVisible();

      fireEvent.scroll(screen.getByRole('menu'));
      expect(screen.getByRole('menu')).toBeVisible();

      fireEvent.scroll(window);
      await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument());
    });

    it('renders supplied groups in order and invokes the matching action', async () => {
      const { onCellFilterAdded } = setup({
        tableRefreshEnabled: true,
        groups: [['filterOut', 'inspect'], ['assistant']],
        onAddToAssistant: jest.fn(),
      });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      expect(Array.from(screen.getByRole('menu').children, (child) => child.textContent)).toEqual([
        'Filter out value',
        'Inspect value',
        '',
        'Add to Assistant',
      ]);
      await userEvent.click(screen.getByRole('menuitem', { name: 'Filter out value' }));
      expect(onCellFilterAdded).toHaveBeenCalledWith({ key: 'Field1', operator: FILTER_OUT_OPERATOR, value: 'hello' });
    });

    it('invokes Assistant from an Assistant-only menu by keyboard', async () => {
      const onAddToAssistant = jest.fn();
      setup({ tableRefreshEnabled: true, groups: [['assistant']], onAddToAssistant });
      await userEvent.tab();
      await userEvent.keyboard('{Enter}');
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Add to Assistant']);
      screen.getByRole('menuitem', { name: 'Add to Assistant' }).focus();
      await userEvent.keyboard('{Enter}');
      expect(onAddToAssistant).toHaveBeenCalledTimes(1);
    });

    it('places Assistant after inspection and filtering', async () => {
      setup({ tableRefreshEnabled: true, onAddToAssistant: jest.fn() });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual([
        'Inspect value',
        'Filter for value',
        'Filter out value',
        'Add to Assistant',
      ]);
      expect(Array.from(screen.getByRole('menu').children, (child) => child.textContent)).toEqual([
        'Inspect value',
        '',
        'Filter for value',
        'Filter out value',
        '',
        'Add to Assistant',
      ]);
    });

    it('omits actions without callbacks, including empty groups', async () => {
      setup({
        tableRefreshEnabled: true,
        groups: [['assistant'], ['filterFor', 'filterOut'], ['inspect']],
        onCellFilterAdded: undefined,
      });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Inspect value']);
      expect(screen.getByRole('menu').children).toHaveLength(1);
    });

    it('preserves inline actions when refresh is disabled even with an Assistant callback', () => {
      setup({ tableRefreshEnabled: false, onAddToAssistant: jest.fn() });
      expect(screen.getByRole('button', { name: 'Inspect value' })).toBeInTheDocument();
      expect(screen.queryByText('Add to Assistant')).not.toBeInTheDocument();
    });

    it.each([false, true])('uses JSON detection for inspection only when enabled (%s)', async (enabled) => {
      const value = '{"count":3}';
      const { setInspectCell } = setup({
        tableRefreshEnabled: true,
        autoDetectJsonEnabled: enabled,
        field: { name: 'value', type: FieldType.string, values: [value], config: {} },
        value,
      });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      await userEvent.click(screen.getByRole('menuitem', { name: 'Inspect value' }));
      expect(setInspectCell).toHaveBeenCalledWith(
        expect.objectContaining({ value, mode: enabled ? TableCellInspectorMode.code : TableCellInspectorMode.text })
      );
    });

    it('opens inspection with the cell value and closes the menu', async () => {
      const { frame, field, setInspectCell } = setup({ tableRefreshEnabled: true });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      await userEvent.click(screen.getByText('Inspect value'));
      expect(setInspectCell).toHaveBeenCalledWith({
        frame,
        field,
        rowIndex: 1,
        value: 'hello',
        mode: TableCellInspectorMode.text,
      });
      expect(screen.getByRole('button', { name: 'Cell actions' })).toHaveAttribute('aria-expanded', 'false');
    });

    it.each([
      ['Filter for value', FILTER_FOR_OPERATOR, 'hello', 'hello'],
      ['Filter out value', FILTER_OUT_OPERATOR, 42, '42'],
      ['Filter for value', FILTER_FOR_OPERATOR, undefined, ''],
    ])('applies %s with operator %s and value %s', async (label, operator, value, expected) => {
      const { onCellFilterAdded } = setup({ tableRefreshEnabled: true, value });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      await userEvent.click(screen.getByText(label));
      expect(onCellFilterAdded).toHaveBeenCalledWith({ key: 'Field1', operator, value: expected });
    });

    it.each([
      [true, false, ['Inspect value']],
      [false, true, ['Filter for value', 'Filter out value']],
    ])('offers only enabled actions (inspect=%s, filters=%s)', async (cellInspect, showFilters, labels) => {
      setup({
        tableRefreshEnabled: true,
        groups: getCellMenuOptions({ cellInspect, showFilters, hasAssistantAction: false }),
      });
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      expect(screen.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(labels);
    });

    it('opens by keyboard and returns focus to the trigger on Escape', async () => {
      setup({ tableRefreshEnabled: true });
      const trigger = screen.getByRole('button', { name: 'Cell actions' });
      await userEvent.tab();
      expect(trigger).toHaveFocus();
      await userEvent.keyboard('{Enter}');
      expect(trigger).toHaveAttribute('aria-expanded', 'true');
      await userEvent.keyboard('{Escape}');
      expect(trigger).toHaveAttribute('aria-expanded', 'false');
      expect(trigger).toHaveFocus();
    });

    it('does not activate cell links when using a portaled menu action', async () => {
      const parentClick = jest.fn();
      const setInspectCell = jest.fn();
      render(
        // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
        <div onClick={parentClick}>
          <TableCellActions
            tableRefreshEnabled
            groups={[['inspect']]}
            frame={createDataFrame({ fields: [] })}
            field={{ name: 'value', type: FieldType.string, values: [], config: {} }}
            rowIdx={0}
            value="hello"
            displayName="value"
            setInspectCell={setInspectCell}
          />
        </div>
      );
      await userEvent.click(screen.getByRole('button', { name: 'Cell actions' }));
      await userEvent.click(screen.getByText('Inspect value'));
      expect(setInspectCell).toHaveBeenCalledWith(
        expect.objectContaining({ value: 'hello', mode: TableCellInspectorMode.text })
      );
      expect(parentClick).not.toHaveBeenCalled();
    });
  });

  it('renders the inspect button when cellInspect is true', () => {
    setup();
    expect(screen.getByLabelText('Inspect value')).toBeInTheDocument();
  });

  it('detects JSON through the inline inspect button', async () => {
    const value = '{"count":3}';
    const { setInspectCell } = setup({
      tableRefreshEnabled: false,
      autoDetectJsonEnabled: true,
      field: { name: 'value', type: FieldType.string, values: [value], config: {} },
      value,
    });
    await userEvent.click(screen.getByRole('button', { name: 'Inspect value' }));
    expect(setInspectCell).toHaveBeenCalledWith(expect.objectContaining({ value, mode: TableCellInspectorMode.code }));
  });

  it('does not render the inspect button when cellInspect is false', () => {
    setup({ cellInspect: false });
    expect(screen.queryByLabelText('Inspect value')).not.toBeInTheDocument();
  });

  it('renders the filter buttons when showFilters is true', () => {
    setup();
    expect(screen.getByLabelText('Filter for value')).toBeInTheDocument();
    expect(screen.getByLabelText('Filter out value')).toBeInTheDocument();
  });

  it('does not render the filter buttons when showFilters is false', () => {
    setup({ showFilters: false });
    expect(screen.queryByLabelText('Filter for value')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Filter out value')).not.toBeInTheDocument();
  });

  it('calls setInspectCell with the built inspect value when the inspect button is clicked', async () => {
    const { frame, field, setInspectCell } = setup();
    await userEvent.click(screen.getByLabelText('Inspect value'));
    expect(setInspectCell).toHaveBeenCalledWith({
      frame,
      field,
      rowIndex: 1,
      value: 'hello',
      mode: TableCellInspectorMode.text,
    });
  });

  it('calls onCellFilterAdded with the "filter for" operator', async () => {
    const { onCellFilterAdded } = setup();
    await userEvent.click(screen.getByLabelText('Filter for value'));
    expect(onCellFilterAdded).toHaveBeenCalledWith({
      key: 'Field1',
      operator: FILTER_FOR_OPERATOR,
      value: 'hello',
    });
  });

  it('calls onCellFilterAdded with the "filter out" operator', async () => {
    const { onCellFilterAdded } = setup();
    await userEvent.click(screen.getByLabelText('Filter out value'));
    expect(onCellFilterAdded).toHaveBeenCalledWith({
      key: 'Field1',
      operator: FILTER_OUT_OPERATOR,
      value: 'hello',
    });
  });

  it('coerces nullish values to an empty string when filtering', async () => {
    const { onCellFilterAdded } = setup({ value: undefined });
    await userEvent.click(screen.getByLabelText('Filter for value'));
    expect(onCellFilterAdded).toHaveBeenCalledWith({
      key: 'Field1',
      operator: FILTER_FOR_OPERATOR,
      value: '',
    });
    await userEvent.click(screen.getByLabelText('Filter out value'));
    expect(onCellFilterAdded).toHaveBeenCalledWith({
      key: 'Field1',
      operator: FILTER_OUT_OPERATOR,
      value: '',
    });
  });

  it('does not throw when onCellFilterAdded is not provided', async () => {
    setup({ onCellFilterAdded: undefined });
    await userEvent.click(screen.getByLabelText('Filter for value'));
    await userEvent.click(screen.getByLabelText('Filter out value'));
    // no assertion needed beyond not throwing
    expect(screen.getByLabelText('Filter for value')).toBeInTheDocument();
  });

  it('stops click propagation so parent cell handlers are not triggered', async () => {
    const parentClick = jest.fn();
    render(
      // eslint-disable-next-line jsx-a11y/no-static-element-interactions, jsx-a11y/click-events-have-key-events
      <div onClick={parentClick}>
        <TableCellActions
          frame={createDataFrame({ fields: [] })}
          field={{ name: 'Field1', type: FieldType.string, values: [], config: {} }}
          rowIdx={0}
          value="hello"
          displayName="Field1"
          cellInspect={true}
          showFilters={false}
          setInspectCell={jest.fn()}
        />
      </div>
    );
    await userEvent.click(screen.getByLabelText('Inspect value'));
    expect(parentClick).not.toHaveBeenCalled();
  });
});
