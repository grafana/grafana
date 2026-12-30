import { act, queryByLabelText, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { seedDataSources } from 'test/helpers/seedDataSources';

import { CoreApp, type DataSourceApi, type FieldType, type LoadingState, type PanelData } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import {
  type DataSourceSrv,
  type GetDataSourceListFilters,
  getDataSourceInstance,
  getDataSourceInstanceSettings,
  getTemplateSrv,
  reportInteraction,
  setTemplateSrv,
  type TemplateSrv,
} from '@grafana/runtime';
import { type DataSourceRef, type DataQuery } from '@grafana/schema';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { mockDataSource } from 'app/features/alerting/unified/testSetup/mockDataSource';
import { DataSourceType } from 'app/features/alerting/unified/utils/datasource';
import { type InternalQueryEditorInsertionPropsV1 } from 'app/features/explore/SignalExplorer/internalInsertionContract';
import { MIXED_DATASOURCE_NAME } from 'app/plugins/datasource/mixed/MixedDataSource';

import { QueryEditorRows, type Props } from './QueryEditorRows';

const mockDS = mockDataSource({
  name: 'CloudManager',
  type: DataSourceType.Alertmanager,
});

const mockVariable = mockDataSource({
  name: '${dsVariable}',
  type: 'datasource',
});

const dsSrvMock: Pick<DataSourceSrv, 'get' | 'getList' | 'getInstanceSettings'> = {
  get: jest.fn(
    async () => ({ getDefaultQuery: undefined, type: DataSourceType.Alertmanager }) as unknown as DataSourceApi
  ),
  getList: jest.fn((filters?: GetDataSourceListFilters) => (filters?.variables ? [mockDS, mockVariable] : [mockDS])),
  getInstanceSettings: jest.fn(() => mockDS),
};

const mockReplace = jest.fn((target?: string) => target ?? '');

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: () => dsSrvMock,
  getTemplateSrv: () => ({
    replace: (target?: string) => mockReplace(target),
    getVariables: () => [],
    containsTemplate: () => false,
    updateTimeRange: () => {},
  }),
  getDataSourceInstance: jest.fn(),
  getDataSourceInstanceSettings: jest.fn(),
  reportInteraction: jest.fn(),
}));

// Lets a test end a drag without simulating one; the real context still renders the rows.
let mockOnDragEnd: ((result: unknown) => void) | undefined;
jest.mock('@hello-pangea/dnd', () => {
  const actual = jest.requireActual('@hello-pangea/dnd');
  return {
    ...actual,
    DragDropContext: (contextProps: { onDragEnd: (result: unknown) => void }) => {
      mockOnDragEnd = contextProps.onDragEnd;
      return <actual.DragDropContext {...contextProps} />;
    },
  };
});
jest
  .mocked(getDataSourceInstance)
  .mockImplementation((...args: unknown[]) => dsSrvMock.get(...(args as Parameters<DataSourceSrv['get']>)));
jest
  .mocked(getDataSourceInstanceSettings)
  .mockImplementation(async (...args: unknown[]) =>
    dsSrvMock.getInstanceSettings(...(args as Parameters<DataSourceSrv['getInstanceSettings']>))
  );

// The query library drawer is enterprise-only, so stand in a button per row that hands the
// staged selection to the callbacks QueryEditorRows wires up. Clicking it drives a replacement
// through the real component tree, including the row -> index mapping.
let stagedSelection: { query?: DataQuery; queries?: DataQuery[] } = {};

jest.mock('app/features/explore/QueryLibrary/QueryLibraryContext', () => ({
  useQueryLibraryContext: () => ({
    renderSavedQueryButtons: (options: {
      query: DataQuery;
      onSelectQuery: (query: DataQuery) => void;
      onSelectQueries?: (queries: DataQuery[]) => void;
    }) => (
      <button
        data-testid={`select-from-library-${options.query.refId}`}
        onClick={() => {
          if (stagedSelection.queries) {
            options.onSelectQueries?.(stagedSelection.queries);
          } else if (stagedSelection.query) {
            options.onSelectQuery(stagedSelection.query);
          }
        }}
      />
    ),
    renderQueryLibraryEditingHeader: () => null,
  }),
}));

/** Render the rows, then pick a single query from the library on the row with the given refId. */
async function selectQueryFromLibrary(testProps: Props, query: DataQuery, refId: string) {
  stagedSelection = { query };
  render(<QueryEditorRows {...testProps} />);
  await userEvent.click(await screen.findByTestId(`select-from-library-${refId}`));
}

