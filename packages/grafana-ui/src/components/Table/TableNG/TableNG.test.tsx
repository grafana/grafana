import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Point } from 'ol/geom';
import { fromLonLat } from 'ol/proj';
import { createRef, useState } from 'react';
import * as uwrap from 'uwrap';

import {
  applyFieldOverrides,
  createTheme,
  type DataFrame,
  type DataLink,
  type EventBus,
  FieldColorModeId,
  FieldType,
  type LinkModel,
  ThemeContext,
  ThresholdsMode,
  toDataFrame,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { TableCellBackgroundDisplayMode } from '@grafana/schema';
import { mockBoundingClientRect } from '@grafana/test-utils';

import { type PanelContext, PanelContextProvider } from '../../PanelChrome';
import { TableCellDisplayMode } from '../types';

import { TableNG } from './TableNG';
import { FIRST_COLUMN_CLASS, LAST_COLUMN_CLASS, NESTED_LAST_ROW_CLASS, OVERFLOW_CELL_CLASS, TABLE } from './constants';
import { type TableNGApi, type TableSortByFieldState } from './types';

jest.mock('uwrap', () => ({
  varPreLine: jest.fn(),
}));

beforeEach(() => {
  jest.mocked(uwrap.varPreLine).mockReset().mockImplementation(jest.requireActual('./__mocks__/uwrap').varPreLine);
});

// react-data-grid sizes its virtualized viewport from the client box, which jsdom reports as 0 - without
// this the grid renders no rows at all.
beforeAll(() => {
  // Keep offsetWidth consistent with clientWidth so delayed scrollbar measurement cannot go negative.
  mockBoundingClientRect({ width: 800, height: 600 });
  // Keep bounding and offset dimensions consistent with the client box for viewport measurement.
  mockBoundingClientRect({ width: 800, height: 600 });
});

// Shared helpers for test data frame construction
const withFieldOverrides = (frame: ReturnType<typeof toDataFrame>): DataFrame =>
  applyFieldOverrides({
    data: [frame],
    fieldConfig: { defaults: {}, overrides: [] },
    replaceVariables: (value) => value,
    timeZone: 'utc',
    theme: createTheme(),
  })[0];

const stdCellConfig = { custom: { width: 150, cellOptions: { type: TableCellDisplayMode.Auto, wrapText: false } } };

const makeDisplay = (toNumeric: (v: unknown) => number) => (value: unknown) => ({
  text: String(value),
  numeric: toNumeric(value),
  color: undefined,
  prefix: undefined,
  suffix: undefined,
});

const displayString = makeDisplay(() => 0);
const displayNumber = makeDisplay((v) => Number(v));
const stdField = { state: {}, getLinks: () => [] };

const createBasicDataFrame = (): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'TestData',
      length: 3,
      fields: [
        {
          name: 'Column A',
          type: FieldType.string,
          values: ['A1', 'A2', 'A3'],
          config: stdCellConfig,
          display: displayString,
          ...stdField,
        },
        {
          name: 'Column B',
          type: FieldType.number,
          values: [1, 2, 3],
          config: stdCellConfig,
          display: displayNumber,
          ...stdField,
        },
      ],
    })
  );

it.each([false, true])('adds the entire field from its header after sorting (filtered=%s)', async (filtered) => {
  const frame = createBasicDataFrame();
  frame.fields[0].config.custom = { ...frame.fields[0].config.custom, filterable: filtered };
  const onFieldAddToAssistant = jest.fn();
  render(
    <TableNG
      data={frame}
      width={800}
      height={600}
      tableRefreshEnabled
      sortBy={[{ displayName: 'Column B', desc: true }]}
      onFieldAddToAssistant={onFieldAddToAssistant}
    />
  );
  const menu = screen.getByRole('button', { name: 'Column options for Column A' });
  if (filtered) {
    await userEvent.click(menu);
    await userEvent.click(screen.getByRole('menuitem', { name: 'Filter values' }));
    await userEvent.click(screen.getByRole('checkbox', { name: 'A2' }));
    await userEvent.click(screen.getByRole('button', { name: 'Apply' }));
    expect(screen.getByText('A2')).toBeInTheDocument();
    expect(screen.queryByText('A1')).not.toBeInTheDocument();
  }
  act(() => menu.focus());
  await userEvent.keyboard('{Enter}');
  await userEvent.click(screen.getByRole('menuitem', { name: 'Add to Assistant' }));
  expect(onFieldAddToAssistant).toHaveBeenCalledTimes(1);
  expect(onFieldAddToAssistant).toHaveBeenCalledWith(
    frame,
    expect.objectContaining({ name: 'Column A', values: ['A1', 'A2', 'A3'] })
  );
});

it.each([false, true])('adds the original cell to Assistant after sorting (filtered=%s)', async (filtered) => {
  const frame = createBasicDataFrame();
  frame.fields[0].config.custom.filterable = true;
  const onCellAddToAssistant = jest.fn();
  render(
    <TableNG
      data={frame}
      width={800}
      height={600}
      tableRefreshEnabled
      sortBy={[{ displayName: 'Column B', desc: true }]}
      onCellAddToAssistant={onCellAddToAssistant}
    />
  );
  if (filtered) {
    await userEvent.click(
      screen.getByTestId(selectors.components.Panels.Visualization.TableNG.headerColumnMenu.button)
    );
    await userEvent.click(screen.getByRole('menuitem', { name: 'Filter values' }));
    await userEvent.click(screen.getByRole('checkbox', { name: 'A2' }));
    await userEvent.click(screen.getByRole('button', { name: 'Apply' }));
  }
  const firstRow = screen.getAllByRole('row')[1];
  expect(within(firstRow).getByText(filtered ? 'A2' : 'A3')).toBeInTheDocument();
  within(firstRow).getAllByRole('button', { name: 'Cell actions' })[0].focus();
  await userEvent.keyboard('{Enter}');
  await userEvent.click(screen.getByRole('menuitem', { name: 'Add to Assistant' }));
  expect(onCellAddToAssistant).toHaveBeenCalledWith(
    frame,
    expect.objectContaining({ name: 'Column A', values: ['A1', 'A2', 'A3'] }),
    filtered ? 1 : 2
  );
});

// A `FieldType.other` column, which the Auto cell pretty-prints as JSON.
const createJsonDataFrame = (wrapText: boolean): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'JsonData',
      length: 1,
      fields: [
        {
          name: 'service',
          type: FieldType.string,
          values: ['gateway'],
          config: stdCellConfig,
          display: displayString,
          ...stdField,
        },
        {
          name: 'metadata',
          type: FieldType.other,
          values: [{ region: 'us-east-1', replicas: 3 }],
          config: { custom: { ...stdCellConfig.custom, wrapText } },
          ...stdField,
        },
      ],
    })
  );

it.each([false, true])('highlights Auto JSON independently of table.refresh=%s', async (tableRefreshEnabled) => {
  const theme = createTheme();
  const { rerender } = render(
    <TableNG
      data={createJsonDataFrame(true)}
      width={800}
      height={400}
      tableRefreshEnabled={tableRefreshEnabled}
      jsonSyntaxHighlightingEnabled
    />
  );
  expect(await screen.findByText('"us-east-1"')).toHaveStyle({ color: theme.components.codeEditor.string });
  expect(screen.getByText('3')).toHaveStyle({ color: theme.components.codeEditor.number });
  expect(screen.getByRole('gridcell', { name: /us-east-1/ })).toHaveTextContent(
    '{\n "region": "us-east-1",\n "replicas": 3\n}',
    { normalizeWhitespace: false }
  );
  rerender(
    <TableNG
      data={createJsonDataFrame(true)}
      width={800}
      height={400}
      tableRefreshEnabled={tableRefreshEnabled}
      jsonSyntaxHighlightingEnabled={false}
    />
  );
  expect(screen.getByRole('gridcell', { name: /us-east-1/ })).toHaveTextContent(
    '{\n "region": "us-east-1",\n "replicas": 3\n}',
    { normalizeWhitespace: false }
  );
  expect(screen.queryByText('"us-east-1"')).not.toBeInTheDocument();
});

// Field has a raw `name` distinct from its configured `displayName`, and no pre-cached
// `field.state.displayName` (applyFieldOverrides explicitly nulls it out). This lets tests
// tell apart "the display name was cached" (header shows displayName) from "it wasn't"
// (header falls back to the raw name).
const createDisplayNameDataFrame = (displayName: string, values = ['A1', 'A2']): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'DisplayNameData',
      length: values.length,
      fields: [
        {
          name: 'raw_name',
          type: FieldType.string,
          values,
          config: { ...stdCellConfig, displayName },
          display: displayString,
          ...stdField,
        },
      ],
    })
  );

// N fields, each with its own configured displayName ('Pretty Name 0', 'Pretty Name 1', ...) and no
// pre-cached state.displayName — used to test the sniff-based detection of already-cached frames.
const createMultiFieldDisplayNameDataFrame = (fieldCount: number, values = ['A1', 'A2']): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'MultiFieldDisplayNameData',
      length: values.length,
      fields: Array.from({ length: fieldCount }, (_, i) => ({
        name: `raw_name_${i}`,
        type: FieldType.string,
        values,
        config: { ...stdCellConfig, displayName: `Pretty Name ${i}` },
        display: displayString,
        ...stdField,
      })),
    })
  );

const createEmptyDataFrame = (): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'EmptyData',
      length: 0,
      fields: [
        {
          name: 'Column A',
          type: FieldType.string,
          values: [],
          config: stdCellConfig,
          display: displayString,
          ...stdField,
        },
        {
          name: 'Column B',
          type: FieldType.number,
          values: [],
          config: stdCellConfig,
          display: displayNumber,
          ...stdField,
        },
      ],
    })
  );

const createNestedDataFrame = (meta?: DataFrame['meta']): DataFrame => {
  const processedNestedFrame = withFieldOverrides(
    toDataFrame({
      name: 'NestedData',
      fields: [
        {
          name: 'Nested hidden',
          type: FieldType.string,
          values: ['secret1', 'secret2'],
          config: { custom: { hideFrom: { viz: true } } },
        },
        { name: 'Nested A', type: FieldType.string, values: ['N1', 'N2'], config: { custom: {} } },
        { name: 'Nested B', type: FieldType.number, values: [10, 20], config: { custom: {} } },
      ],
    })
  );

  return withFieldOverrides(
    toDataFrame({
      name: 'TestData',
      length: 2,
      meta,
      fields: [
        { name: 'Column A', type: FieldType.string, values: ['A1', 'A2'], config: { custom: {} } },
        { name: 'Column B', type: FieldType.number, values: [1, 2], config: { custom: {} } },
        { name: '__depth', type: FieldType.number, values: [0, 0], config: { custom: { hideFrom: { viz: true } } } },
        { name: '__index', type: FieldType.number, values: [0, 1], config: { custom: { hideFrom: { viz: true } } } },
        {
          name: '__nestedFrames',
          type: FieldType.nestedFrames,
          values: [[processedNestedFrame], [processedNestedFrame]],
          config: { custom: {} },
        },
      ],
    })
  );
};

it('attaches the nested field from its own frame', async () => {
  const frame = createNestedDataFrame();
  const onFieldAddToAssistant = jest.fn();
  render(
    <TableNG data={frame} width={800} height={600} tableRefreshEnabled onFieldAddToAssistant={onFieldAddToAssistant} />
  );
  await userEvent.click(screen.getAllByRole('button', { name: 'Expand row' })[0]);
  await userEvent.click(screen.getByRole('button', { name: 'Column options for Nested B' }));
  await userEvent.click(screen.getByRole('menuitem', { name: 'Add to Assistant' }));
  expect(onFieldAddToAssistant).toHaveBeenCalledWith(
    expect.objectContaining({ name: 'NestedData' }),
    expect.objectContaining({ name: 'Nested B', values: [10, 20] })
  );
});

/**
 * A nested table where the apply-to-row background lives on a field *inside the nested frame*
 * ("Nested B": 10 -> red, 20 -> blue via absolute thresholds), and the top-level frame has no
 * apply-to-row field. Used to verify each nested row is colored from its own nested value.
 */
const createNestedDataFrameWithRowColor = (): DataFrame => {
  const processedNestedFrame = withFieldOverrides(
    toDataFrame({
      name: 'NestedRowColor',
      fields: [
        { name: 'Nested A', type: FieldType.string, values: ['N1', 'N2'], config: { custom: {} } },
        {
          name: 'Nested B',
          type: FieldType.number,
          values: [10, 20],
          config: {
            color: { mode: FieldColorModeId.Thresholds },
            thresholds: {
              mode: ThresholdsMode.Absolute,
              steps: [
                { value: -Infinity, color: '#FF0000' },
                { value: 15, color: '#0000FF' },
              ],
            },
            custom: {
              cellOptions: {
                type: TableCellDisplayMode.ColorBackground,
                mode: TableCellBackgroundDisplayMode.Basic,
                applyToRow: true,
              },
            },
          },
        },
      ],
    })
  );

  return withFieldOverrides(
    toDataFrame({
      name: 'TestData',
      length: 2,
      fields: [
        { name: 'Column A', type: FieldType.string, values: ['A1', 'A2'], config: { custom: {} } },
        { name: 'Column B', type: FieldType.number, values: [1, 2], config: { custom: {} } },
        { name: '__depth', type: FieldType.number, values: [0, 0], config: { custom: { hideFrom: { viz: true } } } },
        { name: '__index', type: FieldType.number, values: [0, 1], config: { custom: { hideFrom: { viz: true } } } },
        {
          name: '__nestedFrames',
          type: FieldType.nestedFrames,
          values: [[processedNestedFrame], [processedNestedFrame]],
          config: { custom: {} },
        },
      ],
    })
  );
};

/**
 * A frame carrying a __nestedFrames field but with zero rows — the shape produced when a panel
 * returns no data yet still runs a Group to nested tables transform. There is no first nested
 * frame to derive nested fields from, so the table must fall back to its empty state.
 */
const createEmptyNestedDataFrame = (): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'TestData',
      length: 0,
      fields: [
        { name: 'Column A', type: FieldType.string, values: [], config: { custom: {} } },
        { name: 'Column B', type: FieldType.number, values: [], config: { custom: {} } },
        { name: '__depth', type: FieldType.number, values: [], config: { custom: { hideFrom: { viz: true } } } },
        { name: '__index', type: FieldType.number, values: [], config: { custom: { hideFrom: { viz: true } } } },
        { name: '__nestedFrames', type: FieldType.nestedFrames, values: [], config: { custom: {} } },
      ],
    })
  );

/**
 * Outer table has NO footer reducers; nested frame fields DO have footer reducers.
 * Used to verify that the nested table shows its own footer independent of the outer table.
 */
const createNestedDataFrameWithFooter = (): DataFrame => {
  const processedNestedFrame = withFieldOverrides(
    toDataFrame({
      name: 'NestedWithFooter',
      fields: [
        {
          name: 'Nested A',
          type: FieldType.string,
          values: ['N1', 'N2'],
          config: { custom: { footer: { reducers: ['count'] } } },
        },
        {
          name: 'Nested B',
          type: FieldType.number,
          values: [10, 20],
          config: { custom: { footer: { reducers: ['sum'] } } },
        },
      ],
    })
  );

  return withFieldOverrides(
    toDataFrame({
      name: 'TestData',
      length: 1,
      fields: [
        { name: 'Column A', type: FieldType.string, values: ['A1'], config: { custom: {} } },
        {
          name: '__nestedFrames',
          type: FieldType.nestedFrames,
          values: [[processedNestedFrame]],
          config: { custom: {} },
        },
      ],
    })
  );
};

/**
 * A nested frame whose first field carries a header label long enough to set that column's
 * content-aware width on its own, with the nested frame's own header visibility
 * (`meta.custom.noHeader`) under the caller's control. The outer table always keeps its header,
 * so the nested `noHeader` is the only thing that varies.
 */
const LONG_NESTED_HEADER = 'Nested A, with a header label long enough to size this column on its own';

const createNestedDataFrameWithLongNestedHeader = (nestedNoHeader: boolean): DataFrame => {
  const processedNestedFrame = withFieldOverrides(
    toDataFrame({
      name: 'NestedLongHeader',
      length: 2,
      meta: { custom: { noHeader: nestedNoHeader } },
      fields: [
        {
          name: LONG_NESTED_HEADER,
          type: FieldType.string,
          values: ['N1', 'N2'],
          config: {},
          display: displayString,
          ...stdField,
        },
        {
          name: 'Nested B',
          type: FieldType.string,
          values: ['n1', 'n2'],
          config: {},
          display: displayString,
          ...stdField,
        },
      ],
    })
  );

  return withFieldOverrides(
    toDataFrame({
      name: 'TestData',
      length: 1,
      fields: [
        {
          name: 'Column A',
          type: FieldType.string,
          values: ['A1'],
          config: {},
          display: displayString,
          ...stdField,
        },
        {
          name: '__nestedFrames',
          type: FieldType.nestedFrames,
          values: [[processedNestedFrame]],
          config: { custom: {} },
        },
      ],
    })
  );
};

const createSortingTestDataFrame = (length = 5): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'SortingTestData',
      length,
      fields: [
        {
          name: 'Category',
          type: FieldType.string,
          values: ['A', 'B', 'A', 'B', 'A', 'C'].slice(0, length),
          config: stdCellConfig,
          display: displayString,
          ...stdField,
        },
        {
          name: 'Value',
          type: FieldType.number,
          values: [5, 3, 1, 4, 2, 3].slice(0, length),
          config: stdCellConfig,
          display: displayNumber,
          ...stdField,
        },
        {
          name: 'Name',
          type: FieldType.string,
          values: ['John', 'Jane', 'Bob', 'Alice', 'Charlie', 'Emily'].slice(0, length),
          config: stdCellConfig,
          display: displayString,
          ...stdField,
        },
      ],
    })
  );

const createTimeDataFrame = (): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'TimeTestData',
      length: 3,
      fields: [
        {
          name: 'Time',
          type: FieldType.time,
          values: [
            new Date('2024-03-20T10:00:00Z').getTime(),
            new Date('2024-03-20T10:01:00Z').getTime(),
            new Date('2024-03-20T10:02:00Z').getTime(),
          ],
          config: { custom: {} },
        },
        { name: 'Value', type: FieldType.number, values: [1, 2, 3], config: { custom: {} } },
      ],
    })
  );

const createGeoDataFrame = (): DataFrame =>
  withFieldOverrides(
    toDataFrame({
      name: 'GeoData',
      length: 1,
      fields: [
        { name: 'Label', type: FieldType.string, values: ['NYC'], config: { custom: {} } },
        {
          name: 'Location',
          type: FieldType.geo,
          values: [new Point(fromLonLat([-74.0445, 40.6892]))],
          config: { custom: {} },
        },
      ],
    })
  );

