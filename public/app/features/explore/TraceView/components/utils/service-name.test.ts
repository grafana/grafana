import { INSTRUMENTATION_SCOPE, SERVICE, SPAN_KIND, TAG } from '@grafana/o11y-ds-frontend';

import { type TraceProcess, type TraceSpan } from '../types/trace';

import { getServiceDisplayName, getServiceColorKey, getSpanColorKey } from './service-name';

describe('getServiceDisplayName', () => {
  it('returns only service name when serviceNamespace is not present', () => {
    const process: TraceProcess = {
      serviceName: 'cart-service',
      tags: [],
    };
    expect(getServiceDisplayName(process)).toBe('cart-service');
  });

  it('returns namespace/serviceName when serviceNamespace is present', () => {
    const process: TraceProcess = {
      serviceName: 'cart-service',
      serviceNamespace: 'production',
      tags: [],
    };
    expect(getServiceDisplayName(process)).toBe('production/cart-service');
  });

  it('handles empty serviceName with namespace', () => {
    const process: TraceProcess = {
      serviceName: '',
      serviceNamespace: 'staging',
      tags: [],
    };
    expect(getServiceDisplayName(process)).toBe('staging/');
  });
});

describe('getServiceColorKey', () => {
  it('returns the same value as getServiceDisplayName for color/deduplication', () => {
    const withNamespace: TraceProcess = {
      serviceName: 'api',
      serviceNamespace: 'team-a',
      tags: [],
    };
    const withoutNamespace: TraceProcess = {
      serviceName: 'api',
      tags: [],
    };
    expect(getServiceColorKey(withNamespace)).toBe('team-a/api');
    expect(getServiceColorKey(withoutNamespace)).toBe('api');
  });

  it('produces distinct keys for same serviceName in different namespaces', () => {
    const staging: TraceProcess = { serviceName: 'cart-service', serviceNamespace: 'staging', tags: [] };
    const production: TraceProcess = { serviceName: 'cart-service', serviceNamespace: 'production', tags: [] };
    expect(getServiceColorKey(staging)).toBe('staging/cart-service');
    expect(getServiceColorKey(production)).toBe('production/cart-service');
    expect(getServiceColorKey(staging)).not.toBe(getServiceColorKey(production));
  });
});

describe('getSpanColorKey', () => {
  const makeSpan = (fields: Partial<TraceSpan>) => fields as TraceSpan;
  const querySpan = makeSpan({
    kind: 'client',
    instrumentationLibraryName: 'opentelemetry.instrumentation.sqlalchemy',
    tags: [{ key: 'db.system', value: 'postgresql' }],
    process: { serviceName: 'checkout', tags: [{ key: 'host.name', value: 'node-1' }] },
  });
  const ownSpan = makeSpan({ kind: 'internal', tags: [], process: { serviceName: 'checkout', tags: [] } });

  it('uses the service when no color option is set', () => {
    expect(getSpanColorKey(querySpan, undefined)).toBe('checkout');
    expect(getSpanColorKey(querySpan, { colorBy: SERVICE })).toBe('checkout');
  });

  it('uses the span kind', () => {
    expect(getSpanColorKey(querySpan, { colorBy: SPAN_KIND })).toBe('client');
  });

  it('uses the instrumentation scope, then the service', () => {
    const colorBy = { colorBy: INSTRUMENTATION_SCOPE };
    expect(getSpanColorKey(querySpan, colorBy)).toBe('opentelemetry.instrumentation.sqlalchemy');
    expect(getSpanColorKey(ownSpan, colorBy)).toBe('checkout');
  });

  it('uses a span attribute, then a resource attribute, then the service', () => {
    expect(getSpanColorKey(querySpan, { colorBy: TAG, colorTag: 'db.system' })).toBe('postgresql');
    expect(getSpanColorKey(querySpan, { colorBy: TAG, colorTag: 'host.name' })).toBe('node-1');
    expect(getSpanColorKey(ownSpan, { colorBy: TAG, colorTag: 'db.system' })).toBe('checkout');
  });
});
