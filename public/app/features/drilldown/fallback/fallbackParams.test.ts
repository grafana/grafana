import {
  ALERTS_SOURCE_PARAM,
  alertsSource,
  DISCOVER_LABEL_PARAM,
  DISCOVER_SIGNAL_PARAM,
  fallbackChoices,
  labelParam,
} from './fallbackParams';

describe('fallbackChoices', () => {
  it('lists services from metrics, with the first label of each signal, when the URL says nothing', () => {
    expect(fallbackChoices({})).toEqual({
      signal: 'metrics',
      labels: { metrics: 'job', logs: 'service_name', traces: 'resource.service.name', profiles: 'service_name' },
    });
  });

  it('takes the signal and its label from the URL', () => {
    expect(fallbackChoices({ [DISCOVER_SIGNAL_PARAM]: 'logs', [DISCOVER_LABEL_PARAM]: 'app' })).toMatchObject({
      signal: 'logs',
      labels: { logs: 'app', metrics: 'job' },
    });
  });

  it('takes the label of each other signal from its own variable, and the label variable only for the signal chosen', () => {
    const choices = fallbackChoices({
      [DISCOVER_SIGNAL_PARAM]: 'logs',
      [DISCOVER_LABEL_PARAM]: 'app',
      [labelParam('metrics')]: 'service',
      [labelParam('traces')]: 'span.service_name',
      [labelParam('logs')]: 'ignored',
    });

    expect(choices.labels).toEqual({
      metrics: 'service',
      logs: 'app',
      traces: 'span.service_name',
      profiles: 'service_name',
    });
  });

  it.each([
    { desc: 'a signal that does not exist', query: { [DISCOVER_SIGNAL_PARAM]: 'events' } },
    { desc: 'a signal that is not text', query: { [DISCOVER_SIGNAL_PARAM]: ['logs', 'traces'] } },
    { desc: 'a blank signal', query: { [DISCOVER_SIGNAL_PARAM]: '  ' } },
  ])('lists from metrics for $desc', ({ query }) => {
    expect(fallbackChoices(query).signal).toBe('metrics');
  });

  it('uses the first label of the signal for a blank or non-text label', () => {
    expect(fallbackChoices({ [DISCOVER_LABEL_PARAM]: '   ' }).labels.metrics).toBe('job');
    expect(fallbackChoices({ [DISCOVER_LABEL_PARAM]: ['a', 'b'] }).labels.metrics).toBe('job');
  });

  it('trims a custom label', () => {
    expect(fallbackChoices({ [DISCOVER_LABEL_PARAM]: ' my.label ' }).labels.metrics).toBe('my.label');
  });
});

describe('alertsSource', () => {
  it('is the Grafana Alertmanager when the URL names none, or names it with anything but text', () => {
    expect(alertsSource({})).toBe('grafana');
    expect(alertsSource({ [ALERTS_SOURCE_PARAM]: '  ' })).toBe('grafana');
    expect(alertsSource({ [ALERTS_SOURCE_PARAM]: ['a', 'b'] })).toBe('grafana');
  });

  it('is the Alertmanager the URL names, trimmed', () => {
    expect(alertsSource({ [ALERTS_SOURCE_PARAM]: ' am-1 ' })).toBe('am-1');
  });
});
