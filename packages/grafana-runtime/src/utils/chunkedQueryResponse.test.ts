import { firstValueFrom, from, Subject } from 'rxjs';
import { toArray } from 'rxjs/operators';

import { type DataFrameJSON, type DataQueryResponse, FieldType, LoadingState } from '@grafana/data';

import { type FetchResponse } from '../services';

import { CHUNKED_QUERY_FLUSH_INTERVAL_MS, toChunkedDataQueryResponse } from './chunkedQueryResponse';

const encoder = new TextEncoder();

function response(
  data: string | undefined,
  overrides: Partial<FetchResponse<Uint8Array | undefined>> & { contentType?: string } = {}
): FetchResponse<Uint8Array | undefined> {
  const { contentType = 'text/jsonl', ...rest } = overrides;
  return {
    data: data === undefined ? undefined : encoder.encode(data),
    status: 200,
    statusText: 'OK',
    ok: true,
    headers: new Headers({ 'content-type': contentType }),
    redirected: false,
    type: 'basic',
    url: '/query',
    config: { url: '/query' },
    ...rest,
  };
}

const schema: DataFrameJSON['schema'] = { fields: [{ name: 'value', type: FieldType.number }] };

function line(event: object): string {
  return JSON.stringify(event) + '\n';
}

function frameEvent(refId: string, values: Array<number | null>, extra: object = {}) {
  return line({ refId, frame: { schema, data: { values: [values] } }, ...extra });
}

async function collect(lines: string[]): Promise<DataQueryResponse[]> {
  return firstValueFrom(toChunkedDataQueryResponse(from(lines.map((l) => response(l)))).pipe(toArray()));
}

