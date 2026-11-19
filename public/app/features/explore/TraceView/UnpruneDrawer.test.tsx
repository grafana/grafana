import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { NEVER, Subject, of, throwError } from 'rxjs';

import { createDataFrame, type DataQuery, type DataQueryResponse, type DataSourceApi } from '@grafana/data';
import { mockTimeRange } from '@grafana/plugin-ui/test';

import { UnpruneDrawer, buildUnpruneQuery } from './UnpruneDrawer';
import { type UnpruneTarget } from './components/utils/summary-span';

jest.mock('./TraceView', () => ({
  TraceView: ({ traceProp }: { traceProp: { spans: unknown[] } }) => (
    <div data-testid="trace-view">{traceProp.spans.length} spans</div>
  ),
}));

const timeRange = mockTimeRange();

const traceFrame = createDataFrame({
  fields: [
    { name: 'traceID', values: ['trace-1', 'trace-1'] },
    { name: 'spanID', values: ['span-1', 'span-2'] },
    { name: 'parentSpanID', values: [undefined, 'span-1'] },
    { name: 'operationName', values: ['parent', 'child'] },
    { name: 'serviceName', values: ['svc', 'svc'] },
    { name: 'startTime', values: [1585244579835.187, 1585244579835.341] },
    { name: 'duration', values: [1.098, 0.921] },
  ],
  meta: { preferredVisualisationType: 'trace' },
});

const defaultTarget: UnpruneTarget = {
  summarySpanId: 'summary-1',
  summaryName: 'check-scope',
  spanCount: 10,
  parentSpanId: 'span-1',
  parentService: 'svc',
  parentOperation: 'parent',
};

function setup(query: jest.Mock, onClose = jest.fn(), target: UnpruneTarget = defaultTarget) {
  const datasource = { query } as unknown as DataSourceApi<DataQuery>;
  const result = render(
    <UnpruneDrawer
      traceId="trace-1"
      target={target}
      datasource={datasource}
      timeRange={timeRange}
      splitOpenFn={jest.fn()}
      onClose={onClose}
    />
  );
  return { ...result, onClose };
}

describe('buildUnpruneQuery', () => {
  it('builds an explicit non-pruned descendant query', () => {
    expect(buildUnpruneQuery('trace-1', 'span-1')).toEqual({
      refId: 'unprune',
      queryType: 'traceId',
      query: 'trace-1',
      spanPruning: false,
      filterQuery: '{ span:id = "span-1" }',
      keepHierarchy: false,
      matchDepth: -1,
    });
  });
});

describe('UnpruneDrawer', () => {
  it('queries the datasource once with the unprune query and time range', () => {
    const query = jest.fn().mockReturnValue(NEVER);
    setup(query);

    expect(query).toHaveBeenCalledTimes(1);
    const request = query.mock.calls[0][0];
    expect(request.targets).toEqual([buildUnpruneQuery('trace-1', 'span-1')]);
    expect(request.range).toBe(timeRange);
  });

  it('renders the trace on success', async () => {
    setup(jest.fn().mockReturnValue(of({ data: [traceFrame] })));

    expect(await screen.findByTestId('trace-view')).toBeInTheDocument();
    expect(screen.getByText('10 × check-scope')).toBeInTheDocument();
    expect(screen.getByText('Showing all spans under svc · parent')).toBeInTheDocument();
  });

  it('falls back to the summary name when there is no span count', () => {
    setup(jest.fn().mockReturnValue(NEVER), jest.fn(), { ...defaultTarget, spanCount: undefined });

    expect(screen.getByText('check-scope')).toBeInTheDocument();
  });

  it('shows the error message from an error response and stops loading before the stream completes', async () => {
    const subject = new Subject<DataQueryResponse>();
    setup(jest.fn().mockReturnValue(subject));
    expect(screen.getByTestId('Spinner')).toBeInTheDocument();

    act(() => subject.next({ data: [], error: { message: 'boom' } }));

    expect(await screen.findByText('boom')).toBeInTheDocument();
    expect(screen.queryByTestId('trace-view')).not.toBeInTheDocument();
    expect(screen.queryByTestId('Spinner')).not.toBeInTheDocument();
  });

  it('shows the message from a plain-object fetch error', async () => {
    setup(jest.fn().mockReturnValue(throwError(() => ({ status: 502, data: { message: 'bad gateway' } }))));

    expect(await screen.findByText('bad gateway')).toBeInTheDocument();
  });

  it('shows a message when the query completes without data', async () => {
    setup(jest.fn().mockReturnValue(of()));

    expect(await screen.findByText('No spans returned for this summary.')).toBeInTheDocument();
  });

  it('calls onClose when the drawer is closed', async () => {
    const { onClose } = setup(jest.fn().mockReturnValue(NEVER));

    await userEvent.click(screen.getByRole('button', { name: /close/i }));

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('unsubscribes on unmount', () => {
    const subject = new Subject<DataQueryResponse>();
    const { unmount } = setup(jest.fn().mockReturnValue(subject));
    expect(subject.observed).toBe(true);

    unmount();

    expect(subject.observed).toBe(false);
  });
});
