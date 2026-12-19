import memoizedTraceCriticalPath from '../CriticalPath';
import { getItem } from '../TracePageHeader/SpanGraph';
import { type TraceResponse, type TraceSpanData } from '../types/trace';

import { adjustTraceClockSkew } from './adjust-clock-skew';
import transformTraceData from './transform-trace-data';

const traceID = 'trace-1';

function makeSpan(overrides: Partial<TraceSpanData> & Pick<TraceSpanData, 'spanID'>): TraceSpanData {
  return {
    traceID,
    processID: overrides.spanID,
    operationName: overrides.spanID,
    startTime: 100,
    duration: 100,
    logs: [],
    tags: [],
    references: [],
    flags: 0,
    ...overrides,
  };
}

function makeTrace(spans: TraceSpanData[]) {
  const response: TraceResponse = {
    traceID,
    processes: Object.fromEntries(
      spans.map((span) => [span.processID, { serviceName: `service-${span.processID}`, tags: [] }])
    ),
    spans,
  };
  return transformTraceData(response)!;
}

function clientServerTrace(server: Partial<TraceSpanData>, client: Partial<TraceSpanData> = {}) {
  return makeTrace([
    makeSpan({
      spanID: 'client',
      processID: 'client-process',
      kind: 'client',
      ...client,
    }),
    makeSpan({
      spanID: 'server',
      processID: 'server-process',
      kind: 'server',
      references: [{ refType: 'CHILD_OF', traceID, spanID: 'client' }],
      ...server,
    }),
  ]);
}