/** Render the rows, then pick a multi-query entry from the library on the row with the given refId. */
async function selectQueriesFromLibrary(testProps: Props, queries: DataQuery[], refId: string) {
  stagedSelection = { queries };
  render(<QueryEditorRows {...testProps} />);
  await userEvent.click(await screen.findByTestId(`select-from-library-${refId}`));
}

type DeepPartial<T> = {
  [P in keyof T]?: DeepPartial<T[P]>;
};

function createMockPanelData(overrides?: DeepPartial<PanelData>) {
  const _mockPanelData: DeepPartial<PanelData> = {
    state: 'Loading' as LoadingState,
    series: [
      {
        refId: 'A',
        fields: [
          {
            name: 'Time',
            type: 'time' as FieldType,
            config: { links: Array(1) },
            values: [],
            state: null,
          },
        ],
        length: 360,
      },
    ],
    annotations: [],
    request: {
      app: 'dashboard',
      requestId: 'request',
      timezone: 'browser',
      panelId: 1,
      timeInfo: '',
      interval: '20s',
      intervalMs: 20000,
      targets: [],
      maxDataPoints: 100,
      rangeRaw: {
        from: 'now-6h',
        to: 'now',
      },
    },

    structureRev: 15,
    ...overrides,
  };

  const mockPanelData = _mockPanelData as PanelData;

  return jest.mocked(mockPanelData);
}

const props: Props = {
  queries: [
    {
      datasource: mockDS,
      refId: 'A',
    },
    {
      datasource: mockDS,
      refId: 'B',
    },
  ],
  dsSettings: mockDataSource(),
  onQueriesChange: function (queries: DataQuery[]): void {
    throw new Error('Function not implemented.');
  },
  onAddQuery: function (query: DataQuery): void {
    throw new Error('Function not implemented.');
  },
  onRunQueries: function (): void {
    throw new Error('Function not implemented.');
  },
  onUpdateDatasources: function (datasource: DataSourceRef): void {
    throw new Error('Function not implemented.');
  },
  data: createMockPanelData(),
};

