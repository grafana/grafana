import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Provider } from 'react-redux';
import { of } from 'rxjs';

import { createDataFrame, type DataFrame, type DataSourceApi, FieldType } from '@grafana/data';
import { mockTimeRange } from '@grafana/plugin-ui/test';
import { reportInteraction } from '@grafana/runtime';

import { configureStore } from '../../../store/configureStore';
import { initialExploreState } from '../state/main';
import { makeExplorePaneState } from '../state/utils';

// TODO: rebase after https://github.com/grafana/grafana/pull/105711, as this is already fixed
// eslint-disable-next-line no-restricted-imports
import { frameError, frameOld } from './TraceView.test';
import { TraceViewContainer } from './TraceViewContainer';

jest.mock('@grafana/runtime', () => {
  return {
    ...jest.requireActual('@grafana/runtime'),
    reportInteraction: jest.fn(),
    usePluginLinks: jest.fn().mockReturnValue({ isLoading: false, links: [] }),
    useAppPluginInstalled: jest.fn().mockReturnValue({ loading: false, error: undefined, value: false }),
    useDataSourceInstanceSettings: jest.fn().mockReturnValue({ isLoading: false, settings: undefined }),
  };
});

jest.mock('./components/TracePageHeader/SpanGraph/render-into-canvas', () => ({
  ...jest.requireActual('./components/TracePageHeader/SpanGraph/render-into-canvas'),
  __esModule: true,
  default: jest.fn(),
}));

const TRACE_ID = '1ed38015486087ca';
const ROOT_SPAN_ID = 'a1b2c3d4e5f60718';

const summaryFrame = createDataFrame({
  fields: [
    { name: 'traceID', type: FieldType.string, values: [TRACE_ID, TRACE_ID] },
    { name: 'spanID', type: FieldType.string, values: [ROOT_SPAN_ID, 'ffffffffffffff01'] },
    { name: 'parentSpanID', type: FieldType.string, values: [undefined, ROOT_SPAN_ID] },
    { name: 'operationName', type: FieldType.string, values: ['HTTP GET - root', 'db.query'] },
    { name: 'serviceName', type: FieldType.string, values: ['loki-all', 'loki-all'] },
    { name: 'startTime', type: FieldType.number, values: [1585244579835.187, 1585244579835.341] },
    { name: 'duration', type: FieldType.number, values: [1.098, 0.921] },
    {
      name: 'tags',
      type: FieldType.other,
      values: [
        [{ key: 'span.kind', value: 'server' }],
        [
          { key: 'aggregation.is_summary', value: true },
          { key: 'aggregation.span_count', value: 4 },
        ],
      ],
    },
  ],
  meta: { preferredVisualisationType: 'trace' },
});

function createTempoDatasource(frame: DataFrame) {
  const query = jest.fn(() => of({ data: [frame] }));
  const datasource = { type: 'tempo', uid: 'tempo-uid', name: 'Tempo', query } as unknown as DataSourceApi;
  return { datasource, query };
}

function renderTraceViewContainer(frames: DataFrame[] = [frameOld], datasourceInstance: DataSourceApi | null = null) {
  const initialState = {
    explore: {
      ...initialExploreState,
      panes: {
        left: makeExplorePaneState({
          initialized: true,
          datasourceInstance,
        }),
      },
    },
  };

  const store = configureStore(initialState);

  const { container, baseElement } = render(
    <Provider store={store}>
      <TraceViewContainer exploreId="left" dataFrames={frames} splitOpenFn={() => {}} timeRange={mockTimeRange()} />
    </Provider>
  );
  return {
    header: container.children[0],
    timeline: container.children[1],
    container,
    baseElement,
  };
}