describe('adjustTraceClockSkew', () => {
  it.each([
    ['starts before the client', { startTime: 80, duration: 80 }, 20, 'causal', 'required by parent-child causality'],
    [
      'ends after the client',
      { startTime: 120, duration: 100 },
      -20,
      'client-server',
      'inferred from client/server spans',
    ],
  ])('aligns a short server span that %s', (_name, server, expected, source, explanation) => {
    const adjusted = adjustTraceClockSkew(clientServerTrace(server));

    expect(adjusted.spans.find((span) => span.spanID === 'server')).toMatchObject({
      startTime: server.startTime! + expected,
      clockSkew: {
        adjustment: expected,
        originalStartTime: server.startTime,
        source,
      },
      warnings: [`Best-effort causal correction ${expected > 0 ? '+' : '-'}20μs (${explanation}).`],
    });
  });

  it.each([
    ['starts before the client', 90, 130, 10],
    ['starts within the client', 190, 130, -90],
  ])('aligns the start of an equal or longer server span that %s', (_name, startTime, duration, expected) => {
    const adjusted = adjustTraceClockSkew(clientServerTrace({ startTime, duration }));
    expect(adjusted.spans.find((span) => span.spanID === 'server')?.clockSkew?.adjustment).toBe(expected);
  });

  it('leaves a server span already contained by its client unchanged', () => {
    const adjusted = adjustTraceClockSkew(clientServerTrace({ startTime: 110, duration: 80 }));
    const server = adjusted.spans.find((span) => span.spanID === 'server')!;

    expect(server.startTime).toBe(110);
    expect(server.clockSkew).toBeUndefined();
    expect(server.warnings).toEqual([]);
  });

  it('recognizes legacy span.kind tags', () => {
    const trace = clientServerTrace({ kind: undefined, startTime: 80, duration: 80 });
    trace.spans[0].kind = undefined;
    trace.spans[0].tags = [{ key: 'span.kind', value: 'client' }];
    trace.spans[1].kind = undefined;
    trace.spans[1].tags = [{ key: 'span.kind', value: 'server' }];

    expect(adjustTraceClockSkew(trace).spans[1].clockSkew?.adjustment).toBe(20);
  });

  it('recognizes OTel kind names case-insensitively', () => {
    const trace = clientServerTrace({ kind: 'SERVER', startTime: 80, duration: 80 }, { kind: 'CLIENT' });
    expect(adjustTraceClockSkew(trace).spans[1].clockSkew?.adjustment).toBe(20);
  });

  it.each(['internal', 'producer', 'consumer'])('enforces child start causality for %s spans', (kind) => {
    const adjusted = adjustTraceClockSkew(clientServerTrace({ kind, startTime: 80, duration: 140 }));
    expect(adjusted.spans.find((span) => span.spanID === 'server')).toMatchObject({
      startTime: 100,
      clockSkew: { adjustment: 20, source: 'causal' },
    });
  });

  it('enforces start causality without client/server end containment across FOLLOWS_FROM', () => {
    const adjusted = adjustTraceClockSkew(
      clientServerTrace({
        startTime: 80,
        duration: 140,
        references: [{ refType: 'FOLLOWS_FROM', traceID, spanID: 'client' }],
      })
    );
    const server = adjusted.spans.find((span) => span.spanID === 'server')!;

    expect(server.startTime).toBe(100);
    expect(server.startTime + server.duration).toBe(240);
    expect(server.clockSkew).toEqual({ adjustment: 20, originalStartTime: 80, source: 'causal' });
  });

  it('leaves a causally valid non-client/server child unchanged even when it ends after its parent', () => {
    const adjusted = adjustTraceClockSkew(clientServerTrace({ kind: 'internal', startTime: 120, duration: 180 }));
    const child = adjusted.spans.find((span) => span.spanID === 'server')!;

    expect(child.startTime).toBe(120);
    expect(child.startTime + child.duration).toBe(300);
    expect(child.clockSkew).toBeUndefined();
  });

  it('uses a direct CHILD_OF relationship when other references are present', () => {
    const adjusted = adjustTraceClockSkew(
      clientServerTrace({
        startTime: 80,
        duration: 80,
        references: [
          { refType: 'FOLLOWS_FROM', traceID, spanID: 'external' },
          { refType: 'CHILD_OF', traceID, spanID: 'client' },
        ],
      })
    );

    expect(adjusted.spans.find((span) => span.spanID === 'server')?.clockSkew?.adjustment).toBe(20);
  });

  it('satisfies every causal reference while applying end containment only to CHILD_OF client/server', () => {
    const trace = makeTrace([
      makeSpan({ spanID: 'client', processID: 'client', kind: 'client', startTime: 100, duration: 100 }),
      makeSpan({ spanID: 'follows', processID: 'follows', kind: 'internal', startTime: 150, duration: 50 }),
      makeSpan({
        spanID: 'server',
        processID: 'server',
        kind: 'server',
        startTime: 80,
        duration: 140,
        references: [
          { refType: 'FOLLOWS_FROM', traceID, spanID: 'follows' },
          { refType: 'CHILD_OF', traceID, spanID: 'client' },
        ],
      }),
    ]);

    const server = adjustTraceClockSkew(trace).spans.find((span) => span.spanID === 'server')!;
    expect(server.startTime).toBe(150);
    expect(server.clockSkew?.source).toBe('causal');
  });

  it('shifts nested descendants and logs with the server process', () => {
    const trace = makeTrace([
      makeSpan({ spanID: 'client', processID: 'client-process', kind: 'client' }),
      makeSpan({
        spanID: 'server',
        processID: 'server-process',
        kind: 'server',
        startTime: 80,
        duration: 120,
        references: [{ refType: 'CHILD_OF', traceID, spanID: 'client' }],
        logs: [{ timestamp: 90, fields: [] }],
      }),
      makeSpan({
        spanID: 'nested',
        processID: 'server-process',
        kind: 'internal',
        startTime: 100,
        duration: 30,
        references: [{ refType: 'CHILD_OF', traceID, spanID: 'server' }],
        logs: [{ timestamp: 110, fields: [] }],
      }),
    ]);
    const sourceServer = trace.spans.find((span) => span.spanID === 'server')!;
    const sourceNested = trace.spans.find((span) => span.spanID === 'nested')!;
    sourceNested.processID = 'data-frame-pseudo-process';
    sourceNested.process = { ...sourceServer.process, tags: [...sourceServer.process.tags] };

    const adjusted = adjustTraceClockSkew(trace);
    const server = adjusted.spans.find((span) => span.spanID === 'server')!;
    const nested = adjusted.spans.find((span) => span.spanID === 'nested')!;

    expect(server.startTime).toBe(100);
    expect(server.logs[0].timestamp).toBe(110);
    expect(nested.startTime).toBe(120);
    expect(nested.logs[0].timestamp).toBe(130);
    expect(nested.clockSkew).toEqual({
      adjustment: 20,
      originalStartTime: 100,
      source: 'inherited',
    });
  });

  it('recomputes display bounds and reference pointers without mutating source times or logs', () => {
    const source = clientServerTrace({
      startTime: 50,
      duration: 50,
      logs: [{ timestamp: 60, fields: [] }],
    });
    const sourceServer = source.spans.find((span) => span.spanID === 'server')!;
    const sourceStart = sourceServer.startTime;
    const sourceLogTime = sourceServer.logs[0].timestamp;

    const adjusted = adjustTraceClockSkew(source);
    const server = adjusted.spans.find((span) => span.spanID === 'server')!;

    expect(adjusted.startTime).toBe(100);
    expect(adjusted.endTime).toBe(200);
    expect(adjusted.duration).toBe(100);
    expect(server.relativeStartTime).toBe(0);
    expect(server.references[0].span?.spanID).toBe('client');
    expect(sourceServer.startTime).toBe(sourceStart);
    expect(sourceServer.logs[0].timestamp).toBe(sourceLogTime);
    expect(sourceServer.clockSkew).toBeUndefined();
  });

  it('feeds adjusted timestamps to the critical path and minimap', () => {
    const adjusted = adjustTraceClockSkew(clientServerTrace({ startTime: 80, duration: 100 }));
    const server = adjusted.spans.find((span) => span.spanID === 'server')!;
    const criticalPath = memoizedTraceCriticalPath(adjusted);

    expect(getItem(server).valueOffset).toBe(0);
    expect(criticalPath).toContainEqual({
      spanId: 'server',
      section_start: 100,
      section_end: 200,
    });
  });

  it('does not reapply or remove an existing display adjustment', () => {
    const first = adjustTraceClockSkew(clientServerTrace({ startTime: 80, duration: 80 }));
    const second = adjustTraceClockSkew(first);

    expect(second).toBe(first);
    expect(second.spans.find((span) => span.spanID === 'server')?.clockSkew?.adjustment).toBe(20);
  });
});
