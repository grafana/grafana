import { OpenFeatureTestProvider } from '@openfeature/react-sdk';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import React from 'react';
import { Provider } from 'react-redux';
import { lastValueFrom } from 'rxjs';

import {
  type AbsoluteTimeRange,
  applyFieldOverrides,
  CoreApp,
  createTheme,
  DataFrameType,
  type DataQueryRequest,
  type EventBus,
  EventBusSrv,
  type FieldConfigSource,
  FieldType,
  LogSortOrderChangeEvent,
  LogsSortOrder,
  type ScopedVars,
  standardEditorsRegistry,
  toDataFrame,
  transformDataFrame,
} from '@grafana/data';
import { mockTransformationsRegistry, organizeFieldsTransformer } from '@grafana/data/internal';
import { FlagKeys } from '@grafana/runtime/internal';
import { defaultTableOptions } from '@grafana/schema';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { PanelContextProvider, type PanelContext } from '@grafana/ui';
import { type TableNG } from '@grafana/ui/unstable';
import { getAllOptionEditors } from 'app/core/components/OptionsUI/registry';
import { prefetchRegistryNamespaces } from 'app/features/logs/components/otel/registry';
import { LOGS_DATAPLANE_BODY_NAME, LOGS_DATAPLANE_TIMESTAMP_NAME } from 'app/features/logs/logsFrame';
import { DownloadFormat, downloadLogs } from 'app/features/logs/utils';
import { extractFieldsTransformer } from 'app/features/transformers/extractFields/extractFields';
import { configureStore } from 'app/store/configureStore';

import { LOG_LINE_BODY_FIELD_NAME } from '../../../features/logs/components/fieldSelector/logFields';

import { LogsTable } from './LogsTable';
import { getLogsTableFieldConfigRegistry } from './logsTableFieldConfig';
import { type Options } from './options/types';
import { defaultOptions } from './panelcfg.gen';
import { getPanelData } from './testsUtils';
import { getLogsSystemTransformations } from './transforms/extractLogsFieldsTransform';

let tableNGTimeZone: string | undefined;
let tableNGProps: React.ComponentProps<typeof TableNG>;
jest.mock('@grafana/ui/unstable', () => {
  const actual = jest.requireActual('@grafana/ui/unstable');
  return {
    ...actual,
    TableNG: (props: React.ComponentProps<typeof TableNG>) => {
      tableNGTimeZone = props.timeZone;
      tableNGProps = props;
      return <actual.TableNG {...props} />;
    },
  };
});

jest.mock('app/features/logs/utils', () => ({
  ...jest.requireActual('app/features/logs/utils'),
  downloadLogs: jest.fn(),
}));

jest.mock('app/features/logs/components/otel/registry', () => ({
  ...jest.requireActual('app/features/logs/components/otel/registry'),
  prefetchRegistryNamespaces: jest.fn(),
}));

const fieldConfig: FieldConfigSource = {
  defaults: {},
  overrides: [],
};

const mockEventBus: EventBus = {
  publish: jest.fn(),
  getStream: jest.fn(),
  subscribe: jest.fn(),
  removeAllListeners: jest.fn(),
  newScopedBus: jest.fn(),
};

// react-data-grid sizes its virtualized viewport from the client box, which jsdom reports as 0 - without
// this the table only renders a single column.
beforeAll(() => {
  mockBoundingClientRect({ width: 800, height: 600 });
});

const publishMockFn = jest.fn();
jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getAppEvents: jest.fn(() => ({
    publish: publishMockFn,
  })),
  getDataSourceSrv: jest.fn(() => ({
    get: () => Promise.resolve(null),
  })),
  usePluginLinks: jest.fn().mockReturnValue({
    links: [],
    isLoading: false,
  }),
}));

