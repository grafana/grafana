import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Point } from 'ol/geom';
import { fromLonLat } from 'ol/proj';

import { applyFieldOverrides, createTheme, type DataFrame, type Field, FieldType, toDataFrame } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { TableCellDisplayMode } from '@grafana/schema';
import { mockBoundingClientRect } from '@grafana/test-utils';

import { copyTextToClipboard } from '../../../utils/copyToClipboard';
import { TableCellInspectorMode } from '../types';

import { TableNG } from './TableNG';
import { type TableCellInspection } from './types';

jest.mock('../../CodeMirror/CodeEditorLazy', () => {
  throw new Error('TableNG loaded CodeMirror');
});
jest.mock('../../Monaco/CodeEditor', () => {
  throw new Error('TableNG loaded Monaco');
});
jest.mock('uwrap', () => jest.requireActual('./__mocks__/uwrap'));
jest.mock('../../../utils/copyToClipboard', () => ({
  copyTextToClipboard: jest.fn().mockResolvedValue(undefined),
}));

const OVERSIZED_TEXT = 'x'.repeat(10_001);

const prepareFrame = (frame: Parameters<typeof toDataFrame>[0]): DataFrame =>
  applyFieldOverrides({
    data: [toDataFrame(frame)],
    fieldConfig: { defaults: {}, overrides: [] },
    replaceVariables: (value) => value,
    timeZone: 'utc',
    theme: createTheme(),
  })[0];

const createFrame = (field: Partial<Field>) =>
  prepareFrame({ fields: [{ name: 'message', type: FieldType.string, ...field }] });

const layouts = [
  {
    layout: 'flat',
    build: (field: Partial<Field>) => {
      const data = createFrame(field);
      return { data, inspectedFrame: data };
    },
  },
  {
    layout: 'nested',
    build: (field: Partial<Field>) => {
      const data = prepareFrame({
        meta: { custom: { expandAllRows: true } },
        fields: [
          { name: 'parent', type: FieldType.string, values: ['parent'] },
          { name: 'nested', type: FieldType.nestedFrames, values: [[createFrame(field)]] },
        ],
      });
      return { data, inspectedFrame: data.fields[1].values[0][0] };
    },
  },
];

const triggers = [
  { trigger: 'explicit inspection', value: 'hello world', custom: { inspect: true } },
  { trigger: 'oversized text', value: OVERSIZED_TEXT, custom: { wrapText: false } },
  { trigger: 'the wrapping fallback', value: OVERSIZED_TEXT, custom: { wrapText: true } },
];

const cases = layouts.flatMap((layout) => triggers.map((trigger) => ({ ...layout, ...trigger })));