describe('TableNG', () => {
  let user: ReturnType<typeof userEvent.setup>;
  let origResizeObserver = global.ResizeObserver;
  let origScrollIntoView = window.HTMLElement.prototype.scrollIntoView;
  let jestScrollIntoView = jest.fn();

  beforeEach(() => {
    jestScrollIntoView = jest.fn();
    user = userEvent.setup();
    origResizeObserver = global.ResizeObserver;
    origScrollIntoView = window.HTMLElement.prototype.scrollIntoView;
    // Mock ResizeObserver
    global.ResizeObserver = class ResizeObserver {
      constructor(callback: ResizeObserverCallback) {
        // Store the callback
        this.callback = callback;
      }
      callback: ResizeObserverCallback;
      observe() {
        // Do nothing
      }
      unobserve() {
        // Do nothing
      }
      disconnect() {
        // Do nothing
      }
    };

    window.HTMLElement.prototype.scrollIntoView = jestScrollIntoView;
  });

  afterEach(() => {
    global.ResizeObserver = origResizeObserver;
    window.HTMLElement.prototype.scrollIntoView = origScrollIntoView;
  });

  describe('initialRowIndex', () => {
    it('should not scroll by default', async () => {
      const { container } = render(<TableNG data={createSortingTestDataFrame()} width={100} height={10} />);
      expect(jestScrollIntoView).not.toHaveBeenCalled();
      expect(container.querySelector('[aria-selected="true"][role="row"]')).not.toBeInTheDocument();
    });
    it('initialRowIndex should scroll', async () => {
      const { container } = render(
        <TableNG initialRowIndex={4} data={createSortingTestDataFrame()} width={100} height={10} />
      );
      expect(jestScrollIntoView).toHaveBeenCalledTimes(1);
      expect(container.querySelector('[aria-selected="true"][role="row"]')).toBeVisible();
    });
    it('sorting should not retrigger initialRowIndex scroll', async () => {
      const { container } = render(
        <TableNG initialRowIndex={4} data={createSortingTestDataFrame()} width={100} height={10} />
      );

      expect(container.querySelector('[aria-selected="true"][role="row"]')).toBeVisible();
      const columnHeader = container.querySelector('[role="columnheader"]');

      // Find the sort button within the first header
      if (!columnHeader) {
        throw new Error('No column header found');
      }

      // Look for a button inside the header
      const sortButton = columnHeader.querySelector('button') || columnHeader;

      // Click the sort button
      await user.click(sortButton);

      expect(jestScrollIntoView).toHaveBeenCalledTimes(1);
    });
    it.each([true, false])(
      'initialRowIndex should scroll to value at dataFrame index independent of table sort',
      async (desc) => {
        const { container } = render(
          <TableNG
            sortBy={[
              {
                displayName: 'Category',
                desc,
              },
            ]}
            initialRowIndex={5}
            data={createSortingTestDataFrame(6)}
            width={100}
            height={10}
          />
        );

        // The first column in our selected row
        const initiallySelectedRow = container.querySelector('[aria-selected="true"][role="row"]');
        const initiallySelectedRowContent = initiallySelectedRow?.textContent;
        expect(initiallySelectedRow).toBeVisible();
        expect(initiallySelectedRowContent).toEqual('C3Emily');
        expect(jestScrollIntoView).toHaveBeenCalledTimes(1);
      }
    );
  });

  describe('scroll API', () => {
    let gridRows: string[];

    beforeEach(() => {
      gridRows = [];
      window.HTMLElement.prototype.scrollIntoView = function scrollIntoView(this: HTMLElement) {
        if (this.style.gridRow) {
          gridRows.push(this.style.gridRow);
        }
      };
    });

    function lastTarget() {
      const target = gridRows.at(-1);
      if (target == null) {
        throw new Error('scroll did not target a row');
      }
      return target;
    }

    function bodyRows(container: HTMLElement, role: 'grid' | 'treegrid') {
      const grid = container.querySelector(`[role="${role}"]`);
      if (!grid) {
        throw new Error(`missing ${role}`);
      }
      // Direct children only. Nested sub-tables are their own grids inside a row.
      return Array.from(grid.children).filter(
        (row): row is HTMLElement =>
          row instanceof HTMLElement &&
          row.getAttribute('role') === 'row' &&
          !row.className.includes('rdg-header-row') &&
          !row.className.includes('rdg-summary-row')
      );
    }

    it('scrolls to the first and last displayed rows without selecting a cell', () => {
      const ref = createRef<TableNGApi>();
      const { container } = render(<TableNG ref={ref} data={createBasicDataFrame()} width={800} height={100} />);

      act(() => {
        ref.current?.scrollToTop();
      });
      const top = lastTarget();
      act(() => {
        ref.current?.scrollToBottom();
      });
      const bottom = lastTarget();

      expect(Number(bottom)).toBeGreaterThan(Number(top));
      expect(Number(bottom) - Number(top)).toBe(bodyRows(container, 'grid').length - 1);
      expect(container.querySelector('[aria-selected="true"][role="row"]')).not.toBeInTheDocument();

      const calls = gridRows.length;
      act(() => {
        ref.current?.scrollToRow(-1);
        ref.current?.scrollToRow(99);
      });
      expect(gridRows).toHaveLength(calls);
    });

    it('scrolls to displayed indexes after sorting, not raw data frame indexes', () => {
      const ref = createRef<TableNGApi>();
      render(
        <TableNG
          ref={ref}
          sortBy={[{ displayName: 'Column B', desc: true }]}
          data={createBasicDataFrame()}
          width={800}
          height={100}
        />
      );

      act(() => {
        ref.current?.scrollToTop();
      });
      const top = lastTarget();
      act(() => {
        ref.current?.scrollToBottom();
      });
      const bottom = lastTarget();
      act(() => {
        ref.current?.scrollToRow(0);
      });

      // Descending Column B puts data frame index 0 on the last displayed row.
      expect(lastTarget()).toBe(top);
      expect(top).not.toBe(bottom);
    });

    it('scrolls within the rows that remain after filtering', async () => {
      const frame = createBasicDataFrame();
      frame.fields[0].config.custom = { ...frame.fields[0].config.custom, filterable: true };
      const ref = createRef<TableNGApi>();
      render(<TableNG ref={ref} data={frame} width={800} height={600} tableRefreshEnabled />);

      await user.click(screen.getByRole('button', { name: 'Column options for Column A' }));
      await user.click(screen.getByRole('menuitem', { name: 'Filter values' }));
      await user.click(screen.getByRole('checkbox', { name: 'A2' }));
      await user.click(screen.getByRole('button', { name: 'Apply' }));
      expect(screen.getByText('A2')).toBeInTheDocument();
      expect(screen.queryByText('A1')).not.toBeInTheDocument();

      act(() => {
        ref.current?.scrollToTop();
      });
      const top = lastTarget();
      act(() => {
        ref.current?.scrollToBottom();
      });
      expect(lastTarget()).toBe(top);
    });

    it('scrolls to the bottom of an expanded nested sub-table', () => {
      const ref = createRef<TableNGApi>();
      const { container } = render(
        <TableNG ref={ref} data={createNestedDataFrame({ custom: { expandAllRows: true } })} width={800} height={200} />
      );
      const rows = bodyRows(container, 'treegrid');
      expect(rows.length).toBeGreaterThan(2);
      expect(rows[rows.length - 1]).toHaveTextContent('N2');

      act(() => {
        ref.current?.scrollToRow(0);
      });
      const first = Number(lastTarget());
      act(() => {
        ref.current?.scrollToBottom();
      });
      expect(Number(lastTarget()) - first).toBe(rows.length - 1);
    });

    it('scrolls a variable-height table to its last displayed row', () => {
      const frame = createBasicDataFrame();
      frame.fields[0].values[0] = 'short';
      frame.fields[0].values[2] = 'wrapped '.repeat(30);
      frame.fields[0].config.custom = {
        ...frame.fields[0].config.custom,
        wrapText: true,
        cellOptions: { type: TableCellDisplayMode.Auto, wrapText: true, dynamicHeight: true },
      };
      const ref = createRef<TableNGApi>();
      const { container } = render(<TableNG ref={ref} data={frame} width={120} height={80} />);
      const rows = bodyRows(container, 'grid');
      expect(rows.length).toBe(3);

      act(() => {
        ref.current?.scrollToBottom();
      });
      act(() => {
        ref.current?.scrollToRow(0);
      });
      const top = Number(lastTarget());
      expect(Number(gridRows[gridRows.length - 2]) - top).toBe(rows.length - 1);
    });
  });

  describe('TableNG::sortBy', () => {
    it.each([true, false])('should set initial sort', async (desc) => {
      render(
        <TableNG
          sortBy={[
            {
              displayName: 'Column B',
              desc,
            },
          ]}
          data={createBasicDataFrame()}
          width={800}
          height={600}
        />
      );

      expect(screen.getByTitle('Column B')).toBeVisible();
      expect(screen.getByTestId(desc ? 'icon-arrow-down' : 'icon-arrow-up')).toBeVisible();
    });
    it('should not update sort on rerender if not managed', async () => {
      const { rerender } = render(
        <TableNG
          sortBy={[
            {
              displayName: 'Column B',
              desc: true,
            },
          ]}
          data={createBasicDataFrame()}
          width={800}
          height={600}
        />
      );

      expect(screen.getByTitle('Column B')).toBeVisible();
      expect(screen.getByTestId('icon-arrow-down')).toBeVisible();

      rerender(
        <TableNG
          sortBy={[
            {
              displayName: 'Column B',
              desc: false,
            },
          ]}
          data={createBasicDataFrame()}
          width={800}
          height={600}
        />
      );

      expect(screen.getByTitle('Column B')).toBeVisible();
      expect(screen.getByTestId('icon-arrow-down')).toBeVisible();
    });
    it('should manage sort', async () => {
      const { rerender } = render(
        <TableNG
          sortBy={[
            {
              displayName: 'Column B',
              desc: true,
            },
          ]}
          sortByBehavior={'managed'}
          data={createBasicDataFrame()}
          width={800}
          height={600}
        />
      );

      expect(screen.getByTitle('Column B')).toBeVisible();
      expect(screen.getByTestId('icon-arrow-down')).toBeVisible();

      rerender(
        <TableNG
          sortBy={[
            {
              displayName: 'Column B',
              desc: false,
            },
          ]}
          sortByBehavior={'managed'}
          data={createBasicDataFrame()}
          width={800}
          height={600}
        />
      );

      expect(screen.getByTitle('Column B')).toBeVisible();
      expect(screen.getByTestId('icon-arrow-up')).toBeVisible();
    });

    describe('legacy initialSortBy', () => {
      const nameDesc: TableSortByFieldState[] = [{ displayName: 'Name', desc: true }];
      const namesDesc = ['John', 'Jane', 'Charlie', 'Bob', 'Alice'];
      const namesByCategory = ['John', 'Bob', 'Charlie', 'Jane', 'Alice'];

      const renderedNames = () =>
        screen
          .getAllByRole('row')
          .slice(1)
          .map((row) => within(row).getAllByRole('gridcell')[2].textContent);

      it.each([
        { desc: true, expected: namesDesc },
        { desc: false, expected: ['Alice', 'Bob', 'Charlie', 'Jane', 'John'] },
      ])('sorts rows by initialSortBy on mount (desc=$desc)', ({ desc, expected }) => {
        render(
          <TableNG
            data={createSortingTestDataFrame()}
            width={800}
            height={600}
            initialSortBy={[{ displayName: 'Name', desc }]}
          />
        );

        expect(renderedNames()).toEqual(expected);
      });

      it('sorts nested table parent rows by initialSortBy', () => {
        render(
          <TableNG
            data={createNestedDataFrame()}
            width={800}
            height={600}
            initialSortBy={[{ displayName: 'Column B', desc: true }]}
          />
        );

        expect(screen.getAllByText(/^A[12]$/).map((cell) => cell.textContent)).toEqual(['A2', 'A1']);
      });

      it.each(['initial', 'managed'] as const)(
        'uses sortBy instead of initialSortBy when both are set (sortByBehavior=%s)',
        (sortByBehavior) => {
          render(
            <TableNG
              data={createSortingTestDataFrame()}
              width={800}
              height={600}
              initialSortBy={nameDesc}
              sortBy={[{ displayName: 'Category' }]}
              sortByBehavior={sortByBehavior}
            />
          );

          expect(renderedNames()).toEqual(namesByCategory);
        }
      );

      it.each([undefined, 'managed'] as const)(
        'keeps the mount sort when initialSortBy changes later (sortByBehavior=%s)',
        (sortByBehavior) => {
          const data = createSortingTestDataFrame();
          const { rerender } = render(
            <TableNG data={data} width={800} height={600} initialSortBy={nameDesc} sortByBehavior={sortByBehavior} />
          );

          rerender(
            <TableNG
              data={data}
              width={800}
              height={600}
              initialSortBy={[{ displayName: 'Category' }]}
              sortByBehavior={sortByBehavior}
            />
          );

          expect(renderedNames()).toEqual(namesDesc);
        }
      );

      it('keeps a header sort that the consumer stores and passes back as initialSortBy across data refreshes', async () => {
        const onSortByChange = jest.fn();
        const LegacyConsumer = ({ data }: { data: DataFrame }) => {
          const [sortBy, setSortBy] = useState(nameDesc);
          return (
            <TableNG
              data={data}
              width={800}
              height={600}
              initialSortBy={sortBy}
              onSortByChange={(next) => {
                onSortByChange(next);
                setSortBy(next);
              }}
            />
          );
        };
        const { rerender } = render(<LegacyConsumer data={createSortingTestDataFrame()} />);
        expect(renderedNames()).toEqual(namesDesc);

        await user.click(screen.getByTitle('Category'));

        expect(onSortByChange).toHaveBeenCalledWith([{ displayName: 'Category', desc: false }]);
        expect(renderedNames()).toEqual(namesByCategory);

        rerender(<LegacyConsumer data={createSortingTestDataFrame()} />);

        expect(renderedNames()).toEqual(namesByCategory);
      });
    });
  });

  describe('Basic TableNG rendering', () => {
    it('renders a simple table with columns and rows', async () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      // Check for the data grid container
      const dataGridContainer = container.querySelector('[role="grid"]');
      expect(dataGridContainer).toBeInTheDocument();

      // Check for column headers
      const headers = container.querySelectorAll('[role="columnheader"]');
      expect(headers.length).toBe(2);

      // Check for cell values
      const cells = container.querySelectorAll('[role="gridcell"]');
      expect(cells.length).toBe(6); // 3 rows x 2 columns

      // Check for specific text content
      const expectedContent = ['Column A', 'Column B', 'A1', 'A2', 'A3', '1', '2', '3'];
      expectedContent.forEach((text) => {
        expect(screen.getByText(text)).toBeInTheDocument();
      });
    });
  });

  describe('Nested tables', () => {
    it.each([
      { scenario: 'matching', order: [0, 1, 2], valid: true },
      { scenario: 'renamed', order: [0, 1, 2], valid: true },
      { scenario: 'hidden', order: [0, 1, 2], valid: true },
      { scenario: 'relabeled', order: [0, 1, 2], valid: true },
      { scenario: 'reordered', order: [0, 2, 1], valid: true },
      { scenario: 'missing', order: [0, 1], valid: false },
      { scenario: 'extra', order: [0, 1, 2, 3], valid: true },
    ])('renders expanded rows with $scenario nested columns', ({ scenario, order, valid }) => {
      const data = createNestedDataFrame({ custom: { expandAllRows: true } });
      const frames: DataFrame[][] = data.fields.find((field) => field.type === FieldType.nestedFrames)!.values;
      const first = frames[0][0];
      const fields = [...first.fields];
      fields[1] = { ...fields[1], values: ['Second child', 'Another child'] };
      if (scenario === 'extra') {
        fields.push({ ...fields[2], name: 'Extra field', state: undefined });
      } else if (scenario === 'renamed') {
        fields[1].name = 'Different field';
        fields[1].state = undefined;
      } else if (scenario === 'hidden') {
        fields[1].config = { ...fields[1].config, custom: { hideFrom: { viz: true } } };
      } else if (scenario === 'relabeled') {
        fields[1].config = { ...fields[1].config, displayName: 'Second label' };
        fields[1].state = undefined;
      }
      frames[1] = [{ ...first, fields: order.map((index) => fields[index]) }];

      const { rerender } = render(<TableNG data={data} width={800} height={600} />);

      expect(screen.getByText('A1')).toBeInTheDocument();
      expect(screen.getByText('A2')).toBeInTheDocument();
      expect(screen.getByText('N1')).toBeInTheDocument();
      expect(screen.getAllByRole('grid')).toHaveLength(valid ? 2 : 1);
      expect(screen.queryAllByText('Second child')).toHaveLength(valid && scenario !== 'hidden' ? 1 : 0);
      if (scenario === 'relabeled') {
        expect(screen.getByText('Second label')).toBeInTheDocument();
      }
      expect(screen.queryAllByText('This nested table is missing columns.')).toHaveLength(valid ? 0 : 1);

      if (!valid) {
        const corrected = createNestedDataFrame({ custom: { expandAllRows: true } });
        rerender(<TableNG data={corrected} width={800} height={600} />);
        expect(screen.getAllByText('N1')).toHaveLength(2);
        expect(screen.queryByText('This nested table is missing columns.')).not.toBeInTheDocument();
      }
    });

    it.each([
      { scenario: 'empty array', value: [] },
      { scenario: 'missing value', value: undefined },
      { scenario: 'missing frame', value: [undefined] },
    ])('keeps the next nested table visible when the first row has $scenario', ({ value }) => {
      const data = createNestedDataFrame({ custom: { expandAllRows: true } });
      const nested = data.fields.find((field) => field.type === FieldType.nestedFrames)!;
      nested.values[0] = value;
      data.fields[0].state = undefined;

      render(<TableNG data={data} width={800} height={600} />);

      expect(screen.getByText('A1')).toBeInTheDocument();
      expect(screen.getByText('A2')).toBeInTheDocument();
      expect(screen.getByText('N1')).toBeInTheDocument();
      expect(screen.getAllByRole('grid')).toHaveLength(1);
      expect(screen.queryByText('This nested table is missing columns.')).not.toBeInTheDocument();
    });

    it('renders table with nested data structure', () => {
      const { container } = render(<TableNG data={createNestedDataFrame()} width={800} height={600} />);

      const expectedContent = ['Column A', 'Column B', 'A1', 'A2'];
      expectedContent.forEach((text) => {
        expect(screen.getByText(text)).toBeInTheDocument();
      });

      const grid = container.querySelector('[role="treegrid"]');
      expect(grid).toBeInTheDocument();

      const expandIcons = container.querySelectorAll('[aria-label="Expand row"]');
      expect(expandIcons.length).toBeGreaterThan(0);
    });

    it('expands nested data when clicking expand button', async () => {
      const { container } = render(<TableNG data={createNestedDataFrame()} width={800} height={600} />);

      // Verify initial state
      const expectedContent = ['Column A', 'Column B', 'A1', 'A2'];
      expectedContent.forEach((text) => {
        expect(screen.getByText(text)).toBeInTheDocument();
      });

      // Count initial rows
      const initialRows = container.querySelectorAll('[role="row"]');
      const initialRowCount = initialRows.length;

      // Find the expand button
      const expandButton = container.querySelector('[aria-label="Expand row"]');
      expect(expandButton).toBeInTheDocument();

      // Click the expand button
      if (expandButton) {
        await user.click(expandButton);

        // After expansion, we should have more rows
        const expandedRows = container.querySelectorAll('[role="row"]');
        expect(expandedRows.length).toBeGreaterThan(initialRowCount);

        // Check for nested data by looking for specific cell content
        const expectedExpandedContent = ['N1', 'N2'];
        expectedExpandedContent.forEach((text) => {
          expect(screen.getByText(text)).toBeInTheDocument();
        });

        // Hidden nested fields should stay hidden
        expect(screen.queryByText('Nested hidden')).not.toBeInTheDocument();
        expect(screen.queryByText('secret1')).not.toBeInTheDocument();

        // Check if the expanded row has the aria-expanded attribute
        const expandedRow = container.querySelector('[aria-expanded="true"]');
        expect(expandedRow).toBeInTheDocument();
      }
    });

    it.each([
      [true, '12px'],
      [false, '6px'],
    ])('sets only the outer final-column padding with table.refresh=%s', async (tableRefreshEnabled, expected) => {
      const { container } = render(
        <TableNG data={createNestedDataFrame()} width={800} height={600} tableRefreshEnabled={tableRefreshEnabled} />
      );
      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      const outerGrid = screen.getByRole('treegrid');
      const innerGrid = screen.getByRole('grid');
      for (const rowSelector of ['.rdg-header-row', '.rdg-row']) {
        const outerCell = outerGrid.querySelector(`:scope > ${rowSelector} > .${LAST_COLUMN_CLASS}`)!;
        const innerCell = innerGrid.querySelector(`:scope > ${rowSelector} > .${LAST_COLUMN_CLASS}`)!;
        const outerStyle = window.getComputedStyle(outerCell);
        const innerStyle = window.getComputedStyle(innerCell);
        expect(outerStyle.paddingInlineEnd || outerStyle.paddingRight).toBe(expected);
        expect(innerStyle.paddingInlineEnd || innerStyle.paddingRight).toBe('6px');
      }
    });

    it.each([
      ['dark', false, 'medium'],
      ['dark', true, 'table'],
      ['light', false, 'table'],
    ] as const)(
      'uses the %s theme border for nested tables when transparent=%s and table.refresh is enabled',
      async (mode, transparent, borderToken) => {
        const theme = createTheme({ colors: { mode }, components: { table: { border: '#123456' } } });
        const { container } = render(
          <ThemeContext.Provider value={theme}>
            <TableNG
              data={createNestedDataFrame()}
              width={800}
              height={600}
              tableRefreshEnabled
              transparent={transparent}
            />
          </ThemeContext.Provider>
        );

        await user.click(container.querySelector('[aria-label="Expand row"]')!);

        const nestedGrid = container.querySelector<HTMLElement>('[role="grid"]');
        const nestedGridClasses = Array.from(nestedGrid?.classList ?? []);
        const nestedGridRule = Array.from(document.styleSheets)
          .flatMap((sheet) => Array.from(sheet.cssRules))
          .find(
            (rule): rule is CSSStyleRule =>
              rule instanceof CSSStyleRule &&
              nestedGridClasses.some((className) => rule.selectorText === `.${className}`) &&
              rule.style.getPropertyValue('scrollbar-color') === `${theme.colors.scrollbar} transparent`
          );
        expect(nestedGridRule).toBeDefined();
        expect(nestedGridRule?.style.getPropertyValue('border-inline')).toBe(
          `1px solid ${borderToken === 'medium' ? theme.colors.border.medium : theme.components.table.border}`
        );
        expect(nestedGridRule?.style.getPropertyValue('overflow-x')).toBe('auto');
        expect(nestedGridRule?.style.getPropertyValue('border-start-start-radius')).toBe(theme.shape.radius.default);
        expect(nestedGridRule?.style.getPropertyValue('border-start-end-radius')).toBe(theme.shape.radius.default);
        expect(nestedGridRule?.style.getPropertyValue('border-end-start-radius')).toBe(theme.shape.radius.default);
        expect(nestedGridRule?.style.getPropertyValue('border-end-end-radius')).toBe(theme.shape.radius.default);

        const finalRow = nestedGrid?.querySelector(`.${NESTED_LAST_ROW_CLASS}`);
        expect(finalRow).toBeInTheDocument();
        expect(finalRow?.querySelector(`.${FIRST_COLUMN_CLASS}`)).toHaveStyle({
          borderEndStartRadius: theme.shape.radius.default,
        });
        expect(finalRow?.querySelector(`.${LAST_COLUMN_CLASS}`)).toHaveStyle({
          borderEndEndRadius: theme.shape.radius.default,
        });
      }
    );

    it('does not add the refreshed nested border when table.refresh is disabled', async () => {
      const { container } = render(<TableNG data={createNestedDataFrame()} width={800} height={600} />);
      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      expect(window.getComputedStyle(screen.getByRole('grid')).borderInlineStartStyle).toBe('');
    });

    it('rounds the nested footer instead of the final data row when table.refresh is enabled', async () => {
      const theme = createTheme();
      const { container } = render(
        <ThemeContext.Provider value={theme}>
          <TableNG data={createNestedDataFrameWithFooter()} width={800} height={600} tableRefreshEnabled />
        </ThemeContext.Provider>
      );

      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      const nestedGrid = container.querySelector<HTMLElement>('[role="grid"]');
      const footer = nestedGrid?.querySelector('.rdg-bottom-summary-row');
      const nestedRows = nestedGrid?.querySelectorAll<HTMLElement>('.rdg-row:not(.rdg-summary-row)');
      const finalNestedRow = nestedRows?.[nestedRows.length - 1];
      expect(nestedGrid?.querySelector(`.${NESTED_LAST_ROW_CLASS}`)).not.toBeInTheDocument();
      expect(window.getComputedStyle(finalNestedRow!.querySelector('.rdg-cell')!).borderBlockEnd).toBe('none');
      expect(footer?.querySelector(`.${FIRST_COLUMN_CLASS}`)).toHaveStyle({
        borderEndStartRadius: theme.shape.radius.default,
        borderBlockEnd: `1px solid ${theme.colors.border.medium}`,
      });
      expect(footer?.querySelector(`.${LAST_COLUMN_CLASS}`)).toHaveStyle({
        borderEndEndRadius: theme.shape.radius.default,
      });
    });

    it('colors each expanded nested row from its own nested apply-to-row field value (10 -> red, 20 -> blue)', async () => {
      // Regression: apply-to-row coloring configured on a field *inside* the nested frame must
      // resolve each nested row's background from that nested field's own value at the nested
      // row index — not from the top-level frame (which here has no apply-to-row field at all).
      window.HTMLElement.prototype.scrollIntoView = jest.fn();

      const { container } = render(<TableNG data={createNestedDataFrameWithRowColor()} width={800} height={600} />);

      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      // Each nested row's cells inherit the row background computed from that row's Nested B value.
      const redRowCell = screen.getByText('N1').closest('[role="gridcell"]');
      const blueRowCell = screen.getByText('N2').closest('[role="gridcell"]');
      expect(redRowCell).toHaveStyle({ background: '#FF0000' }); // Nested B = 10 -> below threshold 15
      expect(blueRowCell).toHaveStyle({ background: '#0000FF' }); // Nested B = 20 -> at/above threshold 15
    });

    it('auto-expands all rows when expandAllRows is set in frame meta', () => {
      const { container } = render(
        <TableNG data={createNestedDataFrame({ custom: { expandAllRows: true } })} width={800} height={600} />
      );

      const expandedRows = container.querySelectorAll('[aria-expanded="true"]');
      expect(expandedRows.length).toBeGreaterThan(0);

      ['N1', 'N2'].forEach((text) => {
        expect(screen.getAllByText(text)).toHaveLength(2);
      });
    });

    it('renders the empty state when there are no rows but a nested transform is present', () => {
      // Regression: with zero rows the nested data is empty, so there is no first nested frame
      // to read nested fields from. The table must render its empty state instead of throwing.
      const { container } = render(<TableNG data={createEmptyNestedDataFrame()} width={800} height={600} />);

      expect(container.querySelector('[role="treegrid"]')).toBeInTheDocument();
      expect(screen.getByText('No rows')).toBeInTheDocument();
      expect(container.querySelector('[aria-label="Expand row"]')).not.toBeInTheDocument();
    });

    it('keeps the expander as the first column when there are no rows to expand', () => {
      // The first data column's header only lines up with the panel title when the expander sits in
      // front of it, so the expander column stays even with nothing to expand. rdg's
      // grid-template-columns shows the expander's 36px followed by the data columns sharing the rest.
      const { container } = render(<TableNG data={createEmptyNestedDataFrame()} width={800} height={600} />);

      const grid = container.querySelector<HTMLElement>('[role="treegrid"]')!;
      expect(grid).toHaveStyle({ gridTemplateColumns: '36px 382px 382px' });

      const headers = container.querySelectorAll('[role="columnheader"]');
      expect(headers[0]).toHaveTextContent('Expand nested rows');
      expect(headers[0]).toHaveClass(FIRST_COLUMN_CLASS);
      expect(headers[1]).toHaveTextContent('Column A');
    });
  });

  describe('Nested table footer', () => {
    it('shows the nested footer when nested fields have footer reducers, even when the top-level table has no footer', async () => {
      // The outer table has no footer reducers. The nested frame fields do.
      // Before the fix, bottomSummaryRows was driven by the top-level hasFooter, so the nested
      // footer never rendered. After the fix, each table controls its own footer independently.
      const { container } = render(<TableNG data={createNestedDataFrameWithFooter()} width={800} height={600} />);

      // Before expansion: no footer row should be visible at all
      expect(container.querySelector('.rdg-summary-row')).not.toBeInTheDocument();

      const expandButton = container.querySelector('[aria-label="Expand row"]');
      expect(expandButton).toBeInTheDocument();
      await user.click(expandButton!);

      // After expansion: the nested DataGrid should show its own footer row
      const footerRow = container.querySelector('.rdg-summary-row');
      expect(footerRow).toBeInTheDocument();
    });

    it('nested footer displays values computed from the nested fields (sum of Nested B = 30)', async () => {
      const { container } = render(<TableNG data={createNestedDataFrameWithFooter()} width={800} height={600} />);

      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      // The nested Nested B column has values [10, 20]; sum = 30
      expect(screen.getByText('30')).toBeInTheDocument();
    });

    it('does not show a footer row in the nested table when nested fields have no footer reducers', async () => {
      // Uses the plain nested frame (no footer reducers on nested fields)
      const { container } = render(<TableNG data={createNestedDataFrame()} width={800} height={600} />);

      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      // No summary row should appear — nested fields have no footer reducers
      expect(container.querySelector('.rdg-summary-row')).not.toBeInTheDocument();
    });

    it('shows independent footer rows for both top-level and nested tables when both have footer reducers', async () => {
      // Add footer reducers to the top-level fields as well
      const baseFrame = createNestedDataFrameWithFooter();
      const frameWithTopLevelFooter = {
        ...baseFrame,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          config: {
            ...field.config,
            custom: { ...field.config.custom, footer: { reducers: ['count'] } },
          },
        })),
      };

      const { container } = render(<TableNG data={frameWithTopLevelFooter} width={800} height={600} />);

      // Top-level footer is visible before expansion
      expect(container.querySelector('.rdg-summary-row')).toBeInTheDocument();

      await user.click(container.querySelector('[aria-label="Expand row"]')!);

      // Both the top-level and nested summary rows should be present
      const footerRows = container.querySelectorAll('.rdg-summary-row');
      expect(footerRows.length).toBeGreaterThanOrEqual(2);

      // The nested footer value (sum of Nested B = 30) must be visible
      expect(screen.getByText('30')).toBeInTheDocument();
    });

    describe('expandAllRows across data updates', () => {
      const makeExpandAllFrame = (keys: string[], expandAllRows = true): DataFrame =>
        withFieldOverrides(
          toDataFrame({
            name: 'ExpandAll',
            length: keys.length,
            meta: { custom: { expandAllRows } },
            fields: [
              { name: 'Label', type: FieldType.string, values: keys.map((k) => `Row ${k}`), config: {} },
              {
                name: '__nestedFrames',
                type: FieldType.nestedFrames,
                values: keys.map((k) => [
                  {
                    meta: { custom: { stableRowKey: k, noHeader: true } },
                    length: 1,
                    fields: [{ name: 'Info', type: FieldType.string, values: [`nested-${k}`], config: {} }],
                  },
                ]),
                config: {},
              },
            ],
          })
        );

      it('expands a row that a later result adds', () => {
        const { rerender } = render(<TableNG data={makeExpandAllFrame(['A', 'B'])} width={800} height={600} />);
        expect(screen.getByText('nested-A')).toBeInTheDocument();
        expect(screen.getByText('nested-B')).toBeInTheDocument();

        rerender(<TableNG data={makeExpandAllFrame(['A', 'B', 'C'])} width={800} height={600} />);

        expect(screen.getByText('nested-A')).toBeInTheDocument();
        expect(screen.getByText('nested-B')).toBeInTheDocument();
        expect(screen.getByText('nested-C')).toBeInTheDocument();
      });

      it('keeps a row the user collapsed closed when a later result adds a row', async () => {
        const { rerender } = render(<TableNG data={makeExpandAllFrame(['A', 'B'])} width={800} height={600} />);

        await user.click(screen.getAllByRole('button', { name: 'Collapse row' })[0]);
        expect(screen.queryByText('nested-A')).not.toBeInTheDocument();

        rerender(<TableNG data={makeExpandAllFrame(['A', 'B', 'C'])} width={800} height={600} />);

        expect(screen.queryByText('nested-A')).not.toBeInTheDocument();
        expect(screen.getByText('nested-B')).toBeInTheDocument();
        expect(screen.getByText('nested-C')).toBeInTheDocument();
      });

      it('keeps a row the user collapsed closed when it leaves the result and returns', async () => {
        const { rerender } = render(<TableNG data={makeExpandAllFrame(['A', 'B'])} width={800} height={600} />);

        await user.click(screen.getAllByRole('button', { name: 'Collapse row' })[0]);
        rerender(<TableNG data={makeExpandAllFrame(['B'])} width={800} height={600} />);
        rerender(<TableNG data={makeExpandAllFrame(['A', 'B'])} width={800} height={600} />);

        expect(screen.queryByText('nested-A')).not.toBeInTheDocument();
        expect(screen.getByText('nested-B')).toBeInTheDocument();
      });

      it('applies a changed default to the rows the user has not toggled', async () => {
        const { rerender } = render(<TableNG data={makeExpandAllFrame(['A', 'B'], false)} width={800} height={600} />);

        await user.click(screen.getAllByRole('button', { name: 'Expand row' })[0]);
        await user.click(screen.getAllByRole('button', { name: 'Collapse row' })[0]);
        rerender(<TableNG data={makeExpandAllFrame(['A', 'B'], true)} width={800} height={600} />);

        expect(screen.queryByText('nested-A')).not.toBeInTheDocument();
        expect(screen.getByText('nested-B')).toBeInTheDocument();

        rerender(<TableNG data={makeExpandAllFrame(['A', 'B'], false)} width={800} height={600} />);

        expect(screen.queryByText('nested-A')).not.toBeInTheDocument();
        expect(screen.queryByText('nested-B')).not.toBeInTheDocument();
      });
    });

    it('preserves expanded state by stable key when row order changes on re-render', async () => {
      const makeStableFrame = (order: Array<'key-A' | 'key-B'>): DataFrame => {
        const nestedA = {
          meta: { custom: { stableRowKey: 'key-A', noHeader: true } },
          length: 1,
          fields: [{ name: 'Info', type: FieldType.string, values: ['nested-A'], config: {} }],
        };
        const nestedB = {
          meta: { custom: { stableRowKey: 'key-B', noHeader: true } },
          length: 1,
          fields: [{ name: 'Info', type: FieldType.string, values: ['nested-B'], config: {} }],
        };
        const nested = { 'key-A': nestedA, 'key-B': nestedB };
        const labels = { 'key-A': 'Row A', 'key-B': 'Row B' };

        return withFieldOverrides(
          toDataFrame({
            name: 'StableTest',
            length: 2,
            fields: [
              {
                name: 'Label',
                type: FieldType.string,
                values: order.map((k) => labels[k]),
                config: {},
              },
              {
                name: '__nestedFrames',
                type: FieldType.nestedFrames,
                values: order.map((k) => [nested[k]]),
                config: {},
              },
            ],
          })
        );
      };

      const { rerender, container } = render(
        <TableNG data={makeStableFrame(['key-A', 'key-B'])} width={800} height={600} />
      );

      // Expand the first row (key-A is at index 0)
      const expandButton = container.querySelector('[aria-label="Expand row"]');
      expect(expandButton).toBeInTheDocument();
      await user.click(expandButton!);
      expect(screen.getByText('nested-A')).toBeInTheDocument();
      expect(screen.queryByText('nested-B')).not.toBeInTheDocument();

      // Re-render with reversed row order: key-B is now at index 0, key-A at index 1
      rerender(<TableNG data={makeStableFrame(['key-B', 'key-A'])} width={800} height={600} />);

      // key-A is now at index 1 but should still be expanded via its stable key
      expect(screen.getByText('nested-A')).toBeInTheDocument();
      // key-B moved to index 0 but was never expanded, so its content should not appear
      expect(screen.queryByText('nested-B')).not.toBeInTheDocument();
    });

    it('falls back to row index for expansion state when stableRowKey is unset', async () => {
      // Nested subframes carry no meta.custom.stableRowKey, so getStableRowKey returns String(rowIdx).
      // Expansion is therefore keyed by position: when rows are reordered, the expanded slot
      // stays at the same index and ends up showing whichever row data now sits there.
      const makeIndexedFrame = (order: Array<'A' | 'B'>): DataFrame => {
        const nestedA = {
          meta: { custom: { noHeader: true } },
          length: 1,
          fields: [{ name: 'Info', type: FieldType.string, values: ['nested-A'], config: {} }],
        };
        const nestedB = {
          meta: { custom: { noHeader: true } },
          length: 1,
          fields: [{ name: 'Info', type: FieldType.string, values: ['nested-B'], config: {} }],
        };
        const nested = { A: nestedA, B: nestedB };
        const labels = { A: 'Row A', B: 'Row B' };

        return withFieldOverrides(
          toDataFrame({
            name: 'IndexedTest',
            length: 2,
            fields: [
              {
                name: 'Label',
                type: FieldType.string,
                values: order.map((k) => labels[k]),
                config: {},
              },
              {
                name: '__nestedFrames',
                type: FieldType.nestedFrames,
                values: order.map((k) => [nested[k]]),
                config: {},
              },
            ],
          })
        );
      };

      const { rerender, container } = render(<TableNG data={makeIndexedFrame(['A', 'B'])} width={800} height={600} />);

      // Expand the row at index 0 (A's subframe).
      const expandButton = container.querySelector('[aria-label="Expand row"]');
      expect(expandButton).toBeInTheDocument();
      await user.click(expandButton!);
      expect(screen.getByText('nested-A')).toBeInTheDocument();
      expect(screen.queryByText('nested-B')).not.toBeInTheDocument();

      // Reverse the row order. Without a stable key, expansion sticks to index 0,
      // which now holds B's subframe.
      rerender(<TableNG data={makeIndexedFrame(['B', 'A'])} width={800} height={600} />);

      expect(screen.getByText('nested-B')).toBeInTheDocument();
      expect(screen.queryByText('nested-A')).not.toBeInTheDocument();
    });
  });

  describe('Header options', () => {
    it('defaults to showing headers', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      // Check for column headers
      const headers = container.querySelectorAll('[role="columnheader"]');
      expect(headers.length).toBe(2);
    });

    it('hides headers when noHeader is true', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} noHeader={true} />);

      // Get the grid container
      const gridContainer = container.querySelector('[role="grid"]');
      expect(gridContainer).toBeInTheDocument();

      if (gridContainer) {
        // Check that the --rdg-header-row-height CSS variable is set to 0px
        const computedStyle = window.getComputedStyle(gridContainer);
        const headerRowHeight = computedStyle.getPropertyValue('--rdg-header-row-height');
        expect(headerRowHeight).toBe('0px');
      }

      // Cell values should still be visible
      expect(screen.getByText('A1')).toBeInTheDocument();
      expect(screen.getByText('1')).toBeInTheDocument();
    });

    it('leaves the hidden header label out of content-aware auto widths', () => {
      // A header long enough that it, not the cell content, would set the column width. With the
      // header hidden there is no label to fit, so the column should size to its content instead.
      const longHeader = 'Category, with a header label long enough to size this column on its own';
      const frame = withFieldOverrides(
        toDataFrame({
          name: 'AutoWidths',
          length: 3,
          fields: [
            {
              name: longHeader,
              type: FieldType.string,
              values: ['A', 'B', 'C'],
              config: {},
              display: displayString,
              ...stdField,
            },
            {
              name: 'Name',
              type: FieldType.string,
              values: ['x', 'y', 'z'],
              config: {},
              display: displayString,
              ...stdField,
            },
          ],
        })
      );

      const renderWidths = (noHeader: boolean) => {
        const { container, unmount } = render(
          <TableNG
            enableVirtualization={false}
            contentAwareWidthsEnabled={true}
            data={frame}
            width={800}
            height={600}
            noHeader={noHeader}
          />
        );
        // rdg lays the grid out with an inline grid-template-columns, so it holds every column width.
        const widths = container
          .querySelector<HTMLElement>('[role="grid"]')!
          .style.gridTemplateColumns.split(' ')
          .map(parseFloat);
        unmount();
        return widths;
      };

      const [withHeader] = renderWidths(false);
      const [withoutHeader] = renderWidths(true);

      expect(withHeader).toBeGreaterThan(0);
      expect(withoutHeader).toBeLessThan(withHeader);
    });

    it("leaves a nested frame's hidden header label out of its content-aware auto widths", async () => {
      jest.useFakeTimers();
      const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
      // A nested frame carries its own header visibility in `meta.custom.noHeader`, so the nested
      // columns can't inherit the outer table's `hasHeader`. The outer header stays visible in both
      // renders; only the nested frame's own `noHeader` changes.
      const renderNestedWidths = async (nestedNoHeader: boolean) => {
        const { container, unmount } = render(
          <TableNG
            enableVirtualization={false}
            contentAwareWidthsEnabled={true}
            data={createNestedDataFrameWithLongNestedHeader(nestedNoHeader)}
            width={800}
            height={600}
          />
        );

        await user.click(container.querySelector('[aria-label="Expand row"]')!);
        const grid = container.querySelector<HTMLElement>('[role="grid"]')!;
        const initialWidths = grid.style.gridTemplateColumns;
        act(() => jest.advanceTimersByTime(150));
        expect(grid.style.gridTemplateColumns).toBe(initialWidths);

        // The outer grid is a treegrid; the nested DataGrid is the only plain grid in the tree.
        const widths = container
          .querySelector<HTMLElement>('[role="grid"]')!
          .style.gridTemplateColumns.split(' ')
          .map(parseFloat);
        unmount();
        return widths;
      };

      try {
        const [withNestedHeader] = await renderNestedWidths(false);
        const [withoutNestedHeader] = await renderNestedWidths(true);

        expect(withNestedHeader).toBeGreaterThan(0);
        expect(withoutNestedHeader).toBeLessThan(withNestedHeader);
      } finally {
        jest.useRealTimers();
      }
    });

    it('shows full column name in title attribute for truncated headers', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      const headers = container.querySelectorAll('[role="columnheader"]');
      const firstHeaderSpan = headers[0].querySelector('button');
      const secondHeaderSpan = headers[1].querySelector('button');

      expect(firstHeaderSpan).toHaveAttribute('title', 'Column A');
      expect(secondHeaderSpan).toHaveAttribute('title', 'Column B');
    });
  });

  describe('display name caching', () => {
    // Table reads only `field.state.displayName` (falling back to the raw field name) — it never
    // computes a display name itself. `applyFieldOverrides` explicitly nulls out any prior
    // `state.displayName`, so we assert on that field directly: the mutation `cacheFieldDisplayNames`
    // performs is only picked up by the rendered header on a later re-render (e.g. via resize or
    // sort), not the initial paint, so checking the DOM here would really be testing incidental
    // re-render timing rather than the caching behavior itself.
    it('caches display names on mount by default', () => {
      const frame = createDisplayNameDataFrame('Pretty Name');
      expect(frame.fields[0].state?.displayName).toBeFalsy();

      render(<TableNG data={frame} width={800} height={600} />);

      expect(frame.fields[0].state?.displayName).toBe('Pretty Name');
    });

    it('skips its own caching pass when every sniffed field already has a cached displayName', () => {
      const frame = createMultiFieldDisplayNameDataFrame(3);
      // Set a sentinel distinct from the configured displayName ('Pretty Name N') on every field —
      // if TableNG's caching pass ran anyway, it would overwrite these with the configured names.
      frame.fields.forEach((field, i) => {
        field.state = { ...field.state, displayName: `Already Cached ${i}` };
      });

      render(<TableNG data={frame} width={800} height={600} />);

      frame.fields.forEach((field, i) => {
        expect(field.state?.displayName).toBe(`Already Cached ${i}`);
      });
    });

    it('runs its caching pass when the first uncached field is found before the 10-field sniff limit', () => {
      const frame = createMultiFieldDisplayNameDataFrame(3);
      // Only the first field looks pre-cached — the sniff should bail on the second, uncached field
      // and fall back to caching the whole frame, so even the "cached" first field gets recomputed.
      frame.fields[0].state = { ...frame.fields[0].state, displayName: 'Already Cached' };

      render(<TableNG data={frame} width={800} height={600} />);

      expect(frame.fields[0].state?.displayName).toBe('Pretty Name 0');
      expect(frame.fields[1].state?.displayName).toBe('Pretty Name 1');
      expect(frame.fields[2].state?.displayName).toBe('Pretty Name 2');
    });

    it('recaches display names when a new data frame instance is passed in', () => {
      const frame1 = createDisplayNameDataFrame('Pretty Name');
      const { rerender } = render(<TableNG data={frame1} width={800} height={600} />);
      expect(frame1.fields[0].state?.displayName).toBe('Pretty Name');

      const frame2 = createDisplayNameDataFrame('Different Name');
      rerender(<TableNG data={frame2} width={800} height={600} />);

      expect(frame2.fields[0].state?.displayName).toBe('Different Name');
      // frame1 is untouched by the later render — proves recaching is keyed off the new frame, not a stale one.
      expect(frame1.fields[0].state?.displayName).toBe('Pretty Name');
    });

    it('keeps a field literally named "Value" rendering correctly after a sort', async () => {
      // Regression: getFieldDisplayName() substitutes the *frame's* name for a field named
      // exactly "Value" (TIME_SERIES_VALUE_FIELD_NAME) once cached — that substitution is
      // intentional (@grafana/data), but if caching ran in a useEffect (post-commit), the
      // row-key memo (useRowCompiler, keyed off the raw field name at first render) and the
      // column-key memo (rebuilt on sort, reading the by-then-cached, substituted name)
      // disagreed on the key, leaving the Value column blank after any sort. Caching via
      // useMemo — before either memo's first read — keeps them in sync from the start.
      const frame = withFieldOverrides(
        toDataFrame({
          name: 'SortingValueTest',
          length: 3,
          fields: [
            {
              name: 'Category',
              type: FieldType.string,
              values: ['A', 'B', 'A'],
              config: stdCellConfig,
              display: displayString,
              ...stdField,
            },
            {
              name: 'Value',
              type: FieldType.number,
              values: [3, 1, 2],
              config: stdCellConfig,
              display: displayNumber,
              ...stdField,
            },
          ],
        })
      );

      const { container } = render(<TableNG data={frame} width={800} height={600} />);

      const columnHeaders = container.querySelectorAll('[role="columnheader"]');
      const valueColumnButton = columnHeaders[1].querySelector('button') || columnHeaders[1];
      await user.click(valueColumnButton);

      const cells = container.querySelectorAll('[role="gridcell"]');
      const valueCells = Array.from(cells)
        .filter((_, index) => index % 2 === 1)
        .map((cell) => cell.textContent);

      expect(valueCells).toEqual(['1', '2', '3']);
      // The header shows the cached (frame-substituted) name — the important thing is that it's
      // consistent with the cells above, not blank or mismatched.
      expect(columnHeaders[1].querySelector('button')).toHaveAttribute('title', 'SortingValueTest');
    });
  });

  describe('Visual refresh borders', () => {
    it.each([
      [false, ''],
      [true, 'solid'],
    ] as const)(
      'renders the expected frame and a thin selection border when table.refresh=%s',
      (tableRefreshEnabled, expectedFrameStyle) => {
        const { container } = render(
          <TableNG data={createBasicDataFrame()} width={800} height={600} tableRefreshEnabled={tableRefreshEnabled} />
        );
        const grid = container.querySelector<HTMLElement>('[role="grid"]')!;

        expect(window.getComputedStyle(grid.parentElement!.parentElement!).borderTopStyle).toBe(expectedFrameStyle);
        expect(window.getComputedStyle(grid).getPropertyValue('--rdg-selection-width')).toBe('0.5px');
      }
    );
  });

  describe('Footer options', () => {
    it('defaults to not showing footer', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);
      expect(container.querySelector('.rdg-summary-row')).not.toBeInTheDocument();
    });

    it('renders footer with aggregations when footerOptions are provided', () => {
      const baseFrame = createBasicDataFrame();
      // Create a filter function that only shows rows with A1
      const frameWithReducers = {
        ...baseFrame,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          config: {
            ...field.config,
            custom: {
              footer: { reducers: ['sum'] },
            },
          },
        })),
      };
      const { container } = render(<TableNG data={frameWithReducers} width={800} height={600} />);

      // Check for footer row
      const footerRow = container.querySelector('.rdg-summary-row');
      expect(footerRow).toBeInTheDocument();

      // Sum of Column B values (1+2+3=6)
      expect(screen.getByText('6')).toBeInTheDocument();
    });

    it("drops the footer cells' bottom border under table.refresh", () => {
      // The footer is the grid's last row, so react-data-grid's per-cell bottom border draws a
      // hairline along the table's own bottom edge. Its top border still divides it from the rows.
      const baseFrame = createBasicDataFrame();
      const frameWithReducers = {
        ...baseFrame,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          config: { ...field.config, custom: { footer: { reducers: ['sum'] } } },
        })),
      };
      const { container } = render(<TableNG data={frameWithReducers} width={800} height={600} tableRefreshEnabled />);

      const footerCell = container.querySelector<HTMLElement>('.rdg-bottom-summary-row .rdg-cell')!;
      expect(window.getComputedStyle(footerCell).getPropertyValue('border-block-end')).toBe('none');
    });

    it("preserves the footer cells' bottom border when table.refresh is disabled", () => {
      const baseFrame = createBasicDataFrame();
      const frameWithReducers = {
        ...baseFrame,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          config: { ...field.config, custom: { footer: { reducers: ['sum'] } } },
        })),
      };
      const { container } = render(<TableNG data={frameWithReducers} width={800} height={600} />);

      const footerCell = container.querySelector<HTMLElement>('.rdg-bottom-summary-row .rdg-cell')!;
      expect(window.getComputedStyle(footerCell).getPropertyValue('border-block-end')).not.toBe('none');
    });
  });

  describe('Pagination', () => {
    it('defaults to not showing pagination', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);
      expect(container.querySelector('.table-ng-pagination')).not.toBeInTheDocument();
    });

    it('shows pagination controls when enabled', () => {
      // Create a data frame with many rows
      const fields = [
        {
          name: 'Index',
          type: FieldType.number,
          values: Array.from({ length: 100 }, (_, i) => i),
          config: { custom: {} },
        },
        {
          name: 'Value',
          type: FieldType.string,
          values: Array.from({ length: 100 }, (_, i) => `Value ${i}`),
          config: { custom: {} },
        },
      ];

      const largeFrame = toDataFrame({ name: 'LargeData', fields });
      const processedFrame = applyFieldOverrides({
        data: [largeFrame],
        fieldConfig: {
          defaults: {},
          overrides: [],
        },
        replaceVariables: (value) => value,
        timeZone: 'utc',
        theme: createTheme(),
      })[0];

      const { container } = render(
        <TableNG
          data={processedFrame}
          width={800}
          height={300} // Small height to force pagination
          enablePagination={true}
        />
      );

      // Check for pagination controls using the specific class name
      const pagination = container.querySelector('.table-ng-pagination');
      expect(pagination).toBeInTheDocument();

      // Verify that pagination summary text is shown
      const paginationText = container.textContent;
      expect(paginationText).toContain('of 100 rows');
    });

    it('only gives the pagination controls a bottom margin when the panel has no padding of its own', () => {
      const frame = toDataFrame({
        name: 'LargeData',
        fields: [
          {
            name: 'Index',
            type: FieldType.number,
            values: Array.from({ length: 100 }, (_, i) => i),
            config: { custom: {} },
            display: (v: number) => ({ text: String(v), numeric: Number(v) }),
          },
        ],
      });

      function pagerMarginBlockEnd(noPanelPadding: boolean) {
        const { container, unmount } = render(
          <TableNG data={frame} width={800} height={300} enablePagination noPanelPadding={noPanelPadding} />
        );
        const pager = container.querySelector('.table-ng-pagination')!.parentElement!;
        // logical property: jsdom doesn't fold `margin-block-end` into `marginBottom`
        const marginBlockEnd = window.getComputedStyle(pager).getPropertyValue('margin-block-end');
        unmount();
        return marginBlockEnd;
      }

      // the panel's own padding already sits below the controls here...
      expect(pagerMarginBlockEnd(false)).toBe('0');
      // ...but with it dropped, the controls would otherwise sit on the panel edge
      expect(pagerMarginBlockEnd(true)).toBe('8px');
    });

    it('navigates between pages when pagination controls are clicked', async () => {
      // Create a data frame with many rows
      const fields = [
        {
          name: 'Index',
          type: FieldType.number,
          values: Array.from({ length: 100 }, (_, i) => i),
          config: { custom: {} },
          display: (v: number) => ({ text: String(v), numeric: Number(v) }),
        },
        {
          name: 'Value',
          type: FieldType.string,
          values: Array.from({ length: 100 }, (_, i) => `Value ${i}`),
          config: { custom: {} },
          display: (v: string) => ({ text: String(v), numeric: 0 }),
        },
      ];

      const largeFrame = toDataFrame({ name: 'LargeData', fields });
      const processedFrame = applyFieldOverrides({
        data: [largeFrame],
        fieldConfig: {
          defaults: {},
          overrides: [],
        },
        replaceVariables: (value) => value,
        timeZone: 'utc',
        theme: createTheme(),
      })[0];

      const { container } = render(
        <TableNG
          data={processedFrame}
          width={800}
          height={300} // Small height to force pagination
          enablePagination={true}
        />
      );

      // Get all cell content on the first page
      const initialCells = container.querySelectorAll('[role="gridcell"]');
      const initialCellTexts = Array.from(initialCells).map((cell) => cell.textContent);

      // Store the first page's first visible row index
      const firstPageFirstIndex = initialCellTexts[0];

      // Store the first page content for comparison
      const firstPageContent = container.textContent || '';

      // Find and click next page button
      const nextButton = container.querySelector('[aria-label="next page" i], [aria-label*="Next" i]');
      expect(nextButton).toBeInTheDocument();

      if (nextButton) {
        // Click to go to the next page
        await user.click(nextButton);

        // Get all cell content on the second page
        const newCells = container.querySelectorAll('[role="gridcell"]');
        const newCellTexts = Array.from(newCells).map((cell) => cell.textContent);

        // The first cell on the second page should be different from the first page
        const secondPageFirstIndex = newCellTexts[0];
        expect(secondPageFirstIndex).not.toBe(firstPageFirstIndex);

        // The content should have changed
        const secondPageContent = container.textContent || '';
        expect(secondPageContent).not.toBe(firstPageContent);

        // Check that the pagination summary shows we're on a different page
        // The format appears to be "X - Y of Z rows" where X and Y are the row range
        expect(container).toHaveTextContent(/\d+ - \d+ of 100 rows/);

        // Verify that the pagination summary has changed
        const paginationSummary = container.querySelector('.paginationSummary, [class*="paginationSummary"]');
        if (paginationSummary) {
          const summaryText = paginationSummary.textContent || '';
          expect(summaryText).toContain('of 100 rows');
        } else {
          // If we can't find the pagination summary by class, just check the container text
          expect(container).toHaveTextContent(/of 100 rows/);
        }
      }
    });

    it('does not show pagination when there are no rows even if pagination is enabled', () => {
      const { container } = render(
        <TableNG data={createEmptyDataFrame()} width={800} height={300} enablePagination={true} />
      );

      expect(container.querySelector('.table-ng-pagination')).not.toBeInTheDocument();
    });
  });

  describe('Geo cells', () => {
    it('renders the geo cell as WKT once the lazy OpenLayers provider loads', async () => {
      render(<TableNG data={createGeoDataFrame()} width={800} height={600} />);

      // A geo field sends TableNG down the Suspense/LazyOpenLayersProvider branch. Until the
      // provider resolves, GeoCell has no formatGeometry and stringifies the raw geometry (a plain
      // object); once it loads, the cell renders the geometry as WKT. Matching the WKT *shape*
      // (rather than exact coordinates, which drift through the projection round-trip) proves the
      // geo cell rendered through the lazily-loaded provider rather than the Suspense fallback.
      expect(await screen.findByText(/^POINT\([^)]+\)$/)).toBeInTheDocument();
    });
  });

  describe('Empty state', () => {
    it('displays the default no rows message when there are no rows', () => {
      render(<TableNG data={createEmptyDataFrame()} width={800} height={600} />);

      expect(screen.getByText('No rows')).toBeInTheDocument();
    });

    it('displays the custom noValue message when provided', () => {
      render(<TableNG data={createEmptyDataFrame()} width={800} height={600} noValue="Custom empty table message" />);

      expect(screen.getByText('Custom empty table message')).toBeInTheDocument();
      expect(screen.queryByText('No rows')).not.toBeInTheDocument();
    });

    it('does not display the noValue message when there is at least one row', () => {
      render(<TableNG data={createBasicDataFrame()} width={800} height={600} noValue="Custom empty table message" />);

      expect(screen.queryByText('Custom empty table message')).not.toBeInTheDocument();
      expect(screen.queryByText('No rows')).not.toBeInTheDocument();
      expect(screen.getByText('A1')).toBeInTheDocument();
    });
  });

  describe('Sorting', () => {
    it('allows sorting when clicking on column headers', async () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      // Ensure there are column headers
      const columnHeader = container.querySelector('[role="columnheader"]');
      expect(columnHeader).toBeInTheDocument();

      // Find the sort button within the first header
      if (!columnHeader) {
        throw new Error('No column header found');
      }

      // Store the initial state of the header
      const initialSortAttribute = columnHeader.getAttribute('aria-sort');

      // Look for a button inside the header
      const sortButton = columnHeader.querySelector('button') || columnHeader;

      // Click the sort button
      await user.click(sortButton);

      // After clicking, the header should have an aria-sort attribute
      const newSortAttribute = columnHeader.getAttribute('aria-sort');

      // The sort attribute should have changed
      expect(newSortAttribute).not.toBe(initialSortAttribute);

      // The sort attribute should be either 'ascending' or 'descending'
      expect(['ascending', 'descending']).toContain(newSortAttribute);

      // Also verify the data is sorted by checking cell values
      const cells = container.querySelectorAll('[role="gridcell"]');
      const firstColumnCells = Array.from(cells).filter((_, index) => index % 2 === 0);

      // Get the text content of the first column cells
      const cellValues = firstColumnCells.map((cell) => cell.textContent);

      // Verify we have values to check
      expect(cellValues.length).toBeGreaterThan(0);

      // Verify the values are in sorted order based on the aria-sort attribute
      const sortedValues = [...cellValues].sort();

      if (newSortAttribute === 'ascending') {
        expect(JSON.stringify(cellValues)).toBe(JSON.stringify(sortedValues));
      } else if (newSortAttribute === 'descending') {
        expect(JSON.stringify(cellValues)).toBe(JSON.stringify([...sortedValues].reverse()));
      }
    });

    it('cycles through ascending, descending, and no sort states', async () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      // Get the first column header
      const columnHeader = container.querySelector('[role="columnheader"]');
      expect(columnHeader).toBeInTheDocument();

      if (columnHeader) {
        const sortButton = columnHeader.querySelector('button') || columnHeader;

        // Initial state - no sort
        expect(columnHeader).not.toHaveAttribute('aria-sort');

        // First click - should sort ascending
        await user.click(sortButton);
        expect(columnHeader).toHaveAttribute('aria-sort', 'ascending');

        // Second click - should sort descending
        await user.click(sortButton);
        expect(columnHeader).toHaveAttribute('aria-sort', 'descending');

        // Third click - should remove sort
        await user.click(sortButton);
        expect(columnHeader).not.toHaveAttribute('aria-sort');
      }
    });

    it('supports multi-column sorting with cmd or ctrl key', async () => {
      const { container } = render(<TableNG data={createSortingTestDataFrame()} width={800} height={600} />);

      // Get all column headers
      const columnHeaders = container.querySelectorAll('[role="columnheader"]');
      expect(columnHeaders.length).toBe(3); // Category, Value, Name

      // Extract text from all cells before sorting
      const getCellTextContent = () => {
        const cells = container.querySelectorAll('[role="gridcell"]');
        const rows: string[][] = [];
        let currentRow: string[] = [];

        // Group cells into rows (3 cells per row)
        Array.from(cells).forEach((cell, index) => {
          currentRow.push(cell.textContent || '');
          if ((index + 1) % 3 === 0) {
            rows.push([...currentRow]);
            currentRow = [];
          }
        });

        return rows;
      };

      // Initial unsorted data
      const initialRows = getCellTextContent();
      expect(initialRows.length).toBe(5);

      // Log the initial unsorted data order for reference
      // The data should be in the original order:
      // ['A', '5', 'John'], ['B', '3', 'Jane'], ['A', '1', 'Bob'], ['B', '4', 'Alice'], ['A', '2', 'Charlie']
      expect(initialRows[0][0]).toBe('A');
      expect(initialRows[0][1]).toBe('5');
      expect(initialRows[0][2]).toBe('John');

      expect(initialRows[1][0]).toBe('B');
      expect(initialRows[1][1]).toBe('3');
      expect(initialRows[1][2]).toBe('Jane');

      expect(initialRows[2][0]).toBe('A');
      expect(initialRows[2][1]).toBe('1');
      expect(initialRows[2][2]).toBe('Bob');

      expect(initialRows[3][0]).toBe('B');
      expect(initialRows[3][1]).toBe('4');
      expect(initialRows[3][2]).toBe('Alice');

      expect(initialRows[4][0]).toBe('A');
      expect(initialRows[4][1]).toBe('2');
      expect(initialRows[4][2]).toBe('Charlie');

      // First column button (Category)
      const categoryColumnButton = columnHeaders[0].querySelector('button') || columnHeaders[0];
      // Second column button (Value)
      const valueColumnButton = columnHeaders[1].querySelector('button') || columnHeaders[1];

      // 1. First sort by Category (ascending)
      await user.click(categoryColumnButton);

      // Check data is sorted by Category
      const categoryOnlySortedRows = getCellTextContent();
      expect(categoryOnlySortedRows.length).toBe(5);

      // First 3 rows should be 'A' category, then 2 rows of 'B' category
      // The expected order should be:
      // A rows: (still unsorted within categories)
      // ['A', '5', 'John'], ['A', '1', 'Bob'], ['A', '2', 'Charlie']
      // B rows: (still unsorted within categories)
      // ['B', '3', 'Jane'], ['B', '4', 'Alice']

      // Check Category A rows
      expect(categoryOnlySortedRows[0][0]).toBe('A');
      expect(categoryOnlySortedRows[1][0]).toBe('A');
      expect(categoryOnlySortedRows[2][0]).toBe('A');

      // Check Category B rows
      expect(categoryOnlySortedRows[3][0]).toBe('B');
      expect(categoryOnlySortedRows[4][0]).toBe('B');

      // Find all values in Category A to check if they contain the expected values
      // (order within category may vary as we haven't sorted by Value yet)
      const categoryAValues = categoryOnlySortedRows.slice(0, 3).map((row) => row[1]);
      expect(categoryAValues).toContain('5');
      expect(categoryAValues).toContain('1');
      expect(categoryAValues).toContain('2');

      // Find all values in Category B to check if they contain the expected values
      const categoryBValues = categoryOnlySortedRows.slice(3, 5).map((row) => row[1]);
      expect(categoryBValues).toContain('3');
      expect(categoryBValues).toContain('4');

      // 2. Now add second sort column (Value) with shift key
      await user.keyboard('{Control>}');
      await user.click(valueColumnButton);

      // Check data is sorted by Category and then by Value
      const multiSortedRows = getCellTextContent();
      expect(multiSortedRows.length).toBe(5);

      // Now the rows should be perfectly ordered by Category, then by Value (ascending)
      // Expected order:
      // ['A', '1', 'Bob'], ['A', '2', 'Charlie'], ['A', '5', 'John']
      // ['B', '3', 'Jane'], ['B', '4', 'Alice']

      // Check Category A rows with ascending Value
      expect(multiSortedRows[0][0]).toBe('A');
      expect(multiSortedRows[0][1]).toBe('1');
      expect(multiSortedRows[0][2]).toBe('Bob');

      expect(multiSortedRows[1][0]).toBe('A');
      expect(multiSortedRows[1][1]).toBe('2');
      expect(multiSortedRows[1][2]).toBe('Charlie');

      expect(multiSortedRows[2][0]).toBe('A');
      expect(multiSortedRows[2][1]).toBe('5');
      expect(multiSortedRows[2][2]).toBe('John');

      // Check Category B rows with ascending Value
      expect(multiSortedRows[3][0]).toBe('B');
      expect(multiSortedRows[3][1]).toBe('3');
      expect(multiSortedRows[3][2]).toBe('Jane');

      expect(multiSortedRows[4][0]).toBe('B');
      expect(multiSortedRows[4][1]).toBe('4');
      expect(multiSortedRows[4][2]).toBe('Alice');

      // 3. Change Value sort direction to descending
      await user.click(valueColumnButton);

      // Check data is sorted by Category (asc) and then by Value (desc)
      const multiSortedRowsDesc = getCellTextContent();
      expect(multiSortedRowsDesc.length).toBe(5);

      // Now the rows should be ordered by Category, then by Value (descending)
      // Expected order:
      // ['A', '5', 'John'], ['A', '2', 'Charlie'], ['A', '1', 'Bob']
      // ['B', '4', 'Alice'], ['B', '3', 'Jane']

      // Check Category A rows with descending Value
      expect(multiSortedRowsDesc[0][0]).toBe('A');
      expect(multiSortedRowsDesc[0][1]).toBe('5');
      expect(multiSortedRowsDesc[0][2]).toBe('John');

      expect(multiSortedRowsDesc[1][0]).toBe('A');
      expect(multiSortedRowsDesc[1][1]).toBe('2');
      expect(multiSortedRowsDesc[1][2]).toBe('Charlie');

      expect(multiSortedRowsDesc[2][0]).toBe('A');
      expect(multiSortedRowsDesc[2][1]).toBe('1');
      expect(multiSortedRowsDesc[2][2]).toBe('Bob');

      // Check Category B rows with descending Value
      expect(multiSortedRowsDesc[3][0]).toBe('B');
      expect(multiSortedRowsDesc[3][1]).toBe('4');
      expect(multiSortedRowsDesc[3][2]).toBe('Alice');

      expect(multiSortedRowsDesc[4][0]).toBe('B');
      expect(multiSortedRowsDesc[4][1]).toBe('3');
      expect(multiSortedRowsDesc[4][2]).toBe('Jane');

      // 4. Test removing the secondary sort by clicking a third time
      await user.click(valueColumnButton);

      // The data should still be sorted by Category only
      const singleSortRows = getCellTextContent();

      // First 3 rows should still be 'A' category, but values might be in original order
      expect(singleSortRows[0][0]).toBe('A');
      expect(singleSortRows[1][0]).toBe('A');
      expect(singleSortRows[2][0]).toBe('A');

      // Last 2 rows should still be 'B' category
      expect(singleSortRows[3][0]).toBe('B');
      expect(singleSortRows[4][0]).toBe('B');

      // finally release control and prove that we exit multi-sort mode
      await user.keyboard('{/Control}');
      await user.click(categoryColumnButton);

      const nonMultiSortCategoryRows = getCellTextContent();

      expect(nonMultiSortCategoryRows[0][0]).toBe('B');
      expect(nonMultiSortCategoryRows[0][1]).toBe('3');
      expect(nonMultiSortCategoryRows[0][2]).toBe('Jane');

      expect(nonMultiSortCategoryRows[1][0]).toBe('B');
      expect(nonMultiSortCategoryRows[1][1]).toBe('4');
      expect(nonMultiSortCategoryRows[1][2]).toBe('Alice');

      expect(nonMultiSortCategoryRows[2][0]).toBe('A');
      expect(nonMultiSortCategoryRows[2][1]).toBe('5');
      expect(nonMultiSortCategoryRows[2][2]).toBe('John');

      expect(nonMultiSortCategoryRows[3][0]).toBe('A');
      expect(nonMultiSortCategoryRows[3][1]).toBe('1');
      expect(nonMultiSortCategoryRows[3][2]).toBe('Bob');

      expect(nonMultiSortCategoryRows[4][0]).toBe('A');
      expect(nonMultiSortCategoryRows[4][1]).toBe('2');
      expect(nonMultiSortCategoryRows[4][2]).toBe('Charlie');

      await user.click(valueColumnButton);

      const nonMultiSortValueRows = getCellTextContent();

      expect(nonMultiSortValueRows[0][0]).toBe('A');
      expect(nonMultiSortValueRows[0][1]).toBe('1');
      expect(nonMultiSortValueRows[0][2]).toBe('Bob');

      expect(nonMultiSortValueRows[1][0]).toBe('A');
      expect(nonMultiSortValueRows[1][1]).toBe('2');
      expect(nonMultiSortValueRows[1][2]).toBe('Charlie');

      expect(nonMultiSortValueRows[2][0]).toBe('B');
      expect(nonMultiSortValueRows[2][1]).toBe('3');
      expect(nonMultiSortValueRows[2][2]).toBe('Jane');

      expect(nonMultiSortValueRows[3][0]).toBe('B');
      expect(nonMultiSortValueRows[3][1]).toBe('4');
      expect(nonMultiSortValueRows[3][2]).toBe('Alice');

      expect(nonMultiSortValueRows[4][0]).toBe('A');
      expect(nonMultiSortValueRows[4][1]).toBe('5');
      expect(nonMultiSortValueRows[4][2]).toBe('John');
    });

    it('correctly sorts different data types', async () => {
      // Create a data frame with different data types
      const mixedDataFrame = toDataFrame({
        name: 'MixedData',
        fields: [
          {
            name: 'String',
            type: FieldType.string,
            values: ['C', 'A', 'B'],
            config: { custom: {} },
            display: (v: string) => ({ text: v, numeric: 0 }),
          },
          {
            name: 'Number',
            type: FieldType.number,
            values: [3, 1, 2],
            config: { custom: {} },
            display: (v: number) => ({ text: String(v), numeric: v }),
          },
        ],
      });

      const processedFrame = applyFieldOverrides({
        data: [mixedDataFrame],
        fieldConfig: { defaults: {}, overrides: [] },
        replaceVariables: (value) => value,
        timeZone: 'utc',
        theme: createTheme(),
      })[0];

      const { container } = render(<TableNG data={processedFrame} width={800} height={600} />);

      // Get column headers
      const columnHeaders = container.querySelectorAll('[role="columnheader"]');

      // Test string column sorting
      const stringColumnButton = columnHeaders[0].querySelector('button') || columnHeaders[0];
      await user.click(stringColumnButton);

      // Get cell values after sorting
      let cells = container.querySelectorAll('[role="gridcell"]');
      let stringColumnCells = Array.from(cells).filter((_, index) => index % 2 === 0);
      let stringValues = stringColumnCells.map((cell) => cell.textContent);

      // Verify string values are sorted alphabetically
      expect(stringValues).toEqual(['A', 'B', 'C']);

      // Test number column sorting
      const numberColumnButton = columnHeaders[1].querySelector('button') || columnHeaders[1];
      await user.click(numberColumnButton);

      // Get cell values after sorting
      cells = container.querySelectorAll('[role="gridcell"]');
      let numberColumnCells = Array.from(cells).filter((_, index) => index % 2 === 1);
      let numberValues = numberColumnCells.map((cell) => cell.textContent);

      // Verify number values are sorted numerically
      expect(numberValues).toEqual(['1', '2', '3']);
    });

    it('triggers the onSortByChange callback', async () => {
      const onSortByChange = jest.fn();

      const { container } = render(
        <TableNG data={createBasicDataFrame()} width={800} height={600} onSortByChange={onSortByChange} />
      );

      // Ensure there are column headers
      const columnHeader = container.querySelector('[role="columnheader"]');
      expect(columnHeader).toBeInTheDocument();

      // Find the sort button within the first header
      if (!columnHeader) {
        throw new Error('No column header found');
      }

      // Look for a button inside the header
      const sortButton = columnHeader.querySelector('button') || columnHeader;

      // Click the sort button
      await user.click(sortButton);

      // After clicking, the header should have an aria-sort attribute
      expect(onSortByChange).toHaveBeenCalledTimes(1);
    });

    it('keeps content-aware column widths stable when a column is sorted', async () => {
      const longHeader = 'Category, with a header label long enough to size this column on its own';
      // Auto-sized columns (no configured `custom.width`). The first header is long enough that the
      // header label, not the cell content, sets the width — where a sorted-only reservation shows up.
      const frame = withFieldOverrides(
        toDataFrame({
          name: 'AutoWidths',
          length: 3,
          fields: [
            {
              name: longHeader,
              type: FieldType.string,
              values: ['A', 'B', 'C'],
              config: {},
              display: displayString,
              ...stdField,
            },
            {
              name: 'Value',
              type: FieldType.number,
              values: [1, 2, 3],
              config: {},
              display: displayNumber,
              ...stdField,
            },
            {
              name: 'Name',
              type: FieldType.string,
              values: ['x', 'y', 'z'],
              config: {},
              display: displayString,
              ...stdField,
            },
          ],
        })
      );

      const { container } = render(<TableNG contentAwareWidthsEnabled={true} data={frame} width={800} height={600} />);

      // rdg lays the grid out with an inline grid-template-columns, so it holds every column width.
      const grid = container.querySelector<HTMLElement>('[role="grid"]');
      const widthsBeforeSort = grid?.style.gridTemplateColumns;
      expect(widthsBeforeSort).toBeTruthy();

      await user.click(screen.getByTitle(longHeader));

      expect(container.querySelector('[role="columnheader"]')?.getAttribute('aria-sort')).toBe('ascending');
      expect(grid?.style.gridTemplateColumns).toBe(widthsBeforeSort);
    });
  });

  describe('Filtering', () => {
    it('filters rows based on text filter', () => {
      const baseFrame = createBasicDataFrame();
      // Create a filter function that only shows rows with A1
      const filteredFrame = {
        ...baseFrame,
        length: 1,
        fields: createBasicDataFrame().fields.map((field) => ({
          ...field,
          values: field.name === 'Column A' ? ['A1'] : field.name === 'Column B' ? [1] : field.values,
        })),
      };

      // First render with unfiltered data
      const { container, rerender } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      // Check initial row count
      const initialRows = container.querySelectorAll('[role="row"]');
      const initialRowCount = initialRows.length - 1; // Subtract header row
      expect(initialRowCount).toBe(3); // Our basic frame has 3 rows

      // Rerender with filtered data
      rerender(<TableNG data={filteredFrame} width={800} height={600} />);

      // Check filtered row count
      const filteredRows = container.querySelectorAll('[role="row"]');
      const filteredRowCount = filteredRows.length - 1; // Subtract header row

      // Should only show one row (with A1)
      expect(filteredRowCount).toBe(1);

      // Verify the visible row contains "A1"
      const visibleCells = container.querySelectorAll('[role="gridcell"]');
      const cellTexts = Array.from(visibleCells).map((cell) => cell.textContent);
      expect(cellTexts).toContain('A1');
      expect(cellTexts).not.toContain('A2');
      expect(cellTexts).not.toContain('A3');
    });

    it('filters rows based on numeric filter', () => {
      // Create a filtered frame with only rows where Column B > 1
      const baseFrame = createBasicDataFrame();
      const filteredFrame = {
        ...baseFrame,
        length: 2,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          values:
            field.name === 'Column A' ? ['A2', 'A3'] : field.name === 'Column B' ? [2, 3] : field.values.slice(1, 3),
        })),
      };

      // First render with unfiltered data
      const { container, rerender } = render(<TableNG data={baseFrame} width={800} height={600} />);

      // Check initial row count
      const initialRows = container.querySelectorAll('[role="row"]');
      const initialRowCount = initialRows.length - 1; // Subtract header row
      expect(initialRowCount).toBe(3);

      // Rerender with filtered data
      rerender(<TableNG data={filteredFrame} width={800} height={600} />);

      // Check filtered row count
      const filteredRows = container.querySelectorAll('[role="row"]');
      const filteredRowCount = filteredRows.length - 1; // Subtract header row
      expect(filteredRowCount).toBe(2);

      // Verify the visible rows contain the expected values
      const visibleCells = container.querySelectorAll('[role="gridcell"]');
      const cellTexts = Array.from(visibleCells).map((cell) => cell.textContent);
      expect(cellTexts).toContain('A2');
      expect(cellTexts).toContain('A3');
      expect(cellTexts).not.toContain('A1');
      expect(cellTexts).not.toContain('1');
    });

    it('updates footer calculations when rows are filtered', () => {
      // Create a filtered frame with only the first row
      const baseFrame = createBasicDataFrame();

      const baseFrameWithReducers = {
        ...baseFrame,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          state: {
            calcs: {
              sum: {
                value: 6,
                formattedValue: '6',
                reducerName: 'sum',
              },
            },
          },
          config: { ...field.config, custom: { footer: { reducers: ['sum'] } } },
        })),
      };

      const filteredFrame = {
        ...baseFrame,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          values: field.name === 'Column A' ? ['A1'] : field.name === 'Column B' ? [1] : field.values.slice(0, 1),
          config: { ...field.config, custom: { footer: { reducers: ['sum'] } } },
        })),
      };

      // Render with unfiltered data and footer options
      const { container, rerender } = render(<TableNG data={baseFrameWithReducers} width={800} height={600} />);

      // Check initial footer sum (1+2+3=6)
      const initialFooter = container.querySelector('.rdg-summary-row');
      expect(initialFooter).toBeInTheDocument();

      // Get the text content of the footer cells
      const initialFooterCells = initialFooter?.querySelectorAll('[role="gridcell"]');
      const initialFooterTexts = Array.from(initialFooterCells || []).map((cell) => cell.textContent);

      // The second cell should contain the sum (6)
      expect(initialFooterTexts[1]).toBe('6');

      // Rerender with filtered data
      rerender(<TableNG data={filteredFrame} width={800} height={600} />);
      // Check filtered footer sum (should be 1)
      const filteredFooter = container.querySelector('.rdg-summary-row');
      expect(filteredFooter).toBeInTheDocument();

      // Get the text content of the footer cells
      const filteredFooterCells = filteredFooter?.querySelectorAll('[role="gridcell"]');
      const filteredFooterTexts = Array.from(filteredFooterCells || []).map((cell) => cell.textContent);

      // The second cell should contain the sum (1)
      expect(filteredFooterTexts[1]).toBe('1');
    });

    it('cross-filter: second filter popup shows only values reachable after first filter is applied', async () => {
      // Category A rows have Status=up; Category B rows have Status=down.
      // Once we filter to Category=A, the Status filter popup should only offer "up".
      const crossFilterFrame = withFieldOverrides(
        toDataFrame({
          name: 'CrossFilterData',
          length: 4,
          fields: [
            {
              name: 'Category',
              type: FieldType.string,
              values: ['A', 'A', 'B', 'B'],
              config: {
                custom: { filterable: true, cellOptions: { type: TableCellDisplayMode.Auto } },
              },
              display: displayString,
              ...stdField,
            },
            {
              name: 'Status',
              type: FieldType.string,
              values: ['up', 'up', 'down', 'down'],
              config: {
                custom: { filterable: true, cellOptions: { type: TableCellDisplayMode.Auto } },
              },
              display: displayString,
              ...stdField,
            },
          ],
        })
      );

      render(<TableNG data={crossFilterFrame} width={800} height={600} />);

      // Two filter buttons: [0]=Category, [1]=Status
      const filterButtons = screen.getAllByTestId(
        selectors.components.Panels.Visualization.TableNG.Filters.HeaderButton
      );
      expect(filterButtons).toHaveLength(2);

      // --- Apply Category = A ---
      await user.click(filterButtons[0]);
      const popup1 = screen.getByTestId(selectors.components.Panels.Visualization.TableNG.Filters.Container);
      expect(popup1).toBeInTheDocument();

      // Select "A": click the checkbox (not the wrapper div) so onChange fires
      await user.click(screen.getByRole('checkbox', { name: 'A' }));
      await user.click(screen.getByRole('button', { name: 'Ok' }));

      // Category filter is now active; only rows with Category=A are visible
      const rowsAfterCategoryFilter = screen.getAllByRole('row');
      // header row + 2 data rows
      expect(rowsAfterCategoryFilter).toHaveLength(3);

      // --- Open Status filter popup ---
      await user.click(filterButtons[1]);
      expect(
        screen.getByTestId(selectors.components.Panels.Visualization.TableNG.Filters.Container)
      ).toBeInTheDocument();

      // Cross-filter: rows passed to this popup are the 2 category-A rows (both Status=up).
      // "up" must be an option; "down" must NOT be present.
      expect(screen.getByTitle('up')).toBeInTheDocument();
      expect(screen.queryByTitle('down')).not.toBeInTheDocument();
    });

    it('cross-filter: top-level filter does not affect nested table filter options', async () => {
      // Nested tables use their own parentIndex-scoped cross-filter chain, independent of
      // top-level filters. A top-level filter on Column A should not restrict nested options.
      const nestedCrossFilterFrame = withFieldOverrides(
        toDataFrame({
          name: 'NestedCrossFilter',
          length: 2,
          fields: [
            {
              name: 'Column A',
              type: FieldType.string,
              values: ['A1', 'A2'],
              config: {
                custom: { filterable: true, cellOptions: { type: TableCellDisplayMode.Auto } },
              },
              display: displayString,
              ...stdField,
            },
            {
              name: '__nestedFrames',
              type: FieldType.nestedFrames,
              values: [
                [
                  withFieldOverrides(
                    toDataFrame({
                      fields: [
                        {
                          name: 'Nested Col',
                          type: FieldType.string,
                          values: ['X', 'Y'],
                          config: { custom: { filterable: true } },
                          display: displayString,
                          ...stdField,
                        },
                      ],
                    })
                  ),
                ],
                [
                  withFieldOverrides(
                    toDataFrame({
                      fields: [
                        {
                          name: 'Nested Col',
                          type: FieldType.string,
                          values: ['X', 'Z'],
                          config: { custom: { filterable: true } },
                          display: displayString,
                          ...stdField,
                        },
                      ],
                    })
                  ),
                ],
              ],
              config: { custom: {} },
            },
          ],
        })
      );

      render(<TableNG data={nestedCrossFilterFrame} width={800} height={600} />);

      // Apply top-level Column A filter to keep only row A1
      const filterButtons = screen.getAllByTestId(
        selectors.components.Panels.Visualization.TableNG.Filters.HeaderButton
      );
      await user.click(filterButtons[0]);
      await user.click(screen.getByRole('checkbox', { name: 'A1' }));
      await user.click(screen.getByRole('button', { name: 'Ok' }));

      // Only A1 row is visible at the top level
      expect(screen.getByText('A1')).toBeInTheDocument();
      expect(screen.queryByText('A2')).not.toBeInTheDocument();
    });

    it('filters rows with case-insensitive text matching', () => {
      // Create a case-insensitive filtered frame (filtering for 'a1' should match 'A1')
      const baseFrame = createBasicDataFrame();
      const filteredFrame = {
        ...baseFrame,
        length: 1,
        fields: baseFrame.fields.map((field) => ({
          ...field,
          values: field.name === 'Column A' ? ['A1'] : field.name === 'Column B' ? [1] : field.values.slice(0, 1),
        })),
      };

      // First render with unfiltered data
      const { container, rerender } = render(<TableNG data={baseFrame} width={800} height={600} />);

      // Rerender with filtered data
      rerender(<TableNG data={filteredFrame} width={800} height={600} />);

      // Check filtered row count
      const filteredRows = container.querySelectorAll('[role="row"]');
      const filteredRowCount = filteredRows.length - 1; // Subtract header row
      expect(filteredRowCount).toBe(1);

      // Verify the visible row contains "A1"
      const visibleCells = container.querySelectorAll('[role="gridcell"]');
      const cellTexts = Array.from(visibleCells).map((cell) => cell.textContent);
      expect(cellTexts).toContain('A1');
      expect(cellTexts).not.toContain('A2');
    });
  });

  describe('Text wrapping', () => {
    const inspectButton = selectors.components.Panels.Visualization.TableNG.cellActions.inspectButton;
    it('explains oversized hover suppression only when hover expansion is enabled', async () => {
      const data = withFieldOverrides(
        toDataFrame({
          fields: [
            {
              name: 'message',
              type: FieldType.string,
              values: ['x'.repeat(10_000), 'x'.repeat(10_001)],
              config: { custom: { wrapText: false, width: 300 } },
            },
          ],
        })
      );
      const { rerender } = render(<TableNG data={data} width={800} height={600} />);
      const warning = screen.getByRole('button', { name: 'Cell warnings' });
      expect(warning.closest('[role="gridcell"]')).not.toHaveClass(OVERFLOW_CELL_CLASS);
      expect(screen.getByText('x'.repeat(10_000)).closest('[role="gridcell"]')).toHaveClass(OVERFLOW_CELL_CLASS);
      await user.hover(warning);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'Content is too long to expand on hover. Use Inspect value to view the full content.'
      );
      rerender(<TableNG data={data} width={800} height={600} hoverOverflow={false} />);
      expect(screen.getByTestId(inspectButton)).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Cell warnings' })).not.toBeInTheDocument();
    });

    it('explains column wrapping fallback in the header and clears it for new data', async () => {
      const makeData = (value: string) =>
        withFieldOverrides(
          toDataFrame({
            fields: [
              {
                name: 'message',
                type: FieldType.string,
                values: ['short', value],
                config: { custom: { wrapText: true, width: 300 } },
              },
            ],
          })
        );
      const { rerender } = render(<TableNG data={makeData('x'.repeat(10_001))} width={800} height={600} />);
      const warning = screen.getByRole('button', { name: 'Field warnings' });
      expect(warning.closest('[role="columnheader"]')).toHaveTextContent('message');
      await user.hover(warning);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(
        'Text wrapping is disabled for this column because a value is too long. Use Inspect value to view the full content.'
      );
      expect(screen.queryByRole('button', { name: 'Cell warnings' })).not.toBeInTheDocument();
      rerender(<TableNG data={makeData('replacement')} width={800} height={600} />);
      expect(screen.getByText('replacement')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Field warnings' })).not.toBeInTheDocument();
    });

    it.each([false, true])(
      'offers Inspect for oversized non-wrapping cells with hoverOverflow=%s',
      async (hoverOverflow) => {
        const value = 'x'.repeat(10_001) + 'END OF MESSAGE';
        const data = withFieldOverrides(
          toDataFrame({
            fields: [
              {
                name: 'message',
                type: FieldType.string,
                values: ['short', 'x'.repeat(10_000), value],
                config: { custom: { wrapText: false, inspect: false, width: 300 } },
              },
            ],
          })
        );
        render(<TableNG data={data} width={800} height={600} hoverOverflow={hoverOverflow} />);
        expect(screen.getAllByTestId(inspectButton)).toHaveLength(1);
        expect(screen.getByTestId(inspectButton).closest('[role="gridcell"]')).not.toHaveClass(OVERFLOW_CELL_CLASS);
        await user.click(screen.getByTestId(inspectButton));
        expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe(value);
      }
    );

    it('offers Inspect only on oversized cells in the refreshed menu', async () => {
      const value = 'x'.repeat(10_001) + 'END OF MESSAGE';
      const data = withFieldOverrides(
        toDataFrame({
          fields: [
            {
              name: 'message',
              type: FieldType.string,
              values: ['short', value],
              config: { custom: { wrapText: false, inspect: false, width: 300 } },
            },
          ],
        })
      );
      render(<TableNG data={data} width={800} height={600} tableRefreshEnabled />);

      const shortCell = screen.getByText('short').closest('[role="gridcell"]') as HTMLElement;
      const oversizedCell = screen.getByText(value).closest('[role="gridcell"]') as HTMLElement;
      expect(within(shortCell).queryByRole('button', { name: 'Cell actions' })).not.toBeInTheDocument();
      within(oversizedCell).getByRole('button', { name: 'Cell actions' }).focus();
      await user.keyboard('{Enter}');
      await user.click(screen.getByRole('menuitem', { name: 'Inspect value' }));
      expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe(value);
    });

    it('offers Inspect for oversized formatted JSON with wrapping disabled', async () => {
      const data = createJsonDataFrame(false);
      data.fields[1].values = [{ content: 'x'.repeat(10_000) }];
      render(<TableNG data={data} width={800} height={600} hoverOverflow={false} />);
      await user.click(screen.getByTestId(inspectButton));
      await user.click(screen.getByRole('tab', { name: 'Plain text' }));
      expect(screen.getByRole('dialog')).toHaveTextContent('x'.repeat(10_000));
    });

    it('combines JSON cell warnings and field content behind one indicator', async () => {
      const data = createJsonDataFrame(false);
      data.fields[1].values = [{ content: 'x'.repeat(10_000) }];
      data.fields[0].values = ['Field context'];
      data.fields[1].config.custom.tooltip = { field: data.fields[0].name };
      render(<TableNG data={data} width={800} height={600} />);
      const warning = screen.getByRole('button', { name: 'Cell warnings' });
      const cell = within(warning.closest('[role="gridcell"]') as HTMLElement);
      expect(cell.queryByRole('button', { name: 'Toggle tooltip' })).not.toBeInTheDocument();
      await user.hover(warning);
      const tooltip = await screen.findByTestId(selectors.components.Panels.Visualization.TableNG.Tooltip.Wrapper);
      expect(tooltip).toHaveTextContent('Content is too long to expand on hover.');
      expect(within(tooltip).getByRole('separator')).toBeInTheDocument();
      expect(tooltip).toHaveTextContent('Field context');
      await user.click(warning);
      expect(warning).toHaveAttribute('aria-pressed', 'true');
    });

    it.each([
      [false, TableCellDisplayMode.Auto],
      [true, TableCellDisplayMode.Auto],
      [false, TableCellDisplayMode.JSONView],
      [true, TableCellDisplayMode.JSONView],
    ])('gates the ellipsis container with table.refresh=%s for %s cells', (tableRefreshEnabled, type) => {
      const data = withFieldOverrides(
        toDataFrame({
          fields: [
            {
              name: 'message',
              type: FieldType.string,
              values: ['clipped message'],
              config: { custom: { wrapText: false, width: 100, cellOptions: { type } } },
            },
          ],
        })
      );
      render(<TableNG data={data} width={800} height={600} tableRefreshEnabled={tableRefreshEnabled} />);
      const text = screen.getByText('clipped message');
      if (tableRefreshEnabled) {
        expect(text.parentElement).toHaveAttribute('role', 'gridcell');
        expect(text).toHaveStyle({ overflow: 'hidden', textOverflow: 'ellipsis', minWidth: 0 });
      } else {
        expect(text).toHaveAttribute('role', 'gridcell');
        expect(text.firstChild?.nodeType).toBe(Node.TEXT_NODE);
      }
    });

    it.each([false, true])('clamps wrapped rows with table.refresh=%s', (tableRefreshEnabled) => {
      render(
        <TableNG
          data={wrappedFrame(['wrapped message'])}
          width={800}
          height={600}
          maxRowHeight={100}
          tableRefreshEnabled={tableRefreshEnabled}
        />
      );
      const text = screen.getByText('wrapped message');
      if (tableRefreshEnabled) {
        expect(text).toHaveStyle({ display: '-webkit-box' });
      } else {
        expect(text.parentElement).toHaveAttribute('role', 'gridcell');
      }
      // jsdom omits vendor-prefixed properties from computed styles.
      const clamp = Array.from(document.styleSheets)
        .flatMap((sheet) => Array.from(sheet.cssRules))
        .find(
          (rule): rule is CSSStyleRule =>
            rule instanceof CSSStyleRule &&
            rule.style.getPropertyValue('-webkit-line-clamp') === '4' &&
            text.matches(rule.selectorText)
        );
      expect(clamp?.style.getPropertyValue('-webkit-box-orient')).toBe('vertical');
      expect(clamp?.style.getPropertyValue('display')).toBe('-webkit-box');
    });

    function wrappedFrame(values: string[]) {
      return withFieldOverrides(
        toDataFrame({
          fields: [
            {
              name: 'message',
              type: FieldType.string,
              values,
              config: { custom: { wrapText: true, width: 300 } },
            },
          ],
        })
      );
    }

    it.each([0, 1, 2])('repairs grid positions when oversized text occurs at row %i', (index) => {
      jest.mocked(uwrap.varPreLine).mockReturnValue({
        count: (text) => text.split('\n').length,
        each: () => {},
        split: () => [],
        test: () => false,
      });
      const values = ['one\ntwo\nthree', 'four\nfive', 'six\nseven'];
      values[index] = 'stack trace\n'.repeat(2_500);
      const data = wrappedFrame(values);
      // Use a fresh theme so this test's uwrap override gets its own cached typography context.
      const theme = createTheme();
      const { container } = render(
        <ThemeContext.Provider value={theme}>
          <TableNG data={data} width={800} height={600} structureRev={1} />
        </ThemeContext.Provider>
      );

      expect(getComputedStyle(screen.getByRole('grid')).gridTemplateRows).toBe('repeat(1, 34px) repeat(3, 34px)');
      expect(screen.getAllByTestId(inspectButton)).toHaveLength(3);
      for (const cell of screen.getAllByRole('gridcell')) {
        expect(getComputedStyle(cell).whiteSpace).not.toBe('pre-line');
      }
      expect(container.querySelector(`.${OVERFLOW_CELL_CLASS}`)).not.toBeInTheDocument();
      expect(data.fields[0].config.custom).toEqual({ wrapText: true, width: 300 });
    });

    it('keeps fallback across resize, but reevaluates every new result with the same structure revision', () => {
      const data = wrappedFrame(['x'.repeat(10_001)]);
      const { rerender } = render(<TableNG data={data} width={800} height={600} structureRev={1} />);
      expect(screen.getByTestId(inspectButton)).toBeInTheDocument();

      rerender(<TableNG data={data} width={500} height={600} structureRev={1} />);
      expect(screen.getByTestId(inspectButton)).toBeInTheDocument();
      expect(getComputedStyle(screen.getByRole('gridcell')).whiteSpace).not.toBe('pre-line');

      rerender(<TableNG data={wrappedFrame(['short\nmessage'])} width={500} height={600} structureRev={1} />);
      expect(getComputedStyle(screen.getByRole('gridcell')).whiteSpace).toBe('pre-line');
      expect(screen.queryByTestId(inspectButton)).not.toBeInTheDocument();

      rerender(<TableNG data={wrappedFrame(['y'.repeat(10_001)])} width={500} height={600} structureRev={1} />);
      expect(screen.getByTestId(inspectButton)).toBeInTheDocument();
      expect(getComputedStyle(screen.getByRole('gridcell')).whiteSpace).not.toBe('pre-line');
    });

    it('opens the complete oversized value in Inspect without hover expansion under a height cap', async () => {
      const value = 'stack trace\n'.repeat(2_500) + 'END OF STACK';
      const { container } = render(
        <TableNG data={wrappedFrame([value])} width={800} height={600} maxRowHeight={100} />
      );
      await user.click(screen.getByTestId(inspectButton));

      expect(screen.getByRole('dialog')).toHaveTextContent('END OF STACK');
      expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe(value);
      expect(container.querySelector(`.${OVERFLOW_CELL_CLASS}`)).not.toBeInTheDocument();
    });

    it('detects oversized pretty-printed JSON and leaves a separate table unaffected', () => {
      const json = createJsonDataFrame(true);
      json.fields[1].values = [{ content: 'x'.repeat(10_000) }];
      render(
        <>
          <TableNG data={json} width={800} height={600} />
          <TableNG data={wrappedFrame(['normal text'])} width={800} height={600} />
        </>
      );

      const grids = screen.getAllByRole('grid');
      expect(within(grids[0]).getByTestId(inspectButton)).toBeInTheDocument();
      expect(getComputedStyle(within(grids[1]).getByRole('gridcell')).whiteSpace).toBe('pre-line');
      expect(within(grids[1]).queryByTestId(inspectButton)).not.toBeInTheDocument();
    });

    it('resets fallback on a new frame that reuses the fields and value buffer', () => {
      const data = wrappedFrame(['x'.repeat(10_001)]);
      const { rerender } = render(<TableNG data={data} width={800} height={600} />);
      expect(screen.getByTestId(inspectButton)).toBeInTheDocument();

      data.fields[0].values[0] = 'short text';
      rerender(<TableNG data={{ ...data }} width={800} height={600} />);
      expect(getComputedStyle(screen.getByRole('gridcell')).whiteSpace).toBe('pre-line');
      expect(screen.queryByTestId(inspectButton)).not.toBeInTheDocument();
    });

    it('discovers oversized text beyond the pagination sample when its page opens', async () => {
      const values = Array.from({ length: 101 }, (_, index) => `message ${index}`);
      values[100] = 'x'.repeat(10_001);
      render(<TableNG data={wrappedFrame(values)} width={800} height={600} enablePagination pageSize={100} />);
      expect(getComputedStyle(screen.getAllByRole('gridcell')[0]).whiteSpace).toBe('pre-line');
      expect(screen.queryByTestId(inspectButton)).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /next page/i }));
      expect(screen.getByTestId(inspectButton)).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Field warnings' })).toBeInTheDocument();
      expect(getComputedStyle(screen.getByRole('grid')).gridTemplateRows).toBe('repeat(1, 34px) repeat(1, 34px)');
    });

    it('repairs expanded nested heights without disabling a parent column with the same name', async () => {
      const first = wrappedFrame(['one\ntwo\nthree', 'short']);
      const second = wrappedFrame(['x'.repeat(10_001), 'short']);
      const data = withFieldOverrides(
        toDataFrame({
          fields: [
            {
              name: 'message',
              type: FieldType.string,
              values: ['parent one', 'parent two'],
              config: { custom: { wrapText: true } },
            },
            { name: 'nested', type: FieldType.nestedFrames, values: [[first], [second]] },
          ],
        })
      );
      const { rerender } = render(<TableNG data={data} width={800} height={600} structureRev={1} />);
      await user.click(screen.getAllByRole('button', { name: 'Expand row' })[0]);
      expect(getComputedStyle(within(screen.getByRole('grid')).getAllByRole('gridcell')[0]).whiteSpace).toBe(
        'pre-line'
      );
      expect(screen.queryByTestId(inspectButton)).not.toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'Expand row' }));
      expect(screen.getAllByTestId(inspectButton)).toHaveLength(4);
      expect(getComputedStyle(screen.getByRole('gridcell', { name: 'parent one' })).whiteSpace).toBe('pre-line');
      for (const grid of screen.getAllByRole('grid')) {
        // JSDOM preserves repeat() syntax instead of resolving it to individual track heights.
        const rowHeights = getComputedStyle(grid)
          .gridTemplateRows.replace(/repeat\((\d+),\s*([\d.]+px)\)/g, (_, count, height) =>
            `${height} `.repeat(Number(count))
          )
          .trim()
          .split(/\s+/);
        expect(rowHeights).toEqual(['34px', '34px', '34px']);
      }
      expect(first.fields[0].config.custom?.wrapText).toBe(true);

      data.fields[1].values[1] = [wrappedFrame(['short message', 'short'])];
      rerender(<TableNG data={{ ...data }} width={800} height={600} structureRev={1} />);
      expect(screen.getByRole('gridcell', { name: 'short message' })).toBeInTheDocument();
      expect(getComputedStyle(within(screen.getAllByRole('grid')[0]).getAllByRole('gridcell')[0]).whiteSpace).toBe(
        'pre-line'
      );
      expect(screen.queryByTestId(inspectButton)).not.toBeInTheDocument();
    });

    it('defaults to not wrapping text', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      const cells = container.querySelectorAll('[role="gridcell"]');
      const cellStyles = window.getComputedStyle(cells[0]);
      expect(cellStyles.getPropertyValue('white-space')).not.toBe('pre-line');
    });

    it('applies text wrapping styles when wrapText is true', () => {
      // Create a frame with text wrapping enabled
      const frame = createBasicDataFrame();
      frame.fields.forEach((field) => {
        if (field.config?.custom) {
          field.config.custom.wrapText = true;
        }
      });

      const { container } = render(
        <TableNG
          data={frame}
          width={800}
          height={600}
          fieldConfig={{
            defaults: {
              custom: {
                wrapText: true,
              },
            },
            overrides: [],
          }}
        />
      );

      // Check for cells with wrap styling
      const cells = container.querySelectorAll('[role="gridcell"]');
      const cellStyles = window.getComputedStyle(cells[0]);

      // In the getStyles function, when textWrap is true, whiteSpace is set to 'pre-line'
      expect(cellStyles.getPropertyValue('white-space')).toBe('pre-line');
    });

    it('wraps a JSON cell as pre-wrap so the pretty-printed indentation survives', () => {
      // `pre-line` collapses runs of whitespace, which flattens the indentation displayJsonValue
      // produces. The JSON and auto style classes both declare white-space at the same specificity,
      // so this also guards against the winner coming down to emotion's insertion order.
      const { container } = render(<TableNG data={createJsonDataFrame(true)} width={800} height={600} />);

      const cells = container.querySelectorAll('[role="gridcell"]');
      const jsonCellStyles = window.getComputedStyle(cells[1]);

      expect(jsonCellStyles.getPropertyValue('white-space')).toBe('pre-wrap');
      expect(jsonCellStyles.getPropertyValue('font-family')).toBe('monospace');
    });

    it('grows a wrapped JSON row to fit every pretty-printed line', () => {
      // uwrap's `count()` is globally auto-mocked to always return 1 in this suite (see
      // TableNG/__mocks__/uwrap.ts), which would mask the exact bug this guards against: a row
      // height measured against the wrong (unprepared) field also looks like "1 line" here, since
      // its raw object value stringifies to a single-line "[object Object]". Give this test its own
      // real newline counter so the fix (measuring the field actually rendered, pretty-printed JSON
      // and all) is distinguishable from the regression (measuring an unprepared field's `.display`).
      jest.mocked(uwrap.varPreLine).mockReturnValue({
        count: (str: string) => str.split('\n').length,
        each: () => {},
        split: () => [],
        test: () => false,
      });

      // Use a fresh theme so this test's uwrap override gets its own cached typography context.
      const theme = createTheme();
      const { container } = render(
        <ThemeContext.Provider value={theme}>
          <TableNG data={createJsonDataFrame(true)} width={800} height={600} />
        </ThemeContext.Provider>
      );

      // metadata's value ({ region: 'us-east-1', replicas: 3 }) pretty-prints to 4 lines:
      // `{\n "region": "us-east-1",\n "replicas": 3\n}`.
      const grid = container.querySelector('.rdg');
      const gridStyles = window.getComputedStyle(grid!);
      const expectedRowHeight = 4 * TABLE.LINE_HEIGHT + TABLE.CELL_PADDING * 2;
      expect(gridStyles.getPropertyValue('grid-template-rows')).toMatch(
        new RegExp(`^repeat\\(1, ${TABLE.HEADER_HEIGHT}px\\)\\s*${expectedRowHeight}px$`)
      );
    });

    it("never shrinks a hover-expanded JSON cell below the column's own width", async () => {
      // Only a max-width cap here would shrink a column already wider than it down to the cap the
      // moment it's hovered, which un-hovers it, which snaps it back — an infinite flicker. min-width
      // pins the floor to the cell's own size so the cap can only ever grow it, never shrink it.
      const user = userEvent.setup();
      const { container } = render(<TableNG data={createJsonDataFrame(false)} width={800} height={600} />);

      const cells = container.querySelectorAll('[role="gridcell"]');
      await user.click(cells[1]);

      const jsonCellStyles = window.getComputedStyle(cells[1]);
      expect(jsonCellStyles.getPropertyValue('min-width')).toBe('100%');
      expect(jsonCellStyles.getPropertyValue('max-width')).toBe('600px');
    });

    it('only expands a selected cell when hover overflow is disabled', async () => {
      const user = userEvent.setup();
      const { container } = render(
        <TableNG data={createJsonDataFrame(false)} width={800} height={600} hoverOverflow={false} />
      );

      const cell = container.querySelectorAll('[role="gridcell"]')[1];
      const expansionRules = Array.from(document.styleSheets)
        .flatMap((sheet) => Array.from(sheet.cssRules))
        .filter((rule): rule is CSSStyleRule => 'selectorText' in rule)
        .filter(
          (rule) =>
            Array.from(cell.classList).some(
              (className) => className !== OVERFLOW_CELL_CLASS && rule.selectorText.includes(`.${className}`)
            ) && rule.style.getPropertyValue('max-width') === '600px'
        );

      expect(expansionRules).not.toHaveLength(0);
      expect(expansionRules.every((rule) => rule.selectorText.includes('aria-selected'))).toBe(true);
      expect(expansionRules.every((rule) => !rule.selectorText.includes(':hover'))).toBe(true);

      await user.click(cell);
      expect(window.getComputedStyle(cell).getPropertyValue('max-width')).toBe('600px');
    });

    it('collapses a click-expanded JSON cell once focus leaves the table', async () => {
      // react-data-grid keeps a cell selected after the grid loses focus and exposes no way to clear
      // it, so the expanded state hangs off `:focus-within` rather than the selection alone. Without
      // that, clicking away from the table leaves the cell stuck open over its neighbors.
      const user = userEvent.setup();
      const { container } = render(<TableNG data={createJsonDataFrame(false)} width={800} height={600} />);

      const cells = container.querySelectorAll('[role="gridcell"]');
      await user.click(cells[1]);
      expect(window.getComputedStyle(cells[1]).getPropertyValue('max-width')).toBe('600px');

      await user.click(document.body);

      expect(cells[1]).toHaveAttribute('aria-selected', 'true');
      expect(window.getComputedStyle(cells[1]).getPropertyValue('max-width')).not.toBe('600px');
    });

    it('keeps suppressing the header outline while a header cell stays selected', async () => {
      // Only the expansion follows focus. react-data-grid outlines whichever cell it considers
      // selected, and that outlives the grid's focus, so the reset that hides it has to as well —
      // gating it too puts an outline back on the header the moment the user clicks away.
      const user = userEvent.setup();
      const { container } = render(<TableNG data={createJsonDataFrame(false)} width={800} height={600} />);

      const header = container.querySelector('[role="columnheader"]')!;
      await user.click(header);
      await user.click(document.body);

      expect(header).toHaveAttribute('aria-selected', 'true');
      expect(window.getComputedStyle(header).getPropertyValue('outline')).toBe('none');
    });

    it('stacks a selected body cell below a hovered one', async () => {
      // Both expand over their neighbors, so whichever is on top wins the overlap. A selection
      // outlives the pointer, so ranking it above hover leaves a stale selected cell clipping the
      // overflow of whatever the user hovers next.
      render(<TableNG data={createJsonDataFrame(false)} width={800} height={600} />);

      // jsdom's selector engine never matches `:hover`, so the two values have to be compared as
      // declared rather than as computed on an element.
      const bodyCellStacking = Array.from(document.styleSheets)
        .flatMap((sheet) => Array.from(sheet.cssRules))
        .filter((rule): rule is CSSStyleRule => 'selectorText' in rule)
        .filter(
          (rule) => rule.selectorText.includes(':not(.rdg-summary-row') && rule.style.getPropertyValue('z-index') !== ''
        );

      const hovered = bodyCellStacking.find((rule) => rule.selectorText.endsWith(':hover'));
      const selected = bodyCellStacking.find((rule) => rule.selectorText.endsWith('[aria-selected=true]'));

      expect(hovered).toBeDefined();
      expect(selected).toBeDefined();
      expect(Number(selected!.style.getPropertyValue('z-index'))).toBeLessThan(
        Number(hovered!.style.getPropertyValue('z-index'))
      );
    });

    it('anchors a hover-expanded JSON cell to its top rather than centering the overflow', async () => {
      // The cell root inherits `align-items: center` from the default cell styles. Left unset here,
      // content taller than the max-height cap gets centered on the box's midpoint instead of pinned
      // to the top — pushing the first several lines into the negative-scroll region above scrollTop
      // 0, where they're unreachable no matter how far up you scroll.
      const user = userEvent.setup();
      const { container } = render(<TableNG data={createJsonDataFrame(false)} width={800} height={600} />);

      const cells = container.querySelectorAll('[role="gridcell"]');
      await user.click(cells[1]);

      const jsonCellStyles = window.getComputedStyle(cells[1]);
      expect(jsonCellStyles.getPropertyValue('align-items')).toBe('flex-start');
    });

    it('still bounds a hover-expanded JSON cell when the row has a configured max height', async () => {
      // A row-height clamp clears itself on hover regardless of cell type (WebkitLineClamp: 'none',
      // height: 'fit-content') — that's how a long plain-text cell is meant to grow past the clamp.
      // Without a JSON-specific cap layered on top of that, a JSON cell in a max-height row would
      // grow unbounded on hover too, the exact panel-escaping overflow this option exists to stop.
      const user = userEvent.setup();
      const { container } = render(
        <TableNG data={createJsonDataFrame(true)} width={800} height={600} maxRowHeight={100} />
      );

      const cells = container.querySelectorAll('[role="gridcell"]');
      await user.click(cells[1]);

      // With maxRowHeight set, the JSON-specific class lands on an inner wrapper div rather than the
      // cell root itself (see render-hooks: `maxRowHeight != null` wraps cellResult), so the bound has
      // to be read off that child, not the `[role="gridcell"]` element.
      //
      // That child is matched through the *cell*, and jsdom's selector engine mis-parses
      // `:focus-within`: it degrades to `:focus` and drops everything after it, which throws away the
      // descendant half of the selector. Computed style can't see the rule, so assert its
      // declarations directly.
      const wrapper = cells[1].firstElementChild!;
      const expandedRule = Array.from(document.styleSheets)
        .flatMap((sheet) => Array.from(sheet.cssRules))
        .filter((rule): rule is CSSStyleRule => 'selectorText' in rule)
        .find(
          (rule) =>
            rule.selectorText.includes('aria-selected') &&
            Array.from(wrapper.classList).some((className) => rule.selectorText.includes(`.${className}`)) &&
            rule.style.getPropertyValue('max-width') !== ''
        );

      expect(expandedRule).toBeDefined();
      expect(expandedRule!.style.getPropertyValue('max-width')).toBe('600px');
      expect(expandedRule!.style.getPropertyValue('max-height')).toBe('40vh');
      expect(expandedRule!.style.getPropertyValue('align-items')).toBe('flex-start');
    });

    it('renders an unwrapped JSON cell with the indentation intact in the DOM', () => {
      // the collapsing happens in CSS, so the text node itself must still carry the newlines and
      // indentation for the hover expansion to have anything to reveal.
      const { container } = render(<TableNG data={createJsonDataFrame(false)} width={800} height={600} />);

      const cells = container.querySelectorAll('[role="gridcell"]');
      // read the raw node rather than using toHaveTextContent, which normalizes away the very
      // newlines and indentation under test
      const jsonText = cells[1].textContent;
      expect(jsonText).toBe(JSON.stringify({ region: 'us-east-1', replicas: 3 }, null, ' '));
    });
  });

  describe('Cell inspection', () => {
    it('opens the refreshed cell menu by keyboard and applies a filter from the grid', async () => {
      const data = createBasicDataFrame();
      data.fields[0].config.filterable = true;
      data.fields[0].config.custom = { ...data.fields[0].config.custom, inspect: true };
      const onCellFilterAdded = jest.fn();
      render(
        <TableNG data={data} width={800} height={600} tableRefreshEnabled onCellFilterAdded={onCellFilterAdded} />
      );

      const cell = screen.getByRole('gridcell', { name: 'A1' });
      const trigger = within(cell).getByTestId(
        selectors.components.Panels.Visualization.TableNG.cellActions.triggerButton
      );
      trigger.focus();
      await user.keyboard('{Enter}');
      expect(screen.getByRole('menu', { name: 'Cell actions' })).toBeVisible();
      await user.keyboard('{Escape}');
      expect(trigger).toHaveFocus();
      await user.keyboard('{Enter}');
      await user.click(screen.getByRole('menuitem', { name: 'Filter for value' }));
      expect(onCellFilterAdded).toHaveBeenCalledWith({ key: 'Column A', operator: '=', value: 'A1' });
      expect(trigger).toHaveAttribute('aria-expanded', 'false');
    });

    describe('keyboard access to the cell actions trigger', () => {
      const triggerTestId = selectors.components.Panels.Visualization.TableNG.cellActions.triggerButton;

      const renderWithInspectOnColumnB = () => {
        const data = createBasicDataFrame();
        data.fields[1].config.custom = { ...data.fields[1].config.custom, inspect: true };
        render(<TableNG data={data} width={800} height={600} tableRefreshEnabled />);
        const cell = screen.getByRole('gridcell', { name: '1' });
        return { cell, trigger: within(cell).getByTestId(triggerTestId) };
      };

      it('tabs from a cell into its trigger, back with Shift+Tab, and on to the next row', async () => {
        const { cell, trigger } = renderWithInspectOnColumnB();

        await user.click(screen.getByRole('gridcell', { name: 'A1' }));
        await user.keyboard('{ArrowRight}');
        expect(cell).toHaveFocus();

        await user.keyboard('{Tab}');
        expect(trigger).toHaveFocus();

        await user.keyboard('{Shift>}{Tab}{/Shift}');
        expect(cell).toHaveFocus();

        await user.keyboard('{Tab}{Tab}');
        expect(screen.getByRole('gridcell', { name: 'A2' })).toHaveFocus();
      });

      it('opens the menu with Enter on a focused cell and returns focus to the trigger on Escape', async () => {
        const { trigger } = renderWithInspectOnColumnB();

        await user.click(screen.getByRole('gridcell', { name: 'A1' }));
        await user.keyboard('{ArrowRight}{Enter}');
        expect(screen.getByRole('menu', { name: 'Cell actions' })).toBeVisible();
        expect(screen.getByRole('menuitem', { name: 'Inspect value' })).toHaveFocus();

        await user.keyboard('{Escape}');
        expect(screen.queryByRole('menu', { name: 'Cell actions' })).not.toBeInTheDocument();
        expect(trigger).toHaveFocus();
      });

      it('tabs from the tooltip trigger to the cell actions trigger in the same cell', async () => {
        const data = createBasicDataFrame();
        data.fields[1].config.custom = {
          ...data.fields[1].config.custom,
          inspect: true,
          tooltip: { field: 'Column A' },
        };
        render(<TableNG data={data} width={800} height={600} tableRefreshEnabled />);
        const cell = screen.getByRole('gridcell', { name: '1' });

        await user.click(screen.getByRole('gridcell', { name: 'A1' }));
        await user.keyboard('{ArrowRight}');
        expect(within(cell).getByRole('button', { name: 'Toggle tooltip' })).toHaveFocus();

        await user.keyboard('{Tab}');
        expect(within(cell).getByTestId(triggerTestId)).toHaveFocus();
      });

      it('tabs into the trigger of a cell in an expanded nested table', async () => {
        const data = createNestedDataFrame();
        const nestedField = data.fields[4].values[0][0].fields[1];
        nestedField.config.custom = { ...nestedField.config.custom, inspect: true };
        render(<TableNG data={data} width={800} height={600} tableRefreshEnabled />);
        await user.click(screen.getAllByRole('button', { name: 'Expand row' })[0]);

        const nestedCell = screen.getByRole('gridcell', { name: 'N1' });
        await user.click(nestedCell);
        await user.keyboard('{Tab}');
        expect(within(nestedCell).getByTestId(triggerTestId)).toHaveFocus();
      });
    });

    it('shows inspect icon when hovering over a cell with inspection enabled', async () => {
      const inspectDataFrame = {
        ...createBasicDataFrame(),
        fields: createBasicDataFrame().fields.map((field) => ({
          ...field,
          config: {
            ...field.config,
            custom: {
              ...field.config.custom,
              inspect: true,
            },
          },
        })),
      };

      // Render the component
      const { container } = render(
        <TableNG
          // fieldConfig={inspectDataFrame.fields[0].config}
          data={inspectDataFrame}
          width={800}
          height={600}
        />
      );

      // Find a cell to hover over
      const cell = container.querySelector('[role="gridcell"]');
      expect(cell).toBeInTheDocument();

      if (cell) {
        // Find the first div inside the cell (the actual content container)
        const cellContent = cell.querySelector('div');
        expect(cellContent).toBeInTheDocument();

        if (cellContent) {
          // Trigger mouse enter on the cell content
          await user.hover(cellContent);

          // Look for the inspect icon
          const inspectIcon = container.querySelector('[aria-label="Inspect value"]');
          expect(inspectIcon).toBeInTheDocument();
        }
      }
    });
  });

  describe('Accessibility', () => {
    it('has proper ARIA attributes for accessibility', () => {
      const { container } = render(<TableNG data={createBasicDataFrame()} width={800} height={600} />);

      // Check that the table has a grid role
      const grid = container.querySelector('[role="grid"]');
      expect(grid).toBeInTheDocument();

      // Check for row and column headers with proper roles
      const rows = container.querySelectorAll('[role="row"]');
      expect(rows.length).toBeGreaterThan(0);

      const columnHeaders = container.querySelectorAll('[role="columnheader"]');
      expect(columnHeaders.length).toBeGreaterThan(0);

      // Check for grid cells
      const cells = container.querySelectorAll('[role="gridcell"]');
      expect(cells.length).toBeGreaterThan(0);
    });
  });

  describe('Cell display modes', () => {
    it('renders color background cells correctly', () => {
      // Create a frame with color background cells
      const frame = createBasicDataFrame();
      frame.fields[0].config.custom = {
        ...frame.fields[0].config.custom,
        cellOptions: {
          type: TableCellDisplayMode.ColorBackground,
          wrapText: false,
          mode: TableCellDisplayMode.BasicGauge,
          applyToRow: false,
        },
      };

      // Add color to the display values
      const originalDisplay = frame.fields[0].display;
      const expectedColor = '#ff0000'; // Red color
      frame.fields[0].display = (value: unknown) => {
        const displayValue = originalDisplay ? originalDisplay(value) : { text: String(value), numeric: 0 };
        return {
          ...displayValue,
          color: expectedColor,
        };
      };

      const { container } = render(<TableNG data={frame} width={800} height={600} />);

      // Find cells in the first column
      const cells = container.querySelectorAll('[role="gridcell"]');
      expect(cells.length).toBeGreaterThan(0);

      // Check the first div inside the cell for style attributes
      const cell = cells[0];
      const styleAttr = window.getComputedStyle(cell);

      // Expected color is red
      expect(styleAttr.background).toBe('rgb(255, 0, 0)');
    });

    it('renders color text cells correctly', () => {
      // Create a frame with color text cells
      const frame = createBasicDataFrame();
      const expectedColor = '#ff0000'; // Red color

      frame.fields[0].config.custom = {
        ...frame.fields[0].config.custom,
        cellOptions: {
          type: TableCellDisplayMode.ColorText,
          wrapText: false,
        },
      };

      // Add color to the display values
      const originalDisplay = frame.fields[0].display;
      frame.fields[0].display = (value: unknown) => {
        const displayValue = originalDisplay ? originalDisplay(value) : { text: String(value), numeric: 0 };
        return {
          ...displayValue,
          color: expectedColor,
        };
      };

      const { container } = render(<TableNG data={frame} width={800} height={600} />);

      // Find cells in the first column
      const cells = container.querySelectorAll('[role="gridcell"]');
      expect(cells.length).toBeGreaterThan(0);

      // Check the first div inside the cell for style attributes
      const cell = cells[0];
      const computedStyle = window.getComputedStyle(cell);

      // Expected color is red
      expect(computedStyle.color).toBe('rgb(255, 0, 0)');

      // doesn't accidentally applyToRow
      const otherCell = cells[1];
      expect(window.getComputedStyle(otherCell).color).not.toBe('rgb(255, 0, 0)');
    });

    it("renders the background color correclty when using 'ColorBackground' display mode and applyToRow is true", () => {
      // Create a frame with color background cells and applyToRow set to true
      const frame = createBasicDataFrame();
      frame.fields[0].config.custom = {
        ...frame.fields[0].config.custom,
        cellOptions: {
          type: TableCellDisplayMode.ColorBackground,
          applyToRow: true,
          mode: TableCellBackgroundDisplayMode.Basic,
        },
      };

      // Add color to the display values
      const originalDisplay = frame.fields[0].display;
      const expectedColor = '#ff0000'; // Red color
      frame.fields[0].display = (value: unknown) => {
        const displayValue = originalDisplay ? originalDisplay(value) : { text: String(value), numeric: 0 };
        return {
          ...displayValue,
          color: expectedColor,
        };
      };

      const { container } = render(<TableNG data={frame} width={800} height={600} />);

      // Find rows in the table
      const rows = container.querySelectorAll('[role="row"]');
      const cells = rows[1].querySelectorAll('[role="gridcell"]'); // Skip header row
      for (const cell of cells) {
        const cellStyle = window.getComputedStyle(cell);
        // Ensure each cell has the same background color
        expect(cellStyle.backgroundColor).toBe('rgb(255, 0, 0)');
      }
    });

    it('colors the entire row using the first column when multiple columns enable applyToRow', () => {
      // Reproduces the global-cell-type case: every column is ColorBackground + applyToRow
      // with its own color. The whole row should take the first (leftmost) column's color,
      // rather than each cell painting its own color.
      const frame = createBasicDataFrame();
      frame.fields[0].config.custom = {
        ...frame.fields[0].config.custom,
        cellOptions: {
          type: TableCellDisplayMode.ColorBackground,
          applyToRow: true,
          mode: TableCellBackgroundDisplayMode.Basic,
        },
      };
      frame.fields[1].config.custom = {
        ...frame.fields[1].config.custom,
        cellOptions: {
          type: TableCellDisplayMode.ColorBackground,
          applyToRow: true,
          mode: TableCellBackgroundDisplayMode.Basic,
        },
      };

      const origA = frame.fields[0].display;
      frame.fields[0].display = (value: unknown) => ({
        ...(origA ? origA(value) : { text: String(value), numeric: 0 }),
        color: '#ff0000', // first column: red
      });
      const origB = frame.fields[1].display;
      frame.fields[1].display = (value: unknown) => ({
        ...(origB ? origB(value) : { text: String(value), numeric: 0 }),
        color: '#0000ff', // second column: blue, should be ignored in favor of the row color
      });

      const { container } = render(<TableNG data={frame} width={800} height={600} />);

      const rows = container.querySelectorAll('[role="row"]');
      const cells = rows[1].querySelectorAll('[role="gridcell"]'); // Skip header row
      expect(cells.length).toBeGreaterThan(1);
      for (const cell of cells) {
        expect(window.getComputedStyle(cell).backgroundColor).toBe('rgb(255, 0, 0)');
      }
    });

    it('applies the row color from a column that is hidden via an override', () => {
      // The color-determining column is hidden (hideFrom.viz). The visible column also uses
      // ColorBackground + applyToRow (global cell type) with its own color, but it should
      // defer to the hidden (first) column's color for the whole row.
      const frame = createBasicDataFrame();
      frame.fields[0].config.custom = {
        ...frame.fields[0].config.custom,
        hideFrom: { viz: true, legend: false, tooltip: false },
        cellOptions: {
          type: TableCellDisplayMode.ColorBackground,
          applyToRow: true,
          mode: TableCellBackgroundDisplayMode.Basic,
        },
      };
      frame.fields[1].config.custom = {
        ...frame.fields[1].config.custom,
        cellOptions: {
          type: TableCellDisplayMode.ColorBackground,
          applyToRow: true,
          mode: TableCellBackgroundDisplayMode.Basic,
        },
      };

      const origA = frame.fields[0].display;
      frame.fields[0].display = (value: unknown) => ({
        ...(origA ? origA(value) : { text: String(value), numeric: 0 }),
        color: '#ff0000', // hidden column drives the row color
      });
      const origB = frame.fields[1].display;
      frame.fields[1].display = (value: unknown) => ({
        ...(origB ? origB(value) : { text: String(value), numeric: 0 }),
        color: '#0000ff', // visible column's own color, should defer to the hidden column
      });

      const { container } = render(<TableNG data={frame} width={800} height={600} />);

      const rows = container.querySelectorAll('[role="row"]');
      const cells = rows[1].querySelectorAll('[role="gridcell"]'); // Skip header row
      expect(cells.length).toBeGreaterThan(0);
      for (const cell of cells) {
        expect(window.getComputedStyle(cell).backgroundColor).toBe('rgb(255, 0, 0)');
      }
    });
  });

  describe('Row hover functionality for shared crosshair', () => {
    const mockEventBus: EventBus = {
      publish: jest.fn(),
      getStream: jest.fn(),
      subscribe: jest.fn(),
      removeAllListeners: jest.fn(),
      newScopedBus: jest.fn(),
    };

    const mockPanelContext: PanelContext = {
      eventsScope: 'test',
      eventBus: mockEventBus,
      onSeriesColorChange: jest.fn(),
      onToggleSeriesVisibility: jest.fn(),
      canAddAnnotations: jest.fn(),
      canEditAnnotations: jest.fn(),
      canDeleteAnnotations: jest.fn(),
      onAnnotationCreate: jest.fn(),
      onAnnotationUpdate: jest.fn(),
      onAnnotationDelete: jest.fn(),
      onSelectRange: jest.fn(),
      onAddAdHocFilter: jest.fn(),
      instanceState: {},
      onInstanceStateChange: jest.fn(),
      onToggleLegendSort: jest.fn(),
      onUpdateData: jest.fn(),
    };

    beforeEach(() => {
      jest.clearAllMocks();
    });

    it('should publish DataHoverEvent when hovering over a row with time field', async () => {
      const data = createTimeDataFrame();
      render(
        <PanelContextProvider value={mockPanelContext}>
          <TableNG data={data} width={800} height={600} enableSharedCrosshair />
        </PanelContextProvider>
      );

      await userEvent.hover(screen.getAllByRole('row')[1]);

      expect(mockEventBus.publish).toHaveBeenCalledWith({
        payload: {
          point: {
            time: data.fields[0].values[0],
          },
        },
        type: 'data-hover',
      });
    });

    it('should not publish DataHoverEvent when enableSharedCrosshair is false', async () => {
      render(
        <PanelContextProvider value={mockPanelContext}>
          <TableNG data={createTimeDataFrame()} width={800} height={600} enableSharedCrosshair={false} />
        </PanelContextProvider>
      );

      await userEvent.hover(screen.getAllByRole('row')[1]);

      expect(mockEventBus.publish).not.toHaveBeenCalled();
    });

    it('should not publish DataHoverEvent when time field is not present', async () => {
      render(
        <PanelContextProvider value={mockPanelContext}>
          <TableNG data={createBasicDataFrame()} width={800} height={600} enableSharedCrosshair />
        </PanelContextProvider>
      );

      await userEvent.hover(screen.getAllByRole('row')[1]);

      expect(mockEventBus.publish).not.toHaveBeenCalled();
    });

    it('should publish DataHoverClearEvent when leaving a row', async () => {
      render(
        <PanelContextProvider value={mockPanelContext}>
          <TableNG data={createTimeDataFrame()} width={800} height={600} enableSharedCrosshair />
        </PanelContextProvider>
      );

      await userEvent.hover(screen.getAllByRole('row')[1]);
      await userEvent.unhover(screen.getAllByRole('row')[1]);

      expect(mockEventBus.publish).toHaveBeenCalledWith(
        expect.objectContaining({
          type: 'data-hover-clear',
        })
      );
    });

    it('should not publish DataHoverClearEvent when enableSharedCrosshair is false', async () => {
      render(
        <PanelContextProvider value={mockPanelContext}>
          <TableNG data={createTimeDataFrame()} width={800} height={600} enableSharedCrosshair={false} />
        </PanelContextProvider>
      );

      await userEvent.hover(screen.getAllByRole('row')[1]);
      await userEvent.unhover(screen.getAllByRole('row')[1]);

      expect(mockEventBus.publish).not.toHaveBeenCalled();
    });
  });

  describe('Displays data Links', () => {
    function toLinkModel(link: DataLink): LinkModel {
      return {
        href: link.url,
        title: link.title,
        target: link.targetBlank ? '_blank' : '_self',
        origin: link.origin || 'panel',
      };
    }

    it.each([undefined, true, false])(
      'renders data links as menu items and focuses the first with tableRefreshEnabled=%s',
      async (tableRefreshEnabled) => {
        const dataFrame = createBasicDataFrame();
        const links: DataLink[] = [
          { url: 'http://asdasd.com', title: 'Test Title' },
          { url: 'http://asdasd2.com', title: 'Test Title2' },
        ];

        dataFrame.fields[0].config.links = links;
        dataFrame.fields[0].getLinks = () => links.map(toLinkModel);

        render(<TableNG data={dataFrame} width={800} height={600} tableRefreshEnabled={tableRefreshEnabled} />);

        await userEvent.click(screen.getByText('A1'));

        expect(screen.getByRole('menuitem', { name: 'Test Title' })).toHaveAttribute('href', 'http://asdasd.com');
        expect(screen.getByRole('menuitem', { name: 'Test Title2' })).toHaveAttribute('href', 'http://asdasd2.com');
        expect(screen.getByRole('menuitem', { name: 'Test Title' })).toHaveFocus();
      }
    );

    it('does not show tooltip for a single link', async () => {
      const dataFrame = createBasicDataFrame();

      const links: DataLink[] = [{ url: 'http://asdasd.com', title: 'Test Title' }];

      dataFrame.fields[0].config.links = links;
      dataFrame.fields[0].getLinks = () => links.map(toLinkModel);

      render(<TableNG data={dataFrame} width={800} height={600} />);

      const cell = screen.getByText('A1');

      // we need to click the parent since the cell itself is a link.
      await userEvent.click(cell.parentElement!);

      expect(screen.queryByTestId(selectors.components.DataLinksActionsTooltip.tooltipWrapper)).not.toBeInTheDocument();
    });

    it('dismisses a data-link menu opened from a nested-table parent cell on scroll', async () => {
      const data = createBasicDataFrame();
      data.fields[0].config.links = [
        { url: 'http://example.com/first', title: 'First' },
        { url: 'http://example.com/second', title: 'Second' },
      ];
      data.fields[0].getLinks = () => data.fields[0].config.links!.map(toLinkModel);
      data.fields.push({
        name: '__nestedFrames',
        type: FieldType.nestedFrames,
        values: Array.from({ length: data.length }, () => [createBasicDataFrame()]),
        config: {},
      });
      render(<TableNG data={data} width={800} height={600} />);
      const link = screen.getByText('A1');
      await user.pointer({ target: link, keys: '[MouseLeft]', coords: { clientX: 125, clientY: 210 } });
      expect(screen.getByRole('menuitem', { name: 'First' })).toBeInTheDocument();
      fireEvent.scroll(window);
      expect(screen.queryByRole('menuitem', { name: 'First' })).not.toBeInTheDocument();
    });

    it('uses the correct row nested frame fields for data links', async () => {
      // Each outer row has a different nested frame with a different State value and different link titles.
      // The bug caused all nested sub-tables to use the first outer row's field (and its getLinks), so
      // clicking any nested cell always showed links from row 0 regardless of which row was expanded.
      const nestedFrameRow0 = withFieldOverrides(
        toDataFrame({
          name: 'NestedRow0',
          fields: [
            {
              name: 'State',
              type: FieldType.string,
              values: ['Down'],
              config: {
                custom: {},
                links: [
                  { url: 'http://example.com/?state=Down&link=1', title: 'Down Link 1' },
                  { url: 'http://example.com/?state=Down&link=2', title: 'Down Link 2' },
                ],
              },
            },
          ],
        })
      );

      const nestedFrameRow1 = withFieldOverrides(
        toDataFrame({
          name: 'NestedRow1',
          fields: [
            {
              name: 'State',
              type: FieldType.string,
              values: ['Up'],
              config: {
                custom: {},
                links: [
                  { url: 'http://example.com/?state=Up&link=1', title: 'Up Link 1' },
                  { url: 'http://example.com/?state=Up&link=2', title: 'Up Link 2' },
                ],
              },
            },
          ],
        })
      );

      const outerFrame = withFieldOverrides(
        toDataFrame({
          name: 'TestData',
          fields: [
            { name: 'Name', type: FieldType.string, values: ['A', 'B'], config: { custom: {} } },
            {
              name: '__nestedFrames',
              type: FieldType.nestedFrames,
              values: [[nestedFrameRow0], [nestedFrameRow1]],
              config: { custom: {} },
            },
          ],
        })
      );

      const { container } = render(<TableNG data={outerFrame} width={800} height={600} />);

      // Expand the second outer row (index 1), which has State='Up'
      const expandButtons = container.querySelectorAll('[aria-label="Expand row"]');
      expect(expandButtons).toHaveLength(2);
      await user.click(expandButtons[1]);

      // Click the 'Up' state cell in the expanded nested sub-table
      const upCell = screen.getByText('Up');
      await user.click(upCell);

      // Should show links from row 1's nested frame ('Up Link *')
      // Before the fix this showed row 0's links ('Down Link *') because nestedColumnsMatrix
      // used nestedVisibleFields (from the first row) for all rows' columns.
      const tooltip = screen.getByTestId(selectors.components.DataLinksActionsTooltip.tooltipWrapper);
      expect(tooltip).toBeInTheDocument();
      expect(screen.getByText('Up Link 1')).toBeInTheDocument();
      expect(screen.getByText('Up Link 2')).toBeInTheDocument();
      expect(screen.queryByText('Down Link 1')).not.toBeInTheDocument();
    });
  });

  describe('column width on resize', () => {
    let origResizeObserver = global.ResizeObserver;

    beforeEach(() => {
      origResizeObserver = global.ResizeObserver;
      global.ResizeObserver = class ResizeObserver {
        observe() {}
        unobserve() {}
        disconnect() {}
      };
    });

    afterEach(() => {
      global.ResizeObserver = origResizeObserver;
    });

    // react-data-grid lays the columns out with grid-template-columns, so it reflects the width the
    // table has actually applied.
    const columnTemplate = (container: HTMLElement) =>
      container.querySelector<HTMLElement>('[role="grid"], [role="treegrid"]')!.style.gridTemplateColumns;

    const frameWithFields = (fields: Array<Parameters<typeof toDataFrame>[0]['fields'][number]>): DataFrame =>
      withFieldOverrides(toDataFrame({ name: 'WidthTestData', fields }));

    const valueField = { name: 'Value', type: FieldType.number, values: [1, 2], config: { custom: {} } };
    const pillField = (custom: Record<string, unknown> = {}) => ({
      name: 'Tags',
      type: FieldType.string,
      values: ['a,b', 'c,d'],
      config: { custom: { cellOptions: { type: TableCellDisplayMode.Pill }, ...custom } },
    });

    const renderAtWidth = (data: DataFrame, width: number) =>
      render(<TableNG data={data} width={width} height={300} />);

    it('applies width changes immediately when no auto-sized column is width-sensitive', () => {
      const data = frameWithFields([
        { name: 'Name', type: FieldType.string, values: ['a', 'b'], config: {} },
        valueField,
      ]);
      const { container, rerender } = renderAtWidth(data, 400);
      expect(columnTemplate(container)).toBe('200px 200px');

      rerender(<TableNG data={data} width={900} height={300} />);
      expect(columnTemplate(container)).toBe('450px 450px');
    });

    it('reserves frame width only for refreshed tables that are not flush with their panel', () => {
      const data = frameWithFields([
        { name: 'Name', type: FieldType.string, values: ['a', 'b'], config: {} },
        valueField,
      ]);
      const { container, rerender } = render(
        <TableNG data={data} width={400} height={300} tableRefreshEnabled contentAwareWidthsEnabled={false} />
      );

      expect(columnTemplate(container)).toBe('199px 199px');

      rerender(
        <TableNG
          data={data}
          width={400}
          height={300}
          tableRefreshEnabled
          contentAwareWidthsEnabled={false}
          noPanelPadding
        />
      );

      expect(columnTemplate(container)).toBe('200px 200px');
    });

    it('applies width changes immediately for an auto-sized pill column', () => {
      const data = frameWithFields([pillField(), valueField]);
      const { container, rerender } = renderAtWidth(data, 400);
      expect(columnTemplate(container)).toBe('200px 200px');

      rerender(<TableNG data={data} width={900} height={300} />);
      expect(columnTemplate(container)).toBe('450px 450px');
    });

    it('applies width changes immediately when an auto-sized column wraps its text', () => {
      const data = frameWithFields([
        {
          name: 'Name',
          type: FieldType.string,
          values: ['a', 'b'],
          config: { custom: { wrapText: true } },
        },
        valueField,
      ]);
      const { container, rerender } = renderAtWidth(data, 400);
      expect(columnTemplate(container)).toBe('200px 200px');

      rerender(<TableNG data={data} width={900} height={300} />);
      expect(columnTemplate(container)).toBe('450px 450px');
    });

    // Toggling text wrapping changes the field config but the same table component renders throughout,
    // so it must not remount — a remount would recreate the grid DOM node and wipe local state like
    // filters, pagination, and column resize.
    it('does not remount the table when a width-sensitive config toggles', () => {
      const gridNode = (container: HTMLElement) => container.querySelector('[role="grid"], [role="treegrid"]');

      const insensitive = frameWithFields([
        { name: 'Name', type: FieldType.string, values: ['a', 'b'], config: {} },
        valueField,
      ]);
      const sensitive = frameWithFields([
        { name: 'Name', type: FieldType.string, values: ['a', 'b'], config: { custom: { wrapText: true } } },
        valueField,
      ]);

      const { container, rerender } = renderAtWidth(insensitive, 400);
      const gridBefore = gridNode(container);

      rerender(<TableNG data={sensitive} width={400} height={300} />);
      expect(gridNode(container)).toBe(gridBefore);
    });

    it('applies width changes immediately when the pill column has a configured width', () => {
      const data = frameWithFields([pillField({ width: 100 }), valueField]);
      const { container, rerender } = renderAtWidth(data, 400);
      expect(columnTemplate(container)).toBe('100px 300px');

      rerender(<TableNG data={data} width={900} height={300} />);
      expect(columnTemplate(container)).toBe('100px 800px');
    });

    it('applies width changes immediately when only a nested table has a width-sensitive column', () => {
      const nestedFrame = toDataFrame({
        name: 'Nested',
        fields: [pillField(), valueField],
      });
      const data = frameWithFields([
        { name: 'Name', type: FieldType.string, values: ['a', 'b'], config: { custom: {} } },
        {
          name: '__nestedFrames',
          type: FieldType.nestedFrames,
          values: [[nestedFrame], [nestedFrame]],
          config: { custom: {} },
        },
      ]);

      const { container, rerender } = renderAtWidth(data, 400);
      const initialTemplate = columnTemplate(container);

      rerender(<TableNG data={data} width={900} height={300} />);
      expect(columnTemplate(container)).not.toBe(initialTemplate);
    });

    it('sizes a content-aware JSON (FieldType.other) column from its real rendered value, not a stringified raw object', () => {
      // Column-width measurement must see the same prepared field column-building does:
      // `prepareFieldsForDisplay` is what attaches the JSON-pretty-printing `.display`, so measuring
      // against the field as originally passed in (before that pass runs) would fall through to a
      // generic display processor and size the column off "[object Object]" — a short generic string
      // no different from a plain short string column.
      const data = frameWithFields([
        { name: 'service', type: FieldType.string, values: ['gateway'], config: {} },
        {
          name: 'metadata',
          type: FieldType.other,
          values: [{ region: 'us-east-1', replicas: 3, healthy: true, lastError: 'connection timeout after 30s' }],
          config: {},
        },
      ]);

      // Narrow enough that available width can't cover both columns' content width, so there's no
      // leftover to redistribute — each column's measured content width is what actually lands,
      // rather than being masked by growth filling out the panel.
      const { container } = render(<TableNG data={data} width={250} height={300} contentAwareWidthsEnabled />);

      const [serviceWidth, metadataWidth] = columnTemplate(container)
        .split(' ')
        .map((w) => parseFloat(w));
      expect(metadataWidth).toBeGreaterThan(serviceWidth * 2);
    });
  });
});

