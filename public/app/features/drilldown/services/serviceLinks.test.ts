import { type TargetFilter } from '../telemetry/mapEntityToFilters';

import { buildServiceLink, type LinkTarget } from './serviceLinks';

function label(key: string, value: string, operator: TargetFilter['operator'] = '='): TargetFilter {
  return { key, value, operator, kind: 'label' };
}

function field(key: string, value: string, operator: TargetFilter['operator'] = '='): TargetFilter {
  return { key, value, operator, kind: 'field' };
}

function target(datasourceUid: string, ...filters: TargetFilter[]): LinkTarget {
  return { datasourceUid, filters };
}

// The expected URLs are pinned to each app's own link builder and tests:
// logs-drilldown services/extensions/links.ts and links.test.ts, traces-drilldown utils/links.ts and links.test.ts,
// metrics-drilldown extensions/links.ts and links.test.ts, profiles-drilldown links.ts and links.test.ts.
describe('buildServiceLink', () => {
  describe('logs', () => {
    it('opens the service on its first label filter, with the value as typed and as shown', () => {
      expect(buildServiceLink('logs', target('loki-1', label('service_name', 'banking')))).toBe(
        '/a/grafana-lokiexplore-app/explore/service/banking/logs?var-ds=loki-1&from=now-1h&to=now' +
          '&var-filters=service_name%7C%3D%7C__CV%CE%A9__banking%2Cbanking'
      );
    });

    it('sends label filters as var-filters and field filters as var-metadata', () => {
      expect(
        buildServiceLink(
          'logs',
          target(
            'loki-1',
            label('service_name', 'banking'),
            label('k8s_namespace_name', 'shop'),
            field('pod', 'banking-1')
          )
        )
      ).toBe(
        '/a/grafana-lokiexplore-app/explore/service/banking/logs?var-ds=loki-1&from=now-1h&to=now' +
          '&var-filters=service_name%7C%3D%7C__CV%CE%A9__banking%2Cbanking' +
          '&var-filters=k8s_namespace_name%7C%3D%7C__CV%CE%A9__shop%2Cshop' +
          '&var-metadata=pod%7C%3D%7C__CV%CE%A9__banking-1%2Cbanking-1'
      );
    });

    it('opens on a detected level when it is given, in the variable Logs Drilldown reads it from', () => {
      expect(
        buildServiceLink('logs', target('loki-1', label('service_name', 'banking'), field('pod', 'banking-1')), {
          level: 'error',
        })
      ).toBe(
        '/a/grafana-lokiexplore-app/explore/service/banking/logs?var-ds=loki-1&from=now-1h&to=now' +
          '&var-filters=service_name%7C%3D%7C__CV%CE%A9__banking%2Cbanking' +
          '&var-metadata=pod%7C%3D%7C__CV%CE%A9__banking-1%2Cbanking-1' +
          '&var-levels=detected_level%7C%3D%7Cerror'
      );
    });

    it('leaves the level out of the service picker, which has no stream to filter', () => {
      expect(buildServiceLink('logs', target('loki-1'), { level: 'error' })).toBe(
        '/a/grafana-lokiexplore-app/explore?var-ds=loki-1&from=now-1h&to=now'
      );
    });

    it('does not add a level to the links of the other apps', () => {
      const withLevel = buildServiceLink('traces', target('tempo-1', label('resource.service.name', 'banking')), {
        level: 'error',
      });

      expect(withLevel).toBe(buildServiceLink('traces', target('tempo-1', label('resource.service.name', 'banking'))));
    });

    it('names the path after the first label when it is not service_name', () => {
      expect(buildServiceLink('logs', target('loki-1', label('app', 'banking')))).toBe(
        '/a/grafana-lokiexplore-app/explore/app/banking/logs?var-ds=loki-1&from=now-1h&to=now' +
          '&var-filters=app%7C%3D%7C__CV%CE%A9__banking%2Cbanking'
      );
    });

    it.each([
      { desc: 'no filters', filters: [] },
      { desc: 'field filters only', filters: [field('pod', 'banking-1')] },
    ])('opens the service picker when there are $desc, since a log stream needs a label', ({ filters }) => {
      expect(buildServiceLink('logs', target('loki-1', ...filters))).toBe(
        '/a/grafana-lokiexplore-app/explore?var-ds=loki-1&from=now-1h&to=now'
      );
    });

    it('replaces pipes and commas in values and turns slashes in the path into dashes', () => {
      expect(buildServiceLink('logs', target('loki-1', label('service_name', 'a|b,c/d')))).toBe(
        '/a/grafana-lokiexplore-app/explore/service/a%7Cb%2Cc-d/logs?var-ds=loki-1&from=now-1h&to=now' +
          '&var-filters=service_name%7C%3D%7C__CV%CE%A9__a__gfp__b__gfc__c%2Fd%2Ca__gfp__b__gfc__c%2Fd'
      );
    });
  });

  describe('traces', () => {
    it('opens Traces Drilldown on the filtered spans', () => {
      expect(buildServiceLink('traces', target('tempo-1', label('resource.service.name', 'banking')))).toBe(
        '/a/grafana-exploretraces-app/explore?var-ds=tempo-1&from=now-1h&to=now&var-primarySignal=true' +
          '&var-filters=resource.service.name%7C%3D%7Cbanking'
      );
    });

    it('sends one var-filters per filter', () => {
      expect(
        buildServiceLink(
          'traces',
          target('tempo-1', label('resource.service.name', 'banking'), label('resource.k8s.namespace.name', 'shop'))
        )
      ).toBe(
        '/a/grafana-exploretraces-app/explore?var-ds=tempo-1&from=now-1h&to=now&var-primarySignal=true' +
          '&var-filters=resource.service.name%7C%3D%7Cbanking' +
          '&var-filters=resource.k8s.namespace.name%7C%3D%7Cshop'
      );
    });

    it('opens the app on the datasource alone when there are no filters', () => {
      expect(buildServiceLink('traces', target('tempo-1'))).toBe(
        '/a/grafana-exploretraces-app/explore?var-ds=tempo-1&from=now-1h&to=now'
      );
    });

    it('replaces pipes and commas in values', () => {
      expect(buildServiceLink('traces', target('tempo-1', label('resource.service.name', 'a|b,c')))).toBe(
        '/a/grafana-exploretraces-app/explore?var-ds=tempo-1&from=now-1h&to=now&var-primarySignal=true' +
          '&var-filters=resource.service.name%7C%3D%7Ca__gfp__b__gfc__c'
      );
    });
  });

  describe('metrics', () => {
    it('opens Metrics Drilldown with one filter per label, site included', () => {
      expect(
        buildServiceLink(
          'metrics',
          target(
            'prom-1',
            label('service', 'banking'),
            label('namespace', 'shop'),
            label('asserts_env', 'production'),
            label('asserts_site', 'us-east')
          )
        )
      ).toBe(
        '/a/grafana-metricsdrilldown-app/drilldown?var-ds=prom-1&from=now-1h&to=now' +
          '&var-filters=service%7C%3D%7Cbanking&var-filters=namespace%7C%3D%7Cshop' +
          '&var-filters=asserts_env%7C%3D%7Cproduction&var-filters=asserts_site%7C%3D%7Cus-east'
      );
    });

    it('filters by the job alone when the service has one, because the other labels are not on the metrics it lists', () => {
      expect(
        buildServiceLink(
          'metrics',
          target(
            'prom-1',
            label('job', 'chatops/chatops-slack-gateway'),
            label('service', '', '='),
            label('asserts_env', 'prod-us-central-0'),
            label('namespace', 'chatops'),
            label('asserts_request_type', 'logger', '!=')
          )
        )
      ).toBe(
        '/a/grafana-metricsdrilldown-app/drilldown?var-ds=prom-1&from=now-1h&to=now' +
          '&var-filters=job%7C%3D%7Cchatops%2Fchatops-slack-gateway'
      );
    });

    it('keeps every filter when the job is matched by a pattern and not equal to a value', () => {
      expect(
        buildServiceLink('metrics', target('prom-1', label('job', 'shop/.*', '=~'), label('asserts_env', 'prod')))
      ).toContain('var-filters=asserts_env');
    });

    it('writes the operator of each filter when there is no job, so a pattern and a negation keep their meaning', () => {
      expect(
        buildServiceLink(
          'metrics',
          target('prom-1', label('service', '|banking', '=~'), label('asserts_request_type', 'logger', '!='))
        )
      ).toBe(
        '/a/grafana-metricsdrilldown-app/drilldown?var-ds=prom-1&from=now-1h&to=now' +
          '&var-filters=service%7C%3D%7E%7C__gfp__banking' +
          '&var-filters=asserts_request_type%7C%21%3D%7Clogger'
      );
    });

    it('replaces pipes in values and leaves commas, as Metrics Drilldown does', () => {
      expect(buildServiceLink('metrics', target('prom-1', label('service', 'a|b,c')))).toBe(
        '/a/grafana-metricsdrilldown-app/drilldown?var-ds=prom-1&from=now-1h&to=now' +
          '&var-filters=service%7C%3D%7Ca__gfp__b%2Cc'
      );
    });
  });

  describe('profiles', () => {
    it('opens the labels view on the service_name filter', () => {
      expect(buildServiceLink('profiles', target('pyro-1', label('service_name', 'ebpf/shop/banking')))).toBe(
        '/a/grafana-pyroscope-app/explore?var-dataSource=pyro-1&var-serviceName=ebpf%2Fshop%2Fbanking' +
          '&explorationType=labels&from=now-1h&to=now'
      );
    });

    it('sends the other filters as one comma separated var-filters', () => {
      expect(
        buildServiceLink(
          'profiles',
          target('pyro-1', label('namespace', 'shop'), label('service_name', 'banking'), label('region', 'us'))
        )
      ).toBe(
        '/a/grafana-pyroscope-app/explore?var-dataSource=pyro-1&var-serviceName=banking&explorationType=labels' +
          '&from=now-1h&to=now&var-filters=namespace%7C%3D%7Cshop%2Cregion%7C%3D%7Cus'
      );
    });

    it('replaces pipes and commas in the other filters so they stay one filter', () => {
      expect(
        buildServiceLink('profiles', target('pyro-1', label('service_name', 'banking'), label('namespace', 'a|b,c')))
      ).toBe(
        '/a/grafana-pyroscope-app/explore?var-dataSource=pyro-1&var-serviceName=banking&explorationType=labels' +
          '&from=now-1h&to=now&var-filters=namespace%7C%3D%7Ca__gfp__b__gfc__c'
      );
    });

    it('shows every service when there is no service_name filter, as Profiles Drilldown does', () => {
      expect(buildServiceLink('profiles', target('pyro-1', label('namespace', 'shop')))).toBe(
        '/a/grafana-pyroscope-app/explore?var-dataSource=pyro-1&explorationType=all&from=now-1h&to=now'
      );
    });
  });

  describe('a filter that is not an equality', () => {
    const extra = [label('namespace', 'test', '!='), label('pod', 'canary.*', '=~')];

    it.each([
      {
        app: 'logs' as const,
        withEquality: [label('service_name', 'banking'), field('pod', 'banking-1')],
      },
      { app: 'traces' as const, withEquality: [label('resource.service.name', 'banking')] },
      { app: 'profiles' as const, withEquality: [label('service_name', 'banking'), label('cluster', 'prod')] },
    ])('is left out of the $app link, which the app is only known to read as an equality', ({ app, withEquality }) => {
      expect(buildServiceLink(app, target('ds-1', ...withEquality, ...extra))).toBe(
        buildServiceLink(app, target('ds-1', ...withEquality))
      );
    });
  });

  it('uses the time range it is given', () => {
    expect(
      buildServiceLink('profiles', target('pyro-1', label('service_name', 'banking')), { from: 'now-6h', to: 'now-1h' })
    ).toBe(
      '/a/grafana-pyroscope-app/explore?var-dataSource=pyro-1&var-serviceName=banking&explorationType=labels' +
        '&from=now-6h&to=now-1h'
    );
  });
});
