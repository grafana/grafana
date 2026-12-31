import { OpenFeatureProvider } from '@openfeature/react-sdk';
import { render as rtlRender, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ReactElement, type ComponentProps } from 'react';
import { type Props } from 'react-virtualized-auto-sizer';

import { type DataFrame, type FieldConfigSource, FieldType } from '@grafana/data';
import { joinByFieldTransformer, mockTransformationsRegistry } from '@grafana/data/internal';
import { selectors } from '@grafana/e2e-selectors';
import { config } from '@grafana/runtime';
import { getTestFeatureFlagClient } from '@grafana/test-utils/unstable';
import { type TableNG } from '@grafana/ui/unstable';

import { InspectDataTab } from './InspectDataTab';
import { downloadDataFrameAsCsv } from './utils/download';

const render = (ui: ReactElement) =>
  rtlRender(ui, {
    wrapper: ({ children }) => (
      <OpenFeatureProvider client={getTestFeatureFlagClient()}>{children}</OpenFeatureProvider>
    ),
  });

type TableNGProps = ComponentProps<typeof TableNG>;

jest.mock('./utils/download', () => ({
  ...jest.requireActual('./utils/download'),
  downloadDataFrameAsCsv: jest.fn(),
}));

jest.mock('react-virtualized-auto-sizer', () => {
  return ({ children }: Props) =>
    children({
      height: 1,
      scaledHeight: 1,
      scaledWidth: 1,
      width: 1,
    });
});

// Whether every field already had a displayName cached at the moment InspectDataTab handed the
// frame to TableNG — snapshotted here, before TableNG's own fallback caching pass (which mutates
// field.state on the same object in place) can run and mask the thing we're trying to observe.
let dataArrivedWithCachedDisplayNames: boolean | undefined;
let tableNGFrames: DataFrame[] = [];
let tableNGTimeZone: string | undefined;
jest.mock('@grafana/ui/unstable', () => {
  const actual = jest.requireActual('@grafana/ui/unstable');
  return {
    ...actual,
    // Delegate to the real component so the "grid renders" assertions keep working.
    TableNG: (props: TableNGProps) => {
      dataArrivedWithCachedDisplayNames = props.data.fields.every((f) => Boolean(f.state?.displayName));
      tableNGFrames.push(props.data);
      tableNGTimeZone = props.timeZone;
      return <actual.TableNG {...props} />;
    },
  };
});

const createProps = (propsOverride?: Partial<ComponentProps<typeof InspectDataTab>>) => {
  const defaultProps = {
    isLoading: false,
    options: {
      withTransforms: false,
      withFieldConfig: false,
    },
    data: [
      {
        name: 'First data frame',
        fields: [
          { name: 'time', type: FieldType.time, values: [100, 200, 300], config: {} },
          { name: 'name', type: FieldType.string, values: ['uniqueA', 'b', 'c'], config: {} },
          { name: 'value', type: FieldType.number, values: [1, 2, 3], config: {} },
        ],
        length: 3,
      },
      {
        name: 'Second data frame',
        fields: [
          { name: 'time', type: FieldType.time, values: [400, 500, 600], config: {} },
          { name: 'name', type: FieldType.string, values: ['d', 'e', 'g'], config: {} },
          { name: 'value', type: FieldType.number, values: [4, 5, 6], config: {} },
        ],
        length: 3,
      },
    ],
  };

  return Object.assign(defaultProps, propsOverride) as ComponentProps<typeof InspectDataTab>;
};

