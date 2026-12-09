import { Observable, type Subscription } from 'rxjs';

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
import { toDataQueryError } from './toDataQueryError';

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
  frames: Map<string, DataFrame>;
  schemas: Map<string, DataFrameJSON['schema']>;
  anonymousFrames: number;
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
 * Converts the query service's JSONL query response into one query response.
 *
 * The frames are accumulated while the stream is read, and a single response is emitted when the
 * stream ends, so consumers see the same complete result as for a regular query. The stream
 * ends when the server closes it: there is no terminal record, so a stream that is cut cleanly
 * between two lines cannot be told apart from a complete one.
 *
 * - Browser ReadableStream chunks are arbitrary byte sequences, so lines are retained until their
 *   terminating newline has arrived. Only newly decoded text is searched for the newline.
 * - Later chunks of a frame (same refId and frameId) add their rows to the frame, as the chunked
 *   response protocol defines. They normally carry data only, and a repeated schema is ignored.
 * - An error for one query does not discard the data of the others. A Status record, which ends
 *   a stream that already started, is reported as an error as well and keeps the frames before it.
 * - If the request fails after records were received, the frames are returned with the error. If it
 *   fails before the first record was handled, `fallback` (the regular query, when given) answers
 *   instead, and otherwise the error is passed on.
 * - When the server did not stream (it falls back to one JSON body for requests it cannot
 *   stream, and returns JSON for failures) the body is handled like a regular query response.
 */
