import { firstValueFrom, from, of, Subject, throwError } from 'rxjs';
import { toArray } from 'rxjs/operators';

import { type DataFrame, type DataFrameJSON, type DataQueryResponse, FieldType, LoadingState } from '@grafana/data';

import { type FetchResponse } from '../services';

import { toChunkedDataQueryResponse } from './chunkedQueryResponse';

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

/** The single response a stream produces. */
async function collectOne(lines: string[]): Promise<DataQueryResponse> {
  const responses = await collect(lines);
  expect(responses).toHaveLength(1);
  return responses[0];
}

/** Expects the stream to fail with message after a first record, and returns the response, which keeps the frames. */
async function expectFailure(lines: string[], message: string): Promise<DataQueryResponse> {
  const result = await collectOne(lines);
  expect(result.state).toBe(LoadingState.Error);
  expect(result.errors?.at(-1)?.message).toContain(message);
  return result;
}

describe('toChunkedDataQueryResponse', () => {
  describe('line buffering', () => {
    it('decodes a line split across network chunks once it is complete', async () => {
      const event = frameEvent('A', [42], { frameId: '0' });
      const splitAt = 13;

      const result = await collectOne([event.slice(0, splitAt), event.slice(splitAt)]);

      expect(result.state).toBe(LoadingState.Done);
      expect(result.data).toHaveLength(1);
      expect(result.data[0].refId).toBe('A');
      expect(result.data[0].fields[0].values).toEqual([42]);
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

    it('decodes a long line that arrives in many small network chunks', async () => {
      const values = Array.from({ length: 5000 }, (_, i) => i);
      const event = frameEvent('A', values, { frameId: '0' }) + frameEvent('B', [1]);
      const bytes = encoder.encode(event);
      const parts: Array<FetchResponse<Uint8Array | undefined>> = [];
      for (let i = 0; i < bytes.length; i += 16) {
        parts.push(response(undefined, { data: bytes.slice(i, i + 16) }));
      }

      const responses = await firstValueFrom(toChunkedDataQueryResponse(from(parts)).pipe(toArray()));

      expect(responses).toHaveLength(1);
      expect(responses[0].data.map((f) => f.refId)).toEqual(['A', 'B']);
      expect(responses[0].data[0].fields[0].values).toEqual(values);
    });

    it('decodes several events carried by one network chunk', async () => {
      const result = await collectOne([frameEvent('A', [1]) + frameEvent('B', [2])]);

      expect(result.data.map((f) => [f.refId, f.fields[0].values])).toEqual([
        ['A', [1]],
        ['B', [2]],
      ]);
    });

    it('fails when the stream ends with an incomplete JSONL event', async () => {
      await expect(collect(['{"refId":"A"'])).rejects.toThrow('incomplete JSONL event');
    });

    it('fails with the reason when a line is not valid JSON', async () => {
      await expect(collect(['{"refId" "A"}\n'])).rejects.toThrow('Invalid JSONL event in chunked datasource query');
    });

    it('returns frames in query order when a later query arrives first', async () => {
      const queries = [{ refId: 'A' }, { refId: 'B' }];
      const result = await firstValueFrom(
        toChunkedDataQueryResponse(from([response(frameEvent('B', [2]) + frameEvent('A', [1]))]), queries)
      );

      expect(result.data.map((f) => f.refId)).toEqual(['A', 'B']);
    });

    it('fails when an event has no refId and is not a Status', async () => {
      await expect(collect(['{"frame":{}}\n'])).rejects.toThrow('event is missing refId');
    });
  });

  describe('continuation chunks', () => {
    it('appends data-only chunks of the same frame to the frame it started', async () => {
      const result = await collectOne([
        frameEvent('A', [1, 2], { frameId: '0' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[3, 4]] } } }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[5]] } } }),
      ]);

      expect(result.data).toHaveLength(1);
      expect(result.data[0].fields[0].values).toEqual([1, 2, 3, 4, 5]);
      expect(result.data[0].length).toBe(5);
    });

    it('decodes entities in a continuation with the schema of the first chunk', async () => {
      const result = await collectOne([
        frameEvent('A', [1], { frameId: '0' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[null, 7]], entities: [{ NaN: [0] }] } } }),
      ]);

      expect(result.data[0].fields[0].values).toEqual([1, NaN, 7]);
    });

    it('keeps frames with different frame IDs of one refId as separate frames', async () => {
      const result = await collectOne([
        frameEvent('A', [1], { frameId: '0' }),
        frameEvent('A', [10], { frameId: '1' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } }),
      ]);

      expect(result.data.map((f) => f.fields[0].values)).toEqual([[1, 2], [10]]);
    });

    it('keeps frames of interleaved refIds apart', async () => {
      const result = await collectOne([
        frameEvent('A', [1], { frameId: '0' }),
        frameEvent('B', [10], { frameId: '0' }),
        line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } }),
        line({ refId: 'B', frameId: '0', frame: { data: { values: [[20]] } } }),
      ]);

      expect(result.data.map((f) => [f.refId, f.fields[0].values])).toEqual([
        ['A', [1, 2]],
        ['B', [10, 20]],
      ]);
    });

    it('keeps frames without a frame ID as separate frames', async () => {
      const result = await collectOne([frameEvent('A', [1]), frameEvent('A', [2])]);

      expect(result.data.map((f) => f.fields[0].values)).toEqual([[1], [2]]);
    });

    it('appends the rows of a chunk that repeats the schema and the frame ID', async () => {
      const result = await collectOne([
        frameEvent('A', [1, 2], { frameId: '0' }),
        frameEvent('A', [9], { frameId: '0' }),
      ]);

      expect(result.data.map((f) => f.fields[0].values)).toEqual([[1, 2, 9]]);
      expect(result.data[0].length).toBe(3);
    });

    it('decodes a repeated schema chunk with the schema of the first chunk', async () => {
      const result = await collectOne([
        frameEvent('A', [1], { frameId: '0' }),
        line({
          refId: 'A',
          frameId: '0',
          frame: { schema, data: { values: [[null, 7]], entities: [{ NaN: [0] }] } },
        }),
      ]);

      expect(result.data[0].fields[0].values).toEqual([1, NaN, 7]);
    });

    it('leaves a frame unchanged when a chunk repeats its frame ID with a schema and no data', async () => {
      const result = await collectOne([
        frameEvent('A', [1, 2], { frameId: '0' }),
        line({ refId: 'A', frameId: '0', frame: { schema } }),
      ]);

      expect(result.data.map((f) => f.fields[0].values)).toEqual([[1, 2]]);
    });

    it('fails when a chunk that repeats a frame ID has a different number of fields than the first chunk', async () => {
      const twoFields: DataFrameJSON['schema'] = {
        fields: [
          { name: 'a', type: FieldType.number },
          { name: 'b', type: FieldType.number },
        ],
      };

      await expectFailure(
        [
          frameEvent('A', [1], { frameId: '0' }),
          line({ refId: 'A', frameId: '0', frame: { schema: twoFields, data: { values: [[2], [3]] } } }),
        ],
        'does not match the frame schema'
      );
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
      await expectFailure(
        [
          frameEvent('A', [1], { frameId: '0' }),
          line({ refId: 'A', frameId: '0', frame: { data: { values: [[2], [3]] } } }),
        ],
        'does not match the frame schema'
      );
    });
  });

  // These cases follow the join tests of the plugin SDK (data/frame_continuation_test.go and
  // experimental/datasourcetest/chunking.go), which define how a receiver joins a continuing frame.
  describe('frames that continue an earlier frame', () => {
    interface TestField {
      name: string;
      type: FieldType;
      values: unknown[];
      /** The Go type of the field (typeInfo.frame), and whether it is nullable (typeInfo.nullable). */
      frame?: string;
      nullable?: boolean;
      labels?: Record<string, string>;
    }

    const number = (name: string, values: Array<number | null>, nullable = false): TestField => ({
      name,
      type: FieldType.number,
      values,
      frame: 'float64',
      nullable,
    });
    const time = (name: string, values: number[]): TestField => ({
      name,
      type: FieldType.time,
      values,
      frame: 'time.Time',
    });

    function frameChunk(
      frameId: string,
      fields: TestField[],
      options: { name?: string; meta?: object; continues?: object; refId?: string } = {}
    ) {
      const meta = { ...options.meta, ...(options.continues ? { continues: options.continues } : {}) };
      return line({
        refId: options.refId ?? 'A',
        frameId,
        frame: {
          schema: {
            name: options.name ?? 'frame',
            ...(Object.keys(meta).length ? { meta } : {}),
            fields: fields.map((f) => ({
              name: f.name,
              type: f.type,
              labels: f.labels,
              typeInfo: { frame: f.frame, ...(f.nullable ? { nullable: true } : {}) },
            })),
          },
          data: { values: fields.map((f) => f.values) },
        },
      });
    }

    const valuesOf = (frame: { fields: Array<{ values: unknown[] }> }) => frame.fields.map((f) => f.values);

    it('joins a new series at the end into the earlier frame, which keeps its name and meta', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0, 1]), number('a', [1, 2], true)], {
          meta: { executedQueryString: 'SELECT 1' },
        }),
        frameChunk('2', [time('time', [2]), number('a', [3], true), number('b', [4], true)], {
          name: 'other name',
          continues: { frameId: '1', fields: [0, 1, -1] },
        }),
      ]);

      expect(result.data).toHaveLength(1);
      expect(result.data[0].name).toBe('frame');
      expect(result.data[0].meta?.executedQueryString).toBe('SELECT 1');
      expect(result.data[0].length).toBe(3);
      expect(valuesOf(result.data[0])).toEqual([
        [0, 1, 2],
        [1, 2, 3],
        [null, null, 4],
      ]);
    });

    it('puts the fields in the order of the continuing frame when new series start at the start and in the middle', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0]), number('b', [1], true), number('d', [2], true)]),
        frameChunk(
          '2',
          [
            time('time', [1]),
            number('a', [3], true),
            number('b', [4], true),
            number('c', [5], true),
            number('d', [6], true),
          ],
          { continues: { frameId: '1', fields: [0, -1, 1, -1, 2] } }
        ),
      ]);

      expect(result.data[0].fields.map((f: { name: string }) => f.name)).toEqual(['time', 'a', 'b', 'c', 'd']);
      expect(valuesOf(result.data[0])).toEqual([
        [0, 1],
        [null, 3],
        [1, 4],
        [null, 5],
        [2, 6],
      ]);
    });

    it('uses the fill value in nullable and non-nullable new fields, converted to the type of the field', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0, 1]), number('a', [1, 2])]),
        frameChunk(
          '2',
          [
            time('time', [2]),
            number('a', [3]),
            number('b', [4]),
            number('c', [5], true),
            { name: 'd', type: FieldType.number, values: [6], frame: 'int64' },
          ],
          { continues: { frameId: '1', fields: [0, 1, -1, -1, -1], fillValue: 7.5 } }
        ),
      ]);

      expect(valuesOf(result.data[0])).toEqual([
        [0, 1, 2],
        [1, 2, 3],
        [7.5, 7.5, 4],
        [7.5, 7.5, 5],
        [7, 7, 6],
      ]);
    });

    it('gives a non-nullable new field the zero value, and a nullable one null, when there is no fill value', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0]), number('a', [1])]),
        frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3]), number('c', [4], true)], {
          continues: { frameId: '1', fields: [0, 1, -1, -1] },
        }),
      ]);

      expect(valuesOf(result.data[0])).toEqual([
        [0, 1],
        [1, 2],
        [0, 3],
        [null, 4],
      ]);
    });

    it('joins an earlier frame that has no rows', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', []), number('a', [], true)]),
        frameChunk('2', [time('time', [0]), number('a', [1], true), number('b', [2], true)], {
          continues: { frameId: '1', fields: [0, 1, -1], fillValue: 7.5 },
        }),
      ]);

      expect(valuesOf(result.data[0])).toEqual([[0], [1], [2]]);
      expect(result.data[0].length).toBe(1);
    });

    it('moves meta.uniqueRowIdFields to the new field order', async () => {
      const result = await collectOne([
        frameChunk('1', [number('id', [1]), number('value', [10])], { meta: { uniqueRowIdFields: [0] } }),
        frameChunk('2', [number('added', [30]), number('id', [2]), number('value', [20])], {
          continues: { frameId: '1', fields: [-1, 0, 1] },
        }),
      ]);

      expect(result.data[0].meta?.uniqueRowIdFields).toEqual([1]);
      expect(result.data[0].fields[1].name).toBe('id');
    });

    it('keeps the position of the earlier frame in the response', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0]), number('a', [1])]),
        frameChunk('x', [time('time', [9])], { name: 'other' }),
        frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3])], {
          continues: { frameId: '1', fields: [0, 1, -1] },
        }),
      ]);

      expect(result.data.map((f) => f.name)).toEqual(['frame', 'other']);
      expect(result.data[0].fields).toHaveLength(3);
    });

    it('adds the rows of a later chunk of the continuing frame to the joined frame', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0]), number('a', [1])]),
        frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3])], {
          continues: { frameId: '1', fields: [0, 1, -1] },
        }),
        line({ refId: 'A', frameId: '2', frame: { data: { values: [[2], [3], [4]] } } }),
      ]);

      expect(result.data).toHaveLength(1);
      expect(result.data[0].length).toBe(3);
      expect(valuesOf(result.data[0])).toEqual([
        [0, 1, 2],
        [1, 2, 3],
        [0, 3, 4],
      ]);
    });

    it('does not join a frame without a frame ID, which cannot continue a frame', async () => {
      const result = await collectOne([
        frameChunk('1', [time('time', [0]), number('a', [1])]),
        line({
          refId: 'A',
          frame: {
            schema: {
              fields: [{ name: 'time', type: FieldType.time }],
              meta: { continues: { frameId: '1', fields: [0] } },
            },
            data: { values: [[1]] },
          },
        }),
      ]);

      expect(result.data).toHaveLength(2);
    });

    it('fails when a later chunk uses the frame ID of the frame that was continued', async () => {
      await expectFailure(
        [
          frameChunk('1', [time('time', [0]), number('a', [1])]),
          frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3])], {
            continues: { frameId: '1', fields: [0, 1, -1] },
          }),
          line({ refId: 'A', frameId: '1', frame: { data: { values: [[2], [3]] } } }),
        ],
        'takes no more chunks'
      );
    });

    it('fails when a frame continues a frame that has already been continued', async () => {
      await expectFailure(
        [
          frameChunk('1', [time('time', [0]), number('a', [1])]),
          frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3])], {
            continues: { frameId: '1', fields: [0, 1, -1] },
          }),
          frameChunk('3', [time('time', [2]), number('a', [3]), number('c', [4])], {
            continues: { frameId: '1', fields: [0, 1, -1] },
          }),
        ],
        'already continued'
      );
    });

    it('fails when a frame continues a frame that has not started', async () => {
      await expect(
        collect([
          frameChunk('2', [time('time', [1]), number('a', [2])], { continues: { frameId: '9', fields: [0, 1] } }),
        ])
      ).rejects.toThrow('which has not started');
    });

    it.each([
      ['a mapping with fewer entries than fields', [0, 1], 'does not match the field count'],
      ['an index past the fields of the earlier frame', [0, 5, -1], 'invalid or repeated index'],
      ['an index below -1', [0, -2, -1], 'invalid or repeated index'],
      ['two fields that map to the same field', [0, 0, -1], 'invalid or repeated index'],
      [
        'a field of the earlier frame without a field in the continuing frame',
        [0, -1, -1],
        'has no field in the continuing frame',
      ],
    ])('fails for %s', async (_name, fields, message) => {
      await expectFailure(
        [
          frameChunk('1', [time('time', [0]), number('a', [1])]),
          frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3])], {
            continues: { frameId: '1', fields },
          }),
        ],
        message
      );
    });

    it('fails when a mapped field has another type', async () => {
      await expectFailure(
        [
          frameChunk('1', [time('time', [0]), number('a', [1])]),
          frameChunk('2', [time('time', [1]), { name: 'a', type: FieldType.string, values: ['x'], frame: 'string' }], {
            continues: { frameId: '1', fields: [0, 1] },
          }),
        ],
        'different type'
      );
    });

    it('fails when meta.uniqueRowIdFields of the earlier frame is past its fields', async () => {
      await expectFailure(
        [
          frameChunk('1', [number('a', [1])], { meta: { uniqueRowIdFields: [3] } }),
          frameChunk('2', [number('a', [2]), number('b', [3])], { continues: { frameId: '1', fields: [0, -1] } }),
        ],
        'uniqueRowIdFields'
      );
    });

    it('fails and returns the earlier frame unchanged when the mapping is invalid', async () => {
      const result = await expectFailure(
        [
          frameChunk('1', [time('time', [0]), number('a', [1])]),
          frameChunk('2', [time('time', [1]), number('a', [2]), number('b', [3])], {
            continues: { frameId: '1', fields: [0, 0, -1] },
          }),
        ],
        'invalid or repeated index'
      );

      // A join that fails must not have changed a frame.
      const frames: DataFrame[] = result.data;
      expect(frames).toHaveLength(1);
      expect(frames[0].fields.map((f) => f.values)).toEqual([[0], [1]]);
    });
  });

  describe('accumulating', () => {
    it('emits nothing until the stream ends, and then one response with every frame', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      let completed = false;
      toChunkedDataQueryResponse(source).subscribe({
        next: (r) => emitted.push(r),
        complete: () => (completed = true),
      });

      source.next(response(frameEvent('A', [1], { frameId: '0' })));
      source.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } })));
      expect(emitted).toEqual([]);

      source.complete();

      expect(emitted).toHaveLength(1);
      expect(emitted[0].state).toBe(LoadingState.Done);
      expect(emitted[0].data[0].fields[0].values).toEqual([1, 2]);
      expect(completed).toBe(true);
    });

    it('emits an empty response when the stream has no records', async () => {
      const result = await collectOne(['']);

      expect(result).toEqual({ data: [], state: LoadingState.Done });
    });

    it('stops the upstream request when unsubscribed', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      const subscription = toChunkedDataQueryResponse(source).subscribe((r) => emitted.push(r));

      source.next(response(frameEvent('A', [1], { frameId: '0' })));
      subscription.unsubscribe();

      expect(source.observed).toBe(false);
      expect(emitted).toEqual([]);
    });
  });

  describe('errors', () => {
    it('reports an error for one query without discarding the data of another', async () => {
      const result = await collectOne([
        frameEvent('A', [1]),
        line({ refId: 'B', error: 'query failed', errorSource: 'downstream', status: 400 }),
      ]);

      expect(result.data).toHaveLength(1);
      expect(result.data[0].fields[0].values).toEqual([1]);
      expect(result.state).toBe(LoadingState.Error);
      expect(result.errors).toEqual([{ refId: 'B', message: 'query failed', status: 400, statusText: 'OK' }]);
      expect(result.error).toEqual(result.errors![0]);
    });

    it('uses the status of the response for an error record without a status', async () => {
      const result = await collectOne([line({ refId: 'B', error: 'boom' })]);

      expect(result.errors).toEqual([{ refId: 'B', message: 'boom', status: 200, statusText: 'OK' }]);
    });

    it('keeps the errors of every query', async () => {
      const result = await collectOne([
        line({ refId: 'B', error: 'b failed', status: 500 }) + line({ refId: 'C', error: 'c failed', status: 403 }),
      ]);

      expect(result.errors!.map((e) => [e.refId, e.message, e.status])).toEqual([
        ['B', 'b failed', 500],
        ['C', 'c failed', 403],
      ]);
    });

    it('reports a Status record that ends the stream as an error and keeps the frames received before it', async () => {
      const result = await collectOne([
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

      expect(result.data[0].fields[0].values).toEqual([1, 2]);
      expect(result.errors).toEqual([{ message: 'request timed out', status: 504, statusText: 'OK' }]);
      expect(result.state).toBe(LoadingState.Error);
    });

    it('recognizes a Status record without a kind by its Failure status', async () => {
      const result = await collectOne([line({ status: 'Failure', message: 'denied', code: 403 })]);

      expect(result.errors).toEqual([{ message: 'denied', status: 403, statusText: 'OK' }]);
    });

    it('passes a trace ID of the response on to the response', async () => {
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(from([response(frameEvent('A', [1]), { traceId: 'abc123' })])).pipe(toArray())
      );

      expect(responses).toHaveLength(1);
      expect(responses[0].traceIds).toEqual(['abc123']);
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
  });

  describe('a failing request', () => {
    it('returns the frames received so far together with the error', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const emitted: DataQueryResponse[] = [];
      let completed = false;
      toChunkedDataQueryResponse(source).subscribe({
        next: (r) => emitted.push(r),
        complete: () => (completed = true),
      });

      source.next(response(frameEvent('A', [1])));
      source.error(new Error('network down'));

      expect(emitted).toHaveLength(1);
      expect(emitted[0].state).toBe(LoadingState.Error);
      expect(emitted[0].data[0].fields[0].values).toEqual([1]);
      expect(emitted[0].error).toMatchObject({ message: 'network down' });
      expect(completed).toBe(true);
    });

    it('passes the failure through when nothing was received', async () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const failure = new Error('network down');
      const failed = new Promise<unknown>((resolve) =>
        toChunkedDataQueryResponse(source).subscribe({ error: resolve })
      );

      source.error(failure);

      await expect(failed).resolves.toBe(failure);
    });
  });

  describe('fallback', () => {
    const fallbackResponse: DataQueryResponse = { data: [], state: LoadingState.Done, key: 'fallback' };

    it('answers with the fallback when the request fails before any record was received', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallback = jest.fn(() => of(fallbackResponse));
      const emitted: DataQueryResponse[] = [];
      let completed = false;
      toChunkedDataQueryResponse(source, undefined, fallback).subscribe({
        next: (r) => emitted.push(r),
        complete: () => (completed = true),
      });

      source.error(new Error('network down'));

      expect(fallback).toHaveBeenCalledTimes(1);
      expect(emitted).toEqual([fallbackResponse]);
      expect(completed).toBe(true);
    });

    it('does not answer with the fallback when the request was cancelled', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallback = jest.fn(() => of(fallbackResponse));
      let failure: unknown;
      toChunkedDataQueryResponse(source, undefined, fallback).subscribe({ error: (err) => (failure = err) });

      const cancelled = { cancelled: true, status: -1, data: null, statusText: 'Request was aborted' };
      source.error(cancelled);

      expect(fallback).not.toHaveBeenCalled();
      expect(failure).toBe(cancelled);
    });

    it('answers with the fallback when the first response is a 401, so the regular query can refresh the session', () => {
      const fallback = jest.fn(() => of(fallbackResponse));
      const emitted: DataQueryResponse[] = [];

      toChunkedDataQueryResponse(
        of(
          response(undefined, { status: 401, statusText: 'Unauthorized', ok: false, contentType: 'application/json' })
        ),
        undefined,
        fallback
      ).subscribe((r) => emitted.push(r));

      expect(fallback).toHaveBeenCalledTimes(1);
      expect(emitted).toEqual([fallbackResponse]);
    });

    it('does not answer with the fallback when the connection fails after a Status record', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallback = jest.fn(() => of(fallbackResponse));
      const emitted: DataQueryResponse[] = [];
      toChunkedDataQueryResponse(source, undefined, fallback).subscribe((r) => emitted.push(r));

      source.next(response(line({ kind: 'Status', status: 'Failure', message: 'timeout', code: 504 })));
      source.error(new Error('network down'));

      expect(fallback).not.toHaveBeenCalled();
      expect(emitted).toHaveLength(1);
      expect(emitted[0].errors?.map((e) => e.message)).toEqual(['timeout', 'network down']);
    });

    it('does not use the fallback when the connection fails during the first record, so the query does not run twice', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallback = jest.fn(() => of(fallbackResponse));
      let failure: unknown;
      toChunkedDataQueryResponse(source, undefined, fallback).subscribe({ error: (err) => (failure = err) });

      source.next(response('{"refId":"A","frame":{"schema":'));
      source.error(new Error('network down'));

      expect(fallback).not.toHaveBeenCalled();
      expect(failure).toMatchObject({ message: 'network down' });
    });

    it('does not use the fallback when the first record is not valid, and stops reading the request', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallback = jest.fn(() => of(fallbackResponse));
      let failure: unknown;
      toChunkedDataQueryResponse(source, undefined, fallback).subscribe({ error: (err) => (failure = err) });

      source.next(response('{"refId" "A"}\n'));

      expect(fallback).not.toHaveBeenCalled();
      expect(failure).toMatchObject({ message: expect.stringContaining('Invalid JSONL event') });
      expect(source.observed).toBe(false);
    });

    it('does not use the fallback when the stream ends in an incomplete first record', async () => {
      const fallback = jest.fn(() => of(fallbackResponse));

      await expect(
        firstValueFrom(toChunkedDataQueryResponse(from([response('{"refId":"A"')]), undefined, fallback))
      ).rejects.toThrow('incomplete JSONL event');
      expect(fallback).not.toHaveBeenCalled();
    });

    it('does not use the fallback once a record was received, and returns the frames with the error', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallback = jest.fn(() => of(fallbackResponse));
      const emitted: DataQueryResponse[] = [];
      toChunkedDataQueryResponse(source, undefined, fallback).subscribe((r) => emitted.push(r));

      source.next(response(frameEvent('A', [1])));
      source.error(new Error('network down'));

      expect(fallback).not.toHaveBeenCalled();
      expect(emitted).toHaveLength(1);
      expect(emitted[0].data[0].fields[0].values).toEqual([1]);
      expect(emitted[0].error).toMatchObject({ message: 'network down' });
    });

    it('does not use the fallback when a record after the first one is not valid, and returns the frames with the error', async () => {
      const fallback = jest.fn(() => of(fallbackResponse));

      const result = await firstValueFrom(
        toChunkedDataQueryResponse(
          from([response(frameEvent('A', [1]) + frameEvent('B', [2]) + '{"refId" "B"}\n')]),
          undefined,
          fallback
        )
      );

      expect(fallback).not.toHaveBeenCalled();
      // One bad record for query B does not remove the data of query A.
      expect(result.data.map((f) => [f.refId, f.fields[0].values])).toEqual([
        ['A', [1]],
        ['B', [2]],
      ]);
      expect(result.state).toBe(LoadingState.Error);
      expect(result.error?.message).toContain('Invalid JSONL event');
    });

    it('does not use the fallback for a failing JSON response, which is the answer of the server', async () => {
      const fallback = jest.fn(() => of(fallbackResponse));
      const responses = await firstValueFrom(
        toChunkedDataQueryResponse(
          from([
            response(JSON.stringify({ kind: 'Status', message: 'parse error', code: 400 }), {
              contentType: 'application/json',
              ok: false,
              status: 400,
              statusText: 'Bad Request',
            }),
          ]),
          undefined,
          fallback
        ).pipe(toArray())
      );

      expect(fallback).not.toHaveBeenCalled();
      expect(responses).toHaveLength(1);
      expect(responses[0].error).toMatchObject({ status: 400, message: 'parse error' });
    });

    it('passes on the error of the fallback', async () => {
      const failure = new Error('unary failed');
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const failed = new Promise<unknown>((resolve) =>
        toChunkedDataQueryResponse(source, undefined, () => throwError(() => failure)).subscribe({ error: resolve })
      );

      source.error(new Error('network down'));

      await expect(failed).resolves.toBe(failure);
    });

    it('stops the fallback request when unsubscribed', () => {
      const source = new Subject<FetchResponse<Uint8Array | undefined>>();
      const fallbackSource = new Subject<DataQueryResponse>();
      const subscription = toChunkedDataQueryResponse(source, undefined, () => fallbackSource).subscribe();

      source.error(new Error('network down'));
      expect(fallbackSource.observed).toBe(true);

      subscription.unsubscribe();
      expect(fallbackSource.observed).toBe(false);
    });
  });

  describe('partial results', () => {
    const queries = [{ refId: 'A' }, { refId: 'B' }];

    beforeEach(() => jest.useFakeTimers());
    afterEach(() => jest.useRealTimers());

    function run(options = { partialResults: true }) {
      const chunks = new Subject<FetchResponse<Uint8Array | undefined>>();
      const responses: DataQueryResponse[] = [];
      let completed = false;
      const subscription = toChunkedDataQueryResponse(chunks, queries, undefined, options).subscribe({
        next: (r) => responses.push(r),
        complete: () => (completed = true),
      });
      return { chunks, responses, subscription, isCompleted: () => completed };
    }

    it('emits the frames received so far as loading responses, then the complete response, all with one key', () => {
      const { chunks, responses, isCompleted } = run();

      chunks.next(response(frameEvent('A', [1, 2], { frameId: '0' })));
      expect(responses).toHaveLength(0);
      jest.advanceTimersByTime(0);
      expect(responses).toHaveLength(1);
      expect(responses[0].state).toBe(LoadingState.Loading);
      expect(responses[0].data[0].fields[0].values).toEqual([1, 2]);

      chunks.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[3]] } } })));
      chunks.next(response(frameEvent('B', [7])));
      chunks.complete();

      expect(isCompleted()).toBe(true);
      expect(responses).toHaveLength(2);
      expect(responses[1].state).toBe(LoadingState.Done);
      expect(responses[1].data.map((f) => f.fields[0].values)).toEqual([[1, 2, 3], [7]]);
      expect(new Set(responses.map((r) => r.key))).toEqual(new Set(['chunked-A,B']));
    });

    it('emits at most one partial response per interval, with the records of every chunk until then', () => {
      const { chunks, responses } = run();

      chunks.next(response(frameEvent('A', [1], { frameId: '0' })));
      jest.advanceTimersByTime(0);
      expect(responses).toHaveLength(1);

      chunks.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } })));
      jest.advanceTimersByTime(100);
      chunks.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[3]] } } })));
      jest.advanceTimersByTime(399);
      expect(responses).toHaveLength(1);

      jest.advanceTimersByTime(1);
      expect(responses).toHaveLength(2);
      expect(responses[1].data[0].fields[0].values).toEqual([1, 2, 3]);
    });

    it('does not change a frame it emitted when more rows of that frame arrive', () => {
      const { chunks, responses } = run();

      chunks.next(response(frameEvent('A', [1], { frameId: '0' })));
      jest.advanceTimersByTime(0);
      const emitted = responses[0].data[0];

      chunks.next(response(line({ refId: 'A', frameId: '0', frame: { data: { values: [[2]] } } })));
      chunks.complete();

      expect(emitted.length).toBe(1);
      expect(emitted.fields[0].values).toEqual([1]);
      expect(responses.at(-1)!.data[0].fields[0].values).toEqual([1, 2]);
    });

    it('does not change an emitted frame that a later frame continues with more fields', () => {
      const { chunks, responses } = run();
      const twoFields = { fields: [schema!.fields[0], { name: 'other', type: FieldType.number }] };

      chunks.next(response(frameEvent('A', [1], { frameId: '0' })));
      jest.advanceTimersByTime(0);
      const emitted = responses[0].data[0];

      chunks.next(
        response(
          line({
            refId: 'A',
            frameId: '1',
            frame: {
              schema: { ...twoFields, meta: { continues: { frameId: '0', fields: [0, -1] } } },
              data: { values: [[2], [5]] },
            },
          })
        )
      );
      chunks.complete();

      expect(emitted.fields).toHaveLength(1);
      expect(emitted.fields[0].values).toEqual([1]);
      expect((responses.at(-1)!.data[0] as DataFrame).fields.map((f) => f.values)).toEqual([
        [1, 2],
        [0, 5],
      ]);
    });

    it('reports a query error only in the complete response', () => {
      const { chunks, responses } = run();

      chunks.next(response(frameEvent('A', [1], { frameId: '0' }) + line({ refId: 'B', error: 'boom', status: 500 })));
      jest.advanceTimersByTime(0);
      expect(responses[0].state).toBe(LoadingState.Loading);
      expect(responses[0].errors).toBeUndefined();

      chunks.complete();
      expect(responses.at(-1)!.state).toBe(LoadingState.Error);
      expect(responses.at(-1)!.errors?.[0].message).toContain('boom');
    });

    it('emits nothing after the complete response, and nothing after unsubscribing', () => {
      const first = run();
      first.chunks.next(response(frameEvent('A', [1], { frameId: '0' })));
      first.chunks.complete();
      jest.advanceTimersByTime(1000);
      expect(first.responses.map((r) => r.state)).toEqual([LoadingState.Done]);

      const second = run();
      second.chunks.next(response(frameEvent('A', [1], { frameId: '0' })));
      second.subscription.unsubscribe();
      jest.advanceTimersByTime(1000);
      expect(second.responses).toHaveLength(0);
    });

    it('emits one response without a key when partial results are off', () => {
      const { chunks, responses } = run({ partialResults: false });

      chunks.next(response(frameEvent('A', [1], { frameId: '0' })));
      jest.advanceTimersByTime(1000);
      chunks.complete();

      expect(responses).toHaveLength(1);
      expect(responses[0].key).toBeUndefined();
    });
  });
});
