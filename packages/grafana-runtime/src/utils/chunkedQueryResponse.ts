import { Observable, type Subscription } from 'rxjs';

import {
  type DataFrame,
  type DataFrameJSON,
  dataFrameFromJSON,
  type DataQuery,
  type DataQueryError,
  type DataQueryResponse,
  type Field,
  FieldType,
  LoadingState,
} from '@grafana/data';

import { type FetchResponse, isFetchError } from '../services';

import { type BackendDataSourceResponse, toDataQueryResponse } from './queryResponse';
import { toDataQueryError } from './toDataQueryError';

interface ChunkedQueryEvent {
  refId?: string;
  frameId?: string;
  frame?: Partial<DataFrameJSON>;
  status?: number;
  error?: string;
  /** A Kubernetes Status record: the stream failed after the response was committed. */
  streamFailure?: { message: string; code?: number };
}

interface RefAccumulator {
  frames: Map<string, DataFrame>;
  schemas: Map<string, DataFrameJSON['schema']>;
  anonymousFrames: number;
  /** Frame IDs that were continued by another frame, and take no more chunks. */
  closed: Set<string>;
}

const DEFAULT_PARTIAL_RESULTS_INTERVAL_MS = 500;

export interface ChunkedResponseOptions {
  /** Emit the frames received so far while the stream is read, before the complete response. */
  partialResults?: boolean;
  /** The shortest time between two partial responses. */
  partialResultsIntervalMs?: number;
}