describe('TraceViewContainer', () => {
  let user: ReturnType<typeof userEvent.setup>;

  beforeEach(() => {
    user = userEvent.setup();
  });

  it('toggles children visibility', async () => {
    renderTraceViewContainer();
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(3);
    await user.click(screen.getAllByText('', { selector: 'span[data-testid="SpanTreeOffset--indentGuide"]' })[0]);
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(1);

    await user.click(screen.getAllByText('', { selector: 'span[data-testid="SpanTreeOffset--indentGuide"]' })[0]);
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(3);
  });

  it('toggles collapses and expands one level of spans', async () => {
    renderTraceViewContainer();
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(3);
    await user.click(screen.getByLabelText('Collapse +1'));
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(2);
    await user.click(screen.getByLabelText('Expand +1'));
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(3);
  });

  it('toggles collapses and expands all levels', async () => {
    renderTraceViewContainer();
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(3);
    await user.click(screen.getByLabelText('Collapse all'));
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(1);
    await user.click(screen.getByLabelText('Expand all'));
    expect(screen.queryAllByText('', { selector: 'div[data-testid="span-view"]' }).length).toBe(3);
  });

  it('renders next/prev result buttons', async () => {
    renderTraceViewContainer();

    const nextResultButton = screen.getByRole('button', { name: 'Next result button' });
    const prevResultButton = screen.getByRole('button', { name: 'Prev result button' });

    // Buttons should be disabled when there are no filters applied
    expect(nextResultButton).toBeDisabled();
    expect(prevResultButton).toBeDisabled();
    expect(nextResultButton.getAttribute('tabindex')).toBe('-1');
    expect(prevResultButton.getAttribute('tabindex')).toBe('-1');
  });

  it('opens the banner span detail when Go to span is clicked', async () => {
    renderTraceViewContainer([frameError]);
    expect(screen.queryByText(/Span attributes/)).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Go to span' }));

    expect(screen.getByText(/Span attributes/)).toBeInTheDocument();
  });

  it('renders show all spans switch', async () => {
    renderTraceViewContainer();

    // Find the show all spans switch in the search bar
    const matchesSwitch = await screen.findByRole('switch', { name: 'Show all spans' });
    expect(matchesSwitch).toBeInTheDocument();
    // Switch should be checked (showing all spans) and disabled by default (no filters)
    expect(matchesSwitch).toBeChecked();
    expect(matchesSwitch).toBeDisabled();
  });

  describe('unprune', () => {
    async function expandSummarySpan() {
      const rows = screen.getAllByText('', { selector: 'div[data-testid="span-view"]' });
      await user.click(rows[1]);
    }

    it('opens the unprune drawer for a summary span on a Tempo datasource', async () => {
      const { datasource, query } = createTempoDatasource(summaryFrame);
      renderTraceViewContainer([summaryFrame], datasource);

      await expandSummarySpan();
      await user.click(screen.getByRole('button', { name: 'Show 4 spans' }));

      expect(await screen.findByText('4 × db.query')).toBeInTheDocument();
      expect(screen.getByText('Showing all spans under loki-all · HTTP GET - root')).toBeInTheDocument();
      expect(reportInteraction).toHaveBeenCalledWith(
        'grafana_traces_summary_span_unprune_clicked',
        expect.objectContaining({ datasourceType: 'tempo' })
      );
      expect(query).toHaveBeenCalledTimes(1);
      const request = (query.mock.calls[0] as unknown as [{ targets: unknown[] }])[0];
      expect(request.targets[0]).toMatchObject({
        queryType: 'traceId',
        query: TRACE_ID,
        spanPruning: false,
        filterQuery: `{ span:id = "${ROOT_SPAN_ID}" }`,
        keepHierarchy: false,
        matchDepth: -1,
      });
    });

    it('removes the drawer when it is closed', async () => {
      const { datasource } = createTempoDatasource(summaryFrame);
      renderTraceViewContainer([summaryFrame], datasource);

      await expandSummarySpan();
      await user.click(screen.getByRole('button', { name: 'Show 4 spans' }));
      expect(await screen.findByText('4 × db.query')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /close/i }));
      expect(screen.queryByText('4 × db.query')).not.toBeInTheDocument();
    });

    it('does not show the unprune button without a datasource', async () => {
      renderTraceViewContainer([summaryFrame]);

      await expandSummarySpan();

      expect(screen.getByText('(summary)')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Show 4 spans' })).not.toBeInTheDocument();
    });

    describe('prune status reported by Tempo', () => {
      const withPruneStatus = (pruneStatus: string): DataFrame => ({
        ...summaryFrame,
        meta: { ...summaryFrame.meta, custom: { pruneStatus } },
      });

      it('hides the unprune button when the trace was pruned before it reached Tempo', async () => {
        const frame = withPruneStatus('PRUNED_ON_WRITE');
        const { datasource } = createTempoDatasource(frame);
        renderTraceViewContainer([frame], datasource);

        await expandSummarySpan();

        expect(screen.getByText('(summary)')).toBeInTheDocument();
        expect(screen.queryByRole('button', { name: 'Show 4 spans' })).not.toBeInTheDocument();
      });

      it('keeps the unprune button when Tempo pruned the trace while serving the request', async () => {
        const frame = withPruneStatus('PRUNED_ON_READ');
        const { datasource } = createTempoDatasource(frame);
        renderTraceViewContainer([frame], datasource);

        await expandSummarySpan();

        expect(screen.getByRole('button', { name: 'Show 4 spans' })).toBeInTheDocument();
      });
    });

    it('does not show the unprune button for a non-Tempo datasource', async () => {
      const datasource = {
        type: 'jaeger',
        uid: 'jaeger-uid',
        name: 'Jaeger',
        query: jest.fn(),
      } as unknown as DataSourceApi;
      renderTraceViewContainer([summaryFrame], datasource);

      await expandSummarySpan();

      expect(screen.getByText('(summary)')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Show 4 spans' })).not.toBeInTheDocument();
    });
  });
});
