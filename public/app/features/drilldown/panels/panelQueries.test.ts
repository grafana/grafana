import { type TargetFilter } from '../telemetry/mapEntityToFilters';

import { errorLogCountQuery, logLinesQuery, profileSelector, seriesCountQuery, traceCountQuery } from './panelQueries';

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

describe('seriesCountQuery', () => {
  it('counts the series that carry the labels, whatever their metric', () => {
    expect(
      seriesCountQuery([
        label('service', 'banking'),
        label('namespace', 'shop'),
        label('asserts_env', 'prod'),
        label('asserts_site', 'us-east'),
      ])
    ).toBe('count({service="banking",namespace="shop",asserts_env="prod",asserts_site="us-east"})');
  });

  it('escapes values', () => {
    expect(seriesCountQuery([label('service', 'a"b')])).toBe('count({service="a\\"b"})');
  });

  it('leaves field filters out', () => {
    expect(seriesCountQuery([label('job', 'shop/banking'), field('pod', 'x')])).toBe('count({job="shop/banking"})');
  });

  it('selects by a regular expression that cannot match an empty value', () => {
    expect(seriesCountQuery([label('job', '(.+/)?banking', '=~')])).toBe('count({job=~"(.+/)?banking"})');
  });

  it.each([
    { desc: 'negations alone', filters: [label('asserts_request_type', 'logger', '!=')] },
    { desc: 'an empty value alone', filters: [label('service', '')] },
    { desc: 'a pattern that matches empty alone', filters: [label('service', '|banking', '=~')] },
    { desc: 'a pattern that is not valid', filters: [label('service', '(', '=~')] },
  ])('has no query for $desc, because Prometheus rejects a selector that matches the empty value', ({ filters }) => {
    expect(seriesCountQuery(filters)).toBeUndefined();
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

  it('writes the operator of each filter in the series count selector, the way the Knowledge Graph matches a service', () => {
    expect(
      seriesCountQuery([
        label('job', 'shop/banking'),
        label('service', '|banking', '=~'),
        label('asserts_request_type', 'logger', '!='),
      ])
    ).toBe('count({job="shop/banking",service=~"|banking",asserts_request_type!="logger"})');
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
    expect(seriesCountQuery([label('job', 'shop/query\\.grafana\\.app', '=~')])).toBe(
      'count({job=~"shop/query\\\\.grafana\\\\.app"})'
    );
  });
});

describe('without anything to select by', () => {
  it.each([
    { name: 'traceCountQuery', build: traceCountQuery },
    { name: 'seriesCountQuery', build: seriesCountQuery },
    { name: 'errorLogCountQuery', build: errorLogCountQuery },
    { name: 'logLinesQuery', build: logLinesQuery },
    { name: 'profileSelector', build: profileSelector },
  ])('$name has no query for no filters, so it cannot read every service', ({ build }) => {
    expect(build([])).toBeUndefined();
  });
});