describe('TableNG cell inspection', () => {
  const user = userEvent.setup();

  const inspectButton = selectors.components.Panels.Visualization.TableNG.cellActions.inspectButton;
  const inspectLastRow = async () => user.click(screen.getAllByTestId(inspectButton).at(-1)!);

  beforeAll(() => {
    mockBoundingClientRect({ width: 800, height: 600 });
  });

  beforeEach(() => {
    jest.mocked(copyTextToClipboard).mockClear();
  });

  describe('built-in viewer', () => {
    it.each(cases)('shows and copies the full value for $trigger in a $layout table', async (testCase) => {
      const { build, value, custom } = testCase;
      const { data } = build({ values: ['first', value], config: { custom } });
      render(<TableNG data={data} width={800} height={600} />);
      await inspectLastRow();

      const dialog = screen.getByRole('dialog', { name: 'Inspect value' });
      expect(dialog.querySelector('pre')?.textContent).toBe(value);
      await user.click(within(dialog).getByText('Copy to Clipboard'));
      expect(copyTextToClipboard).toHaveBeenCalledWith(value, expect.anything());
    });

    it('opens JSON formatted and keeps the raw value one tab away', async () => {
      const value = ' {"region":"eu","ids":[1]} ';
      const frame = createFrame({ values: [value], config: { custom: { inspect: true } } });
      render(<TableNG data={frame} width={800} height={600} autoDetectJsonEnabled />);
      await inspectLastRow();

      const dialog = screen.getByRole('dialog', { name: 'Inspect value' });
      const formatted = '{\n  "region": "eu",\n  "ids": [\n    1\n  ]\n}';
      expect(within(dialog).getByRole('tab', { name: 'Formatted' })).toHaveAttribute('aria-selected', 'true');
      expect(dialog.querySelector('pre')?.textContent).toBe(formatted);
      await user.click(within(dialog).getByText('Copy to Clipboard'));
      expect(copyTextToClipboard).toHaveBeenLastCalledWith(formatted, expect.anything());

      await user.click(within(dialog).getByRole('tab', { name: 'Plain text' }));
      expect(dialog.querySelector('pre')?.textContent).toBe(value);
      await user.click(within(dialog).getByText('Copy to Clipboard'));
      expect(copyTextToClipboard).toHaveBeenLastCalledWith(value, expect.anything());
    });

    it('closes when dismissed', async () => {
      const frame = createFrame({ values: ['hello'], config: { custom: { inspect: true } } });
      render(<TableNG data={frame} width={800} height={600} />);
      await inspectLastRow();
      await user.click(screen.getByRole('button', { name: 'Close' }));
      expect(screen.getByRole('gridcell', { name: 'hello' })).toBeInTheDocument();
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });
  });

  describe('onInspectCell', () => {
    const onInspectCell = jest.fn<void, [TableCellInspection]>();

    beforeEach(() => {
      onInspectCell.mockClear();
    });

    it.each(cases)('replaces the built-in viewer for $trigger in a $layout table', async (testCase) => {
      const { build, value, custom } = testCase;
      const { data, inspectedFrame } = build({ values: ['first', value], config: { custom } });
      render(<TableNG data={data} width={800} height={600} onInspectCell={onInspectCell} />);
      await inspectLastRow();

      expect(onInspectCell).toHaveBeenCalledTimes(1);
      const { frame, field, ...cell } = onInspectCell.mock.calls[0][0];
      expect(frame.fields.indexOf(field)).toBe(0);
      expect(inspectedFrame.fields.indexOf(field)).toBe(0);
      expect(cell).toEqual({
        rowIndex: 1,
        value,
        mode: TableCellInspectorMode.text,
        plainText: value,
        formattedText: value,
      });
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });

    it('identifies the source row on a later page of a sorted table', async () => {
      const frame = createFrame({ values: ['b', 'a', 'c'], config: { custom: { inspect: true } } });
      render(
        <TableNG
          data={frame}
          width={800}
          height={600}
          sortBy={[{ displayName: 'message', desc: true }]}
          enablePagination
          pageSize={1}
          onInspectCell={onInspectCell}
        />
      );
      await user.click(screen.getByRole('button', { name: /next page/i }));
      expect(screen.getByRole('gridcell', { name: 'b' })).toBeInTheDocument();
      await inspectLastRow();
      expect(onInspectCell).toHaveBeenCalledWith(expect.objectContaining({ rowIndex: 0, value: 'b' }));
    });

    it('passes the field of the frame for JSON cells, which render from a display copy', async () => {
      const value = { region: 'eu' };
      const frame = createFrame({
        type: FieldType.other,
        values: [value],
        config: { custom: { inspect: true, cellOptions: { type: TableCellDisplayMode.JSONView } } },
      });
      render(<TableNG data={frame} width={800} height={600} onInspectCell={onInspectCell} />);
      await inspectLastRow();

      const { field, value: inspectedValue, mode, plainText, formattedText } = onInspectCell.mock.calls[0][0];
      expect(frame.fields.indexOf(field)).toBe(0);
      expect(inspectedValue).toBe(value);
      expect({ mode, plainText, formattedText }).toEqual({
        mode: TableCellInspectorMode.code,
        plainText: '{"region":"eu"}',
        formattedText: '{\n  "region": "eu"\n}',
      });
    });

    it('formats a geometry as WKT and keeps the original geometry as the value', async () => {
      const value = new Point(fromLonLat([-74.0445, 40.6892]));
      const frame = createFrame({ type: FieldType.geo, values: [value], config: { custom: { inspect: true } } });
      render(<TableNG data={frame} width={800} height={600} onInspectCell={onInspectCell} />);
      const wkt = 'POINT(-74.0445 40.68919999999997)';
      await screen.findByRole('gridcell', { name: wkt });
      await inspectLastRow();

      const { value: inspectedValue, mode, plainText, formattedText } = onInspectCell.mock.calls[0][0];
      expect(inspectedValue).toBe(value);
      expect({ mode, plainText, formattedText }).toEqual({
        mode: TableCellInspectorMode.code,
        plainText: wkt,
        formattedText: wkt,
      });
    });

    it('calls the latest callback after the host replaces it', async () => {
      const frame = createFrame({ values: ['hello'], config: { custom: { inspect: true } } });
      const previous = jest.fn();
      const { rerender } = render(<TableNG data={frame} width={800} height={600} onInspectCell={previous} />);
      rerender(<TableNG data={frame} width={800} height={600} onInspectCell={onInspectCell} />);
      await inspectLastRow();
      expect(onInspectCell).toHaveBeenCalledTimes(1);
      expect(previous).not.toHaveBeenCalled();
    });
  });
});
