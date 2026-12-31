import { type Trace, type TraceSpan } from '../types/trace';
import { formatDuration } from '../utils/date';

function isSpanKind(span: TraceSpan, kind: 'client' | 'server') {
  if (span.kind) {
    return span.kind.toLowerCase() === kind;
  }
  return (
    Array.isArray(span.tags) &&
    span.tags.some((tag) => tag.key === 'span.kind' && String(tag.value).toLowerCase() === kind)
  );
}

function isSameProcess(left: TraceSpan, right: TraceSpan) {
  if (left.processID === right.processID) {
    return true;
  }

  const leftProcess = left.process;
  const rightProcess = right.process;
  if (
    leftProcess.serviceName !== rightProcess.serviceName ||
    leftProcess.serviceNamespace !== rightProcess.serviceNamespace ||
    leftProcess.tags.length !== rightProcess.tags.length
  ) {
    return false;
  }

  return leftProcess.tags.every(
    (tag, index) => tag.key === rightProcess.tags[index].key && tag.value === rightProcess.tags[index].value
  );
}

function getSynchronousContainmentAdjustment(parent: TraceSpan, child: TraceSpan) {
  const parentEnd = parent.startTime + parent.duration;
  const childEnd = child.startTime + child.duration;

  if (childEnd <= parentEnd) {
    return 0;
  }
  if (child.duration < parent.duration) {
    return parentEnd - childEnd;
  }

  return parent.startTime - child.startTime;
}

function connectReferences(spans: TraceSpan[]) {
  const spansById = new Map(spans.map((span) => [span.spanID, span]));

  for (const span of spans) {
    span.references = span.references.map((reference) => ({
      ...reference,
      span: spansById.get(reference.spanID),
    }));
    span.subsidiarilyReferencedBy = (span.subsidiarilyReferencedBy ?? []).map((reference) => ({
      ...reference,
      span: spansById.get(reference.spanID),
    }));
  }
}

/**
 * Creates an adjusted display trace without changing source timestamps.
 *
 * Causal references establish a start-time lower bound for a child. A direct
 * CHILD_OF client-to-server relationship additionally establishes a synchronous end bound.
 * Descendants on the same process inherit the parent's clock offset.
 */
