import { type TargetFilter } from '../telemetry/mapEntityToFilters';

import { errorLogCountQuery, latencyP95Query, logLinesQuery, profileSelector, traceCountQuery } from './panelQueries';

const label = (key: string, value: string, operator: TargetFilter['operator'] = '='): TargetFilter => ({
  key,
  value,
  operator,
  kind: 'label',
});
const field = (key: string, value: string, operator: TargetFilter['operator'] = '='): TargetFilter => ({
  key,
  value,
  operator,
  kind: 'field',
});

describe('traceCountQuery', () => {
  it('counts the spans of the matching service by status, whatever their kind', () => {
    expect(traceCountQuery([label('resource.service.name', 'banking')])).toBe(
      '{ resource.service.name="banking" } | count_over_time() by (status)'
    );
  });

  it('joins several filters with &&', () => {
    expect(
      traceCountQuery([label('resource.service.name', 'banking'), label('resource.k8s.namespace.name', 'shop')])
    ).toBe('{ resource.service.name="banking" && resource.k8s.namespace.name="shop" } | count_over_time() by (status)');
  });

  it('escapes backslashes and double quotes in values', () => {
    expect(traceCountQuery([label('resource.service.name', 'a"b\\c')])).toBe(
      '{ resource.service.name="a\\"b\\\\c" } | count_over_time() by (status)'
    );
  });
});

describe('latencyP95Query', () => {
  it('selects the recorded p95 by the service labels', () => {
    expect(
      latencyP95Query([
        label('service', 'banking'),
        label('namespace', 'shop'),
        label('asserts_env', 'prod'),
        label('asserts_site', 'us-east'),
      ])
    ).toBe(
      'max(asserts:latency:service:p95{service="banking",namespace="shop",asserts_env="prod",asserts_site="us-east"})'
    );
  });

  it('escapes values', () => {
    expect(latencyP95Query([label('service', 'a"b')])).toBe('max(asserts:latency:service:p95{service="a\\"b"})');
  });
});

describe('errorLogCountQuery', () => {
  it('counts error lines per minute in the stream the label filters select', () => {
    expect(errorLogCountQuery([label('service_name', 'banking'), label('k8s_namespace_name', 'shop')])).toBe(
      'sum(count_over_time({service_name="banking", k8s_namespace_name="shop"} | detected_level="error" [60s]))'
    );
  });

  it('narrows the stream with the field filters, in order', () => {
    expect(errorLogCountQuery([label('service_name', 'banking'), field('pod', 'banking-1'), field('node', 'n1')])).toBe(
      'sum(count_over_time({service_name="banking"} | pod="banking-1" | node="n1" | detected_level="error" [60s]))'
    );
  });

  it('has no query for field filters alone, because Loki needs a stream selector', () => {
    expect(errorLogCountQuery([field('pod', 'banking-1')])).toBeUndefined();
  });

  it('escapes values', () => {
    expect(errorLogCountQuery([label('service_name', 'a"b')])).toBe(
      'sum(count_over_time({service_name="a\\"b"} | detected_level="error" [60s]))'
    );
  });
});

describe('logLinesQuery', () => {
  it('selects the lines of the stream the label filters name, whatever their level', () => {
    expect(logLinesQuery([label('service_name', 'banking'), label('k8s_namespace_name', 'shop')])).toBe(
      '{service_name="banking", k8s_namespace_name="shop"}'
    );
  });

  it('narrows the stream with the field filters, in order, as the error count does', () => {
    expect(logLinesQuery([label('service_name', 'banking'), field('pod', 'banking-1'), field('node', 'n1')])).toBe(
      '{service_name="banking"} | pod="banking-1" | node="n1"'
    );
  });

  it('has no query for field filters alone', () => {
    expect(logLinesQuery([field('pod', 'banking-1')])).toBeUndefined();
  });

  it('escapes values', () => {
    expect(logLinesQuery([label('service_name', 'a"b')])).toBe('{service_name="a\\"b"}');
  });
});

describe('profileSelector', () => {
  it('selects the profiles by the label filters', () => {
    expect(profileSelector([label('namespace', 'shop'), label('service_name', 'ebpf/shop/banking')])).toBe(
      '{namespace="shop",service_name="ebpf/shop/banking"}'
    );
  });

  it('leaves field filters out', () => {
    expect(profileSelector([label('service_name', 'banking'), field('pod', 'x')])).toBe('{service_name="banking"}');
  });
});

describe('operators', () => {
  it('writes the operator of each filter in a trace selector', () => {
    expect(
      traceCountQuery([
        label('resource.service.name', 'banking'),
        label('span.http.route', '/pay.*', '=~'),
        label('resource.k8s.namespace.name', 'test', '!='),
      ])
    ).toBe(
      '{ resource.service.name="banking" && span.http.route=~"/pay.*" && resource.k8s.namespace.name!="test" } | count_over_time() by (status)'
    );
  });

  it('writes the operator of each filter in the latency selector, the way the Knowledge Graph matches a service', () => {
    expect(
      latencyP95Query([
        label('job', 'shop/banking'),
        label('service', '|banking', '=~'),
        label('asserts_request_type', 'logger', '!='),
      ])
    ).toBe('max(asserts:latency:service:p95{job="shop/banking",service=~"|banking",asserts_request_type!="logger"})');
  });

  it('writes the operator of label and field filters in the log query', () => {
    expect(errorLogCountQuery([label('service_name', 'bank.*', '=~'), field('pod', 'canary', '!=')])).toBe(
      'sum(count_over_time({service_name=~"bank.*"} | pod!="canary" | detected_level="error" [60s]))'
    );
  });

  it('writes the operator of each filter in the profile selector', () => {
    expect(profileSelector([label('service_name', 'banking'), label('cluster', 'test', '!=')])).toBe(
      '{service_name="banking",cluster!="test"}'
    );
  });

  it('doubles the backslashes of a regular expression, so the quoted string holds the expression as written', () => {
    expect(latencyP95Query([label('job', 'shop/query\\.grafana\\.app', '=~')])).toBe(
      'max(asserts:latency:service:p95{job=~"shop/query\\\\.grafana\\\\.app"})'
    );
  });
});

describe('without anything to select by', () => {
  it.each([
    { name: 'traceCountQuery', build: traceCountQuery },
    { name: 'latencyP95Query', build: latencyP95Query },
    { name: 'errorLogCountQuery', build: errorLogCountQuery },
    { name: 'logLinesQuery', build: logLinesQuery },
    { name: 'profileSelector', build: profileSelector },
  ])('$name has no query for no filters, so it cannot read every service', ({ build }) => {
    expect(build([])).toBeUndefined();
  });
});
