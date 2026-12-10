import { render, screen } from '@testing-library/react';

import { dateTime, LogLevel, type PluginExtensionLink } from '@grafana/data';
import { setPluginLinksHook } from '@grafana/runtime';

import { RelatedLogsContext, type TraceRelatedLogs } from '../../../relatedLogs';
import { type TraceSpan } from '../../types/trace';

import { RelatedLogs } from './RelatedLogs';

const query = { refId: 't2l:default:trace_id', expr: '{service_name="frontend"} |= "a1"' };
const row = { key: '1', timeMs: 0, level: LogLevel.critical, message: 'disk full' };
const relatedLogs: TraceRelatedLogs = {
  status: 'done',
  spans: new Map([['a1', { count: 2, errorCount: 1, partial: true, rows: [row] }]]),
  incomplete: new Set(['b1']),
  unassignedCount: 0,
  timeRange: { from: dateTime(0), to: dateTime(60000), raw: { from: 'now-1h', to: 'now' } },
  getSpanQuery: (span) => (span.spanID === 'a1' ? query : undefined),
};
const drilldownLink = { pluginId: 'grafana-lokiexplore-app', path: '/a/grafana-lokiexplore-app/explore' };
const usePluginLinks = jest.fn(() => ({ isLoading: false, links: [drilldownLink as PluginExtensionLink] }));

const renderSection = (spanID: string) =>
  render(
    <RelatedLogsContext.Provider value={relatedLogs}>
      <RelatedLogs span={{ spanID } as TraceSpan} timeZone="utc" setRedrawListView={jest.fn()} />
    </RelatedLogsContext.Provider>
  );

describe('RelatedLogs', () => {
  beforeAll(() => setPluginLinksHook(usePluginLinks));

  it('previews the span logs as a lower bound and opens the span query in Logs Drilldown', () => {
    renderSection('a1');

    expect(screen.getByText('2+ related logs, 1 with error severity')).toBeInTheDocument();
    expect(screen.getByRole('listitem')).toHaveTextContent('00:00:00.000CRITdisk full');
    expect(screen.getByText('Showing 1 of 2+ related logs.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open in Logs Drilldown' })).toHaveAttribute('href', drilldownLink.path);
    expect(usePluginLinks).toHaveBeenLastCalledWith(
      expect.objectContaining({ context: { targets: [query], timeRange: relatedLogs.timeRange.raw, timeZone: 'utc' } })
    );
  });

  it('does not report a definitive zero for a span whose logs could not all be loaded or linked', () => {
    renderSection('b1');

    expect(
      screen.getByText('No related logs found for this span, but some logs could not be loaded or linked to a span.')
    ).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Open in Logs Drilldown' })).not.toBeInTheDocument();
  });
});