const setUp = (
  props?: Partial<React.ComponentProps<typeof LogsTable>>,
  options?: Partial<Options>,
  app = CoreApp.Dashboard,
  panelContext?: Partial<PanelContext>,
  flagValueMap: Record<string, boolean> = {}
) => {
  const store = configureStore();
  return render(
    <PanelContextProvider
      value={{
        app,
        eventsScope: 'test',
        eventBus: new EventBusSrv(),
        ...panelContext,
      }}
    >
      <LogsTable
        data={getPanelData()}
        id={0}
        timeZone={'UTC'}
        options={{
          ...defaultOptions,
          ...defaultTableOptions,
          showHeader: true,
          frameIndex: 0,
          ...options,
        }}
        transparent={false}
        width={800}
        height={600}
        fieldConfig={fieldConfig}
        renderCounter={0}
        title={''}
        eventBus={mockEventBus}
        onOptionsChange={function (options: Options): void {
          throw new Error('Function not implemented.');
        }}
        onFieldConfigChange={function (config: FieldConfigSource): void {
          throw new Error('Function not implemented.');
        }}
        replaceVariables={function (value: string, scopedVars?: ScopedVars, format?: string | Function): string {
          throw new Error('Function not implemented.');
        }}
        onChangeTimeRange={function (timeRange: AbsoluteTimeRange): void {
          throw new Error('Function not implemented.');
        }}
        {...props}
      />
    </PanelContextProvider>,
    {
      wrapper: ({ children }) => (
        <Provider store={store}>
          <OpenFeatureTestProvider flagValueMap={flagValueMap}>{children}</OpenFeatureTestProvider>
        </Provider>
      ),
    }
  );
};

