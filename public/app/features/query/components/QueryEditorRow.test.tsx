import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type PropsWithChildren, type ReactNode } from 'react';

import {
  CoreApp,
  type DataQueryRequest,
  type DataSourceApi,
  dateTime,
  LoadingState,
  type PanelData,
  toDataFrame,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { getDataSourceInstance, getDataSourceInstanceSettings } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
import { mockDataSource } from 'app/features/alerting/unified/testSetup/mockDataSource';
import { type InternalQueryEditorInsertionPropsV1 } from 'app/features/explore/SignalExplorer/internalInsertionContract';
import { ExpressionDatasourceUID } from 'app/features/expressions/types';

import { filterPanelDataToQuery, type Props, QueryEditorRow } from './QueryEditorRow';
import { pinScrollIntoView } from './pinScrollIntoView';

// Spy on the pin helper while keeping its real behavior, so tests can assert how often a pin starts.
jest.mock('./pinScrollIntoView', () => {
  const actual = jest.requireActual('./pinScrollIntoView');
  return { ...actual, pinScrollIntoView: jest.fn(actual.pinScrollIntoView) };
});

const mockDS = mockDataSource({
  name: 'test',
  type: 'testdata',
});

// Mock the QueryLibraryContext
const mockQueryLibraryContext = {
  queryLibraryEnabled: true,
  renderQueryLibraryEditingHeader: jest.fn(),
  renderSavedQueryButtons: jest.fn(() => null),
  openDrawer: jest.fn(),
  closeDrawer: jest.fn(),
  isDrawerOpen: false,
  context: 'test',
};

jest.mock('app/features/explore/QueryLibrary/QueryLibraryContext', () => ({
  useQueryLibraryContext: () => mockQueryLibraryContext,
}));

// Mock the internationalization function
jest.mock('@grafana/i18n', () => ({
  ...jest.requireActual('@grafana/i18n'),
  t: (key: string, defaultValue: string) => defaultValue,
}));

jest.mock('@grafana/assistant', () => ({
  useAssistant: () => ({ isAvailable: false }),
  useProvidePageContext: jest.fn(),
  OpenAssistantButton: () => null,
  createAssistantContextItem: jest.fn(),
}));

const mockGet = jest.fn((..._args: unknown[]) => Promise.resolve(mockDS));
const mockGetInstanceSettings = jest.fn((..._args: unknown[]) => mockDS);
const mockReportInteraction = jest.fn();
const mockReplace = jest.fn((target?: string) => target ?? '');

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: () => ({
    get: mockGet,
    getList: () => {},
    getInstanceSettings: mockGetInstanceSettings,
  }),
  getTemplateSrv: () => ({
    replace: (target?: string) => mockReplace(target),
    getVariables: () => [],
    containsTemplate: () => false,
    updateTimeRange: () => {},
  }),
  reportInteraction: (...args: unknown[]) => mockReportInteraction(...args),
  getDataSourceInstance: jest.fn((...args: unknown[]) => mockGet(...args)),
  getDataSourceInstanceSettings: jest.fn((...args: unknown[]) => Promise.resolve(mockGetInstanceSettings(...args))),
}));
// Draggable fails to render in tests, so we mock it out
jest.mock('app/core/components/QueryOperationRow/QueryOperationRow', () => ({
  QueryOperationRow: (
    props: PropsWithChildren<{
      actions?: (props: { isOpen: boolean; onOpen: () => void; onClose: () => void }) => ReactNode;
    }>
  ) => (
    <div>
      {props.actions?.({ isOpen: true, onOpen: jest.fn(), onClose: jest.fn() })}
      {props.children}
    </div>
  ),
}));

function makePretendRequest(requestId: string, subRequests?: DataQueryRequest[]): DataQueryRequest {
  return {
    requestId,
    // subRequests,
  } as DataQueryRequest;
}

