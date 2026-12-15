import {
  matchServiceValue,
  parseServiceValue,
  SERVICE_LABELS,
  translateServiceLabel,
  translateServiceName,
} from './labelMap';

const eq = (key: string, value: string) => ({ key, value, operator: '=', kind: 'label' });

describe('SERVICE_LABELS', () => {
  it('lists the labels each signal holds a service in, and the label a signal is looked up by first', () => {
    expect(SERVICE_LABELS.metrics).toEqual(['job', 'service', 'service_name']);
    expect(SERVICE_LABELS.logs).toEqual(['service_name', 'service', 'app', 'container']);
    expect(SERVICE_LABELS.traces).toEqual(['resource.service.name', 'span.service_name']);
    expect(SERVICE_LABELS.profiles).toEqual(['service_name']);
  });
});

describe('parseServiceValue', () => {
  it('takes the value of a label that holds a name as the name, trimmed', () => {
    expect(parseServiceValue('traces', 'resource.service.name', '  banking ')).toEqual({ service: 'banking' });
    expect(parseServiceValue('logs', 'app', 'shop/banking')).toEqual({ service: 'shop/banking' });
    expect(parseServiceValue('metrics', 'service_name', 'banking')).toEqual({ service: 'banking' });
  });

  it.each([
    ['metrics', 'job'],
    ['logs', 'job'],
    ['logs', 'service_name'],
    ['profiles', 'service_name'],
  ] as const)('splits the path a %s %s holds into its namespace and service', (signal, label) => {
    expect(parseServiceValue(signal, label, 'shop/banking')).toEqual({ service: 'banking', namespace: 'shop' });
  });

  it('drops the prefix before the namespace', () => {
    expect(parseServiceValue('profiles', 'service_name', 'ebpf/shop/banking')).toEqual({
      service: 'banking',
      namespace: 'shop',
    });
  });

  it('names the service alone for a path with no slash', () => {
    expect(parseServiceValue('metrics', 'job', 'banking')).toEqual({ service: 'banking' });
  });

  it('ignores empty segments of a path', () => {
    expect(parseServiceValue('metrics', 'job', '/banking/')).toEqual({ service: 'banking' });
  });

  it.each([
    ['logs', 'service_name', ''],
    ['logs', 'service_name', '   '],
    ['metrics', 'job', '/'],
  ] as const)('names nothing for %s %s with the value %j', (signal, label, value) => {
    expect(parseServiceValue(signal, label, value)).toBeUndefined();
  });
});

describe('matchServiceValue', () => {
  const banking = { service: 'banking', namespace: 'shop' };

  it('prefers <namespace>/<service>, then the same with a prefix, then the service alone', () => {
    expect(matchServiceValue(banking, ['banking', 'ebpf/shop/banking', 'shop/banking'])).toEqual({
      status: 'found',
      value: 'shop/banking',
    });
    expect(matchServiceValue(banking, ['banking', 'ebpf/shop/banking'])).toEqual({
      status: 'found',
      value: 'ebpf/shop/banking',
    });
    expect(matchServiceValue(banking, ['banking', 'other/payments'])).toEqual({ status: 'found', value: 'banking' });
  });

  it('never fits the service of another namespace to a service with a namespace', () => {
    expect(matchServiceValue(banking, ['lab/banking', 'ebpf/lab/banking'])).toEqual({ status: 'not-found' });
  });

  it('never fits a value that only contains the name', () => {
    expect(matchServiceValue({ service: 'ad' }, ['assistant/assistant-admin', 'adservice', 'shop/bad'])).toEqual({
      status: 'not-found',
    });
  });

  it('fits the service alone first, then a path that ends with it, when there is no namespace', () => {
    expect(matchServiceValue({ service: 'banking' }, ['shop/banking', 'banking'])).toEqual({
      status: 'found',
      value: 'banking',
    });
    expect(matchServiceValue({ service: 'banking' }, ['shop/banking', 'shop/payments'])).toEqual({
      status: 'found',
      value: 'shop/banking',
    });
  });

  it('chooses nothing when services of the same name exist in several namespaces', () => {
    expect(matchServiceValue({ service: 'banking' }, ['shop/banking', 'lab/banking', 'x/payments'])).toEqual({
      status: 'ambiguous',
      values: ['shop/banking', 'lab/banking'],
    });
  });

  it('chooses nothing when two prefixes fit the same namespace and service', () => {
    expect(matchServiceValue(banking, ['ebpf/shop/banking', 'java/shop/banking'])).toEqual({
      status: 'ambiguous',
      values: ['ebpf/shop/banking', 'java/shop/banking'],
    });
  });

  it('counts a value listed twice once', () => {
    expect(matchServiceValue(banking, ['shop/banking', 'shop/banking'])).toEqual({
      status: 'found',
      value: 'shop/banking',
    });
  });

  it('is not found in no values', () => {
    expect(matchServiceValue(banking, [])).toEqual({ status: 'not-found' });
  });
});