describe('LogsTable', () => {
  let origResizeObserver = global.ResizeObserver;

  beforeAll(() => {
    mockTransformationsRegistry([organizeFieldsTransformer, extractFieldsTransformer]);
    standardEditorsRegistry.setInit(getAllOptionEditors);
  });

  it('passes panel timezone to TableNG for value filtering', async () => {
    setUp({ timeZone: 'Pacific/Auckland' });
    await screen.findByRole('grid');
    expect(tableNGTimeZone).toBe('Pacific/Auckland');
  });

  beforeEach(() => {
    origResizeObserver = global.ResizeObserver;
    // Mock ResizeObserver
    global.ResizeObserver = class ResizeObserver {
      callback: unknown;
      constructor(callback: unknown) {
        this.callback = callback;
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };
  });

  afterEach(() => {
    global.ResizeObserver = origResizeObserver;
  });

  it('should render', async () => {
    const { container } = setUp();
    await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());
    expect(container.querySelector('[role="gridcell"]')).toBeVisible();

    // Table headers (time, level from labels, body by default)
    const headers = container.querySelectorAll('[role="columnheader"]');
    expect(headers).toHaveLength(3);
    expect(headers[0].textContent).toEqual('timestamp');
    expect(headers[1].textContent).toEqual('level');
    expect(headers[2].textContent).toEqual('body');
  });

  describe('OTel schema registry', () => {
    const otelData = () =>
      getPanelData({
        series: [
          toDataFrame({
            meta: { type: DataFrameType.LogLines },
            fields: [
              { name: LOGS_DATAPLANE_TIMESTAMP_NAME, type: FieldType.time, values: [1] },
              { name: LOGS_DATAPLANE_BODY_NAME, type: FieldType.string, values: ['log 1'] },
              {
                name: 'labels',
                type: FieldType.other,
                values: [{ severity_number: '9', severity: 'info', k8s_pod_name: 'pod-1' }],
              },
            ],
          }),
        ],
      });

    beforeEach(() => {
      jest.mocked(prefetchRegistryNamespaces).mockClear();
    });

    it('prefetches the attribute names of OTel logs so their details have categories ready', async () => {
      setUp({ data: otelData() }, undefined, CoreApp.Dashboard, undefined, { [FlagKeys.GrafanaOtelLogDetails]: true });

      await screen.findByRole('grid');

      await waitFor(() => expect(prefetchRegistryNamespaces).toHaveBeenCalled());
      expect([...jest.mocked(prefetchRegistryNamespaces).mock.calls[0][0]]).toEqual(
        expect.arrayContaining(['severity_number', 'k8s_pod_name'])
      );
    });

    it('does not prefetch when OTel log details are disabled', async () => {
      setUp({ data: otelData() });

      await screen.findByRole('grid');

      expect(prefetchRegistryNamespaces).not.toHaveBeenCalled();
    });

    it('does not prefetch when the panel has log details disabled', async () => {
      setUp({ data: otelData() }, { enableLogDetails: false }, CoreApp.Dashboard, undefined, {
        [FlagKeys.GrafanaOtelLogDetails]: true,
      });

      await screen.findByRole('grid');

      expect(prefetchRegistryNamespaces).not.toHaveBeenCalled();
    });
  });

  it.each([false, true])(
    'filters log rows with table.refresh=%s while preserving the legacy header',
    async (enabled) => {
      setUp(undefined, { showControls: false }, CoreApp.Dashboard, undefined, { [FlagKeys.TableRefresh]: enabled });

      await userEvent.click(await screen.findByRole('button', { name: 'Filter level' }));
      await userEvent.click(screen.getByRole('checkbox', { name: 'info' }));
      await userEvent.click(screen.getByRole('button', { name: enabled ? 'Apply' : 'Ok' }));

      expect(tableNGProps).toEqual(
        expect.objectContaining({
          tableRefreshEnabled: false,
          jsonSyntaxHighlightingEnabled: false,
          contentAwareWidthsEnabled: enabled,
          rangeFiltersEnabled: enabled,
        })
      );
      expect(screen.getByText('log 1')).toBeInTheDocument();
      expect(screen.queryByText('log 2')).not.toBeInTheDocument();
    }
  );

  it.each([CoreApp.Dashboard, CoreApp.Explore])(
    'keeps JSON fields plain in %s with new table features enabled',
    async (app) => {
      const data = getPanelData();
      const frame = toDataFrame({
        ...data.series[0],
        fields: [
          ...data.series[0].fields,
          { name: 'payload', type: FieldType.other, config: {}, values: [{ count: 42 }, [1, 2, 3]] },
        ],
      });
      setUp(
        { data: getPanelData({ series: [frame] }) },
        { displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, 'payload'], showControls: false },
        app,
        undefined,
        { [FlagKeys.TableRefresh]: true }
      );
      const objectCell = await screen.findByRole('gridcell', { name: /count/ });
      const arrayCell = await screen.findByRole('gridcell', { name: /\[\s*1,\s*2,\s*3\s*\]/ });
      expect(objectCell).toHaveTextContent(/\{\s*"count":\s*42\s*\}/);
      expect(arrayCell).toHaveTextContent(/\[\s*1,\s*2,\s*3\s*\]/);
      expect(objectCell.querySelector('span[style*="color"]')).not.toBeInTheDocument();
      expect(arrayCell.querySelector('span[style*="color"]')).not.toBeInTheDocument();
    }
  );

  describe('Panel controls', () => {
    it('should display', async () => {
      setUp(undefined, { showControls: true });
      await waitFor(() => expect(screen.getByLabelText('Expand')).toBeInTheDocument());

      // Expand the options
      await userEvent.click(screen.getByLabelText('Expand'));
      expect(screen.queryByLabelText('Expanded')).toBeInTheDocument();
      expect(screen.queryByLabelText('Newest logs first')).toBeInTheDocument();
    });

    it('should publish app event', async () => {
      const onOptionsChange = jest.fn().mockImplementation((options: Options) => {});
      setUp({ onOptionsChange }, { showControls: true });
      await waitFor(() => expect(screen.getByLabelText('Collapse sidebar')).toBeInTheDocument());

      // Expand the options
      expect(publishMockFn).toHaveBeenCalledTimes(0);
      await userEvent.click(screen.getByLabelText(/Sorted by new/i));
      expect(publishMockFn).toHaveBeenCalledTimes(1);
      expect(publishMockFn).toHaveBeenCalledWith(
        new LogSortOrderChangeEvent({
          order: LogsSortOrder.Ascending,
        })
      );
    });

    it('downloads from the raw frame when displayed fields exclude the log body', async () => {
      // Regression: organizeFields removes body from data.series for display. Download must use the
      // raw frame — dataFrameToLogsModel needs body — or the export is empty.
      const downloadLogsMock = jest.mocked(downloadLogs);
      downloadLogsMock.mockClear();

      const { container } = setUp(undefined, {
        showControls: true,
        allowDownload: true,
        displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, 'level'],
      });

      await waitFor(() => expect(screen.getByLabelText('Download logs')).toBeInTheDocument());

      const headers = container.querySelectorAll('[role="columnheader"]');
      expect(Array.from(headers).map((h) => h.textContent)).toEqual(['timestamp', 'level']);

      await userEvent.click(screen.getByLabelText('Download logs'));
      await userEvent.click(await screen.findByText('json'));

      expect(downloadLogsMock).toHaveBeenCalledTimes(1);
      expect(downloadLogsMock).toHaveBeenCalledWith(DownloadFormat.Json, expect.any(Array), expect.anything(), [
        LOGS_DATAPLANE_TIMESTAMP_NAME,
        'level',
      ]);

      const rows = downloadLogsMock.mock.calls[0][1];
      expect(rows.map((row) => row.entry)).toEqual(['log 1', 'log 2']);
      expect(rows[0].dataFrame.fields.some((field) => field.name === LOGS_DATAPLANE_BODY_NAME)).toBe(true);
    });
  });

  describe('Wrap text', () => {
    it('not in Dashboards, with logs controls enabled, when wrap text is set via options only, toggling calls onOptionsChange but not onFieldConfigChange', async () => {
      const onOptionsChange = jest.fn();
      const onFieldConfigChange = jest.fn();
      setUp({ onOptionsChange, onFieldConfigChange }, { showControls: true, wrapText: false }, CoreApp.Explore);
      await waitFor(() => expect(screen.getByLabelText('Enable text wrapping')).toBeInTheDocument());
      expect(onOptionsChange).not.toHaveBeenCalled();
      expect(onFieldConfigChange).not.toHaveBeenCalled();

      await userEvent.click(screen.getByLabelText('Enable text wrapping'));

      expect(onOptionsChange).toHaveBeenCalledTimes(1);
      expect(onOptionsChange).toHaveBeenCalledWith(expect.objectContaining({ wrapText: true }));
      expect(onFieldConfigChange).not.toHaveBeenCalled();
    });

    it('in Dashboards, when wrap text is set via field config, toggling calls onFieldConfigChange but not onOptionsChange', async () => {
      const onOptionsChange = jest.fn();
      const onFieldConfigChange = jest.fn();
      const fieldConfigWithWrapText: FieldConfigSource = {
        defaults: { custom: { wrapText: false } },
        overrides: [],
      };
      setUp({ onOptionsChange, onFieldConfigChange, fieldConfig: fieldConfigWithWrapText }, { showControls: true });
      await waitFor(() => expect(screen.getByLabelText('Enable text wrapping')).toBeInTheDocument());
      expect(onOptionsChange).not.toHaveBeenCalled();
      expect(onFieldConfigChange).not.toHaveBeenCalled();

      await userEvent.click(screen.getByLabelText('Enable text wrapping'));

      expect(onOptionsChange).not.toHaveBeenCalled();
      expect(onFieldConfigChange).toHaveBeenCalledTimes(1);
      expect(onFieldConfigChange).toHaveBeenCalledWith(
        expect.objectContaining({
          defaults: expect.objectContaining({
            custom: expect.objectContaining({ wrapText: true }),
          }),
        })
      );
    });
  });

  describe('fieldSelector', () => {
    it('should add to displayed fields', async () => {
      const onOptionsChange = jest.fn().mockImplementation((options: Options) => {});
      setUp({ onOptionsChange });
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());
      // Level is shown by default; `service` is extracted from labels and starts unchecked
      expect(screen.getByRole('checkbox', { name: /service/i })).not.toBeChecked();
      expect(onOptionsChange).toBeCalledTimes(0);

      await userEvent.click(screen.getByRole('checkbox', { name: /service/i }));
      expect(onOptionsChange).toBeCalledTimes(1);
      expect(onOptionsChange).toBeCalledWith(
        expect.objectContaining({
          displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, 'level', LOG_LINE_BODY_FIELD_NAME, 'service'],
        })
      );
    });

    it('should remove from displayed fields', async () => {
      const onOptionsChange = jest.fn().mockImplementation((options: Options) => {});
      setUp(
        { onOptionsChange },
        { displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, LOGS_DATAPLANE_BODY_NAME, 'level'] }
      );
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());
      expect(screen.getByRole('checkbox', { name: /level/i })).toBeChecked();
      expect(onOptionsChange).toBeCalledTimes(0);

      await userEvent.click(screen.getByRole('checkbox', { name: /level/i }));
      expect(onOptionsChange).toBeCalledTimes(1);
      expect(onOptionsChange).toBeCalledWith(
        expect.objectContaining({ displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, LOG_LINE_BODY_FIELD_NAME] })
      );
    });

    it('should reset to default displayed fields', async () => {
      const onOptionsChange = jest.fn().mockImplementation((options: Options) => {});
      setUp(
        { onOptionsChange },
        { displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, LOG_LINE_BODY_FIELD_NAME, 'level'] }
      );
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());
      expect(screen.getByRole('checkbox', { name: /level/i })).toBeChecked();
      expect(onOptionsChange).toBeCalledTimes(0);

      await userEvent.click(screen.getByText('Reset'));
      expect(onOptionsChange).toBeCalledTimes(1);
      expect(onOptionsChange).toBeCalledWith(
        expect.objectContaining({
          displayedFields: [LOGS_DATAPLANE_TIMESTAMP_NAME, 'level', LOG_LINE_BODY_FIELD_NAME],
        })
      );
    });
  });

  describe('custom cell renderer', () => {
    it('when level is the second column, renders exactly one custom cell per data row', async () => {
      const onOptionsChange = jest.fn();
      const { container } = setUp(
        { onOptionsChange },
        {
          enableLogDetails: true,
        }
      );
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());

      const headers = container.querySelectorAll('[role="columnheader"]');
      expect(headers).toHaveLength(3);
      expect(headers[0].textContent).toEqual('timestamp');
      expect(headers[1].textContent).toEqual('level');

      // Two log rows; show details exists only in the custom timestamp column (one per row).
      expect(screen.getAllByLabelText('Show details')).toHaveLength(2);
    });

    it('when level is the first column, renders exactly one custom cell per data row', async () => {
      const onOptionsChange = jest.fn();
      const { container } = setUp(
        { onOptionsChange },
        {
          enableLogDetails: true,
          displayedFields: ['level', LOGS_DATAPLANE_TIMESTAMP_NAME, LOGS_DATAPLANE_BODY_NAME],
        }
      );
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());

      const headers = container.querySelectorAll('[role="columnheader"]');
      expect(headers).toHaveLength(3);
      expect(headers[0].textContent).toEqual('level');
      expect(headers[1].textContent).toEqual('timestamp');

      expect(screen.getAllByLabelText('Show details')).toHaveLength(2);
    });
  });

  describe('Log details', () => {
    it('opens the log details view when "Show details" is clicked', async () => {
      setUp(undefined, { enableLogDetails: true });
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());

      expect(screen.queryByLabelText('Close log details sidebar')).not.toBeInTheDocument();

      await userEvent.click(screen.getAllByLabelText('Show details')[0]);

      await waitFor(() => {
        expect(screen.getByLabelText('Close log details sidebar')).toBeInTheDocument();
      });
    });

    it('calls onAddAdHocFilter when using filter-for from log details', async () => {
      const onAddAdHocFilter = jest.fn();
      setUp(undefined, { enableLogDetails: true }, CoreApp.Dashboard, { onAddAdHocFilter });
      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());

      await userEvent.click(screen.getAllByLabelText('Show details')[0]);

      await userEvent.click(screen.getAllByLabelText('Filter for value')[0]);

      expect(onAddAdHocFilter).toHaveBeenCalledTimes(1);
      expect(onAddAdHocFilter).toHaveBeenCalledWith({
        key: 'level',
        value: 'info',
        operator: '=',
      });

      await userEvent.click(screen.getAllByLabelText('Filter out value')[0]);

      expect(onAddAdHocFilter).toHaveBeenCalledTimes(2);
      expect(onAddAdHocFilter).toHaveBeenCalledWith({
        key: 'level',
        value: 'info',
        operator: '!=',
      });
    });
  });

  describe('Labels extracted before the panel', () => {
    // What a dashboard hands the panel: system transformations, then field overrides.
    const getDashboardData = async (labels?: Array<Record<string, string>>) => {
      const series = getPanelData().series.map((frame) => ({
        ...frame,
        fields: frame.fields.map((field) => (labels && field.name === 'labels' ? { ...field, values: labels } : field)),
      }));
      const data = await lastValueFrom(transformDataFrame(getLogsSystemTransformations({ series }), series));

      return getPanelData({
        series: applyFieldOverrides({
          data,
          fieldConfig,
          fieldConfigRegistry: getLogsTableFieldConfigRegistry(),
          replaceVariables: (value) => value,
          theme: createTheme(),
        }),
      });
    };

    it('lists each label once in the field selector', async () => {
      setUp({ data: await getDashboardData() });

      expect(await screen.findByRole('checkbox', { name: 'service' })).toBeInTheDocument();
      expect(screen.queryByRole('checkbox', { name: 'service 1' })).not.toBeInTheDocument();
      expect(screen.getByRole('columnheader', { name: 'level' })).toBeInTheDocument();
    });

    it('downloads rows without the extracted columns', async () => {
      const downloadLogsMock = jest.mocked(downloadLogs);
      downloadLogsMock.mockClear();
      setUp({ data: await getDashboardData() }, { showControls: true, allowDownload: true });

      await userEvent.click(await screen.findByLabelText('Download logs'));
      await userEvent.click(await screen.findByText('csv'));

      const [, rows] = downloadLogsMock.mock.calls[0];
      expect(rows[0].dataFrame.fields.map((field) => field.name)).toEqual(['timestamp', 'body', 'labels']);
    });

    it('keeps the level column, log details and downloads when a transformation removed the labels field', async () => {
      const downloadLogsMock = jest.mocked(downloadLogs);
      downloadLogsMock.mockClear();
      const { series } = await getDashboardData();
      const data = getPanelData({
        series: series.map((frame) => ({ ...frame, fields: frame.fields.filter(({ name }) => name !== 'labels') })),
      });
      setUp({ data }, { showControls: true, allowDownload: true, enableLogDetails: true });

      expect(await screen.findByRole('columnheader', { name: 'level' })).toBeInTheDocument();

      await userEvent.click(screen.getByLabelText('Download logs'));
      await userEvent.click(await screen.findByText('csv'));
      const [, rows] = downloadLogsMock.mock.calls[0];
      expect(rows.map((row) => row.labels)).toEqual([
        { service: 'frontend', level: 'info' },
        { service: 'backend', level: 'error' },
      ]);

      await userEvent.click(screen.getAllByLabelText('Show details')[0]);
      await screen.findByLabelText('Close log details sidebar');
      // One button for each label: level and service.
      expect(screen.getAllByLabelText('Filter for value')).toHaveLength(2);
    });

    it('does not read a severity label as the severity field of the log', async () => {
      const labels = [
        { severity: 'S1', level: 'info' },
        { severity: 'S2', level: 'error' },
      ];
      setUp({ data: await getDashboardData(labels) });

      expect(await screen.findByRole('columnheader', { name: 'level' })).toBeInTheDocument();
      expect(screen.queryByRole('columnheader', { name: 'severity' })).not.toBeInTheDocument();
    });
  });

  describe('Missing time field', () => {
    it('shows "Data is missing a time field" when frames have rows but no time field', async () => {
      setUp({
        data: getPanelData({
          series: [
            toDataFrame({
              fields: [{ name: LOGS_DATAPLANE_BODY_NAME, type: FieldType.string, values: ['log 1', 'log 2'] }],
            }),
          ],
        }),
      });

      expect(await screen.findByText('Data is missing a time field')).toBeInTheDocument();
    });
  });

  describe('Loki time column tooltip', () => {
    const lokiTooltip =
      "Sorting this column only changes the order of the displayed results. To update the query's time-based sort order, use the Sort control on the right.";

    it('shows a tooltip on the timestamp column when the query uses Loki', async () => {
      const { container } = setUp({
        data: getPanelData({
          request: {
            targets: [{ refId: 'A', datasource: { type: 'loki' } }],
          } as DataQueryRequest,
        }),
      });

      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());

      expect(screen.getByRole('button', { name: lokiTooltip })).toBeInTheDocument();
      const timestampHeader = Array.from(container.querySelectorAll('[role="columnheader"]')).find((header) =>
        header.textContent?.includes('timestamp')
      );
      expect(timestampHeader).toContainElement(screen.getByRole('button', { name: lokiTooltip }));
    });

    it('does not show a timestamp tooltip for other data sources', async () => {
      setUp({
        data: getPanelData({
          request: {
            targets: [{ refId: 'A', datasource: { type: 'elasticsearch' } }],
          } as DataQueryRequest,
        }),
      });

      await waitFor(() => expect(screen.queryByText('Selected fields')).toBeInTheDocument());

      expect(screen.queryByRole('button', { name: lokiTooltip })).not.toBeInTheDocument();
    });
  });

  describe('filter popover menu', () => {
    let selectionSpy: jest.SpyInstance;

    // user-event drives its own selection on mouse down, which the mocked selection doesn't support, so use fireEvent.
    function selectTextIn(cell: Element, text: string) {
      selectionSpy = jest.spyOn(document, 'getSelection').mockReturnValue({
        toString: () => text,
        rangeCount: 1,
        getRangeAt: () => ({ commonAncestorContainer: cell }),
      } as unknown as Selection);
    }

    afterEach(() => {
      selectionSpy?.mockRestore();
    });

    it('adds a line contains filter for the selected text and closes the menu', async () => {
      const onClickFilterString = jest.fn();
      const [frame] = getPanelData().series;
      setUp({ data: getPanelData({ series: [{ ...frame, refId: 'A' }] }) }, { onClickFilterString });
      const cell = (await screen.findByText('log 1')).closest('[role="gridcell"]')!;

      selectTextIn(cell, 'log 1');
      fireEvent.click(cell);
      fireEvent.click(await screen.findByText('Add as line contains filter'));

      expect(onClickFilterString).toHaveBeenCalledTimes(1);
      expect(onClickFilterString).toHaveBeenCalledWith('log 1', 'A');
      // The selection is still active, but clicking the menu must not reopen it.
      expect(screen.queryByText('Add as line contains filter')).not.toBeInTheDocument();
    });

    it('does not show the menu when the selection is not inside a cell', async () => {
      setUp(undefined, { onClickFilterString: jest.fn() });
      const cell = (await screen.findByText('log 1')).closest('[role="gridcell"]')!;

      selectTextIn(cell.parentElement!, 'log 1');
      fireEvent.click(cell);

      expect(screen.queryByText('Add as line contains filter')).not.toBeInTheDocument();
    });

    it('does not show the menu when no filter callbacks are provided', async () => {
      setUp();
      const cell = (await screen.findByText('log 1')).closest('[role="gridcell"]')!;

      selectTextIn(cell, 'log 1');
      fireEvent.click(cell);

      expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
    });
  });
});