export function adjustTraceClockSkew(trace: Trace): Trace {
  if (trace.spans.length === 0) {
    return { ...trace, spans: [] };
  }
  if (trace.spans.some((span) => span.clockSkew)) {
    return trace;
  }

  const spansById = new Map<string, TraceSpan>();
  const sourceSpansById = new Map(trace.spans.map((span) => [span.spanID, span]));
  const adjustedSpans = trace.spans.map((sourceSpan) => {
    const span: TraceSpan = {
      ...sourceSpan,
      startTime: sourceSpan.startTime,
      logs: sourceSpan.logs.map((log) => ({ ...log })),
      references: sourceSpan.references.map((reference) => ({ ...reference, span: undefined })),
      warnings: [...sourceSpan.warnings],
      childSpanIds: [...sourceSpan.childSpanIds],
      subsidiarilyReferencedBy: [...(sourceSpan.subsidiarilyReferencedBy ?? [])],
      clockSkew: undefined,
    };
    spansById.set(span.spanID, span);
    return span;
  });
  const applied = new Set<string>();
  const applying = new Set<string>();

  const applyAdjustment = (span: TraceSpan) => {
    if (applied.has(span.spanID) || applying.has(span.spanID)) {
      return;
    }
    applying.add(span.spanID);

    const sourceSpan = sourceSpansById.get(span.spanID)!;
    const causalParents = sourceSpan.references
      .filter((reference) => reference.refType === 'CHILD_OF' || reference.refType === 'FOLLOWS_FROM')
      .map((reference) => spansById.get(reference.spanID))
      .filter((parent): parent is TraceSpan => parent !== undefined);
    causalParents.forEach(applyAdjustment);

    const primaryReference =
      sourceSpan.references.find((reference) => reference.refType === 'CHILD_OF') ??
      sourceSpan.references.find((reference) => reference.refType === 'FOLLOWS_FROM');
    const primaryParent = primaryReference ? spansById.get(primaryReference.spanID) : undefined;
    let adjustment =
      primaryParent && isSameProcess(primaryParent, sourceSpan) ? (primaryParent.clockSkew?.adjustment ?? 0) : 0;
    let source: 'causal' | 'client-server' | 'inherited' = 'inherited';

    span.startTime = sourceSpan.startTime + adjustment;

    const latestCausalStart = causalParents.reduce(
      (latest, parent) => Math.max(latest, parent.startTime),
      Number.NEGATIVE_INFINITY
    );
    if (span.startTime < latestCausalStart) {
      adjustment += latestCausalStart - span.startTime;
      span.startTime = latestCausalStart;
      source = 'causal';
    }

    const clientParent = sourceSpan.references
      .filter((reference) => reference.refType === 'CHILD_OF')
      .map((reference) => spansById.get(reference.spanID))
      .find((parent): parent is TraceSpan => parent !== undefined && isSpanKind(parent, 'client'));
    if (clientParent && isSpanKind(span, 'server')) {
      const containmentAdjustment = getSynchronousContainmentAdjustment(clientParent, span);
      const causalMinimum = latestCausalStart - sourceSpan.startTime;
      const desiredAdjustment = adjustment + containmentAdjustment;
      if (containmentAdjustment !== 0 && desiredAdjustment >= causalMinimum) {
        adjustment = desiredAdjustment;
        span.startTime = sourceSpan.startTime + adjustment;
        source = 'client-server';
      }
    }

    if (adjustment !== 0) {
      span.clockSkew = {
        adjustment,
        originalStartTime: sourceSpan.startTime,
        source,
      };
      span.warnings = [
        ...span.warnings,
        `Best-effort causal correction ${formatClockSkewAdjustment(adjustment)} (${
          source === 'client-server'
            ? 'inferred from client/server spans'
            : source === 'causal'
              ? 'required by parent-child causality'
              : 'inherited from parent process'
        }).`,
      ];
    }

    span.logs = sourceSpan.logs.map((log) => ({ ...log, timestamp: log.timestamp + adjustment }));
    applying.delete(span.spanID);
    applied.add(span.spanID);
  };

  adjustedSpans.forEach(applyAdjustment);

  connectReferences(adjustedSpans);

  const bounds = adjustedSpans.reduce(
    (current, span) => ({
      startTime: Math.min(current.startTime, span.startTime),
      endTime: Math.max(current.endTime, span.startTime + span.duration),
    }),
    { startTime: Number.POSITIVE_INFINITY, endTime: Number.NEGATIVE_INFINITY }
  );
  const { startTime, endTime } = bounds;

  for (const span of adjustedSpans) {
    span.relativeStartTime = span.startTime - startTime;
    span.childSpanIds.sort((leftId, rightId) => {
      const left = spansById.get(leftId);
      const right = spansById.get(rightId);
      return (right?.startTime ?? 0) + (right?.duration ?? 0) - ((left?.startTime ?? 0) + (left?.duration ?? 0));
    });
  }

  return {
    ...trace,
    startTime,
    endTime,
    duration: endTime - startTime,
    spans: adjustedSpans,
  };
}

export function traceHasClockSkewAdjustment(trace: Trace) {
  return adjustTraceClockSkew(trace).spans.some((span) => span.clockSkew !== undefined);
}

export function getSourceSpanStartTime(span: TraceSpan) {
  return span.clockSkew?.originalStartTime ?? span.startTime;
}

export function formatClockSkewAdjustment(adjustment: number) {
  const magnitude = formatDuration(Math.abs(adjustment));
  return `${adjustment > 0 ? '+' : '-'}${magnitude}`;
}
