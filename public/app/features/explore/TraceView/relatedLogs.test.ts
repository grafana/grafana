import { renderHook, waitFor } from '@testing-library/react';
import { Observable, of } from 'rxjs';

import {
  createDataFrame,
  DataFrameType,
  type DataQueryRequest,
  type DataSourceApi,
  FieldType,
  type QueryResultMeta,
} from '@grafana/data';
import { type TraceToLogsOptionsV2 } from '@grafana/o11y-ds-frontend';
import { getDataSourceInstance, setTemplateSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { type LokiQuery } from 'app/features/loki-helpers/types';
import { TemplateSrv } from 'app/features/templating/template_srv';

import { type Trace, type TraceSpan } from './components/types/trace';
import { getRelatedLogsSummary, useRelatedLogs } from './relatedLogs';

jest.mock('@grafana/runtime', () => ({ ...jest.requireActual('@grafana/runtime'), getDataSourceInstance: jest.fn() }));

const T = '0af7651916cd43dd8448eb211c80319c';
const IDS = `trace_id="${T}" or traceID="${T}" or traceId="${T}" or TraceID="${T}" or TraceId="${T}" or otel_trace_id="${T}"`;
const options = { datasourceUid: 'logs', tags: [{ key: 'service.name' }], customQuery: false };

const span = (spanID: string, service: string) =>
  ({
    spanID,
    traceID: T,
    tags: [],
    process: { serviceName: service, tags: [{ key: 'service.name', value: service }] },
  }) as unknown as TraceSpan;
const loki = { uid: 'logs', type: 'loki' } as never;
const elasticsearch = { uid: 'logs', type: 'elasticsearch' } as never;
const trace = (spans: TraceSpan[]) => ({ traceID: T, spans, startTime: 1e15, duration: 1e6 }) as unknown as Trace;

function mockLogs(
  respond: (expr: string) => { rows: Array<Partial<Record<string, string>>>; meta?: QueryResultMeta } | null
) {
  const requests: Array<Array<[string, string, number | undefined]>> = [];
  const runQuery = ({ targets }: DataQueryRequest<LokiQuery & { query?: string }>) => {
    requests.push(targets.map(({ refId, expr, query, maxLines }) => [refId, expr ?? query, maxLines]));
    const responses = targets.map(({ refId, expr, query }) => ({ refId, response: respond(expr ?? query) }));
    const frames = responses.flatMap(({ refId, response }) =>
      response
        ? createDataFrame({
            refId,
            meta: { type: DataFrameType.LogLines, ...response.meta },
            fields: [
              { name: 'labels', type: FieldType.other, values: response.rows },
              { name: 'timestamp', type: FieldType.time, values: response.rows.map(() => 1e12) },
              { name: 'body', type: FieldType.string, values: response.rows.map((row) => row.line) },
            ],
          })
        : []
    );
    return of({ data: frames, errors: responses.flatMap(({ refId, response }) => (response ? [] : { refId })) });
  };
  jest.mocked(getDataSourceInstance).mockResolvedValue({ query: runQuery } as unknown as DataSourceApi);
  return requests;
}

const renderRelatedLogs = (spans: TraceSpan[], settings = loki, traceToLogsOptions: TraceToLogsOptionsV2 = options) =>
  renderHook((props) => useRelatedLogs(true, props.trace, settings, traceToLogsOptions), {
    initialProps: { trace: trace(spans) },
  });

describe('useRelatedLogs', () => {
  beforeAll(() => setTemplateSrv(new TemplateSrv()));
  beforeEach(() => setTestFlags({ [FlagKeys.GrafanaDynamicTraceToLogs]: true }));
  afterEach(() => setTestFlags({}));

  it('searches every service in batched requests and links verified logs to their spans', async () => {
    const requests = mockLogs((expr) =>
      expr.startsWith('{service_name="frontend"} | logfmt')
        ? {
            rows: [
              { trace_id: T, span_id: 'a1', detected_level: 'error', line: 'retrying' },
              { trace_id: T, span_id: 'A1', level: 'info', line: 'done' },
              { trace_id: 'other', span_id: 'a1', level: 'error', line: 'other trace' },
            ],
          }
        : { rows: expr.includes('|=') && expr.includes('checkout') ? [{ line: `order ${T} placed` }] : [] }
    );
    const spans = [span('a1', 'frontend'), span('a2', 'frontend'), span('b1', 'checkout')];

    const { result } = renderRelatedLogs(spans);

    await waitFor(() => expect(result.current?.status).toBe('done'));
    expect(requests).toEqual([
      [
        ['0', `{service_name="frontend"} | logfmt | json | drop __error__ | ${IDS}`, 1000],
        ['1', `{service_name="checkout"} | logfmt | json | drop __error__ | ${IDS}`, 1000],
      ],
      [
        ['0', `{job=~"(.*/)?(checkout)"} | logfmt | json | drop __error__ | ${IDS}`, 1000],
        ['1', `{service_name="checkout"} |= "${T}"`, 1000],
      ],
    ]);
    const relatedLogs = result.current!;
    expect([...relatedLogs.spans].map(([id, { count, errorCount }]) => [id, count, errorCount])).toEqual([
      ['a1', 2, 1],
    ]);
    expect([...relatedLogs.incomplete]).toEqual(['b1']);
    expect(getRelatedLogsSummary(trace(spans), relatedLogs)).toBe(
      '1 span has error logs; 1 is not marked as an error. 1 related log has no matching span ID. Some spans may have more related logs than shown.'
    );
    expect(relatedLogs.getSpanQuery(spans[0], relatedLogs.spans.get('a1')?.refId)).toEqual({
      expr: `{service_name="frontend"} | logfmt | json | drop __error__ | trace_id="${T}" | span_id="a1"`,
      refId: 't2l:default:trace_id',
      datasource: { type: 'loki', uid: 'logs' },
    });
  });

  it('shows truncated results as lower bounds and failed services as incomplete rather than empty', async () => {
    mockLogs((query) =>
      query.includes('frontend') ? { rows: [{ trace_id: T, span_id: 'a1', line: 'kept' }], meta: { limit: 1 } } : null
    );
    const spans = [span('a1', 'frontend'), span('b1', 'checkout')];

    const { result } = renderRelatedLogs(spans, elasticsearch, { ...options, filterByTraceID: true });

    await waitFor(() => expect(result.current?.status).toBe('done'));
    expect(result.current?.spans.get('a1')).toMatchObject({ count: 1, partial: true });
    expect([...result.current!.incomplete]).toEqual(['a1', 'b1']);
  });

  it('cancels the lookup of the previous trace when the trace changes', async () => {
    const cancel = jest.fn();
    const query = jest.fn(() => new Observable(() => cancel));
    jest.mocked(getDataSourceInstance).mockResolvedValue({ query } as unknown as DataSourceApi);
    const { result, rerender } = renderRelatedLogs([span('a1', 'frontend')]);
    await waitFor(() => expect(query).toHaveBeenCalledTimes(1));

    mockLogs(() => ({ rows: [{ trace_id: T, span_id: 'b1', line: 'new trace' }] }));
    rerender({ trace: trace([span('b1', 'checkout')]) });

    await waitFor(() => expect(result.current?.spans.get('b1')?.count).toBe(1));
    expect(cancel).toHaveBeenCalledTimes(1);
  });
});