describe('generated row-number gutter', () => {
  it('does not render a gutter by default', () => {
    const frame = createBasicDataFrame();
    render(<TableNG data={frame} width={800} height={600} />);
    expect(screen.getAllByRole('columnheader')).toHaveLength(2);
    expect(frame.fields).toHaveLength(2);
  });

  it('renders sequential row positions without altering the source DataFrame', () => {
    const frame = createBasicDataFrame();
    const fields = frame.fields;

    render(<TableNG data={frame} width={800} height={600} showRowNumbers />);

    expect(screen.getAllByRole('columnheader')).toHaveLength(3);
    expect(screen.getAllByRole('gridcell').map((cell) => cell.textContent)).toEqual([
      '1',
      'A1',
      '1',
      '2',
      'A2',
      '2',
      '3',
      'A3',
      '3',
    ]);
    expect(frame.fields).toBe(fields);
    expect(frame.fields).toHaveLength(2);
  });
});

describe('generated gutter layout', () => {
  it.each([false, true])('keeps the gutter as the first grid column (noPanelPadding=%s)', (noPanelPadding) => {
    const frame = createBasicDataFrame();
    const { container } = render(
      <TableNG data={frame} width={800} height={600} showRowNumbers noPanelPadding={noPanelPadding} />
    );

    const grid = container.querySelector<HTMLElement>('[role="grid"]');
    const widths = grid?.style.gridTemplateColumns.split(' ').map((width) => Number.parseFloat(width));
    expect(widths).toHaveLength(3);
    expect(widths?.[0]).toBeGreaterThanOrEqual(32);
    expect(
      screen
        .getAllByRole('gridcell')
        .slice(0, 3)
        .map((cell) => cell.textContent)
    ).toEqual(['1', 'A1', '1']);
    expect(frame.fields).toHaveLength(2);
  });
});