describe('translateServiceLabel', () => {
  // Values shaped as ops holds them: a Prometheus job and a Loki service_name are <namespace>/<service>, Pyroscope adds
  // an ebpf prefix, and Tempo holds the service alone.
  const values = {
    logs: ['assistant/assistant-admin', 'assistant/assistant', 'agento11y'],
    traces: ['assistant-admin', 'assistant', 'agento11y'],
    profiles: ['ebpf/assistant/assistant-admin', 'assistant/assistant-admin', 'rtk'],
  };

  it('finds the value each data source holds for a service picked by its job', () => {
    expect(
      translateServiceLabel({ signal: 'metrics', label: 'job', value: 'assistant/assistant-admin' }, values)
    ).toEqual({
      service: 'assistant-admin',
      namespace: 'assistant',
      filters: {
        metrics: { status: 'found', filter: eq('job', 'assistant/assistant-admin') },
        logs: { status: 'found', filter: eq('service_name', 'assistant/assistant-admin') },
        traces: { status: 'found', filter: eq('resource.service.name', 'assistant-admin') },
        profiles: { status: 'found', filter: eq('service_name', 'assistant/assistant-admin') },
      },
    });
  });

  it('keeps the label and the value as listed in the signal the service was picked in', () => {
    const { filters } =
      translateServiceLabel({ signal: 'logs', label: 'app', value: ' banking ' }, { traces: ['banking'] }) ?? {};

    expect(filters?.logs).toEqual({ status: 'found', filter: eq('app', 'banking') });
    expect(filters?.traces).toEqual({ status: 'found', filter: eq('resource.service.name', 'banking') });
  });

  it('translates a service picked in Pyroscope with its prefix', () => {
    const translation = translateServiceLabel(
      { signal: 'profiles', label: 'service_name', value: 'ebpf/assistant/assistant-admin' },
      { ...values, metrics: ['assistant/assistant-admin'] }
    );

    expect(translation?.filters.profiles).toEqual({
      status: 'found',
      filter: eq('service_name', 'ebpf/assistant/assistant-admin'),
    });
    expect(translation?.filters.metrics).toEqual({ status: 'found', filter: eq('job', 'assistant/assistant-admin') });
    expect(translation?.filters.logs).toEqual({
      status: 'found',
      filter: eq('service_name', 'assistant/assistant-admin'),
    });
  });

  it('uses the label the user chose for a signal, against the values of that label', () => {
    const translation = translateServiceLabel(
      { signal: 'metrics', label: 'job', value: 'assistant/assistant-admin' },
      { logs: ['assistant-admin'], traces: ['assistant-admin'] },
      { logs: 'app', traces: 'span.service_name' }
    );

    expect(translation?.filters.logs).toEqual({ status: 'found', filter: eq('app', 'assistant-admin') });
    expect(translation?.filters.traces).toEqual({
      status: 'found',
      filter: eq('span.service_name', 'assistant-admin'),
    });
  });

  it('leaves a signal unchecked, with the exact service name, when its values are not available', () => {
    const translation = translateServiceLabel({ signal: 'metrics', label: 'job', value: 'shop/banking' });

    expect(translation?.filters.logs).toEqual({ status: 'unchecked', filter: eq('service_name', 'banking') });
    expect(translation?.filters.traces).toEqual({
      status: 'unchecked',
      filter: eq('resource.service.name', 'banking'),
    });
  });

  it('says a signal does not hold the service, with the label it looked in', () => {
    const translation = translateServiceLabel(
      { signal: 'metrics', label: 'job', value: 'shop/banking' },
      { logs: ['lab/banking'], traces: [] }
    );

    expect(translation?.filters.logs).toEqual({ status: 'not-found', label: 'service_name' });
    expect(translation?.filters.traces).toEqual({ status: 'not-found', label: 'resource.service.name' });
  });

  it('says a signal is ambiguous when services of the same name exist in several namespaces', () => {
    const translation = translateServiceLabel(
      { signal: 'traces', label: 'resource.service.name', value: 'banking' },
      { logs: ['shop/banking', 'lab/banking'] }
    );

    expect(translation?.filters.logs).toEqual({
      status: 'ambiguous',
      label: 'service_name',
      values: ['shop/banking', 'lab/banking'],
    });
  });

  it('uses a label outside the table as it is, and takes its value as the name', () => {
    const translation = translateServiceLabel(
      { signal: 'logs', label: 'workload', value: 'banking' },
      { traces: ['banking'], profiles: ['rtk'] },
      { traces: 'my.custom.service' }
    );

    expect(translation?.filters.logs).toEqual({ status: 'found', filter: eq('workload', 'banking') });
    expect(translation?.filters.traces).toEqual({ status: 'found', filter: eq('my.custom.service', 'banking') });
    expect(translation?.filters.profiles).toEqual({ status: 'not-found', label: 'service_name' });
  });

  it('gives no translation for a blank value', () => {
    expect(translateServiceLabel({ signal: 'metrics', label: 'job', value: '  ' })).toBeUndefined();
  });
});

