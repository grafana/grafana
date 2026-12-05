import { type TraceKeyValuePair } from '@grafana/data';

import { type TraceSpan, type TraceSpanReference } from '../types/trace';

import { countSummarySpans, getUnpruneParent, isSummarySpan, partitionAggregationTags } from './summary-span';

const summarySpan = { aggregation: { isSummary: true, isPreservedOutlier: false, spanCount: 3 } } as TraceSpan;
const preservedOutlierSpan = { aggregation: { isSummary: false, isPreservedOutlier: true } } as TraceSpan;
const normalSpan = {} as TraceSpan;

describe('isSummarySpan', () => {
  it('is true only for spans flagged as summaries', () => {
    expect(isSummarySpan(summarySpan)).toBe(true);
    expect(isSummarySpan(preservedOutlierSpan)).toBe(false);
    expect(isSummarySpan(normalSpan)).toBe(false);
  });
});

describe('countSummarySpans', () => {
  it('counts only summary spans', () => {
    expect(countSummarySpans([summarySpan, preservedOutlierSpan, normalSpan, summarySpan])).toBe(2);
  });

  it('returns 0 when there are no summary spans', () => {
    expect(countSummarySpans([preservedOutlierSpan, normalSpan])).toBe(0);
    expect(countSummarySpans([])).toBe(0);
  });
});

describe('getUnpruneParent', () => {
  const summary = { isSummary: true, isPreservedOutlier: false, spanCount: 3 };
  const childOf = (parent?: TraceSpan, spanID = parent?.spanID ?? 'abc') =>
    ({ refType: 'CHILD_OF', spanID, traceID: 't', span: parent }) as TraceSpanReference;
  const makeSpan = (spanID: string, refs: TraceSpanReference[], isSummary = false) =>
    ({ spanID, references: refs, aggregation: isSummary ? summary : undefined }) as TraceSpan;

  it('returns undefined for non-summary spans', () => {
    const parent = makeSpan('abc1', []);
    expect(getUnpruneParent(makeSpan('ff', [childOf(parent)]))).toBeUndefined();
  });

  it('returns the real parent span', () => {
    const parent = makeSpan('abc1', []);
    expect(getUnpruneParent(makeSpan('s1', [childOf(parent)], true))).toBe(parent);
  });

  it('climbs past summary parents to the real ancestor', () => {
    const grandparent = makeSpan('def2', []);
    const parentSummary = makeSpan('s1', [childOf(grandparent)], true);
    expect(getUnpruneParent(makeSpan('s2', [childOf(parentSummary)], true))).toBe(grandparent);
  });

  it('ignores FOLLOWS_FROM references', () => {
    const linked = makeSpan('abc1', []);
    const ref = { ...childOf(linked), refType: 'FOLLOWS_FROM' } as TraceSpanReference;
    expect(getUnpruneParent(makeSpan('s1', [ref], true))).toBeUndefined();
  });

  it('returns undefined when the parent reference is unresolved', () => {
    expect(getUnpruneParent(makeSpan('s1', [childOf(undefined, 'abc1')], true))).toBeUndefined();
  });

  it('returns undefined when all ancestors are summaries', () => {
    const root = makeSpan('s1', [], true);
    expect(getUnpruneParent(makeSpan('s2', [childOf(root)], true))).toBeUndefined();
  });

  it('returns undefined for non-hex parent IDs', () => {
    const parent = makeSpan('abc" || true', []);
    expect(getUnpruneParent(makeSpan('s1', [childOf(parent)], true))).toBeUndefined();
  });

  it('terminates on cyclic references', () => {
    const a = makeSpan('s1', [], true);
    const b = makeSpan('s2', [childOf(a)], true);
    a.references = [childOf(b)];
    expect(getUnpruneParent(a)).toBeUndefined();
  });
});

describe('partitionAggregationTags', () => {
  it('splits aggregation.* tags from the rest, preserving order', () => {
    const tags: TraceKeyValuePair[] = [
      { key: 'http.method', value: 'POST' },
      { key: 'aggregation.is_summary', value: 'true' },
      { key: 'http.status_code', value: '200' },
      { key: 'aggregation.span_count', value: '3' },
    ];

    const { aggregationTags, otherTags } = partitionAggregationTags(tags);

    expect(aggregationTags.map((t) => t.key)).toEqual(['aggregation.is_summary', 'aggregation.span_count']);
    expect(otherTags.map((t) => t.key)).toEqual(['http.method', 'http.status_code']);
  });

  it('returns an empty aggregation list when no aggregation.* tags are present', () => {
    const tags: TraceKeyValuePair[] = [{ key: 'http.method', value: 'POST' }];

    const { aggregationTags, otherTags } = partitionAggregationTags(tags);

    expect(aggregationTags).toEqual([]);
    expect(otherTags).toEqual(tags);
  });

  it('handles an empty tag list', () => {
    expect(partitionAggregationTags([])).toEqual({ aggregationTags: [], otherTags: [] });
  });
});