describe('filterPanelDataToQuery', () => {
  const data: PanelData = {
    state: LoadingState.Done,
    series: [
      toDataFrame({ refId: 'A', fields: [{ name: 'AAA' }], meta: {} }),
      toDataFrame({ refId: 'B', fields: [{ name: 'B111' }], meta: {} }),
      toDataFrame({ refId: 'B', fields: [{ name: 'B222' }], meta: {} }),
      toDataFrame({ refId: 'B', fields: [{ name: 'B333' }], meta: {} }),
      toDataFrame({ refId: 'C', fields: [{ name: 'CCCC' }], meta: { requestId: 'sub3' } }),
    ],
    errors: [
      {
        refId: 'B',
        message: 'Error!!',
      },
    ],
    request: makePretendRequest('111', [
      makePretendRequest('sub1'),
      makePretendRequest('sub2'),
      makePretendRequest('sub3'),
    ]),
    timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  };

  it('should not have an error unless the refId matches', () => {
    const panelData = filterPanelDataToQuery(data, 'A');
    expect(panelData?.series.length).toBe(1);
    expect(panelData?.series[0].refId).toBe('A');
    expect(panelData?.error).toBeUndefined();
    expect(panelData?.errors).toBeUndefined();
  });

  it('should match the error to the query', () => {
    const panelData = filterPanelDataToQuery(data, 'B');
    expect(panelData?.series.length).toBe(3);
    expect(panelData?.series[0].refId).toBe('B');
    expect(panelData?.error!.refId).toBe('B');
    expect(panelData?.errors![0].refId).toBe('B');
  });

  it('should include errors when missing data', () => {
    const withError = {
      series: [],
      error: {
        message: 'Error!!',
      },
      errors: [{ message: 'Error!!' }],
    } as unknown as PanelData;

    const panelData = filterPanelDataToQuery(withError, 'B');
    expect(panelData).toBeDefined();
    expect(panelData?.state).toBe(LoadingState.Error);
    expect(panelData?.error).toBe(withError.error);
    expect(panelData?.errors).toEqual(withError.errors);
  });

  it('should set the state to done if the frame has no errors', () => {
    const withError = {
      ...data,
    };
    withError.state = LoadingState.Error;

    const panelDataB = filterPanelDataToQuery(withError, 'B');
    expect(panelDataB?.series.length).toBe(3);
    expect(panelDataB?.series[0].refId).toBe('B');
    expect(panelDataB?.state).toBe(LoadingState.Error);

    const panelDataA = filterPanelDataToQuery(withError, 'A');
    expect(panelDataA?.series.length).toBe(1);
    expect(panelDataA?.series[0].refId).toBe('A');
    expect(panelDataA?.state).toBe(LoadingState.Done);
  });

  it('should return error for query that returns no data, but another query does return data', () => {
    const withError = {
      ...data,
      state: LoadingState.Error,
      error: {
        message: 'Sad',
        refId: 'Q',
      },
    };

    const panelDataB = filterPanelDataToQuery(withError, 'Q');
    expect(panelDataB?.series.length).toBe(0);
    expect(panelDataB?.error?.refId).toBe('Q');
    expect(panelDataB?.errors![0].refId).toBe('Q');
  });

  it('should not set the state to done if the frame is loading and has no errors', () => {
    const loadingData: PanelData = {
      state: LoadingState.Loading,
      series: [
        toDataFrame({ refId: 'A', fields: [{ name: 'AAA' }], meta: {} }),
        toDataFrame({ refId: 'B', fields: [{ name: 'B111' }], meta: {} }),
      ],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };

    const panelDataB = filterPanelDataToQuery(loadingData, 'B');
    expect(panelDataB?.state).toBe(LoadingState.Loading);

    const panelDataA = filterPanelDataToQuery(loadingData, 'A');
    expect(panelDataA?.state).toBe(LoadingState.Loading);
  });
  it('should keep the state in loading until all queries are finished, even if the current query has errored', () => {
    const loadingData: PanelData = {
      state: LoadingState.Loading,
      series: [],
      error: {
        refId: 'A',
        message: 'Error',
      },
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };

    const panelDataA = filterPanelDataToQuery(loadingData, 'A');
    expect(panelDataA?.state).toBe(LoadingState.Loading);
  });
  it('should keep the state in loading until all queries are finished, if another query has errored', () => {
    const loadingData: PanelData = {
      state: LoadingState.Loading,
      series: [],
      error: {
        refId: 'B',
        message: 'Error',
      },
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };

    const panelDataA = filterPanelDataToQuery(loadingData, 'A');
    expect(panelDataA?.state).toBe(LoadingState.Loading);
  });
});