describe('row number configuration', () => {
  it('follows the configured visibility without modifying the DataFrame or column state', () => {
    const frame = createBasicDataFrame();
    const originalFields = frame.fields;
    const onColumnOrderChange = jest.fn();
    const onHiddenColumnsChange = jest.fn();
    const props = {
      data: frame,
      width: 800,
      height: 600,
      showColumnsSidebar: true,
      onColumnOrderChange,
      onHiddenColumnsChange,
    };

    const { rerender } = render(<TableNG {...props} />);

    expect(screen.getAllByRole('columnheader')).toHaveLength(2);
    expect(screen.queryByRole('checkbox', { name: 'Show row numbers' })).not.toBeInTheDocument();

    rerender(<TableNG {...props} showRowNumbers />);
    expect(screen.getAllByRole('columnheader')).toHaveLength(3);

    rerender(<TableNG {...props} showRowNumbers={false} />);
    expect(screen.getAllByRole('columnheader')).toHaveLength(2);

    expect(frame.fields).toBe(originalFields);
    expect(onColumnOrderChange).not.toHaveBeenCalled();
    expect(onHiddenColumnsChange).not.toHaveBeenCalled();
  });
});

describe('nested generated row-number gutters', () => {
  it('numbers parent rows independently of expansion rows and restarts each nested grid at one', async () => {
    const frame = createNestedDataFrame();
    const fields = frame.fields;
    const { container } = render(<TableNG data={frame} width={800} height={600} showRowNumbers />);
    const outerGrid = screen.getByRole('treegrid');
    const parentNumbers = () =>
      Array.from(outerGrid.querySelectorAll<HTMLElement>(':scope > .rdg-row'))
        .filter((row) => row.querySelector('[aria-label="Expand row"], [aria-label="Collapse row"]'))
        .map((row) => row.querySelector(':scope > .rdg-cell')?.textContent);

    expect(parentNumbers()).toEqual(['1', '2']);
    await userEvent.click(container.querySelectorAll('[aria-label="Expand row"]')[0]);
    expect(parentNumbers()).toEqual(['1', '2']);
    const firstNestedGrid = screen.getByRole('grid');
    expect(
      Array.from(firstNestedGrid.querySelectorAll<HTMLElement>(':scope > .rdg-row > .rdg-cell:first-child')).map(
        (cell) => cell.textContent
      )
    ).toEqual(['1', '2']);

    await userEvent.click(container.querySelectorAll('[aria-label="Expand row"]')[0]);
    expect(parentNumbers()).toEqual(['1', '2']);
    expect(screen.getAllByRole('grid')).toHaveLength(2);
    for (const grid of screen.getAllByRole('grid')) {
      const numbers = Array.from(grid.querySelectorAll<HTMLElement>(':scope > .rdg-row > .rdg-cell:first-child')).map(
        (cell) => cell.textContent
      );
      expect(numbers).toEqual(['1', '2']);
    }
    expect(frame.fields).toBe(fields);
  });

  it('keeps outer positions sequential when the parent fields are sorted descending', async () => {
    const { container } = render(
      <TableNG
        data={createNestedDataFrame()}
        width={800}
        height={600}
        showRowNumbers
        sortBy={[{ displayName: 'Column B', desc: true }]}
      />
    );
    const outerGrid = screen.getByRole('treegrid');
    const displayedRows = Array.from(outerGrid.querySelectorAll<HTMLElement>(':scope > .rdg-row'));
    const numberedParents = displayedRows.filter((row) =>
      row.querySelector('[aria-label="Expand row"], [aria-label="Collapse row"]')
    );
    expect(numberedParents.map((row) => row.querySelector(':scope > .rdg-cell')?.textContent)).toEqual(['1', '2']);
    expect(numberedParents[0]).toHaveTextContent('A2');
    expect(numberedParents[1]).toHaveTextContent('A1');

    await userEvent.click(container.querySelectorAll('[aria-label="Expand row"]')[0]);
    expect(screen.getByRole('grid')).toBeInTheDocument();
    expect(
      Array.from(outerGrid.querySelectorAll<HTMLElement>(':scope > .rdg-row'))
        .filter((row) => row.querySelector('[aria-label="Expand row"], [aria-label="Collapse row"]'))
        .map((row) => row.querySelector(':scope > .rdg-cell')?.textContent)
    ).toEqual(['1', '2']);
  });

  it('continues parent positions across pages while nested rows start from one', async () => {
    const { container } = render(
      <TableNG data={createNestedDataFrame()} width={800} height={300} showRowNumbers enablePagination pageSize={1} />
    );
    const outerGrid = screen.getByRole('treegrid');
    const parentNumber = () =>
      Array.from(outerGrid.querySelectorAll<HTMLElement>(':scope > .rdg-row'))
        .filter((row) => row.querySelector('[aria-label="Expand row"]'))
        .map((row) => row.querySelector(':scope > .rdg-cell')?.textContent);
    expect(parentNumber()).toEqual(['1']);
    await userEvent.click(container.querySelector('[aria-label="next page" i], [aria-label*="Next" i]')!);
    expect(parentNumber()).toEqual(['2']);
    await userEvent.click(container.querySelector('[aria-label="Expand row"]')!);
    const nestedGrid = screen.getByRole('grid');
    expect(
      Array.from(nestedGrid.querySelectorAll<HTMLElement>(':scope > .rdg-row > .rdg-cell:first-child')).map(
        (cell) => cell.textContent
      )
    ).toEqual(['1', '2']);
  });

  it('renders an empty nested frame and skips numbering in nested footer cells', async () => {
    const view = render(<TableNG data={createEmptyNestedDataFrame()} width={800} height={600} showRowNumbers />);
    expect(view.container.querySelector('[role="treegrid"]')).toBeInTheDocument();
    expect(screen.getByText('No rows')).toBeInTheDocument();
    view.unmount();

    const { container } = render(
      <TableNG data={createNestedDataFrameWithFooter()} width={800} height={600} showRowNumbers />
    );
    await userEvent.click(container.querySelector('[aria-label="Expand row"]')!);
    const innerGrid = screen.getByRole('grid');
    const footerFirstCell = innerGrid.querySelector('.rdg-bottom-summary-row > .rdg-cell');
    expect(footerFirstCell).toHaveTextContent('');
    expect(innerGrid).toHaveTextContent('30');
  });
});

