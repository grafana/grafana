import { buildFallbackTargets, type FallbackTargetsInput } from './buildTargets';
import { translateServiceLabel } from './labelMap';

const eq = (key: string, value: string) => ({ key, value, operator: '=', kind: 'label' });

const datasourceUids: FallbackTargetsInput['datasourceUids'] = {
  metrics: 'prom-1',
  logs: 'loki-1',
  traces: 'tempo-1',
  profiles: 'pyro-1',
};

// Values shaped as ops holds them.
const values = {
  logs: ['assistant/assistant-admin', 'agento11y'],
  traces: ['assistant-admin', 'agento11y'],
  profiles: ['ebpf/assistant/assistant-admin', 'assistant/assistant-admin'],
};

function build(
  picked: Parameters<typeof translateServiceLabel>[0],
  found: Parameters<typeof translateServiceLabel>[1] = values,
  uids: FallbackTargetsInput['datasourceUids'] = datasourceUids
) {
  const translation = translateServiceLabel(picked, found);
  if (!translation) {
    throw new Error('no translation');
  }
  return buildFallbackTargets({ translation, datasourceUids: uids });
}

describe('buildFallbackTargets', () => {
  it('gives each signal the data source it reads and the one filter the service was matched by', () => {
    const targets = build({ signal: 'metrics', label: 'job', value: 'assistant/assistant-admin' });

    expect(targets).toEqual({
      metric: { status: 'resolved', datasourceUid: 'prom-1', filters: [eq('job', 'assistant/assistant-admin')] },
      log: {
        status: 'resolved',
        datasourceUid: 'loki-1',
        filters: [eq('service_name', 'assistant/assistant-admin')],
      },
      trace: {
        status: 'resolved',
        datasourceUid: 'tempo-1',
        filters: [eq('resource.service.name', 'assistant-admin')],
      },
      profile: {
        status: 'resolved',
        datasourceUid: 'pyro-1',
        filters: [eq('service_name', 'assistant/assistant-admin')],
      },
    });
  });

  it('adds none of the Knowledge Graph scope filters to the metrics selector', () => {
    const { metric } = build({ signal: 'metrics', label: 'job', value: 'assistant/assistant-admin' });

    expect(metric.status === 'resolved' ? metric.filters.map((filter) => filter.key) : []).toEqual(['job']);
  });

  it('has no config name, since no telemetry config gave the target', () => {
    const { log } = build({ signal: 'metrics', label: 'job', value: 'assistant/assistant-admin' });

    expect(log).not.toHaveProperty('configName');
  });

  it('is not configured for a signal with no data source, and leaves the others working', () => {
    const { metric, trace, log } = build(
      { signal: 'metrics', label: 'job', value: 'assistant/assistant-admin' },
      values,
      { metrics: 'prom-1', logs: 'loki-1' }
    );

    expect(trace).toEqual({ status: 'not-configured' });
    expect(metric.status).toBe('resolved');
    expect(log.status).toBe('resolved');
  });

  it('selects the service name as it is when the values of a data source were not available', () => {
    const { log, trace } = build({ signal: 'metrics', label: 'job', value: 'shop/banking' }, {});

    expect(log).toEqual({ status: 'resolved', datasourceUid: 'loki-1', filters: [eq('service_name', 'banking')] });
    expect(trace).toEqual({
      status: 'resolved',
      datasourceUid: 'tempo-1',
      filters: [eq('resource.service.name', 'banking')],
    });
  });

  it('selects the service name as it is when a data source holds no value for the service, so the panel names what found nothing', () => {
    const { log } = build({ signal: 'metrics', label: 'job', value: 'shop/banking' });

    expect(log).toEqual({ status: 'resolved', datasourceUid: 'loki-1', filters: [eq('service_name', 'banking')] });
  });

  it('is unknown, naming the values, when several fit, and never chooses one', () => {
    const { log, trace } = build(
      { signal: 'traces', label: 'resource.service.name', value: 'banking' },
      { ...values, logs: ['shop/banking', 'lab/banking'] }
    );

    expect(log).toEqual({ status: 'unknown', message: 'Several services match: shop/banking, lab/banking' });
    expect(trace.status).toBe('resolved');
  });

  it('keeps the label and value of the signal the service was picked in', () => {
    const { log } = build({ signal: 'logs', label: 'app', value: 'agento11y' });

    expect(log).toEqual({ status: 'resolved', datasourceUid: 'loki-1', filters: [eq('app', 'agento11y')] });
  });
});