describe('translateServiceName', () => {
  const values = {
    metrics: ['hosted-exporters/hosted-exporters-api', 'other/hosted-exporters-api'],
    logs: ['hosted-exporters/hosted-exporters-api', 'agento11y'],
    traces: ['hosted-exporters-api', 'agento11y'],
    profiles: ['ebpf/hosted-exporters/hosted-exporters-api'],
  };

  it('matches every signal against the values its data source holds, using the namespace to tell services apart', () => {
    const translation = translateServiceName(
      { service: 'hosted-exporters-api', namespace: 'hosted-exporters' },
      values
    );

    expect(translation.filters).toEqual({
      metrics: { status: 'found', filter: eq('job', 'hosted-exporters/hosted-exporters-api') },
      logs: { status: 'found', filter: eq('service_name', 'hosted-exporters/hosted-exporters-api') },
      traces: { status: 'found', filter: eq('resource.service.name', 'hosted-exporters-api') },
      profiles: { status: 'found', filter: eq('service_name', 'ebpf/hosted-exporters/hosted-exporters-api') },
    });
  });

  it('chooses nothing without a namespace when the service exists in several', () => {
    const translation = translateServiceName({ service: 'hosted-exporters-api' }, values);

    expect(translation.filters.metrics).toEqual({
      status: 'ambiguous',
      label: 'job',
      values: ['hosted-exporters/hosted-exporters-api', 'other/hosted-exporters-api'],
    });
    expect(translation.filters.traces).toEqual({
      status: 'found',
      filter: eq('resource.service.name', 'hosted-exporters-api'),
    });
  });

  it('leaves a signal unchecked when its values are not available, and uses the labels the user chose', () => {
    const translation = translateServiceName({ service: 'banking' }, {}, { logs: 'app' });

    expect(translation.filters.logs).toEqual({ status: 'unchecked', filter: eq('app', 'banking') });
  });
});