describe('InspectDataTab', () => {
  describe('when panel is not passed as prop (Explore)', () => {
    it('should render InspectDataTab', async () => {
      render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      expect(screen.getByTestId(selectors.components.PanelInspector.Data.content)).toBeInTheDocument();
    });
    it('should render Data Option row', async () => {
      render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      expect(screen.getByText(/Data options/i)).toBeInTheDocument();
    });
    it('should show available options', async () => {
      render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      const dataOptions = screen.getByText(/Data options/i);
      await userEvent.click(dataOptions);
      expect(screen.getByText(/Show data frame/i)).toBeInTheDocument();
      expect(screen.getByText(/Download for Excel/i)).toBeInTheDocument();
    });
    it('should show available dataFrame options', async () => {
      render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      const dataOptions = screen.getByText(/Data options/i);
      await userEvent.click(dataOptions);
      const dataFrameInput = screen.getByRole('combobox', { name: /Select dataframe/i });
      await userEvent.click(dataFrameInput);
      expect(screen.getByText(/Second data frame/i)).toBeInTheDocument();
    });
    it('should show download logs button if logs data', async () => {
      const oldConfig = config.exploreHideLogsDownload;
      config.exploreHideLogsDownload = false;
      const dataWithLogs = [
        {
          name: 'Data frame with logs',
          fields: [
            { name: 'time', type: FieldType.time, values: [100, 200, 300], config: {} },
            { name: 'name', type: FieldType.string, values: ['uniqueA', 'b', 'c'], config: {} },
            { name: 'value', type: FieldType.number, values: [1, 2, 3], config: {} },
          ],
          length: 3,
          meta: {
            preferredVisualisationType: 'logs',
          },
        },
      ] as unknown as DataFrame[];
      render(<InspectDataTab {...createProps({ data: dataWithLogs })} />);
      await screen.findByRole('grid');
      expect(screen.getByText(/Download logs/i)).toBeInTheDocument();
      config.exploreHideLogsDownload = oldConfig;
    });
    it('should not show download logs button if logs data but config disabled', async () => {
      const oldConfig = config.exploreHideLogsDownload;
      config.exploreHideLogsDownload = true;
      const dataWithLogs = [
        {
          name: 'Data frame with logs',
          fields: [
            { name: 'time', type: FieldType.time, values: [100, 200, 300], config: {} },
            { name: 'name', type: FieldType.string, values: ['uniqueA', 'b', 'c'], config: {} },
            { name: 'value', type: FieldType.number, values: [1, 2, 3], config: {} },
          ],
          length: 3,
          meta: {
            preferredVisualisationType: 'logs',
          },
        },
      ] as unknown as DataFrame[];
      render(<InspectDataTab {...createProps({ data: dataWithLogs })} />);
      await screen.findByRole('grid');
      expect(screen.queryByText(/Download logs/i)).not.toBeInTheDocument();
      config.exploreHideLogsDownload = oldConfig;
    });
    it('should not show download logs button if no logs data', async () => {
      render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      expect(screen.queryByText(/Download logs/i)).not.toBeInTheDocument();
    });
    it('should show download traces button if traces data', async () => {
      const dataWithtraces = [
        {
          name: 'Data frame with traces',
          fields: [
            { name: 'traceID', values: ['3fa414edcef6ad90', '3fa414edcef6ad90'], config: {} },
            { name: 'spanID', values: ['3fa414edcef6ad90', '0f5c1808567e4403'], config: {} },
            { name: 'parentSpanID', values: [undefined, '3fa414edcef6ad90'], config: {} },
            {
              name: 'operationName',
              values: ['HTTP GET - api_traces_traceid', '/tempopb.Querier/FindTraceByID'],
              config: {},
            },
            { name: 'serviceName', values: ['tempo-querier', 'tempo-querier'], config: {} },
            {
              name: 'serviceTags',
              values: [
                [
                  { key: 'cluster', type: 'string', value: 'ops-tools1' },
                  { key: 'container', type: 'string', value: 'tempo-query' },
                ],
                [
                  { key: 'cluster', type: 'string', value: 'ops-tools1' },
                  { key: 'container', type: 'string', value: 'tempo-query' },
                ],
              ],
              config: {},
            },
            { name: 'startTime', values: [1605873894680.409, 1605873894680.587], config: {} },
            { name: 'duration', values: [1049.141, 1.847], config: {} },
            { name: 'logs', values: [[], []], config: {} },
            {
              name: 'tags',
              values: [
                [
                  { key: 'sampler.type', type: 'string', value: 'probabilistic' },
                  { key: 'sampler.param', type: 'float64', value: 1 },
                ],
                [
                  { key: 'component', type: 'string', value: 'gRPC' },
                  { key: 'span.kind', type: 'string', value: 'client' },
                ],
              ],
              config: {},
            },
            { name: 'warnings', values: [undefined, undefined], config: {} },
            { name: 'stackTraces', values: [undefined, undefined], config: {} },
          ],
          length: 2,
          meta: {
            preferredVisualisationType: 'trace',
            custom: {
              traceFormat: 'jaeger',
            },
          },
        },
      ] as unknown as DataFrame[];
      render(<InspectDataTab {...createProps({ data: dataWithtraces })} />);
      await screen.findByRole('grid');
      expect(screen.getByText(/Download traces/i)).toBeInTheDocument();
    });
    it('should not show download traces button if no traces data', async () => {
      render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      expect(screen.queryByText(/Download traces/i)).not.toBeInTheDocument();
    });
    it('should show download service graph button', async () => {
      const sgFrames = [
        {
          name: 'Nodes',
          fields: [],
          meta: {
            preferredVisualisationType: 'nodeGraph',
          },
          config: {},
        },
        {
          name: 'Edges',
          fields: [],
          meta: {
            preferredVisualisationType: 'nodeGraph',
          },
          config: {},
        },
      ] as unknown as DataFrame[];
      render(
        <InspectDataTab
          {...createProps({
            data: sgFrames,
          })}
        />
      );
      await screen.findByRole('grid');
      expect(screen.getByText(/Download service graph/i)).toBeInTheDocument();
    });
    it('should download the displayed data frame when the selected one no longer exists', async () => {
      const { rerender } = render(<InspectDataTab {...createProps()} />);
      await screen.findByRole('grid');
      await userEvent.click(screen.getByText(/Data options/i));
      await userEvent.click(screen.getByRole('combobox', { name: /Select dataframe/i }));
      await userEvent.click(screen.getByText('Second data frame (1)'));

      const [first] = createProps().data!;
      rerender(<InspectDataTab {...createProps({ data: [first] })} />);
      await userEvent.click(screen.getByText(/Download CSV/i));

      expect(downloadDataFrameAsCsv).toHaveBeenCalledWith(
        expect.objectContaining({ name: 'First data frame' }),
        undefined,
        {},
        'noop',
        false
      );
    });
  });

  describe('table rendering', () => {
    beforeAll(() => {
      mockTransformationsRegistry([joinByFieldTransformer]);
    });

    beforeEach(() => {
      dataArrivedWithCachedDisplayNames = undefined;
      tableNGFrames = [];
    });

    it('passes inspector timezone to TableNG for value filtering', () => {
      render(<InspectDataTab {...createProps({ timeZone: 'Pacific/Auckland' })} />);
      expect(screen.getByRole('grid')).toBeInTheDocument();
      expect(tableNGTimeZone).toBe('Pacific/Auckland');
    });

    it('should render the data with TableNG instead of the legacy Table', () => {
      // CommonTableNG reads table.refresh via useFlagTableRefresh, which needs an OpenFeature client.
      render(<InspectDataTab {...createProps()} />);
      expect(screen.getByTestId(selectors.components.PanelInspector.Data.content)).toBeInTheDocument();
      // react-data-grid (TableNG) uses role="grid", unlike the legacy Table's role="table"
      expect(screen.getByRole('grid')).toBeInTheDocument();
      expect(screen.queryByRole('table')).not.toBeInTheDocument();
    });

    it('should pass TableNG data with display names already cached, even with withFieldConfig applied', () => {
      // withFieldConfig runs the data through applyFieldOverrides, which always clears any
      // previously cached displayName (see fieldOverrides.ts) — the fix must re-cache after that,
      // not before, or the pre-cache never survives to the frame TableNG actually renders.
      render(<InspectDataTab {...createProps({ options: { withTransforms: false, withFieldConfig: true } })} />);

      expect(dataArrivedWithCachedDisplayNames).toBe(true);
    });

    it('should show the data without field config and a warning when the field config throws', async () => {
      const fieldConfig = {
        defaults: {},
        // Saved JSON can hold anything; a matched override without properties makes applyFieldOverrides throw
        overrides: [{ matcher: { id: 'byName', options: 'value' }, properties: undefined }],
      } as unknown as FieldConfigSource;

      render(
        <InspectDataTab {...createProps({ fieldConfig, options: { withTransforms: false, withFieldConfig: true } })} />
      );

      expect(await screen.findByRole('grid')).toBeInTheDocument();
      expect(screen.getByText('Field config could not be applied')).toBeInTheDocument();
      expect(screen.getByText(/Cannot read properties of undefined/)).toBeInTheDocument();
      expect(tableNGFrames.at(-1)!.fields.map((f) => f.name)).toEqual(['time', 'name', 'value']);
    });

    it('should warn when the field config throws and there is no data', () => {
      const fieldConfig = {
        defaults: {},
        // Matchers are built before any frame is read, so bad options throw even with no data
        overrides: [{ matcher: { id: 'byNames', options: null }, properties: [] }],
      } as unknown as FieldConfigSource;

      render(
        <InspectDataTab
          {...createProps({ data: [], fieldConfig, options: { withTransforms: false, withFieldConfig: true } })}
        />
      );

      expect(screen.getByText('Field config could not be applied')).toBeInTheDocument();
      expect(screen.getByText('No data')).toBeInTheDocument();
    });

    it('should not warn when the field config applies', async () => {
      const fieldConfig: FieldConfigSource = {
        defaults: {},
        overrides: [{ matcher: { id: 'byName', options: 'value' }, properties: [{ id: 'unit', value: 'short' }] }],
      };

      render(
        <InspectDataTab {...createProps({ fieldConfig, options: { withTransforms: false, withFieldConfig: true } })} />
      );

      expect(await screen.findByRole('grid')).toBeInTheDocument();
      expect(screen.queryByText('Field config could not be applied')).not.toBeInTheDocument();
    });

    it('should not prefix display names with the frame name when there are multiple frames', () => {
      render(<InspectDataTab {...createProps()} />);

      expect(tableNGFrames.at(-1)!.fields.map((f) => f.state?.displayName)).toEqual(['time', 'name', 'value']);
    });

    it('should not show a join computed from older data after the data refreshes', async () => {
      const hasValue = (frame: DataFrame, value: string) => frame.fields.some((f) => f.values.includes(value));
      const selectDataFrame = async (label: string) => {
        await userEvent.click(screen.getByRole('combobox', { name: /Select dataframe/i }));
        await userEvent.click(screen.getByText(label));
      };
      const renderTab = (data?: DataFrame[]) => <InspectDataTab {...createProps({ ...(data && { data }) })} />;

      const { rerender } = render(renderTab());
      await userEvent.click(screen.getByText(/Data options/i));
      await selectDataFrame('Series joined by time');
      await waitFor(() => expect(hasValue(tableNGFrames.at(-1)!, 'd')).toBe(true));
      expect(hasValue(tableNGFrames.at(-1)!, 'uniqueA')).toBe(true);

      await selectDataFrame('First data frame (0)');
      const [first, second] = createProps().data!;
      const refreshedFirst = {
        ...first,
        fields: first.fields.map((f) => (f.name === 'name' ? { ...f, values: ['uniqueB', 'b', 'c'] } : f)),
      };
      rerender(renderTab([refreshedFirst, second]));

      tableNGFrames = [];
      await selectDataFrame('Series joined by time');
      await waitFor(() => expect(hasValue(tableNGFrames.at(-1)!, 'd')).toBe(true));
      expect(hasValue(tableNGFrames.at(-1)!, 'uniqueB')).toBe(true);
      expect(tableNGFrames.some((frame) => hasValue(frame, 'uniqueA'))).toBe(false);
    });

    it('should show the joined frame when panel transformations are applied', async () => {
      const hasValue = (frame: DataFrame, value: string) => frame.fields.some((f) => f.values.includes(value));
      render(<InspectDataTab {...createProps({ options: { withTransforms: true, withFieldConfig: false } })} />);

      await userEvent.click(screen.getByText(/Data options/i));
      await userEvent.click(screen.getByRole('combobox', { name: /Select dataframe/i }));
      await userEvent.click(screen.getByText('Series joined by time'));
      await waitFor(() => expect(hasValue(tableNGFrames.at(-1)!, 'd')).toBe(true));
      expect(hasValue(tableNGFrames.at(-1)!, 'uniqueA')).toBe(true);
    });
  });
});
