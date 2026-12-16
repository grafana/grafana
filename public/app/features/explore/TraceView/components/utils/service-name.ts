import { type TraceKeyValuePair } from '@grafana/data';
import { INSTRUMENTATION_SCOPE, SPAN_KIND, type SpanBarOptions, TAG } from '@grafana/o11y-ds-frontend';

import { type TraceProcess, type TraceSpan } from '../types/trace';

/**
 * Returns a display-friendly service identifier that includes the namespace when present.
 * Format: "namespace/serviceName" (when namespace exists) or "serviceName" (when it doesn't).
 *
 * This is used consistently across the trace view for:
 * - Span bar labels
 * - Hover tooltips
 * - Color key generation (so same-named services in different namespaces get distinct colors)
 * - Span detail overview
 * - Trace name generation
 */
export function getServiceDisplayName(process: TraceProcess): string {
  if (process.serviceNamespace) {
    return `${process.serviceNamespace}/${process.serviceName}`;
  }
  return process.serviceName;
}

/**
 * Returns a unique key for the service, incorporating namespace when present.
 * Used for color assignment and service deduplication.
 */
export function getServiceColorKey(process: TraceProcess): string {
  return getServiceDisplayName(process);
}

/**
 * Returns the value of a tag on the span, looking at its attributes before its resource attributes.
 */
export function findSpanTagValue(span: TraceSpan, key: string): string | undefined {
  const match = (kv: TraceKeyValuePair) => kv.key === key;
  const found = span.tags?.find(match) ?? span.process?.tags?.find(match);
  return found === undefined ? undefined : String(found.value);
}

/**
 * Returns the key that sets a span's color, as the span bar options choose it.
 * A span that lacks the chosen span kind, instrumentation scope, or tag keeps its service color.
 */
export function getSpanColorKey(span: TraceSpan, spanBarOptions: SpanBarOptions | undefined): string {
  const colorBy = spanBarOptions?.colorBy;
  if (colorBy === SPAN_KIND && span.kind) {
    return span.kind;
  }
  if (colorBy === INSTRUMENTATION_SCOPE && span.instrumentationLibraryName) {
    return span.instrumentationLibraryName;
  }
  const colorTag = spanBarOptions?.colorTag?.trim() ?? '';
  if (colorBy === TAG && colorTag !== '') {
    const value = findSpanTagValue(span, colorTag);
    if (value !== undefined && value !== '') {
      return value;
    }
  }
  return getServiceColorKey(span.process);
}
