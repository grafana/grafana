import { parseServiceValue, SERVICE_LABELS, translateServiceLabel } from './labelMap';

const eq = (key: string, value: string) => ({ key, value, operator: '=', kind: 'label' });

describe('SERVICE_LABELS', () => {
  it('lists the labels each signal holds a service in, and the label a signal is looked up by first', () => {
    expect(SERVICE_LABELS.metrics).toEqual(['service_name', 'job', 'service']);
    expect(SERVICE_LABELS.logs).toEqual(['service_name', 'service', 'app', 'container']);
    expect(SERVICE_LABELS.traces).toEqual(['resource.service.name', 'span.service_name']);
    expect(SERVICE_LABELS.profiles).toEqual(['service_name']);
  });
});

describe('parseServiceValue', () => {
  it('takes the value of an ordinary label as the name, trimmed', () => {
    expect(parseServiceValue('service_name', '  banking ')).toEqual({ service: 'banking' });
    expect(parseServiceValue('app', 'shop/banking')).toEqual({ service: 'shop/banking' });
  });

  it('splits a job into its namespace and service', () => {
    expect(parseServiceValue('job', 'shop/banking')).toEqual({ service: 'banking', namespace: 'shop' });
  });

  it('takes the last two segments of a job that carries a prefix', () => {
    expect(parseServiceValue('job', 'ebpf/shop/banking')).toEqual({ service: 'banking', namespace: 'shop' });
  });

  it('names the service alone for a job with no slash', () => {
    expect(parseServiceValue('job', 'banking')).toEqual({ service: 'banking' });
  });

  it('ignores empty segments of a job', () => {
    expect(parseServiceValue('job', '/banking/')).toEqual({ service: 'banking' });
  });

  it.each([
    ['service_name', ''],
    ['service_name', '   '],
    ['job', '/'],
    ['job', ' '],
  ])('names nothing for %s with the value %j', (label, value) => {
    expect(parseServiceValue(label, value)).toBeUndefined();
  });
});

describe('translateServiceLabel', () => {
  it('translates a metrics job into the first label of each other signal', () => {
    expect(translateServiceLabel({ signal: 'metrics', label: 'job', value: 'shop/banking' })).toEqual({
      service: 'banking',
      namespace: 'shop',
      filters: {
        metrics: eq('job', 'shop/banking'),
        logs: eq('service_name', 'banking'),
        traces: eq('resource.service.name', 'banking'),
        profiles: eq('service_name', 'banking'),
      },
    });
  });

  it('keeps the label and the value as listed in the signal the service was picked in', () => {
    const { filters } = translateServiceLabel({ signal: 'logs', label: 'app', value: ' banking ' }) ?? {};

    expect(filters?.logs).toEqual(eq('app', 'banking'));
    expect(filters?.metrics).toEqual(eq('service_name', 'banking'));
  });

  it('uses the label the user chose for a signal', () => {
    const translation = translateServiceLabel(
      { signal: 'metrics', label: 'job', value: 'shop/banking' },
      { logs: 'app', traces: 'span.service_name' }
    );

    expect(translation?.filters.logs).toEqual(eq('app', 'banking'));
    expect(translation?.filters.traces).toEqual(eq('span.service_name', 'banking'));
    expect(translation?.filters.profiles).toEqual(eq('service_name', 'banking'));
  });

  it('gives a job chosen for a signal the namespace and service of the picked value', () => {
    const translation = translateServiceLabel(
      { signal: 'metrics', label: 'job', value: 'shop/banking' },
      { logs: 'job' }
    );

    expect(translation?.filters.logs).toEqual(eq('job', 'shop/banking'));
  });

  it('matches the service under any namespace when a job is chosen and the namespace is not known', () => {
    const translation = translateServiceLabel(
      { signal: 'logs', label: 'service_name', value: 'banking' },
      { metrics: 'job' }
    );

    expect(translation?.filters.metrics).toEqual({ key: 'job', value: '(.+/)?banking', operator: '=~', kind: 'label' });
    expect(translation?.namespace).toBeUndefined();
  });

  it('escapes the characters of the service name that a regular expression reads', () => {
    const translation = translateServiceLabel(
      { signal: 'traces', label: 'resource.service.name', value: 'query.grafana+app' },
      { metrics: 'job' }
    );

    expect(translation?.filters.metrics.value).toBe('(.+/)?query\\.grafana\\+app');
  });

  it('uses a label outside the table as it is, and takes its value as the name', () => {
    const translation = translateServiceLabel(
      { signal: 'logs', label: 'workload', value: 'banking' },
      { traces: 'my.custom.service' }
    );

    expect(translation?.filters.logs).toEqual(eq('workload', 'banking'));
    expect(translation?.filters.traces).toEqual(eq('my.custom.service', 'banking'));
    expect(translation?.filters.metrics).toEqual(eq('service_name', 'banking'));
  });

  it('gives no translation for a blank value', () => {
    expect(translateServiceLabel({ signal: 'metrics', label: 'job', value: '  ' })).toBeUndefined();
  });
});
