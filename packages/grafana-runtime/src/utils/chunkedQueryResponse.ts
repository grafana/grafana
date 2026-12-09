import { Observable } from 'rxjs';

import {
  type DataFrame,
  type DataFrameJSON,
  dataFrameFromJSON,
  type DataQuery,
  type DataQueryError,
  type DataQueryResponse,
  LoadingState,
} from '@grafana/data';

import { type FetchResponse } from '../services';

import { type BackendDataSourceResponse, toDataQueryResponse } from './queryResponse';

/** How often, at most, accumulated frames are handed to the query runner. */
export const CHUNKED_QUERY_FLUSH_INTERVAL_MS = 100;

const ERRORS_PACKET_KEY = 'chunked-query-errors';
const COMPLETE_PACKET_KEY = 'chunked-query-complete';

interface ChunkedQueryEvent {
  refId?: string;
  frameId?: string;
  frame?: Partial<DataFrameJSON>;
  status?: number;
  error?: string;
  errorSource?: string;
  /** A Kubernetes Status record: the stream failed after the response was committed. */
  streamFailure?: { message: string; code?: number };
}

interface RefAccumulator {
  /** Whether a packet for this ref has been emitted. The query runner orders series by first packet. */
  emitted: boolean;
  frames: Map<string, DataFrame>;
  schemas: Map<string, DataFrameJSON['schema']>;
  anonymousFrames: number;
  dirty: boolean;
}

export interface ChunkedQueryOptions {
  /** Defaults to {@link CHUNKED_QUERY_FLUSH_INTERVAL_MS}. */
  flushIntervalMs?: number;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function parseFrame(value: unknown): Partial<DataFrameJSON> {
  if (!isObject(value)) {
    throw new Error('event has an invalid frame');
  }
  const hasSchema = isObject(value.schema) && Array.isArray(value.schema.fields);
  const hasData = isObject(value.data) && Array.isArray(value.data.values);
  // A frame carries a schema with its first chunk. Later chunks of the same frame carry data only.
  if (!hasSchema && !hasData) {
    throw new Error('event has an invalid frame');
  }
  if (value.schema !== undefined && !hasSchema) {
    throw new Error('event has an invalid frame schema');
  }
  if (value.data !== undefined && !hasData) {
    throw new Error('event has invalid frame data');
  }
  return value;
}

function parseEvent(line: string): ChunkedQueryEvent {
  const value: unknown = JSON.parse(line);
  if (!isObject(value)) {
    throw new Error('event is not an object');
  }

  // A Kubernetes Status ends a stream whose headers were already sent, for example a
  // request timeout or a downstream failure after the first frames. It has no refId.
  if (value.kind === 'Status' || (typeof value.refId !== 'string' && value.status === 'Failure')) {
    return {
      streamFailure: {
        message: typeof value.message === 'string' ? value.message : 'The chunked query stream failed',
        code: typeof value.code === 'number' ? value.code : undefined,
      },
    };
  }

  if (typeof value.refId !== 'string') {
    throw new Error('event is missing refId');
  }

  const event: ChunkedQueryEvent = { refId: value.refId };
  if (typeof value.frameId === 'string' && value.frameId !== '') {
    event.frameId = value.frameId;
  }
  if (typeof value.status === 'number') {
    event.status = value.status;
  }
  if (typeof value.error === 'string' && value.error !== '') {
    event.error = value.error;
  }
  if (typeof value.errorSource === 'string') {
    event.errorSource = value.errorSource;
  }
  if (value.frame !== undefined && value.frame !== null) {
    event.frame = parseFrame(value.frame);
  }
  return event;
}

function toQueryError(event: ChunkedQueryEvent, response: FetchResponse<Uint8Array | undefined>): DataQueryError {
  if (event.streamFailure) {
    return {
      message: event.streamFailure.message,
      status: event.streamFailure.code ?? response.status,
      statusText: response.statusText,
      traceId: response.traceId,
    };
  }
  return {
    refId: event.refId,
    message: event.error,
    // The status of the response is 200 once the stream has started, so the per-query status wins.
    status: event.status ?? response.status,
    statusText: response.statusText,
    traceId: response.traceId,
  };
}

function toResponseError(response: FetchResponse<Uint8Array | undefined>): DataQueryError {
  return {
    message: `Chunked query request failed with status ${response.status}: ${response.statusText}`,
    status: response.status,
    statusText: response.statusText,
    traceId: response.traceId,
  };
}

/**
 * Copy a frame for emission. The accumulator keeps appending to its own value arrays, so each
 * emitted frame needs its own field objects and value arrays, otherwise panels that memoize on
 * identity would not see the new rows. The cached field state is dropped because calculations
 * cached on it (reducers, display names) were computed on fewer rows.
 */
function snapshotFrame(frame: DataFrame): DataFrame {
  return {
    ...frame,
    fields: frame.fields.map((field) => {
      const { state: _state, ...rest } = field;
      return {
        ...rest,
        values: field.values.slice(),
        ...(field.nanos ? { nanos: field.nanos.slice() } : {}),
      };
    }),
  };
}

/** Append the rows of `next` (a continuation decoded with the first chunk's schema) to `frame`. */
function appendRows(frame: DataFrame, next: DataFrame) {
  frame.fields.forEach((field, index) => {
    const extra = next.fields[index];
    // push in a loop: spreading a large chunk into push() can overflow the call stack
    for (const value of extra.values) {
      field.values.push(value);
    }
    if (extra.nanos) {
      field.nanos ??= new Array<number>(field.values.length - extra.values.length).fill(0);
      for (const value of extra.nanos) {
        field.nanos.push(value);
      }
    } else if (field.nanos) {
      for (let i = 0; i < extra.values.length; i++) {
        field.nanos.push(0);
      }
    }
  });
  frame.length += next.length;
}

function newAccumulator(): RefAccumulator {
  return { emitted: false, frames: new Map(), schemas: new Map(), anonymousFrames: 0, dirty: false };
}

function isJSONLResponse(response: FetchResponse<Uint8Array | undefined>): boolean {
  return response.ok && (response.headers?.get?.('content-type') ?? '').toLowerCase().includes('jsonl');
}

function concat(parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((total, part) => total + part.length, 0));
  let offset = 0;
  for (const part of parts) {
    out.set(part, offset);
    offset += part.length;
  }
  return out;
}