export function toChunkedDataQueryResponse(
  chunks: Observable<FetchResponse<Uint8Array | undefined>>,
  queries?: DataQuery[],
  fallback?: () => Observable<DataQueryResponse>
): Observable<DataQueryResponse> {
  return new Observable((subscriber) => {
    const decoder = new TextDecoder();
    // The text of the line that has not been terminated yet.
    let partialLine = '';
    let mode: 'unknown' | 'stream' | 'buffered' = 'unknown';
    let lastResponse: FetchResponse<Uint8Array | undefined> | undefined;
    const bodyParts: Uint8Array[] = [];

    // Seeded in query order, so frames come out in the order a regular query response lists them.
    const refs = new Map<string, RefAccumulator>();
    for (const query of queries ?? []) {
      if (!refs.has(query.refId)) {
        refs.set(query.refId, { frames: new Map(), schemas: new Map(), anonymousFrames: 0 });
      }
    }
    const errors: DataQueryError[] = [];
    let traceIds: string[] | undefined;
    // Set once the first record was handled. Before that nothing was delivered, so the request can
    // still be answered by the fallback.
    let started = false;
    // Set when the observable has ended, so late events of the chunked request are ignored.
    let done = false;
    let subscription: Subscription | undefined;
    let fallbackSubscription: Subscription | undefined;

    const toResponse = (): DataQueryResponse => {
      const data: DataFrame[] = [];
      for (const acc of refs.values()) {
        for (const frame of acc.frames.values()) {
          data.push(frame);
        }
      }
      const result: DataQueryResponse = {
        data,
        state: errors.length > 0 ? LoadingState.Error : LoadingState.Done,
      };
      if (errors.length > 0) {
        result.error = errors[0];
        result.errors = [...errors];
      }
      if (traceIds) {
        result.traceIds = traceIds;
      }
      return result;
    };

    const accumulatorFor = (refId: string): RefAccumulator => {
      let acc = refs.get(refId);
      if (!acc) {
        acc = { frames: new Map(), schemas: new Map(), anonymousFrames: 0 };
        refs.set(refId, acc);
      }
      return acc;
    };

    const handleFrame = (refId: string, event: ChunkedQueryEvent) => {
      const acc = accumulatorFor(refId);
      const json = event.frame!;

      // A later chunk with the frame ID of a frame that has started adds rows to that frame, whether
      // or not it repeats the schema. The rows are decoded with the schema of the first chunk.
      const frame = event.frameId ? acc.frames.get(event.frameId) : undefined;
      const schema = event.frameId ? acc.schemas.get(event.frameId) : undefined;
      if (frame && schema) {
        if (json.data) {
          if (json.data.values.length !== frame.fields.length) {
            throw new Error('chunked frame continuation does not match the frame schema');
          }
          appendRows(frame, dataFrameFromJSON({ schema, data: json.data }));
        }
        return;
      }

      if (!json.schema) {
        throw new Error(`frame ${event.frameId ?? ''} continues a frame that has not started`);
      }
      // A chunk without a frame ID is a separate frame.
      const frameKey = event.frameId ?? `anonymous-${acc.anonymousFrames++}`;
      const first = dataFrameFromJSON({ schema: json.schema, data: json.data });
      first.refId ??= refId;
      acc.frames.set(frameKey, first);
      acc.schemas.set(frameKey, json.schema);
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
        // The stream already delivered its error, so a later failure must not be answered by the fallback.
        started = true;
        return;
      }

      if (event.error) {
        errors.push(toQueryError(event, response));
      }
      if (event.frame) {
        handleFrame(event.refId!, event);
      }
      started = true;
    };

    const fail = (err: unknown) => {
      if (done) {
        return;
      }
      done = true;
      // Stop reading the chunked request.
      subscription?.unsubscribe();
      if (!started && fallback) {
        fallbackSubscription = fallback().subscribe({
          next: (response) => subscriber.next(response),
          error: (fallbackErr) => subscriber.error(fallbackErr),
          complete: () => subscriber.complete(),
        });
        return;
      }
      subscriber.error(err);
    };

    // Splits the newly decoded text into lines. Searching only `text` keeps the cost linear in the
    // size of the response, however long a single line is.
    const handleText = (text: string, response: FetchResponse<Uint8Array | undefined>) => {
      let start = 0;
      for (let end = text.indexOf('\n'); end !== -1; end = text.indexOf('\n', start)) {
        const line = partialLine + text.slice(start, end);
        partialLine = '';
        start = end + 1;
        handleLine(line, response);
      }
      partialLine += text.slice(start);
    };

    subscription = chunks.subscribe({
      next: (response) => {
        if (done) {
          return;
        }
        try {
          lastResponse = response;
          if (mode === 'unknown' && response.status === 401 && fallback) {
            // chunked() does not refresh the session. Let the regular query answer: fetch() rotates the
            // token and sends the request again.
            fail(toResponseError(response));
            return;
          }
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

          handleText(decoder.decode(response.data, { stream: true }), response);
        } catch (err) {
          fail(err);
        }
      },
      error: (err) => {
        if (done) {
          return;
        }
        // The request failed while the response was being read. Keep what was received, so the
        // user sees the data with the error rather than only the error.
        if (mode === 'stream' && started) {
          done = true;
          errors.push(toDataQueryError(err));
          subscriber.next(toResponse());
          subscriber.complete();
          return;
        }
        fail(err);
      },
      complete: () => {
        if (done) {
          return;
        }
        try {
          if (mode === 'buffered' && lastResponse) {
            const text = new TextDecoder().decode(concat(bodyParts));
            let body: BackendDataSourceResponse | undefined;
            try {
              body = text.length ? JSON.parse(text) : undefined;
            } catch {
              body = undefined;
            }
            done = true;
            if (body === undefined && !lastResponse.ok) {
              const error = toResponseError(lastResponse);
              subscriber.next({ data: [], error, errors: [error], state: LoadingState.Error });
            } else {
              subscriber.next(toDataQueryResponse({ ...lastResponse, data: body }, queries));
            }
            subscriber.complete();
            return;
          }

          partialLine += decoder.decode();
          if (partialLine.trim().length > 0) {
            throw new Error('Chunked datasource query response ended with an incomplete JSONL event');
          }

          done = true;
          subscriber.next(toResponse());
          subscriber.complete();
        } catch (err) {
          fail(err);
        }
      },
    });

    return () => {
      subscription?.unsubscribe();
      fallbackSubscription?.unsubscribe();
    };
  });
}