describe('frame results with warnings', () => {
  const metaWarning = {
    notices: [
      {
        severity: 'warning',
        text: 'Reduce operation is not needed. Input query or expression A is already reduced data.',
      },
    ],
  };
  const metaInfo = {
    notices: [
      {
        severity: 'info',
        text: 'For your info, something is up.',
      },
    ],
  };
  const metaWarningAndInfo = {
    notices: [
      {
        severity: 'warning',
        text: 'Reduce operation is not needed. Input query or expression A is already reduced data.',
      },
      {
        severity: 'info',
        text: 'For your info, something is up.',
      },
    ],
  };

  const dataWithWarningsAndInfo: PanelData = {
    state: LoadingState.Done,
    series: [
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B1' }],
        meta: metaWarningAndInfo,
      }),
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B2' }],
        meta: metaWarningAndInfo,
      }),
    ],
    timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  };

  const dataWithWarningsOnly: PanelData = {
    state: LoadingState.Done,
    series: [
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B1' }],
        meta: metaWarning,
      }),
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B2' }],
        meta: metaWarning,
      }),
    ],
    timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  };

  const dataWithInfosOnly: PanelData = {
    state: LoadingState.Done,
    series: [
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B1' }],
        meta: metaInfo,
      }),
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B2' }],
        meta: metaInfo,
      }),
    ],
    timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  };

  const dataWithoutWarningsOrInfo: PanelData = {
    state: LoadingState.Done,
    series: [
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B1' }],
        meta: {},
      }),
      toDataFrame({
        refId: 'B',
        fields: [{ name: 'B2' }],
        meta: {},
      }),
    ],
    timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  };

  const renderRow = async (data: PanelData) => {
    render(
      <QueryEditorRow
        dataSource={mockDS}
        query={{ refId: 'B' }}
        queries={[{ refId: 'B' }]}
        data={data}
        id="test"
        index={0}
        onAddQuery={jest.fn()}
        onRunQuery={jest.fn()}
        onChange={jest.fn()}
        onRemoveQuery={jest.fn()}
        range={data.timeRange}
      />
    );
    await screen.findByTestId(selectors.components.QueryEditorRows.rows);
  };

  it('should show both badges and de-duplicate messages', async () => {
    await renderRow(dataWithWarningsAndInfo);

    expect(screen.getByText('1 warning')).toBeInTheDocument();
    expect(screen.getByText('1 info')).toBeInTheDocument();
  });

  it('should show a warning badge and de-duplicate warning messages', async () => {
    await renderRow(dataWithWarningsOnly);

    expect(screen.getByText('1 warning')).toBeInTheDocument();
    expect(screen.queryByText(/info/)).not.toBeInTheDocument();
  });

  it('should show an info badge and de-duplicate info messages', async () => {
    await renderRow(dataWithInfosOnly);

    expect(screen.getByText('1 info')).toBeInTheDocument();
    expect(screen.queryByText(/warning/)).not.toBeInTheDocument();
  });

  it.each([
    ['1 warning', 'Reduce operation is not needed. Input query or expression A is already reduced data.'],
    ['1 info', 'For your info, something is up.'],
  ])('keeps the %s notice visible when moving the pointer into the tooltip', async (badge, message) => {
    const user = userEvent.setup();
    await renderRow(dataWithWarningsAndInfo);

    const badgeElement = screen.getByText(badge);
    await user.hover(badgeElement);
    const tooltip = await screen.findByRole('tooltip');
    expect(tooltip).toHaveTextContent(message);

    fireEvent.mouseLeave(badgeElement, { relatedTarget: tooltip });

    expect(screen.getByRole('tooltip')).toHaveTextContent(message);
  });

  it('should not show any badge when there are no warnings or info', async () => {
    await renderRow(dataWithoutWarningsOrInfo);

    expect(screen.queryByText(/warning/)).not.toBeInTheDocument();
    expect(screen.queryByText(/info/)).not.toBeInTheDocument();
  });
});
describe('QueryEditorRow', () => {
  const props = (data: PanelData): Props<DataQuery> => ({
    dataSource: mockDS,
    query: { refId: 'B' },
    data,
    queries: [{ refId: 'B' }],
    id: 'test',
    onAddQuery: jest.fn(),
    onRunQuery: jest.fn(),
    onChange: jest.fn(),
    onRemoveQuery: jest.fn(),
    onReplace: jest.fn(),
    index: 0,
    range: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  });
  it('forwards scopedVars when resolving a query datasource variable', async () => {
    jest.mocked(getDataSourceInstanceSettings).mockClear();
    const data = {
      state: LoadingState.Done,
      series: [],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };
    // A section-scoped (row/tab) datasource variable can only be resolved with the panel's scene
    // scope, so QueryEditorRow must forward scopedVars to getInstanceSettings.
    const scopedVars = { __sceneObject: { value: {} } };
    const query = { refId: 'B', datasource: { uid: '${ds_var}', type: 'prometheus' } };
    render(<QueryEditorRow {...props(data)} query={query} scopedVars={scopedVars} />);

    await waitFor(() => {
      expect(getDataSourceInstanceSettings).toHaveBeenCalledWith(query.datasource, scopedVars);
    });
  });
  it('should display error message in corresponding panel', async () => {
    const data = {
      state: LoadingState.Error,
      series: [],
      errors: [{ message: 'Error!!', refId: 'B' }],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };
    render(<QueryEditorRow {...props(data)} />);
    expect(await screen.findByText('Error!!')).toBeInTheDocument();
  });
  it('should display error message in corresponding panel if only error field is provided', async () => {
    const data = {
      state: LoadingState.Error,
      series: [],
      error: { message: 'Error!!', refId: 'B' },
      errors: [],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };
    render(<QueryEditorRow {...props(data)} />);
    expect(await screen.findByText('Error!!')).toBeInTheDocument();
  });
  it('should not display error message if error.refId doesnt match', async () => {
    const data = {
      state: LoadingState.Error,
      series: [],
      errors: [{ message: 'Error!!', refId: 'A' }],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };
    render(<QueryEditorRow {...props(data)} />);
    await waitFor(() => {
      expect(screen.queryByText('Error!!')).not.toBeInTheDocument();
    });
  });

  describe('scroll into view', () => {
    let scrollIntoViewSpy: jest.Mock;
    let originalScrollIntoView: typeof HTMLElement.prototype.scrollIntoView;

    const data: PanelData = {
      state: LoadingState.Done,
      series: [],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };

    beforeEach(() => {
      // jsdom doesn't implement scrollIntoView, so patch the prototype rather than spy on it.
      originalScrollIntoView = HTMLElement.prototype.scrollIntoView;
      scrollIntoViewSpy = jest.fn();
      HTMLElement.prototype.scrollIntoView = scrollIntoViewSpy;
      jest.mocked(pinScrollIntoView).mockClear();
    });

    afterEach(() => {
      HTMLElement.prototype.scrollIntoView = originalScrollIntoView;
    });

    it('scrolls the row into view once it renders', async () => {
      render(<QueryEditorRow {...props(data)} scrollIntoView />);

      // The jest-setup ResizeObserver mock may fire an extra re-pin, so assert on the first
      // (deliberate) call rather than the total count.
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());
      expect(scrollIntoViewSpy.mock.instances[0]).toBe(screen.getByTestId(selectors.components.QueryEditorRows.rows));
      expect(scrollIntoViewSpy).toHaveBeenNthCalledWith(1, { behavior: 'smooth', block: 'start' });
    });

    it('keeps pinning after the scroll and reports back when the user takes over', async () => {
      const onScrollIntoView = jest.fn();
      render(<QueryEditorRow {...props(data)} scrollIntoView onScrollIntoView={onScrollIntoView} />);

      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());
      // The row stays pinned until the layout settles or the user scrolls, so the flag isn't
      // cleared right after the first scroll.
      expect(onScrollIntoView).not.toHaveBeenCalled();

      fireEvent.wheel(window);

      expect(onScrollIntoView).toHaveBeenCalledTimes(1);
    });

    it('starts the pin only once, even as the row keeps re-rendering', async () => {
      const initialProps = props(data);
      const { rerender } = render(<QueryEditorRow {...initialProps} scrollIntoView />);
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());

      rerender(<QueryEditorRow {...initialProps} scrollIntoView data={{ ...data }} />);

      expect(pinScrollIntoView).toHaveBeenCalledTimes(1);
    });

    it('cancels the pin when the scroll is retargeted at another row', async () => {
      const onScrollIntoView = jest.fn();
      const initialProps = props(data);
      const { rerender } = render(
        <QueryEditorRow {...initialProps} scrollIntoView onScrollIntoView={onScrollIntoView} />
      );
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());

      rerender(<QueryEditorRow {...initialProps} scrollIntoView={false} onScrollIntoView={onScrollIntoView} />);
      fireEvent.wheel(window);

      // The pin is gone, so the row neither re-scrolls nor reports back — reporting would clear the
      // owner's new scroll target.
      expect(onScrollIntoView).not.toHaveBeenCalled();
    });

    it('reports back when the row unmounts mid-pin, so the owner flag is cleared', async () => {
      const onScrollIntoView = jest.fn();
      const { unmount } = render(
        <QueryEditorRow {...props(data)} scrollIntoView onScrollIntoView={onScrollIntoView} />
      );
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());
      expect(onScrollIntoView).not.toHaveBeenCalled();

      // Switching data pane tabs unmounts the row while it is still pinned.
      unmount();

      expect(onScrollIntoView).toHaveBeenCalledTimes(1);
    });

    it('does not report again on unmount once the pin has finished', async () => {
      const onScrollIntoView = jest.fn();
      const { unmount } = render(
        <QueryEditorRow {...props(data)} scrollIntoView onScrollIntoView={onScrollIntoView} />
      );
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());

      fireEvent.wheel(window);
      unmount();

      expect(onScrollIntoView).toHaveBeenCalledTimes(1);
    });

    it('does not report on unmount after the scroll was retargeted at another row', async () => {
      const onScrollIntoView = jest.fn();
      const initialProps = props(data);
      const { rerender, unmount } = render(
        <QueryEditorRow {...initialProps} scrollIntoView onScrollIntoView={onScrollIntoView} />
      );
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());

      rerender(<QueryEditorRow {...initialProps} scrollIntoView={false} onScrollIntoView={onScrollIntoView} />);
      unmount();

      // Reporting would clear the owner's new scroll target.
      expect(onScrollIntoView).not.toHaveBeenCalled();
    });

    it('pins again if the row is retargeted later', async () => {
      const initialProps = props(data);
      const { rerender } = render(<QueryEditorRow {...initialProps} scrollIntoView />);
      await waitFor(() => expect(scrollIntoViewSpy).toHaveBeenCalled());

      rerender(<QueryEditorRow {...initialProps} scrollIntoView={false} />);
      rerender(<QueryEditorRow {...initialProps} scrollIntoView />);

      expect(pinScrollIntoView).toHaveBeenCalledTimes(2);
    });

    it('does not scroll when the flag is not set', async () => {
      render(<QueryEditorRow {...props(data)} />);

      await waitFor(() => expect(screen.getByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument());

      expect(scrollIntoViewSpy).not.toHaveBeenCalled();
    });
  });

  describe('plugin editor while datasource changes', () => {
    let editorQueryIds: string[];

    function FakeQueryEditor({ query }: { query: DataQuery }) {
      editorQueryIds.push(query.datasource?.uid ?? 'none');
      return <div data-testid="fake-query-editor">{query.datasource?.uid ?? 'none'}</div>;
    }

    const data: PanelData = {
      state: LoadingState.Done,
      series: [],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };

    beforeEach(() => {
      editorQueryIds = [];
      mockGet.mockImplementation((..._args: unknown[]) =>
        Promise.resolve({
          ...mockDS,
          components: { QueryEditor: FakeQueryEditor },
        })
      );
    });

    afterEach(() => {
      mockGet.mockImplementation((..._args: unknown[]) => Promise.resolve(mockDS));
      mockReplace.mockImplementation((target?: string) => target ?? '');
      jest
        .mocked(getDataSourceInstance)
        .mockImplementation((...args: unknown[]) => mockGet(...args) as unknown as Promise<DataSourceApi>);
      jest
        .mocked(getDataSourceInstanceSettings)
        .mockImplementation((...args: unknown[]) => Promise.resolve(mockGetInstanceSettings(...args)));
    });

    it('hides the plugin editor immediately when the query datasource changes', async () => {
      const initialProps = props(data);
      const { rerender } = render(<QueryEditorRow {...initialProps} />);

      expect(await screen.findByTestId('fake-query-editor')).toHaveTextContent('none');
      const rendersBeforeChange = editorQueryIds.length;

      rerender(
        <QueryEditorRow
          {...initialProps}
          query={{ refId: 'B', datasource: { uid: 'other-ds', type: 'loki' } }}
          queries={[{ refId: 'B', datasource: { uid: 'other-ds', type: 'loki' } }]}
        />
      );

      // The previous plugin editor must not paint against the new query while the next
      // datasource is still loading. `queryByTestId` can miss that paint if a later
      // setState unmounts it in the same RTL flush.
      expect(editorQueryIds.slice(rendersBeforeChange)).toEqual([]);
      expect(screen.queryByTestId('fake-query-editor')).not.toBeInTheDocument();

      expect(await screen.findByTestId('fake-query-editor')).toHaveTextContent('other-ds');
    });

    it('hides the plugin editor immediately when a datasource variable interpolates to a new uid', async () => {
      let interpolatedUid = 'prom-uid';
      mockReplace.mockImplementation((target?: string) => (target === '${ds}' ? interpolatedUid : (target ?? '')));

      const query = { refId: 'B', datasource: { uid: '${ds}', type: 'prometheus' } };
      const initialProps = { ...props(data), query, queries: [query] };
      const { rerender } = render(<QueryEditorRow {...initialProps} />);

      expect(await screen.findByTestId('fake-query-editor')).toHaveTextContent('${ds}');
      const rendersBeforeChange = editorQueryIds.length;

      interpolatedUid = 'loki-uid';
      rerender(<QueryEditorRow {...initialProps} data={{ ...data }} />);

      expect(editorQueryIds.slice(rendersBeforeChange)).toEqual([]);
      expect(screen.queryByTestId('fake-query-editor')).not.toBeInTheDocument();

      expect(await screen.findByTestId('fake-query-editor')).toHaveTextContent('${ds}');
    });

    it('does not keep the previous plugin editor mounted when both instance lookups fail', async () => {
      const onDataSourceLoaded = jest.fn();
      jest.mocked(getDataSourceInstanceSettings).mockImplementation(async (ref) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        return uid === 'gone' ? undefined : mockDS;
      });
      jest.mocked(getDataSourceInstance).mockImplementation(async (uid) => {
        if (uid === 'gone' || uid == null) {
          throw new Error('unavailable');
        }
        return {
          ...mockDS,
          components: { QueryEditor: FakeQueryEditor },
        } as unknown as DataSourceApi;
      });

      const initialProps = { ...props(data), onDataSourceLoaded };
      const { rerender } = render(<QueryEditorRow {...initialProps} />);

      expect(await screen.findByTestId('fake-query-editor')).toBeInTheDocument();
      expect(onDataSourceLoaded).toHaveBeenCalledTimes(1);

      rerender(
        <QueryEditorRow
          {...initialProps}
          query={{ refId: 'B', datasource: { uid: 'gone', type: 'prometheus' } }}
          queries={[{ refId: 'B', datasource: { uid: 'gone', type: 'prometheus' } }]}
        />
      );

      // Wait until the default-instance fallback has also rejected. State is
      // left untouched (same as main on throw), so the row stays mounted but
      // isWaiting hides the stale plugin editor against the new query.
      await waitFor(() => {
        expect(jest.mocked(getDataSourceInstance).mock.calls.some((call) => call[0] == null)).toBe(true);
      });
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 0));
      });

      expect(screen.queryByTestId('fake-query-editor')).not.toBeInTheDocument();
      expect(screen.getByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
      expect(onDataSourceLoaded).toHaveBeenCalledTimes(1);
    });

    it('retries loading after both instance lookups fail when the query datasource changes', async () => {
      jest.mocked(getDataSourceInstanceSettings).mockImplementation(async (ref) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        return uid === 'gone' ? undefined : mockDS;
      });
      jest.mocked(getDataSourceInstance).mockImplementation(async (uid) => {
        if (uid == null) {
          throw new Error('unavailable');
        }
        return {
          ...mockDS,
          components: { QueryEditor: FakeQueryEditor },
        } as unknown as DataSourceApi;
      });

      const initialProps = props(data);
      const { rerender } = render(
        <QueryEditorRow {...initialProps} query={{ refId: 'B', datasource: { uid: 'gone', type: 'prometheus' } }} />
      );

      await waitFor(() => {
        expect(jest.mocked(getDataSourceInstance).mock.calls.some((call) => call[0] == null)).toBe(true);
      });
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 0));
      });

      // First load never produced an instance, so the row stays unmounted
      // (same as main's `if (!datasource) return null`).
      expect(screen.queryByTestId(selectors.components.QueryEditorRows.rows)).not.toBeInTheDocument();
      expect(screen.queryByTestId('fake-query-editor')).not.toBeInTheDocument();

      rerender(
        <QueryEditorRow
          {...initialProps}
          query={{ refId: 'B', datasource: { uid: 'recovered-ds', type: 'prometheus' } }}
          queries={[{ refId: 'B', datasource: { uid: 'recovered-ds', type: 'prometheus' } }]}
        />
      );

      expect(await screen.findByTestId('fake-query-editor')).toBeInTheDocument();
    });
  });

  describe('query editor insertion', () => {
    const data: PanelData = {
      state: LoadingState.Done,
      series: [],
      timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
    };
    let receivedRegistrar: unknown;

    function FakeQueryEditor(editorProps: InternalQueryEditorInsertionPropsV1) {
      receivedRegistrar = editorProps.unstable_queryEditorInsertionV1;
      return <div data-testid="fake-query-editor" />;
    }

    function resolveDatasourceAs(type: string) {
      mockGet.mockImplementation(() =>
        Promise.resolve({ ...mockDS, type, components: { QueryEditor: FakeQueryEditor } })
      );
    }

    beforeEach(() => {
      receivedRegistrar = undefined;
    });

    afterEach(() => {
      mockGet.mockImplementation((..._args: unknown[]) => Promise.resolve(mockDS));
    });

    it('hands the registrar to a Prometheus query editor', async () => {
      resolveDatasourceAs('prometheus');
      const registrar = { register: jest.fn() };

      render(<QueryEditorRow {...props(data)} queryEditorInsertion={registrar} />);

      expect(await screen.findByTestId('fake-query-editor')).toBeInTheDocument();
      expect(receivedRegistrar).toBe(registrar);
    });

    it('keeps the registrar from editors of other datasources', async () => {
      resolveDatasourceAs('loki');

      render(<QueryEditorRow {...props(data)} queryEditorInsertion={{ register: jest.fn() }} />);

      expect(await screen.findByTestId('fake-query-editor')).toBeInTheDocument();
      expect(receivedRegistrar).toBeUndefined();
    });
  });

  describe('Query Library Integration', () => {
    let testData: PanelData;
    let mockOnExitEdit: jest.MockedFunction<() => void>;

    beforeEach(() => {
      jest.clearAllMocks();
      mockQueryLibraryContext.renderQueryLibraryEditingHeader.mockReturnValue(null);
      mockOnExitEdit = jest.fn();

      // Standard test data for QueryEditorRow
      testData = {
        series: [],
        timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
        state: LoadingState.Done,
      };
    });

    it('should render query library editing header when editSavedQueryRef is provided', async () => {
      render(
        <QueryEditorRow {...props(testData)} editSavedQueryRef="test-ref" onExitQueryLibraryEdit={mockOnExitEdit} />
      );

      // Wait for async datasource loading and component rendering
      await waitFor(() => {
        expect(mockQueryLibraryContext.renderQueryLibraryEditingHeader).toHaveBeenCalledWith(
          expect.objectContaining({ refId: 'B' }),
          undefined, // app
          'test-ref', // editSavedQueryRef
          expect.any(Function), // onCancelEdit
          expect.any(Function), // onUpdateSuccess
          expect.any(Function), // onSelectQuery
          'edit' // mode
        );
      });
    });

    it('routes both cancelling and saving to the single exit callback', async () => {
      render(
        <QueryEditorRow {...props(testData)} editSavedQueryRef="test-ref" onExitQueryLibraryEdit={mockOnExitEdit} />
      );

      await waitFor(() => {
        expect(mockQueryLibraryContext.renderQueryLibraryEditingHeader).toHaveBeenCalled();
      });

      const [, , , onCancelEdit, onUpdateSuccess] =
        mockQueryLibraryContext.renderQueryLibraryEditingHeader.mock.calls[0];

      onUpdateSuccess();
      expect(mockOnExitEdit).toHaveBeenCalledTimes(1);

      onCancelEdit();
      expect(mockOnExitEdit).toHaveBeenCalledTimes(2);

      // The cancelled event now comes from the editing header, which dispatches it through the Query
      // Library context so it picks up the app/is_v2 stamping this raw call was missing.
      expect(mockReportInteraction).not.toHaveBeenCalledWith(
        'query_library-update_query_from_explore_cancelled',
        expect.anything()
      );
    });

    it('should render the add-mode header when addingSavedQuery is set without an editSavedQueryRef', async () => {
      const mockOnCancelAdd = jest.fn();
      render(<QueryEditorRow {...props(testData)} addingSavedQuery={true} onCancelAddSavedQuery={mockOnCancelAdd} />);

      await waitFor(() => {
        expect(mockQueryLibraryContext.renderQueryLibraryEditingHeader).toHaveBeenCalledWith(
          expect.objectContaining({ refId: 'B' }),
          undefined, // app
          undefined, // editSavedQueryRef (none for a brand-new query)
          mockOnCancelAdd, // onCancelEdit → exits add mode
          expect.any(Function), // onUpdateSuccess
          expect.any(Function), // onSelectQuery
          'add' // mode
        );
      });
    });

    it('should not render query library editing header when editSavedQueryRef is not provided', async () => {
      render(<QueryEditorRow {...props(testData)} />);

      await waitFor(() => {
        expect(screen.getByTestId(selectors.components.QueryEditorRows.rows)).toBeInTheDocument();
      });

      expect(mockQueryLibraryContext.renderQueryLibraryEditingHeader).not.toHaveBeenCalled();
    });

    it('should not render saved queries buttons when app is unified alerting', async () => {
      render(<QueryEditorRow {...props(testData)} app={CoreApp.UnifiedAlerting} />);

      await waitFor(() => {
        expect(screen.queryByText('Saved queries')).not.toBeInTheDocument();
      });
    });

    it('should not render saved queries buttons when query is an expression query', async () => {
      const expressionQuery = {
        refId: 'B',
        datasource: {
          uid: ExpressionDatasourceUID,
          type: '__expr__',
        },
      };

      const expressionProps = {
        ...props(testData),
        query: expressionQuery,
        queries: [expressionQuery],
      };

      render(<QueryEditorRow {...expressionProps} />);

      await waitFor(() => {
        expect(screen.queryByText('Save query')).not.toBeInTheDocument();
        expect(screen.queryByText('Replace with saved query')).not.toBeInTheDocument();
      });
    });
  });
});