/**
 * Converts the query service's JSONL query response into incremental query packets.
 *
 * - Browser ReadableStream chunks are arbitrary byte sequences, so lines are retained until their
 *   terminating newline has arrived.
 * - Later chunks of a frame (same refId and frameId) carry data only and are appended to the frame.
 * - The query runner replaces a packet that has the same key, so each packet holds the cumulative
 *   frames of one refId, and emissions are throttled to one per flush interval.
 * - An error for one query does not discard the data of the others. A Status record, which ends
 *   a stream that already started, is reported as an error as well.
 * - When the server did not stream (it falls back to one JSON body for requests it cannot
 *   stream, and returns JSON for failures) the body is handled like a regular query response.
 */
export function toChunkedDataQueryResponse(
  chunks: Observable<FetchResponse<Uint8Array | undefined>>,
  queries?: DataQuery[],
  options: ChunkedQueryOptions = {}
): Observable<DataQueryResponse> {
  const flushIntervalMs = options.flushIntervalMs ?? CHUNKED_QUERY_FLUSH_INTERVAL_MS;

  return new Observable((subscriber) => {
    const decoder = new TextDecoder();
    let remainder = '';
    let mode: 'unknown' | 'stream' | 'buffered' = 'unknown';
    let lastResponse: FetchResponse<Uint8Array | undefined> | undefined;
    const bodyParts: Uint8Array[] = [];

    // Seeded in query order: the query runner lists series in the order their packets first arrived,
    // and a regular response lists them in query order.
    const refs = new Map<string, RefAccumulator>();
    for (const query of queries ?? []) {
      if (!refs.has(query.refId)) {
        refs.set(query.refId, newAccumulator());
      }
    }
    const errors: DataQueryError[] = [];
    let errorsDirty = false;
    let traceIds: string[] | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let lastFlush = 0;

    const flush = () => {
      if (timer !== undefined) {
        clearTimeout(timer);
        timer = undefined;
      }
      lastFlush = Date.now();

      // A ref that comes first in query order is announced (empty) before a later ref's data, so
      // that a later ref that finishes earlier does not take its place.
      const entries = Array.from(refs);
      let last = -1;
      entries.forEach(([, acc], index) => {
        if (acc.dirty) {
          last = index;
        }
      });
      for (const [refId, acc] of entries.slice(0, last + 1)) {
        if (!acc.dirty && acc.emitted) {
          continue;
        }
        acc.dirty = false;
        acc.emitted = true;
        subscriber.next({
          key: `chunked-query-${refId}`,
          data: Array.from(acc.frames.values(), snapshotFrame),
          state: LoadingState.Streaming,
          traceIds,
        });
      }

      if (errorsDirty) {
        errorsDirty = false;
        // The query runner keeps the errors of the last packet that has any, so the packet is cumulative.
        subscriber.next({
          key: ERRORS_PACKET_KEY,
          data: [],
          error: errors[0],
          errors: [...errors],
          state: LoadingState.Error,
          traceIds,
        });
      }
    };

    const scheduleFlush = () => {
      if (timer !== undefined) {
        return;
      }
      const wait = Math.max(0, flushIntervalMs - (Date.now() - lastFlush));
      timer = setTimeout(() => {
        timer = undefined;
        flush();
      }, wait);
    };

    const accumulatorFor = (refId: string): RefAccumulator => {
      let acc = refs.get(refId);
      if (!acc) {
        acc = newAccumulator();
        refs.set(refId, acc);
      }
      return acc;
    };

    const handleFrame = (refId: string, event: ChunkedQueryEvent) => {
      const acc = accumulatorFor(refId);
      const json = event.frame!;

      if (json.schema) {
        // A chunk without a frame ID is a separate frame. Reusing a frame ID replaces that frame.
        const frameKey = event.frameId ?? `anonymous-${acc.anonymousFrames++}`;
        const frame = dataFrameFromJSON({ schema: json.schema, data: json.data });
        frame.refId ??= refId;
        acc.frames.set(frameKey, frame);
        acc.schemas.set(frameKey, json.schema);
      } else {
        const frame = event.frameId ? acc.frames.get(event.frameId) : undefined;
        const schema = event.frameId ? acc.schemas.get(event.frameId) : undefined;
        if (!frame || !schema) {
          throw new Error(`frame ${event.frameId ?? ''} continues a frame that has not started`);
        }
        if (json.data!.values.length !== frame.fields.length) {
          throw new Error('chunked frame continuation does not match the frame schema');
        }
        appendRows(frame, dataFrameFromJSON({ schema, data: json.data }));
      }
      acc.dirty = true;
    };

    const handleLine = (line: string, response: FetchResponse<Uint8Array | undefined>) => {
      if (line.trim().length === 0) {
        return;
      }

      let event: ChunkedQueryEvent;
      try {
        event = parseEvent(line);
      } catch (err) {
        throw new Error(
          `Invalid JSONL event in chunked datasource query response${err instanceof Error ? `: ${err.message}` : ''}`
        );
      }

      if (response.traceId && !traceIds) {
        traceIds = [response.traceId];
      }

      if (event.streamFailure) {
        errors.push(toQueryError(event, response));
        errorsDirty = true;
        scheduleFlush();
        return;
      }

      if (event.error) {
        errors.push(toQueryError(event, response));
        errorsDirty = true;
      }
      if (event.frame) {
        handleFrame(event.refId!, event);
      }
      if (event.error || event.frame) {
        scheduleFlush();
      }
    };

    const failWith = (err: unknown) => {
      flush();
      subscriber.error(err);
    };

    const subscription = chunks.subscribe({
      next: (response) => {
        try {
          lastResponse = response;
          if (mode === 'unknown') {
            mode = isJSONLResponse(response) ? 'stream' : 'buffered';
          }
          if (!response.data) {
            return;
          }

          if (mode === 'buffered') {
            bodyParts.push(response.data);
            return;
          }

          remainder += decoder.decode(response.data, { stream: true });
          const lines = remainder.split('\n');
          remainder = lines.pop() ?? '';
          for (const line of lines) {
            handleLine(line, response);
          }
        } catch (err) {
          failWith(err);
        }
      },
      error: (err) => failWith(err),
      complete: () => {
        try {
          if (mode === 'buffered' && lastResponse) {
            const text = new TextDecoder().decode(concat(bodyParts));
            let body: BackendDataSourceResponse | undefined;
            try {
              body = text.length ? JSON.parse(text) : undefined;
            } catch {
              body = undefined;
            }
            if (body === undefined && !lastResponse.ok) {
              const error = toResponseError(lastResponse);
              subscriber.next({ key: ERRORS_PACKET_KEY, data: [], error, errors: [error], state: LoadingState.Error });
            } else {
              subscriber.next(toDataQueryResponse({ ...lastResponse, data: body }, queries));
            }
            subscriber.complete();
            return;
          }

          remainder += decoder.decode();
          if (remainder.trim().length > 0) {
            throw new Error('Chunked datasource query response ended with an incomplete JSONL event');
          }

          flush();
          subscriber.next({
            key: COMPLETE_PACKET_KEY,
            data: [],
            state: errors.length > 0 ? LoadingState.Error : LoadingState.Done,
            traceIds,
          });
          subscriber.complete();
        } catch (err) {
          failWith(err);
        }
      },
    });

    return () => {
      if (timer !== undefined) {
        clearTimeout(timer);
        timer = undefined;
      }
      subscription.unsubscribe();
    };
  });
}