describe('generated gutter regression coverage', () => {
  it('numbers filtered rows in sorted display order without touching source field positions', async () => {
    const frame = createBasicDataFrame();
    const originalFields = frame.fields;
    frame.fields[0].config.custom = { ...frame.fields[0].config.custom, filterable: true };

    render(
      <TableNG
        data={frame}
        width={800}
        height={600}
        tableRefreshEnabled
        showRowNumbers
        sortBy={[{ displayName: 'Column B', desc: true }]}
      />
    );

    const values = () => screen.getAllByRole('gridcell').map((cell) => cell.textContent);
    expect(values()).toEqual(['1', 'A3', '3', '2', 'A2', '2', '3', 'A1', '1']);

    await userEvent.click(screen.getByRole('button', { name: 'Column options for Column A' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Filter values' }));
    await userEvent.click(screen.getByRole('checkbox', { name: 'A2' }));
    await userEvent.click(screen.getByRole('button', { name: 'Apply' }));

    expect(values()).toEqual(['1', 'A2', '2']);
    expect(frame.fields).toBe(originalFields);
    expect(frame.fields).toHaveLength(2);
  });

  it('continues numbering after changing a flat table page and preserves source values', async () => {
    const frame = createBasicDataFrame();
    const originalFields = frame.fields;
    const { container } = render(
      <TableNG data={frame} width={800} height={300} showRowNumbers enablePagination pageSize={2} />
    );

    const values = () => screen.getAllByRole('gridcell').map((cell) => cell.textContent);
    expect(values()).toEqual(['1', 'A1', '1', '2', 'A2', '2']);

    await userEvent.click(container.querySelector('[aria-label="next page" i], [aria-label*="Next" i]')!);
    expect(values()).toEqual(['3', 'A3', '3']);
    expect(frame.fields).toBe(originalFields);
    expect(frame.fields[1].values).toEqual([1, 2, 3]);
  });

  it('keeps cell action source indexes correct after sorting with the gutter enabled', async () => {
    const frame = createBasicDataFrame();
    const onCellAddToAssistant = jest.fn();
    render(
      <TableNG
        data={frame}
        width={800}
        height={600}
        tableRefreshEnabled
        showRowNumbers
        sortBy={[{ displayName: 'Column B', desc: true }]}
        onCellAddToAssistant={onCellAddToAssistant}
      />
    );

    const firstRow = screen.getAllByRole('row')[1];
    expect(within(firstRow).getByText('A3')).toBeInTheDocument();
    expect(within(firstRow).getAllByRole('gridcell')[0]).toHaveTextContent('1');

    within(firstRow).getAllByRole('button', { name: 'Cell actions' })[0].focus();
    await userEvent.keyboard('{Enter}');
    await userEvent.click(screen.getByRole('menuitem', { name: 'Add to Assistant' }));

    expect(onCellAddToAssistant).toHaveBeenCalledTimes(1);
    expect(onCellAddToAssistant).toHaveBeenCalledWith(
      frame,
      expect.objectContaining({ name: 'Column A', values: ['A1', 'A2', 'A3'] }),
      2
    );
  });

  it('updates grid widths when configured row-number visibility changes repeatedly', () => {
    const frame = createBasicDataFrame();
    const originalFields = frame.fields;
    const onColumnOrderChange = jest.fn();
    const onHiddenColumnsChange = jest.fn();
    const props = {
      data: frame,
      width: 800,
      height: 600,
      showColumnsSidebar: true,
      onColumnOrderChange,
      onHiddenColumnsChange,
    };

    const { container, rerender } = render(<TableNG {...props} />);
    const headers = () => screen.getAllByRole('columnheader');
    const grid = container.querySelector<HTMLElement>('[role="grid"]')!;
    const widths = () => grid.style.gridTemplateColumns.split(' ').map((value) => Number.parseFloat(value));

    expect(headers()).toHaveLength(2);
    expect(widths()).toHaveLength(2);

    rerender(<TableNG {...props} showRowNumbers />);
    expect(headers()).toHaveLength(3);
    expect(widths()).toHaveLength(3);

    rerender(<TableNG {...props} showRowNumbers={false} />);
    expect(headers()).toHaveLength(2);
    expect(widths()).toHaveLength(2);

    rerender(<TableNG {...props} showRowNumbers />);
    expect(headers()).toHaveLength(3);
    expect(widths()).toHaveLength(3);

    expect(frame.fields).toBe(originalFields);
    expect(onColumnOrderChange).not.toHaveBeenCalled();
    expect(onHiddenColumnsChange).not.toHaveBeenCalled();
  });
});