describe('toChunkedDataQueryResponse', () => {
  describe('line buffering', () => {
    it('emits a streaming packet once a line split across network chunks is complete', async () => {
      const event = frameEvent('A', [42], { frameId: '0' });
      const splitAt = 13;

      const responses = await collect([event.slice(0, splitAt), event.slice(splitAt)]);

      expect(responses).toHaveLength(2);
      expect(responses[0]).toMatchObject({ key: 'chunked-query-A', state: LoadingState.Streaming });
      expect(responses[0].data).toHaveLength(1);
      expect(responses[0].data[0].refId).toBe('A');
      expect(responses[0].data[0].fields[0].values).toEqual([42]);
      expect(responses[1]).toEqual({ key: 'chunked-query-complete', data: [], state: LoadingState.Done });
    });

    it('splits a multi-byte character that spans two network chunks without corrupting it', async () => {
      const event = line({ refId: 'A', frame: { schema: { fields: [{ name: 'naïve ☃', type: FieldType.number }] } } });
      const bytes = encoder.encode(event);
      const snowman = bytes.indexOf(0xe2);

      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(
          from([
            response(undefined, { data: bytes.slice(0, snowman + 1) }),
            response(undefined, { data: bytes.slice(snowman + 1) }),
          ])
        ).pipe(toArray())
      );

      expect(responses[0].data[0].fields[0].name).toBe('naïve ☃');
    });

    it('emits one packet per refId when a single network chunk carries several events', async () => {
      const responses = await collect([frameEvent('A', [1]) + frameEvent('B', [2])]);

      expect(responses.map((r) => r.key)).toEqual(['chunked-query-A', 'chunked-query-B', 'chunked-query-complete']);
      expect(responses[1].data[0].fields[0].values).toEqual([2]);
    });

    it('fails when the stream ends with an incomplete JSONL event', async () => {
      await expect(collect(['{"refId":"A"'])).rejects.toThrow('incomplete JSONL event');
    });

    it('fails with the reason when a line is not valid JSON', async () => {
      await expect(collect(['{"refId" "A"}\n'])).rejects.toThrow('Invalid JSONL event in chunked datasource query');
    });

    it('keeps query order when a later query streams first', async () => {
      const queries = [{ refId: 'A' }, { refId: 'B' }];
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(from([response(frameEvent('B', [2]) + frameEvent('A', [1]))]), queries).pipe(
          toArray()
        )
      );

      expect(responses.map((r) => r.key)).toEqual(['chunked-query-A', 'chunked-query-B', 'chunked-query-complete']);
    });

    it('announces earlier queries before the data of a later query', async () => {
      const queries = [{ refId: 'A' }, { refId: 'B' }];
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(from([response(frameEvent('B', [2]))]), queries).pipe(toArray())
      );

      expect(responses.map((r) => r.key)).toEqual(['chunked-query-A', 'chunked-query-B', 'chunked-query-complete']);
      expect(responses[0].data).toEqual([]);
    });

    it('fails when an event has no refId and is not a Status', async () => {
      await expect(collect(['{"frame":{}}\n'])).rejects.toThrow('event is missing refId');
    });
  });

  describe('continuation chunks', () => {
    it('appends data-only chunks of the same frame to the frame it started', async () => {
      const responses = await collect([
        frameEvent('A', [1, 2], { frameId: '0' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[3, 4]] } } }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[5]] } } }),
      ]);

      const packets = responses.filter((r) => r.key === 'chunked-query-A');
      const last = packets[packets.length - 1];
      expect(last.data).toHaveLength(1);
      expect(last.data[0].fields[0].values).toEqual([1, 2, 3, 4, 5]);
      expect(last.data[0].length).toBe(5);
    });

    it('decodes entities in a continuation with the schema of the first chunk', async () => {
      const responses = await collect([
        frameEvent('A', [1], { frameId: '0' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[null, 7]], entities: [{ NaN: [0] }] } } }),
      ]);

      const last = responses.filter((r) => r.key === 'chunked-query-A').pop()!;
      expect(last.data[0].fields[0].values).toEqual([1, NaN, 7]);
    });

    it('keeps frames with different frame IDs of one refId as separate frames in one packet', async () => {
      const responses = await collect([
        frameEvent('A', [1], { frameId: '0' }),
        frameEvent('A', [10], { frameId: '1' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } }),
      ]);

      const last = responses.filter((r) => r.key === 'chunked-query-A').pop()!;
      expect(last.data.map((f) => f.fields[0].values)).toEqual([[1, 2], [10]]);
    });

    it('keeps frames without a frame ID as separate frames', async () => {
      const responses = await collect([frameEvent('A', [1]), frameEvent('A', [2])]);

      const last = responses.filter((r) => r.key === 'chunked-query-A').pop()!;
      expect(last.data.map((f) => f.fields[0].values)).toEqual([[1], [2]]);
    });

    it('replaces a frame when a chunk with a schema reuses its frame ID', async () => {
      const responses = await collect([
        frameEvent('A', [1, 2], { frameId: '0' }),
        frameEvent('A', [9], { frameId: '0' }),
      ]);

      const last = responses.filter((r) => r.key === 'chunked-query-A').pop()!;
      expect(last.data.map((f) => f.fields[0].values)).toEqual([[9]]);
    });

    it('fails when a data-only chunk continues a frame that has not started', async () => {
      await expect(collect([line({ refId: 'A', frameId: '0', frame: { data: { values: [[1]] } } })])).rejects.toThrow(
        'continues a frame that has not started'
      );
    });

    it('fails when a data-only chunk has no frame ID', async () => {
      await expect(collect([line({ refId: 'A', frame: { data: { values: [[1]] } } })])).rejects.toThrow(
        'continues a frame that has not started'
      );
    });

    it('fails when a continuation has a different number of fields than the schema', async () => {
      await expect(
        collect([
          frameEvent('A', [1], { frameId: '0' }),
          line({ refId: 'A', frameId: '0', frame: { data: { values: [[2], [3]] } } }),
        ])
      ).rejects.toThrow('does not match the frame schema');
    });

    it('does not change a frame that was already emitted when later chunks are appended', async () => {
      jest.useFakeTimers();
      try {
        const source = new Subject<FetchResponse<Uint8Array | undefined>>();
        const emitted: DataQueryResponse[] = [];
        toChunkedDataQueryResponse(source).subscribe((r) => emitted.push(r));

        source.next(response(frameEvent('A', [1], { frameId: '0' })));
        jest.advanceTimersByTime(0);
        source.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } })));
        jest.advanceTimersByTime(CHUNKED_QUERY_FLUSH_INTERVAL_MS);

        expect(emitted).toHaveLength(2);
        expect(emitted[0].data[0].fields[0].values).toEqual([1]);
        expect(emitted[1].data[0].fields[0].values).toEqual([1, 2]);
        expect(emitted[1].data[0]).not.toBe(emitted[0].data[0]);
      } finally {
        jest.useRealTimers();
      }
    });
  });

  describe('coalescing', () => {
    beforeEach(() => {
      jest.useFakeTimers();
    });

    afterEach(() => {
      jest.useRealTimers();
    });

    it('emits the first rows right away and batches the rows that follow into one packet per interval', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      toChunkedDataQueryResponse(source).subscribe((r) => emitted.push(r));

      source.next(response(frameEvent('A', [1], { frameId: '0' })));
      expect(emitted).toHaveLength(0);
      jest.advanceTimersByTime(0);
      expect(emitted).toHaveLength(1);

      source.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } })));
      source.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[3]] } } })));
      jest.advanceTimersByTime(CHUNKED_QUERY_FLUSH_INTERVAL_MS - 1);
      expect(emitted).toHaveLength(1);

      jest.advanceTimersByTime(1);
      expect(emitted).toHaveLength(2);
      expect(emitted[1].data[0].fields[0].values).toEqual([1, 2, 3]);
    });

    it('flushes the pending rows before completing', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      toChunkedDataQueryResponse(source).subscribe((r) => emitted.push(r));

      source.next(response(frameEvent('A', [1], { frameId: '0' })));
      source.complete();

      expect(emitted.map((r) => [r.key, r.state])).toEqual([
        ['chunked-query-A', LoadingState.Streaming],
        ['chunked-query-complete', LoadingState.Done],
      ]);
    });

    it('honours a custom flush interval', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      toChunkedDataQueryResponse(source, undefined, { flushIntervalMs: 1000 }).subscribe((r) => emitted.push(r));

      source.next(response(frameEvent('A', [1], { frameId: '0' })));
      jest.advanceTimersByTime(0);
      source.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } })));
      jest.advanceTimersByTime(999);
      expect(emitted).toHaveLength(1);
      jest.advanceTimersByTime(1);
      expect(emitted).toHaveLength(2);
    });

    it('stops the upstream request and drops pending rows when unsubscribed', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      const subscription = toChunkedDataQueryResponse(source).subscribe((r) => emitted.push(r));

      source.next(response(frameEvent('A', [1], { frameId: '0' })));
      subscription.unsubscribe();
      jest.advanceTimersByTime(CHUNKED_QUERY_FLUSH_INTERVAL_MS * 10);

      expect(source.observed).toBe(false);
      expect(emitted).toEqual([]);
    });
  });

  describe('errors', () => {
    it('reports an error for one query without discarding the data of another', async () => {
      const responses = await collect([
        frameEvent('A', [1]),
        line({ refId: 'B', error: 'query failed', errorSource: 'downstream', status: 400 }),
      ]);

      const a = responses.find((r) => r.key === 'chunked-query-A')!;
      expect(a.data[0].fields[0].values).toEqual([1]);

      const errors = responses.find((r) => r.key === 'chunked-query-errors')!;
      expect(errors.state).toBe(LoadingState.Error);
      expect(errors.errors).toEqual([{ refId: 'B', message: 'query failed', status: 400, statusText: 'OK' }]);
      expect(errors.error).toEqual(errors.errors![0]);
      expect(responses[responses.length - 1]).toEqual({
        key: 'chunked-query-complete',
        data: [],
        state: LoadingState.Error,
      });
    });

    it('uses the status of the response for an error record without a status', async () => {
      const responses = await collect([line({ refId: 'B', error: 'boom' })]);

      expect(responses.find((r) => r.key === 'chunked-query-errors')!.errors).toEqual([
        { refId: 'B', message: 'boom', status: 200, statusText: 'OK' },
      ]);
    });

    it('keeps the errors of every query in the last errors packet, because the query runner keeps only that one', async () => {
      const responses = await collect([
        line({ refId: 'B', error: 'b failed', status: 500 }) + line({ refId: 'C', error: 'c failed', status: 403 }),
      ]);

      const errorPackets = responses.filter((r) => r.key === 'chunked-query-errors');
      const last = errorPackets[errorPackets.length - 1];
      expect(last.errors!.map((e) => [e.refId, e.message, e.status])).toEqual([
        ['B', 'b failed', 500],
        ['C', 'c failed', 403],
      ]);
    });

    it('reports a Status record that ends the stream as an error and keeps the frames received before it', async () => {
      const responses = await collect([
        frameEvent('A', [1, 2]),
        line({
          kind: 'Status',
          apiVersion: 'v1',
          status: 'Failure',
          message: 'request timed out',
          reason: 'Timeout',
          code: 504,
        }),
      ]);

      expect(responses.find((r) => r.key === 'chunked-query-A')!.data[0].fields[0].values).toEqual([1, 2]);
      expect(responses.find((r) => r.key === 'chunked-query-errors')!.errors).toEqual([
        { message: 'request timed out', status: 504, statusText: 'OK' },
      ]);
      expect(responses[responses.length - 1].state).toBe(LoadingState.Error);
    });

    it('recognizes a Status record without a kind by its Failure status', async () => {
      const responses = await collect([line({ status: 'Failure', message: 'denied', code: 403 })]);

      expect(responses.find((r) => r.key === 'chunked-query-errors')!.errors).toEqual([
        { message: 'denied', status: 403, statusText: 'OK' },
      ]);
    });

    it('passes a trace ID of the response on to the packets', async () => {
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(from([response(frameEvent('A', [1]), { traceId: 'abc123' })])).pipe(toArray())
      );

      expect(responses[0].traceIds).toEqual(['abc123']);
      expect(responses[responses.length - 1].traceIds).toEqual(['abc123']);
    });
  });

  describe('responses that are not streamed', () => {
    const body = JSON.stringify({ results: { A: { frames: [{ schema, data: { values: [[5, 6]] } }] } } });

    it('handles a JSON body, split across network chunks, like a regular query response', async () => {
      const split = 20;
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(
          from([
            response(body.slice(0, split), { contentType: 'application/json' }),
            response(body.slice(split), { contentType: 'application/json' }),
          ]),
          [{ refId: 'A' }]
        ).pipe(toArray())
      );

      expect(responses).toHaveLength(1);
      expect(responses[0].state).toBe(LoadingState.Done);
      expect(responses[0].data).toHaveLength(1);
      expect(responses[0].data[0].refId).toBe('A');
      expect(responses[0].data[0].fields[0].values).toEqual([5, 6]);
    });

    it('reports a failing JSON response with the status and the message of the body', async () => {
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(
          from([
            response(JSON.stringify({ kind: 'Status', message: 'denied', code: 403 }), {
              contentType: 'application/json',
              ok: false,
              status: 403,
              statusText: 'Forbidden',
            }),
          ])
        ).pipe(toArray())
      );

      expect(responses).toHaveLength(1);
      expect(responses[0].state).toBe(LoadingState.Error);
      expect(responses[0].error).toMatchObject({ status: 403, statusText: 'Forbidden', message: 'denied' });
    });

    it('reports the status and status text when a failing response has no body', async () => {
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(
          from([response(undefined, { ok: false, status: 502, statusText: 'Bad Gateway' })])
        ).pipe(toArray())
      );

      expect(responses).toEqual([
        {
          key: 'chunked-query-errors',
          data: [],
          state: LoadingState.Error,
          error: {
            message: 'Chunked query request failed with status 502: Bad Gateway',
            status: 502,
            statusText: 'Bad Gateway',
          },
          errors: [
            {
              message: 'Chunked query request failed with status 502: Bad Gateway',
              status: 502,
              statusText: 'Bad Gateway',
            },
          ],
        },
      ]);
    });

    it('passes a failure of the request through after emitting what was received', async () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      const failure = new Error('network down');
      const failed = new Promise<unknown>((resolve) =>
        toChunkedDataQueryResponse(source).subscribe({ next: (r) => emitted.push(r), error: resolve })
      );

      source.next(response(frameEvent('A', [1])));
      source.error(failure);

      await expect(failed).resolves.toBe(failure);
      expect(emitted.map((r) => r.key)).toEqual(['chunked-query-A']);
    });
  });
});
