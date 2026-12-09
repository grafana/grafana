import { type MetricsTarget } from '../metrics/resolveMetricsTarget';
import { type SignalTarget } from '../telemetry/resolveSignalTargets';

import { chosenDataSources, dataSourceParam, SIGNALS, withChosenDataSources } from './dataSources';

describe('chosenDataSources', () => {
  it('reads the data source of each signal from its var-ds variable', () => {
    expect(
      chosenDataSources({
        'var-ds-metrics': 'prom-2',
        'var-ds-logs': 'loki-2',
        'var-ds-traces': 'tempo-2',
        'var-ds-profiles': 'pyro-2',
      })
    ).toEqual({ metrics: 'prom-2', logs: 'loki-2', traces: 'tempo-2', profiles: 'pyro-2' });
  });

  it('leaves out a signal the URL does not name, names with an empty value, or names more than once', () => {
    expect(
      chosenDataSources({ 'var-ds-metrics': '', 'var-ds-logs': ['a', 'b'], 'var-ds-traces': undefined, other: 'x' })
    ).toEqual({});
  });

  it('names the variable of each signal the way the Drilldown apps do', () => {
    expect(SIGNALS.map(dataSourceParam)).toEqual(['var-ds-metrics', 'var-ds-logs', 'var-ds-traces', 'var-ds-profiles']);
  });
});

describe('withChosenDataSources', () => {
  const filters = [{ key: 'service_name', value: 'banking', operator: '=' as const, kind: 'label' as const }];
  const resolved = (datasourceUid: string): SignalTarget => ({
    status: 'resolved',
    configName: 'config',
    datasourceUid,
    filters,
    alternatives: [filters],
  });
  const targets = {
    log: resolved('loki-1'),
    trace: resolved('tempo-1'),
    profile: resolved('pyro-1'),
    metric: { status: 'resolved', datasourceUid: 'prom-1', filters } as MetricsTarget,
  };

  it('moves each chosen signal onto its data source and keeps the filters and alternatives', () => {
    const result = withChosenDataSources(targets, {
      logs: 'loki-2',
      traces: 'tempo-2',
      profiles: 'pyro-2',
      metrics: 'prom-2',
    });

    expect(result).toEqual({
      log: { ...targets.log, datasourceUid: 'loki-2' },
      trace: { ...targets.trace, datasourceUid: 'tempo-2' },
      profile: { ...targets.profile, datasourceUid: 'pyro-2' },
      metric: { ...targets.metric, datasourceUid: 'prom-2' },
    });
  });

  it('leaves a signal with no choice on the data source its config gave', () => {
    const result = withChosenDataSources(targets, { logs: 'loki-2' });

    expect(result.log).toMatchObject({ datasourceUid: 'loki-2' });
    expect(result.trace).toBe(targets.trace);
    expect(result.profile).toBe(targets.profile);
    expect(result.metric).toBe(targets.metric);
  });

  it.each([{ status: 'not-configured' as const }, { status: 'unknown' as const, message: 'no access' }])(
    'does not make a $status signal resolved by a choice',
    (unresolved) => {
      const result = withChosenDataSources({ ...targets, log: unresolved as SignalTarget }, { logs: 'loki-2' });

      expect(result.log).toBe(unresolved);
    }
  );

  it('does not change the targets it was given', () => {
    const before = JSON.stringify(targets);

    withChosenDataSources(targets, { logs: 'loki-2', metrics: 'prom-2' });

    expect(JSON.stringify(targets)).toBe(before);
  });
});