describe('QueryEditorRows', () => {
  // The picker's option list is virtualised, so it needs non-zero element sizes to render rows.
  beforeAll(() => {
    mockBoundingClientRect();
  });

  beforeEach(() => {
    stagedSelection = {};
  });

  it('Should call onQueriesChange with skipAutoImport when replacing query', async () => {
    const onQueriesChangeMock = jest.fn();
    const onUpdateDatasourcesMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: onUpdateDatasourcesMock,
      onRunQueries: onRunQueriesMock,
    };

    const replacementQuery = {
      refId: 'A',
      datasource: { uid: 'new-datasource', type: 'prometheus' },
      expr: 'new query content',
    };

    await selectQueryFromLibrary(testProps, replacementQuery, 'A');

    expect(onQueriesChangeMock).toHaveBeenCalledWith(
      [
        { ...replacementQuery, refId: 'A' }, // preserves original refId
        props.queries[1], // second query unchanged
      ],
      { skipAutoImport: true }
    );
  });

  it('Should replace a single query with multiple queries in place, preserving the original refId for the first', async () => {
    const onQueriesChangeMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: jest.fn(),
      onRunQueries: onRunQueriesMock,
    };

    const replacements = [
      { refId: 'X', datasource: mockDS, expr: 'q1' },
      { refId: 'Y', datasource: mockDS, expr: 'q2' },
      { refId: 'Z', datasource: mockDS, expr: 'q3' },
    ];

    await selectQueriesFromLibrary(testProps, replacements, 'A');

    expect(onQueriesChangeMock).toHaveBeenCalledWith(
      [
        { ...replacements[0], refId: 'A' }, // first reuses the replaced query's refId
        { ...replacements[1], refId: 'C' }, // rest get fresh refIds that don't collide with B
        { ...replacements[2], refId: 'D' },
        props.queries[1], // second query (B) unchanged
      ],
      { skipAutoImport: true }
    );
    expect(onRunQueriesMock).toHaveBeenCalled();
  });

  it('Should be a no-op when replacing with an empty query list', async () => {
    const onQueriesChangeMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    await selectQueriesFromLibrary(
      {
        ...props,
        onQueriesChange: onQueriesChangeMock,
        onUpdateDatasources: jest.fn(),
        onRunQueries: onRunQueriesMock,
      },
      [],
      'A'
    );

    expect(onQueriesChangeMock).not.toHaveBeenCalled();
    expect(onRunQueriesMock).not.toHaveBeenCalled();
  });

  it('Should switch to mixed datasource when replacing with multiple queries spanning datasources', async () => {
    const onQueriesChangeMock = jest.fn();
    const onUpdateDatasourcesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: onUpdateDatasourcesMock,
      onRunQueries: jest.fn(),
      dsSettings: { ...props.dsSettings, uid: 'current-datasource' },
      queries: [{ datasource: { uid: 'current-datasource', type: 'prometheus' }, refId: 'A' }],
    };

    const replacements = [
      { refId: 'X', datasource: { uid: 'prom', type: 'prometheus' }, expr: 'q1' },
      { refId: 'Y', datasource: { uid: 'loki', type: 'loki' }, expr: 'q2' },
    ];

    await selectQueriesFromLibrary(testProps, replacements, 'A');

    expect(onUpdateDatasourcesMock).toHaveBeenCalledWith({ uid: MIXED_DATASOURCE_NAME });
  });

  it('Should call onUpdateDatasources when replacing query with different datasource creates mixed scenario', async () => {
    const onQueriesChangeMock = jest.fn();
    const onUpdateDatasourcesMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: onUpdateDatasourcesMock,
      dsSettings: { ...props.dsSettings, uid: 'current-datasource' },
      queries: [
        { datasource: { uid: 'current-datasource', type: 'alertmanager' }, refId: 'A' },
        { datasource: { uid: 'current-datasource', type: 'alertmanager' }, refId: 'B' },
      ],
      onRunQueries: onRunQueriesMock,
    };

    const replacementQuery = {
      refId: 'A',
      datasource: { uid: 'different-datasource', type: 'prometheus' },
      expr: 'new query content',
    };

    await selectQueryFromLibrary(testProps, replacementQuery, 'A');

    expect(onUpdateDatasourcesMock).toHaveBeenCalledWith({
      uid: MIXED_DATASOURCE_NAME,
    });
  });

  it('Should call onUpdateDatasources when replacing query results in single different datasource', async () => {
    const onQueriesChangeMock = jest.fn();
    const onUpdateDatasourcesMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: onUpdateDatasourcesMock,
      onRunQueries: onRunQueriesMock,
      dsSettings: { ...props.dsSettings, uid: 'current-datasource' },
      queries: [{ datasource: { uid: 'current-datasource', type: 'alertmanager' }, refId: 'A' }],
    };

    const replacementQuery = {
      refId: 'A',
      datasource: { uid: 'different-datasource', type: 'prometheus' },
      expr: 'new query content',
    };

    await selectQueryFromLibrary(testProps, replacementQuery, 'A');

    expect(onUpdateDatasourcesMock).toHaveBeenCalledWith({
      uid: 'different-datasource',
    });
  });

  it('Should not call onUpdateDatasources when replacing query with same datasource', async () => {
    const onQueriesChangeMock = jest.fn();
    const onUpdateDatasourcesMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: onUpdateDatasourcesMock,
      onRunQueries: onRunQueriesMock,
      dsSettings: { ...props.dsSettings, uid: 'same-datasource' },
      queries: [
        { datasource: { uid: 'same-datasource', type: 'prometheus' }, refId: 'A' },
        { datasource: { uid: 'same-datasource', type: 'prometheus' }, refId: 'B' },
      ],
    };

    const replacementQuery = {
      refId: 'A',
      datasource: { uid: 'same-datasource', type: 'prometheus' },
      expr: 'new query content',
    };

    await selectQueryFromLibrary(testProps, replacementQuery, 'A');

    expect(onUpdateDatasourcesMock).not.toHaveBeenCalled();
  });

  it('Should call onUpdateDatasources with mixed datasource when replacing creates mixed scenario', async () => {
    const onQueriesChangeMock = jest.fn();
    const onUpdateDatasourcesMock = jest.fn();
    const onRunQueriesMock = jest.fn();

    const testProps = {
      ...props,
      onQueriesChange: onQueriesChangeMock,
      onUpdateDatasources: onUpdateDatasourcesMock,
      onRunQueries: onRunQueriesMock,
      dsSettings: { ...props.dsSettings, uid: 'current-datasource' },
      queries: [
        { datasource: { uid: 'datasource-1', type: 'loki' }, refId: 'A' },
        { datasource: { uid: 'datasource-2', type: 'test-data' }, refId: 'B' },
      ],
    };

    const replacementQuery = {
      refId: 'A',
      datasource: { uid: 'datasource-3', type: 'prometheus' },
      expr: 'new query content',
    };

    await selectQueryFromLibrary(testProps, replacementQuery, 'A');

    expect(onUpdateDatasourcesMock).toHaveBeenCalledWith({
      uid: MIXED_DATASOURCE_NAME,
    });
  });

  it('Should render queries', async () => {
    const {
      renderResult: { rerender },
    } = renderScenario();
    expect(await screen.findAllByTestId(selectors.components.QueryEditorRows.rows)).toHaveLength(2);

    rerender(
      <QueryEditorRows
        {...props}
        queries={[
          {
            datasource: mockDS,
            refId: 'A',
          },
        ]}
      />
    );

    expect(await screen.findAllByTestId(selectors.components.QueryEditorRows.rows)).toHaveLength(1);
  });

  it('Should mark each query row with the datasource plugin boundary', async () => {
    renderScenario();

    const rowA = await screen.findByTestId(
      selectors.components.Plugins.queryEditorRow(DataSourceType.Alertmanager, 'A')
    );
    expect(rowA).toHaveAttribute('data-plugin-id', DataSourceType.Alertmanager);
    expect(
      await screen.findByTestId(selectors.components.Plugins.queryEditorRow(DataSourceType.Alertmanager, 'B'))
    ).toBeInTheDocument();
  });

  it('Should be able to expand and collapse queries', async () => {
    renderScenario();
    const queryEditorRows = await screen.findAllByTestId(selectors.components.QueryEditorRows.rows);

    for (const childQuery of queryEditorRows) {
      const toggleExpandButton = queryByLabelText(childQuery, 'Collapse query row') as HTMLElement;

      expect(toggleExpandButton).toBeInTheDocument();
      expect(toggleExpandButton.getAttribute('aria-expanded')).toBe('true');

      await userEvent.click(toggleExpandButton);

      expect(toggleExpandButton.getAttribute('aria-expanded')).toBe('false');
    }
  });

  it('Should have proper keyboard navigation for expand/collapse buttons', async () => {
    const user = userEvent.setup();
    renderScenario();
    const queryEditorRows = await screen.findAllByTestId(selectors.components.QueryEditorRows.rows);

    for (const childQuery of queryEditorRows) {
      const toggleExpandButton = queryByLabelText(childQuery, 'Collapse query row') as HTMLElement;
      act(() => toggleExpandButton.focus());
      expect(toggleExpandButton).toHaveAttribute('aria-expanded', 'true');

      // Toggle with Enter
      await user.keyboard('{Enter}');
      expect(toggleExpandButton).toHaveAttribute('aria-expanded', 'false');

      // Toggle with Space
      await user.keyboard(' ');
      expect(toggleExpandButton).toHaveAttribute('aria-expanded', 'true');
    }
  });

  it('Should be able to duplicate queries', async () => {
    const onAddQuery = jest.fn();
    const onQueryCopied = jest.fn();

    renderScenario({ onAddQuery, onQueryCopied });
    const queryEditorRows = await screen.findAllByTestId(selectors.components.QueryEditorRows.rows);
    for (const childQuery of queryEditorRows) {
      const duplicateQueryButton = queryByLabelText(childQuery, 'Duplicate query') as HTMLElement;

      expect(duplicateQueryButton).toBeInTheDocument();

      await userEvent.click(duplicateQueryButton);
    }

    expect(onAddQuery).toHaveBeenCalledTimes(queryEditorRows.length);
    expect(onQueryCopied).toHaveBeenCalledTimes(queryEditorRows.length);
  });

  it('Should be able to delete queries', async () => {
    const onQueriesChange = jest.fn();
    const onQueryRemoved = jest.fn();
    renderScenario({ onQueriesChange, onQueryRemoved });

    const queryEditorRows = await screen.findAllByTestId(selectors.components.QueryEditorRows.rows);
    for (const childQuery of queryEditorRows) {
      const deleteQueryButton = queryByLabelText(childQuery, 'Remove query') as HTMLElement;

      expect(deleteQueryButton).toBeInTheDocument();

      await userEvent.click(deleteQueryButton);
    }

    expect(onQueriesChange).toHaveBeenCalledTimes(queryEditorRows.length);
    expect(onQueryRemoved).toHaveBeenCalledTimes(queryEditorRows.length);
  });

  it('Should call getDefaultQuery when changing datasource with mixed datasource enabled', async () => {
    const user = userEvent.setup();
    const onQueriesChangeMock = jest.fn();

    const mixedDsSettings = mockDataSource(
      { name: MIXED_DATASOURCE_NAME, uid: MIXED_DATASOURCE_NAME },
      { mixed: true }
    );

    const getDefaultQuery = jest.fn(() => ({ defaultFromDS: 'yes' }));
    // The data source list only holds plugins with at least one capability
    const promDS = mockDataSource({ uid: 'prom', name: 'Prometheus', type: 'prometheus' }, { metrics: true });
    // Mutate singleton dsSrvMock to return a datasource that has getDefaultQuery
    dsSrvMock.get = jest.fn(() => Promise.resolve({ getDefaultQuery } as unknown as DataSourceApi));
    dsSrvMock.getInstanceSettings = jest.fn(() => ({ ...mockDS, type: 'alertmanager' }));
    // The row pickers list data sources from the async cache
    seedDataSources([mockDS, promDS], { legacySrv: 'none' });

    // A mixed group shows a datasource picker per row.
    render(<QueryEditorRows {...props} dsSettings={mixedDsSettings} onQueriesChange={onQueriesChangeMock} />);

    // Pick a different type than the existing one to trigger the default query path
    const [firstRowPicker] = await screen.findAllByTestId(selectors.components.DataSourcePicker.inputV2);
    await user.click(firstRowPicker);
    await user.click(await screen.findByText('Prometheus'));

    await waitFor(() => expect(onQueriesChangeMock).toHaveBeenCalled());

    const updatedQueries = onQueriesChangeMock.mock.calls[0][0] as Array<DataQuery & { defaultFromDS?: string }>;
    expect(updatedQueries[0].defaultFromDS).toBe('yes');
    expect(getDefaultQuery).toHaveBeenCalledTimes(1);
  });

  describe('datasource settings resolution', () => {
    const settingsCalls = () => jest.mocked(getDataSourceInstanceSettings).mock.calls.length;

    const panelRef = {
      resolve: () => ({ state: { key: 'panel-1' } }),
    } as NonNullable<Props['panelRef']>;

    const rowQueries: DataQuery[] = [
      { refId: 'A', datasource: { uid: 'ds-a', type: 'prometheus' } },
      { refId: 'B', datasource: { uid: 'ds-b', type: 'loki' } },
    ];

    const baseProps: Props = {
      ...props,
      queries: rowQueries,
      onQueriesChange: jest.fn(),
      onAddQuery: jest.fn(),
      onRunQueries: jest.fn(),
      onUpdateDatasources: jest.fn(),
      panelRef,
    };

    beforeEach(() => {
      jest.mocked(getDataSourceInstanceSettings).mockClear();
    });

    afterEach(() => {
      mockReplace.mockImplementation((target?: string) => target ?? '');
      dsSrvMock.getInstanceSettings = jest.fn(() => mockDS);
      jest
        .mocked(getDataSourceInstanceSettings)
        .mockImplementation(async (...args: unknown[]) =>
          dsSrvMock.getInstanceSettings(...(args as Parameters<DataSourceSrv['getInstanceSettings']>))
        );
    });

    it('does not re-resolve settings when only panel data changes', async () => {
      const { rerender } = render(<QueryEditorRows {...baseProps} />);
      expect(await screen.findAllByTestId(selectors.components.QueryEditorRows.rows)).toHaveLength(2);

      const callsAfterMount = settingsCalls();

      await act(async () => {
        rerender(<QueryEditorRows {...baseProps} data={{ ...baseProps.data }} />);
      });

      expect(settingsCalls()).toBe(callsAfterMount);
    });

    it('does not re-resolve settings when query.datasource is a new object with the same uid', async () => {
      const { rerender } = render(<QueryEditorRows {...baseProps} />);
      expect(await screen.findAllByTestId(selectors.components.QueryEditorRows.rows)).toHaveLength(2);
      const callsAfterMount = settingsCalls();

      await act(async () => {
        rerender(
          <QueryEditorRows
            {...baseProps}
            queries={[
              { refId: 'A', datasource: { uid: 'ds-a', type: 'prometheus' } },
              { refId: 'B', datasource: { uid: 'ds-b', type: 'loki' } },
            ]}
          />
        );
      });

      expect(settingsCalls()).toBe(callsAfterMount);
    });

    it('re-resolves settings when query.datasource uid changes', async () => {
      const { rerender } = render(<QueryEditorRows {...baseProps} />);
      expect(await screen.findAllByTestId(selectors.components.QueryEditorRows.rows)).toHaveLength(2);
      const callsAfterMount = settingsCalls();

      await act(async () => {
        rerender(
          <QueryEditorRows
            {...baseProps}
            queries={[{ refId: 'A', datasource: { uid: 'ds-c', type: 'prometheus' } }, rowQueries[1]]}
          />
        );
      });

      expect(settingsCalls()).toBeGreaterThan(callsAfterMount);
    });

    it('re-resolves settings when a datasource variable interpolates to a new uid', async () => {
      let interpolatedUid = 'prom-uid';
      mockReplace.mockImplementation((target?: string) => (target === '${ds}' ? interpolatedUid : (target ?? '')));

      const variableQueries: DataQuery[] = [{ refId: 'A', datasource: { uid: '${ds}', type: 'prometheus' } }];
      const { rerender } = render(<QueryEditorRows {...baseProps} queries={variableQueries} />);
      expect(await screen.findByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
      const callsAfterMount = settingsCalls();

      interpolatedUid = 'loki-uid';
      await act(async () => {
        rerender(<QueryEditorRows {...baseProps} queries={variableQueries} data={{ ...baseProps.data }} />);
      });

      expect(settingsCalls()).toBeGreaterThan(callsAfterMount + 1);
    });

    it('does not re-resolve settings when panel data changes but the interpolated uid is unchanged', async () => {
      mockReplace.mockImplementation((target?: string) => (target === '${ds}' ? 'prom-uid' : (target ?? '')));

      const variableQueries: DataQuery[] = [{ refId: 'A', datasource: { uid: '${ds}', type: 'prometheus' } }];
      const { rerender } = render(<QueryEditorRows {...baseProps} queries={variableQueries} />);
      expect(await screen.findByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
      const callsAfterMount = settingsCalls();

      await act(async () => {
        rerender(<QueryEditorRows {...baseProps} queries={variableQueries} data={{ ...baseProps.data }} />);
      });

      expect(settingsCalls()).toBe(callsAfterMount);
    });

    it('renders a mixed-panel row when interpolation resolves the datasource by name', async () => {
      mockReplace.mockImplementation((target?: string) => (target === '${ds}' ? 'Prometheus' : (target ?? '')));

      const wrappedSettings = {
        ...mockDataSource({ name: 'Prometheus', uid: 'prom-uid', type: 'prometheus' }),
        name: '${ds}',
        uid: '${ds}',
        rawRef: { type: 'prometheus', uid: 'prom-uid' },
      };
      jest.mocked(getDataSourceInstanceSettings).mockResolvedValue(wrappedSettings);
      dsSrvMock.getInstanceSettings = jest.fn((ref) => {
        const key = typeof ref === 'string' ? ref : ref?.uid;
        return key === '${ds}' || key === 'Prometheus' ? wrappedSettings : mockDS;
      });

      const mixedSettings = mockDataSource(
        { name: MIXED_DATASOURCE_NAME, uid: MIXED_DATASOURCE_NAME },
        { mixed: true }
      );

      // The row picker resolves `${ds}` in the async cache, through the template service the runtime holds, not the
      // mocked getTemplateSrv export
      seedDataSources([mockDataSource({ name: 'Prometheus', uid: 'prom-uid', type: 'prometheus' }), mixedSettings], {
        legacySrv: 'none',
      });
      const previousTemplateSrv: TemplateSrv = jest.requireActual('@grafana/runtime').getTemplateSrv();
      setTemplateSrv(getTemplateSrv());

      try {
        render(
          <QueryEditorRows
            {...baseProps}
            dsSettings={mixedSettings}
            queries={[{ refId: 'A', datasource: { uid: '${ds}', type: 'prometheus' } }]}
          />
        );

        expect(await screen.findByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
        expect(await screen.findByPlaceholderText('${ds}')).toBeInTheDocument();
      } finally {
        setTemplateSrv(previousTemplateSrv);
      }
    });

    it('shows Mixed in the row picker when the query datasource is Mixed', async () => {
      const mixedSettings = mockDataSource(
        { name: MIXED_DATASOURCE_NAME, uid: MIXED_DATASOURCE_NAME, type: 'mixed' },
        { mixed: true }
      );
      jest.mocked(getDataSourceInstanceSettings).mockResolvedValue(undefined);
      dsSrvMock.getInstanceSettings = jest.fn((ref) => {
        const key = typeof ref === 'string' ? ref : ref?.uid;
        return key === MIXED_DATASOURCE_NAME ? mixedSettings : mockDS;
      });
      seedDataSources([mockDS, mixedSettings], { legacySrv: 'none' });

      render(
        <QueryEditorRows
          {...baseProps}
          dsSettings={mixedSettings}
          queries={[{ refId: 'A', datasource: { uid: MIXED_DATASOURCE_NAME, type: 'mixed' } }]}
        />
      );

      expect(await screen.findByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
      expect(await screen.findByPlaceholderText(MIXED_DATASOURCE_NAME)).toBeInTheDocument();
    });

    it('falls back to mixed group settings when query datasource resolution fails', async () => {
      const mixedSettings = mockDataSource(
        { name: MIXED_DATASOURCE_NAME, uid: MIXED_DATASOURCE_NAME },
        { mixed: true }
      );
      jest.mocked(getDataSourceInstanceSettings).mockResolvedValue(undefined);
      dsSrvMock.getInstanceSettings = jest.fn((ref) => {
        const key = typeof ref === 'string' ? ref : ref?.uid;
        return key === MIXED_DATASOURCE_NAME ? mixedSettings : mockDS;
      });
      seedDataSources([mockDS, mixedSettings], { legacySrv: 'none' });

      render(
        <QueryEditorRows
          {...baseProps}
          dsSettings={mixedSettings}
          queries={[{ refId: 'A', datasource: { uid: 'missing-ds', type: 'prometheus' } }]}
        />
      );

      expect(await screen.findByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
      expect(await screen.findByPlaceholderText(MIXED_DATASOURCE_NAME)).toBeInTheDocument();
    });

    it.each([
      { name: 'legacy expression uid', uid: '-100', settingsUid: '__expr__' },
      { name: 'default datasource uid', uid: 'default', settingsUid: 'prom-uid' },
    ])('renders a mixed-panel row for a $name', async ({ uid, settingsUid }) => {
      const resolvedSettings = mockDataSource({ name: 'Prometheus', uid: settingsUid, type: 'prometheus' });
      jest.mocked(getDataSourceInstanceSettings).mockResolvedValue(resolvedSettings);

      const mixedSettings = mockDataSource(
        { name: MIXED_DATASOURCE_NAME, uid: MIXED_DATASOURCE_NAME },
        { mixed: true }
      );

      render(
        <QueryEditorRows
          {...baseProps}
          dsSettings={mixedSettings}
          queries={[{ refId: 'A', datasource: { uid, type: 'prometheus' } }]}
        />
      );

      expect(await screen.findByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
    });
  });

  describe('callbacks handed to a datasource query editor', () => {
    const queryA: DataQuery & { expr?: string } = { refId: 'A', datasource: mockDS };
    const queryB: DataQuery & { expr?: string } = { refId: 'B', datasource: mockDS };
    let firstOnChangeForA: ((query: DataQuery) => void) | undefined;

    // Holds on to the first onChange it receives, like editors that register a Monaco listener or build a
    // debounced handler once on mount.
    const RetainingQueryEditor = ({ query, onChange }: { query: DataQuery; onChange: (q: DataQuery) => void }) => {
      if (query.refId === 'A' && !firstOnChangeForA) {
        firstOnChangeForA = onChange;
      }
      return <div data-testid={`query-editor-${query.refId}`} />;
    };

    beforeEach(() => {
      firstOnChangeForA = undefined;
      jest.mocked(getDataSourceInstance).mockResolvedValue({
        type: DataSourceType.Alertmanager,
        getDefaultQuery: undefined,
        components: { QueryEditor: RetainingQueryEditor },
      } as unknown as DataSourceApi);
    });

    afterEach(() => {
      jest
        .mocked(getDataSourceInstance)
        .mockImplementation((...args: unknown[]) => dsSrvMock.get(...(args as Parameters<DataSourceSrv['get']>)));
    });

    // An editor calling an onChange it got on an earlier render must still merge into the latest queries,
    // rather than reverting edits made to other rows since then.
    it('merges an edit from an onChange received on an earlier render into the latest queries', async () => {
      const onQueriesChange = jest.fn();
      const rowsProps = { ...props, onQueriesChange, queries: [queryA, queryB] };
      const { rerender } = render(<QueryEditorRows {...rowsProps} />);
      await screen.findByTestId('query-editor-A');

      const editedB = { ...queryB, expr: 'edited B' };
      rerender(<QueryEditorRows {...rowsProps} queries={[queryA, editedB]} />);

      const editedA = { ...queryA, expr: 'edited A' };
      act(() => firstOnChangeForA!(editedA));

      expect(onQueriesChange).toHaveBeenLastCalledWith([editedA, editedB]);
    });
  });

  describe('query editor insertion', () => {
    const registrarsByRefId = new Map<string, unknown>();

    const InsertionQueryEditor = ({
      query,
      ...editorProps
    }: { query: DataQuery } & InternalQueryEditorInsertionPropsV1) => {
      registrarsByRefId.set(query.refId, editorProps.unstable_queryEditorInsertionV1);
      return <div data-testid={`query-editor-${query.refId}`} />;
    };

    beforeEach(() => {
      registrarsByRefId.clear();
      jest.mocked(getDataSourceInstance).mockResolvedValue({
        type: 'prometheus',
        getDefaultQuery: undefined,
        components: { QueryEditor: InsertionQueryEditor },
      } as unknown as DataSourceApi);
    });

    afterEach(() => {
      jest
        .mocked(getDataSourceInstance)
        .mockImplementation((...args: unknown[]) => dsSrvMock.get(...(args as Parameters<DataSourceSrv['get']>)));
    });

    it('hands each query editor the registrar for its own refId', async () => {
      const registrarA = { register: jest.fn() };
      const registrarB = { register: jest.fn() };
      const registrars: Record<string, typeof registrarA> = { A: registrarA, B: registrarB };
      const getQueryEditorInsertion = jest.fn((refId: string) => registrars[refId]);

      render(<QueryEditorRows {...props} getQueryEditorInsertion={getQueryEditorInsertion} />);

      expect(await screen.findByTestId('query-editor-A')).toBeInTheDocument();
      expect(await screen.findByTestId('query-editor-B')).toBeInTheDocument();
      expect(registrarsByRefId.get('A')).toBe(registrarA);
      expect(registrarsByRefId.get('B')).toBe(registrarB);
    });
  });
});

function renderScenario(overrides?: Partial<Props>) {
  Object.assign(props, overrides);

  return {
    renderResult: render(<QueryEditorRows {...props} />),
  };
}

describe('QueryEditorRows query editor analytics', () => {
  function EditingQueryEditor({ query, onChange }: { query: DataQuery; onChange: (query: DataQuery) => void }) {
    return <button onClick={() => onChange({ ...query, queryType: 'edited' })}>Edit query {query.refId}</button>;
  }

  const editingDatasource = {
    name: 'CloudManager',
    type: DataSourceType.Alertmanager,
    components: { QueryEditor: EditingQueryEditor },
  } as unknown as DataSourceApi;

  beforeEach(() => {
    // Other suites in this file replace these mocks, so set what the rows load here.
    jest.mocked(getDataSourceInstance).mockResolvedValue(editingDatasource);
    jest.mocked(getDataSourceInstanceSettings).mockResolvedValue(mockDS);
    jest.mocked(reportInteraction).mockClear();
  });

  afterEach(() => {
    jest
      .mocked(getDataSourceInstance)
      .mockImplementation((...args: unknown[]) => dsSrvMock.get(...(args as Parameters<DataSourceSrv['get']>)));
    jest
      .mocked(getDataSourceInstanceSettings)
      .mockImplementation(async (...args: unknown[]) =>
        dsSrvMock.getInstanceSettings(...(args as Parameters<DataSourceSrv['getInstanceSettings']>))
      );
  });

  it('reports an edit in a query row', async () => {
    const onQueryEdited = jest.fn();
    const onQueriesChange = jest.fn();
    render(<QueryEditorRows {...props} onQueriesChange={onQueriesChange} onQueryEdited={onQueryEdited} />);

    await userEvent.click(await screen.findByRole('button', { name: 'Edit query B' }));

    expect(onQueriesChange).toHaveBeenCalledWith([props.queries[0], { ...props.queries[1], queryType: 'edited' }]);
    expect(onQueryEdited).toHaveBeenCalledTimes(1);
  });

  it.each([
    { app: CoreApp.PanelEditor, reportOptions: undefined },
    { app: CoreApp.Explore, reportOptions: { silent: true } },
  ])('reports a query reorder in $app with options $reportOptions', async ({ app, reportOptions }) => {
    const onQueriesChange = jest.fn();
    render(<QueryEditorRows {...props} app={app} onQueriesChange={onQueriesChange} />);
    await screen.findByRole('button', { name: 'Edit query B' });

    act(() => mockOnDragEnd?.({ source: { index: 0 }, destination: { index: 1 } }));

    expect(onQueriesChange).toHaveBeenCalledWith([props.queries[1], props.queries[0]]);
    expect(reportInteraction).toHaveBeenCalledWith(
      'grafana_panel_edit_next_interaction',
      { action: 'reorder', item_type: 'query', editor: 'classic' },
      reportOptions
    );
  });
});