describe('QueryEditorRow analytics', () => {
  const data: PanelData = {
    state: LoadingState.Done,
    series: [],
    timeRange: { from: dateTime(), to: dateTime(), raw: { from: 'now-1d', to: 'now' } },
  };

  function EditingQueryEditor({ query, onChange }: { query: DataQuery; onChange: (query: DataQuery) => void }) {
    return (
      <>
        <button onClick={() => onChange({ ...query, hide: false, datasource: { uid: 'edited' } })}>Edit query</button>
        <button onClick={() => onChange({ ...query })}>Echo query</button>
      </>
    );
  }

  function renderRow(overrides: Partial<Props<DataQuery>> = {}) {
    const onQueryEdited = jest.fn();
    const onChange = jest.fn();
    render(
      <QueryEditorRow
        dataSource={mockDS}
        query={{ refId: 'B' }}
        queries={[{ refId: 'B' }]}
        data={data}
        id="test"
        index={0}
        onAddQuery={jest.fn()}
        onRunQuery={jest.fn()}
        onChange={onChange}
        onRemoveQuery={jest.fn()}
        onReplace={jest.fn()}
        onQueryEdited={onQueryEdited}
        range={data.timeRange}
        {...overrides}
      />
    );
    return { onQueryEdited, onChange };
  }

  beforeEach(() => {
    mockReportInteraction.mockClear();
    mockGet.mockImplementation((..._args: unknown[]) =>
      Promise.resolve({ ...mockDS, components: { QueryEditor: EditingQueryEditor } })
    );
  });

  afterEach(() => {
    mockGet.mockImplementation((..._args: unknown[]) => Promise.resolve(mockDS));
  });

  it('reports an edit from the data source query editor', async () => {
    const { onQueryEdited, onChange } = renderRow();

    fireEvent.click(await screen.findByRole('button', { name: 'Edit query' }));

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onQueryEdited).toHaveBeenCalledTimes(1);
  });

  it('does not report an editor that sends back the query it was given', async () => {
    const { onQueryEdited, onChange } = renderRow();

    fireEvent.click(await screen.findByRole('button', { name: 'Echo query' }));

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onQueryEdited).not.toHaveBeenCalled();
  });

  it('does not report hiding a query as an edit', async () => {
    const { onQueryEdited, onChange } = renderRow();
    await screen.findByRole('button', { name: 'Edit query' });

    await userEvent.click(screen.getByTestId(selectors.components.QueryEditorRow.actionButton('Hide response')));

    expect(onChange).toHaveBeenCalledWith({ refId: 'B', hide: true });
    expect(onQueryEdited).not.toHaveBeenCalled();
  });

  it('reports a query hidden in the panel editor as a classic editor action', async () => {
    renderRow();
    await screen.findByRole('button', { name: 'Edit query' });

    await userEvent.click(screen.getByTestId(selectors.components.QueryEditorRow.actionButton('Hide response')));

    expect(mockReportInteraction).toHaveBeenCalledWith(
      'grafana_panel_edit_next_interaction',
      { action: 'toggle_hide', item_type: 'query', source: 'content_header', editor: 'classic' },
      undefined
    );
  });

  it('keeps the action silent outside the panel editor', async () => {
    renderRow({ app: CoreApp.Explore });
    await screen.findByRole('button', { name: 'Edit query' });

    await userEvent.click(screen.getByTestId(selectors.components.QueryEditorRow.actionButton('Hide response')));

    expect(mockReportInteraction).toHaveBeenCalledWith(
      'grafana_panel_edit_next_interaction',
      { action: 'toggle_hide', item_type: 'query', source: 'content_header', editor: 'classic' },
      { silent: true }
    );
  });
});