/** The value of `meta.continues` on the first chunk of a frame that adds fields to an earlier frame. */
interface FrameContinuation {
  frameId: string;
  /** For each field of the new frame: the index of the same field in the earlier frame, or -1 if it is new. */
  fields: number[];
  fillValue?: number;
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

/** Append the values of `extra` (decoded with the schema of the first chunk) to `field`. */
function appendField(field: Field, extra: Field) {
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
}

/** Append the rows of `next` (a continuation decoded with the first chunk's schema) to `frame`. */
function appendRows(frame: DataFrame, next: DataFrame) {
  frame.fields.forEach((field, index) => appendField(field, next.fields[index]));
  frame.length += next.length;
}

interface FieldTypeInfo {
  frame?: string;
  nullable?: boolean;
}

/** The `typeInfo` (Go type, nullable) the plugin SDK writes in the schema of a field. */
function typeInfoOf(fieldSchema: unknown): FieldTypeInfo | undefined {
  const info = isObject(fieldSchema) ? fieldSchema.typeInfo : undefined;
  if (!isObject(info)) {
    return undefined;
  }
  return {
    frame: typeof info.frame === 'string' ? info.frame : undefined,
    nullable: info.nullable === true,
  };
}

/** The `meta.continues` of the schema of a frame, when it has a valid one. */
function continuationOf(schemaMeta: unknown): FrameContinuation | undefined {
  const value = isObject(schemaMeta) ? schemaMeta.continues : undefined;
  if (!isObject(value)) {
    return undefined;
  }
  const { frameId, fields, fillValue } = value;
  if (typeof frameId !== 'string' || !Array.isArray(fields) || !fields.every((j) => typeof j === 'number')) {
    throw new Error('meta.continues needs a frameId and a list of field indexes');
  }
  return { frameId, fields, fillValue: typeof fillValue === 'number' ? fillValue : undefined };
}

/**
 * The value of a new field in the rows of the earlier frame. The plugin SDK converts the fill value to the
 * type of the field, and keeps the zero value of the type when there is no fill value: null for a nullable
 * field, and 0, an empty string or false for a non-nullable number, string or boolean. Other types get null.
 */
function fillForNewField(field: Field, typeInfo: FieldTypeInfo | undefined, fillValue?: number) {
  const goType = typeInfo?.frame ?? '';
  if (field.type === FieldType.number && fillValue !== undefined) {
    return /^u?int/.test(goType) ? Math.trunc(fillValue) : fillValue;
  }
  if (typeInfo?.nullable) {
    return null;
  }
  switch (field.type) {
    case FieldType.number:
      return 0;
    case FieldType.string:
      return '';
    case FieldType.boolean:
      return false;
    default:
      return null;
  }
}

/**
 * Joins `next`, the first chunk of a frame that continues `earlier` with more fields, into `earlier`.
 * It follows data.JoinContinuation of the plugin SDK: the result has the fields of `next` in its order,
 * the rows of `earlier` followed by those of `next`, and the name and meta of `earlier`. A field that is
 * new gets the fill value, or the zero value of its type, in the rows of `earlier`. It validates before
 * it changes `earlier`.
 */
function joinContinuation(
  earlier: DataFrame,
  next: DataFrame,
  continues: FrameContinuation,
  schemaFields: unknown[]
): DataFrame {
  if (continues.fields.length !== next.fields.length) {
    throw new Error('continues.fields does not match the field count of the frame');
  }
  // For each field of the earlier frame, the field of `next` that maps to it.
  const mappedFrom = earlier.fields.map(() => -1);
  continues.fields.forEach((j, i) => {
    if (j === -1) {
      return;
    }
    if (!Number.isInteger(j) || j < 0 || j >= earlier.fields.length || mappedFrom[j] !== -1) {
      throw new Error(`continues.fields maps field ${i} to an invalid or repeated index ${j}`);
    }
    if (earlier.fields[j].type !== next.fields[i].type) {
      throw new Error(`field ${i} has a different type than field ${j} of the earlier frame`);
    }
    mappedFrom[j] = i;
  });
  if (mappedFrom.includes(-1)) {
    throw new Error('a field of the earlier frame has no field in the continuing frame');
  }
  for (const j of earlier.meta?.uniqueRowIdFields ?? []) {
    if (!Number.isInteger(j) || j < 0 || j >= earlier.fields.length) {
      throw new Error(`uniqueRowIdFields has index ${j}, and the earlier frame has ${earlier.fields.length} fields`);
    }
  }
  for (const frame of [earlier, next]) {
    if (frame.fields.some((f) => f.values.length !== frame.fields[0].values.length)) {
      throw new Error('the fields of a frame that is joined have different lengths');
    }
  }

  const earlierRows = earlier.length;
  const fields = next.fields.map((nextField, i) => {
    const j = continues.fields[i];
    if (j !== -1) {
      appendField(earlier.fields[j], nextField);
      return earlier.fields[j];
    }
    // A new field: the rows of the earlier frame get the fill value, or the zero value of the field.
    const fill = fillForNewField(nextField, typeInfoOf(schemaFields[i]), continues.fillValue);
    const values: unknown[] = new Array(earlierRows).fill(fill);
    for (const value of nextField.values) {
      values.push(value);
    }
    const nanos = nextField.nanos ? new Array<number>(earlierRows).fill(0).concat(nextField.nanos) : undefined;
    return { ...nextField, values, nanos };
  });

  const uniqueRowIdFields = earlier.meta?.uniqueRowIdFields;
  return {
    ...earlier,
    fields,
    length: earlierRows + next.length,
    meta: uniqueRowIdFields
      ? { ...earlier.meta, uniqueRowIdFields: uniqueRowIdFields.map((j) => mappedFrom[j]) }
      : earlier.meta,
  };
}

/**
 * A copy of `frame` that rows can be added to without changing `frame`: new fields with their own arrays. The
 * copy has no field state, which caches things computed from the values, such as calcs.
 */
function copyFrame(frame: DataFrame): DataFrame {
  return {
    ...frame,
    fields: frame.fields.map(({ state: _state, ...field }) => ({
      ...field,
      values: field.values.slice(),
      nanos: field.nanos?.slice(),
    })),
  };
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
 * - A frame whose first chunk has `meta.continues` adds fields to an earlier frame of the same refId.
 *   It is joined into that frame, as data.JoinContinuation of the plugin SDK does, and the earlier
 *   frame ID takes no more chunks. Only a chunk with a frame ID can continue a frame.
 * - The frames of a query come out in the order of `queries`, as in a regular query response.
 * - An error for one query does not discard the data of the others. A Status record, which ends
 *   a stream that already started, is reported as an error as well and keeps the frames before it.
 * - If the request fails after records were received, the frames are returned with the error, whether the
 *   connection failed or a later record could not be decoded. If it
 *   fails before any response arrived, `fallback` (the regular query, when given) answers instead,
 *   and otherwise the error is passed on. Once a response arrived, the server ran the query, so it
 *   is not sent again. A 401 as the first response also goes to the fallback, because the regular
 *   query refreshes the session and sends the request again.
 * - When the server did not stream (it falls back to one JSON body for requests it cannot
 *   stream, and returns JSON for failures) the body is handled like a regular query response.
 * - With `partialResults`, the frames received so far are also emitted while the stream is read, at most
 *   every `partialResultsIntervalMs`, as responses with LoadingState.Loading and no errors. Every response
 *   then has the same key, so that each one replaces the one before it in runRequest. A frame that was
 *   emitted is never changed afterwards: rows that arrive later go to a copy of it.
 */
export function toChunkedDataQueryResponse(
  chunks: Observable<FetchResponse<Uint8Array | undefined>>,
  queries?: DataQuery[],
  fallback?: () => Observable<DataQueryResponse>,
  options: ChunkedResponseOptions = {}
): Observable<DataQueryResponse> {
  const { partialResults = false, partialResultsIntervalMs = DEFAULT_PARTIAL_RESULTS_INTERVAL_MS } = options;
  // The key of every response of this request, when it emits partial results.
  const key = partialResults ? `chunked-${(queries ?? []).map((q) => q.refId).join(',')}` : undefined;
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
        refs.set(query.refId, { frames: new Map(), schemas: new Map(), anonymousFrames: 0, closed: new Set() });
      }
    }
    const errors: DataQueryError[] = [];
    let traceIds: string[] | undefined;
    // Set once the first record was handled. From then on, a failure keeps the frames received so far.
    let started = false;
    // Set when the observable has ended, so late events of the chunked request are ignored.
    let done = false;
    let subscription: Subscription | undefined;
    let fallbackSubscription: Subscription | undefined;
    // Frames that were emitted, and so must not change any more.
    const emitted = new WeakSet<DataFrame>();
    let lastPartialAt = 0;
    let partialTimer: ReturnType<typeof setTimeout> | undefined;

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
      if (key) {
        result.key = key;
      }
      if (errors.length > 0) {
        result.error = errors[0];
        result.errors = [...errors];
      }
      if (traceIds) {
        result.traceIds = traceIds;
      }
      return result;
    };

    // The frame with `frameKey`, copied first if it was emitted, so that it can be changed.
    const writableFrame = (acc: RefAccumulator, frameKey: string): DataFrame | undefined => {
      const frame = acc.frames.get(frameKey);
      if (!frame || !emitted.has(frame)) {
        return frame;
      }
      const copy = copyFrame(frame);
      acc.frames.set(frameKey, copy);
      return copy;
    };

    const emitPartial = () => {
      partialTimer = undefined;
      if (done) {
        return;
      }
      lastPartialAt = Date.now();
      const partial = toResponse();
      partial.data.forEach((frame) => emitted.add(frame));
      // Errors are reported with the complete response, so that a partial one never shows one too early.
      subscriber.next({ ...partial, state: LoadingState.Loading, error: undefined, errors: undefined });
    };

    // Emits the frames received so far soon, but at most once every partialResultsIntervalMs. Waiting for the
    // next tick also groups the records of the network chunks that arrive together into one response.
    const schedulePartial = () => {
      if (!partialResults || !started || done || partialTimer) {
        return;
      }
      partialTimer = setTimeout(emitPartial, Math.max(0, lastPartialAt + partialResultsIntervalMs - Date.now()));
    };

    const stopPartials = () => {
      clearTimeout(partialTimer);
      partialTimer = undefined;
    };

    const accumulatorFor = (refId: string): RefAccumulator => {
      let acc = refs.get(refId);
      if (!acc) {
        acc = { frames: new Map(), schemas: new Map(), anonymousFrames: 0, closed: new Set() };
        refs.set(refId, acc);
      }
      return acc;
    };

    const handleFrame = (refId: string, event: ChunkedQueryEvent) => {
      const acc = accumulatorFor(refId);
      const json = event.frame!;

      if (event.frameId && acc.closed.has(event.frameId)) {
        throw new Error(`frame ${event.frameId} was continued by another frame and takes no more chunks`);
      }

      // A later chunk with the frame ID of a frame that has started adds rows to that frame, whether
      // or not it repeats the schema. The rows are decoded with the schema of the first chunk.
      const frame = event.frameId ? writableFrame(acc, event.frameId) : undefined;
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
      // Only a chunk with a frame ID can continue a frame: later chunks refer to a frame by its ID.
      const continues = event.frameId ? continuationOf(json.schema.meta) : undefined;
      if (continues) {
        const earlier = writableFrame(acc, continues.frameId);
        if (acc.closed.has(continues.frameId)) {
          throw new Error(`frame ${frameKey} continues frame ${continues.frameId}, which was already continued`);
        }
        if (!earlier) {
          throw new Error(`frame ${frameKey} continues frame ${continues.frameId}, which has not started`);
        }
        // The joined frame takes the place of the earlier one, under the new frame ID, so that later chunks
        // of the new frame add rows to it.
        const joined = joinContinuation(earlier, first, continues, json.schema.fields);
        acc.frames = new Map(
          [...acc.frames].map(([key, f]) => (key === continues.frameId ? [frameKey, joined] : [key, f]))
        );
        acc.schemas.delete(continues.frameId);
        acc.schemas.set(frameKey, json.schema);
        acc.closed.add(continues.frameId);
        return;
      }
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

      // A Status record has no frame: it ends the stream with its error.
      if (event.streamFailure || event.error) {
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
      stopPartials();
      // Stop reading the chunked request.
      subscription?.unsubscribe();
      // Only a request that got no response yet, or a 401 as its first response, runs as a regular query.
      // Once the server answered, it ran the query: running it again would query the datasource twice.
      // A cancelled request is not run again.
      if (mode === 'unknown' && fallback && !(isFetchError(err) && err.cancelled)) {
        fallbackSubscription = fallback().subscribe({
          next: (response) => subscriber.next(response),
          error: (fallbackErr) => subscriber.error(fallbackErr),
          complete: () => subscriber.complete(),
        });
        return;
      }
      // The frames received so far are consistent, also when a record could not be decoded: a record changes them
      // only once it was checked. Keep them, so the user sees the data with the error rather than only the error.
      if (started) {
        errors.push(toDataQueryError(err));
        subscriber.next(toResponse());
        subscriber.complete();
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
          schedulePartial();
        } catch (err) {
          fail(err);
        }
      },
      error: (err) => fail(err),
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
          stopPartials();
          subscriber.next(toResponse());
          subscriber.complete();
        } catch (err) {
          fail(err);
        }
      },
    });

    return () => {
      stopPartials();
      subscription?.unsubscribe();
      fallbackSubscription?.unsubscribe();
    };
  });
}
