// Two trace shapes, so one stack shows both prune banners:
//
//   checkout           -> wide fan-outs of identical leaf spans. Stored raw, so
//                         Tempo prunes them on read when span_pruning=true
//                         (PRUNED_ON_READ).
//   checkout-prepruned -> already contains a summary span carrying
//                         aggregation.is_summary=true, as if an upstream collector
//                         had pruned it. Tempo reports PRUNED_ON_WRITE even with
//                         pruning off, and skips pruning the trace.
//
// Pruning groups LEAF spans by name plus identical values of the group-by
// attributes, so the repeated leaves carry fixed attributes only.
import { sleep } from 'k6';
import tracing from 'k6/x/tracing';
import { randomIntBetween } from 'https://jslib.k6.io/k6-utils/1.2.0/index.js';

export const options = {
  vus: 1,
  duration: __ENV.DURATION || '30m',
};

const client = new tracing.Client({
  endpoint: __ENV.ENDPOINT || 'tempo:4317',
  exporter: tracing.EXPORTER_OTLP,
  tls: { insecure: true },
});

function builder() {
  const spans = [];
  return {
    spans,
    add(span) {
      spans.push(span);
      return spans.length - 1;
    },
    fanOut(count, span) {
      for (let i = 0; i < count; i++) {
        spans.push(span);
      }
    },
  };
}

const shop = { attributes: { namespace: 'shop' } };

function checkoutTrace() {
  const b = builder();

  const root = b.add({
    service: 'shop-backend',
    name: 'checkout',
    duration: { min: 1200, max: 2600 },
    attributeSemantics: tracing.SEMANTICS_HTTP,
    resource: shop,
  });

  const fetchArticles = b.add({
    service: 'article-service',
    name: 'fetch-articles',
    parentIdx: root,
    duration: { min: 300, max: 700 },
    resource: shop,
  });
  b.fanOut(20, {
    service: 'article-service',
    name: 'fetch-article',
    parentIdx: fetchArticles,
    duration: { min: 4, max: 25 },
    attributes: { 'cache.hit': false },
    resource: shop,
  });

  const settle = b.add({
    service: 'billing-service',
    name: 'settle',
    parentIdx: root,
    duration: { min: 200, max: 600 },
    resource: { attributes: { namespace: 'billing' } },
  });
  b.fanOut(12, {
    service: 'billing-service',
    name: 'charge-item',
    parentIdx: settle,
    duration: { min: 5, max: 30 },
    attributes: { 'payment.method': 'card' },
    resource: { attributes: { namespace: 'billing' } },
  });

  return { spans: b.spans };
}

// What an upstream spanpruning processor emits: one summary span in place of the
// 20 fetch-article leaves, plus a few leaves it left alone.
function prePrunedTrace() {
  const b = builder();

  const root = b.add({
    service: 'shop-backend',
    name: 'checkout-prepruned',
    duration: { min: 1200, max: 2600 },
    attributeSemantics: tracing.SEMANTICS_HTTP,
    resource: shop,
  });

  const fetchArticles = b.add({
    service: 'article-service',
    name: 'fetch-articles',
    parentIdx: root,
    duration: { min: 300, max: 700 },
    resource: shop,
  });
  b.add({
    service: 'article-service',
    name: 'fetch-article',
    parentIdx: fetchArticles,
    duration: { min: 140, max: 160 },
    attributes: {
      'cache.hit': false,
      'aggregation.is_summary': true,
      'aggregation.span_count': 20,
      'aggregation.duration_min_ns': 4000000,
      'aggregation.duration_max_ns': 25000000,
      'aggregation.duration_avg_ns': 12000000,
      'aggregation.duration_total_ns': 240000000,
    },
    resource: shop,
  });

  const settle = b.add({
    service: 'billing-service',
    name: 'settle',
    parentIdx: root,
    duration: { min: 200, max: 600 },
    resource: { attributes: { namespace: 'billing' } },
  });
  b.fanOut(8, {
    service: 'billing-service',
    name: 'charge-item',
    parentIdx: settle,
    duration: { min: 5, max: 30 },
    attributes: { 'payment.method': 'card' },
    resource: { attributes: { namespace: 'billing' } },
  });

  return { spans: b.spans };
}

export default function () {
  const template = randomIntBetween(1, 2) === 1 ? checkoutTrace() : prePrunedTrace();
  client.push(new tracing.TemplatedGenerator(template).traces());
  sleep(randomIntBetween(1, 3));
}

export function teardown() {
  client.shutdown();
}
