import { RuleFormType } from '../../types/rule-form';
import { alertRuleFactory, recordingRuleFactory } from '../mocks/factories';

import { navigateToClone } from './cloneDeletedRule';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  locationService: { push: jest.fn() },
  config: { appSubUrl: '' },
}));

function getLocationServiceMock() {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return jest.requireMock('@grafana/runtime').locationService as { push: jest.Mock };
}

describe('navigateToClone', () => {
  beforeEach(() => getLocationServiceMock().push.mockClear());

  it('alert rule: pushes to /alerting/new with defaults, returnTo and isManualRestore', () => {
    navigateToClone(alertRuleFactory.build(), 'alert');
    const { push } = getLocationServiceMock();
    expect(push).toHaveBeenCalledTimes(1);
    const url: string = push.mock.calls[0][0];
    // Must start with the bare path — no appSubUrl prefix (locationService adds it).
    expect(url).toMatch(/^\/alerting\/new\?/);
    const params = new URLSearchParams(url.split('?')[1]);
    expect(params.get('returnTo')).toBe('/alerting/rules/alert/deleted');
    expect(params.get('isManualRestore')).toBe('true');
    expect(JSON.parse(params.get('defaults')!).type).toBe(RuleFormType.grafana);
  });

  it('recording rule: pushes to /alerting/new/grafana-recording with defaults, returnTo and isManualRestore', () => {
    navigateToClone(recordingRuleFactory.build(), 'recording');
    const { push } = getLocationServiceMock();
    expect(push).toHaveBeenCalledTimes(1);
    const url: string = push.mock.calls[0][0];
    expect(url).toMatch(/^\/alerting\/new\/grafana-recording\?/);
    const params = new URLSearchParams(url.split('?')[1]);
    expect(params.get('returnTo')).toBe('/alerting/rules/recording/deleted');
    expect(params.get('isManualRestore')).toBe('true');
    expect(JSON.parse(params.get('defaults')!).type).toBe(RuleFormType.grafanaRecording);
  });

  it('does not prepend appSubUrl — locationService handles subpath prefix', () => {
    navigateToClone(alertRuleFactory.build(), 'alert');
    const url: string = getLocationServiceMock().push.mock.calls[0][0];
    expect(url.startsWith('/alerting/new')).toBe(true);
  });
});
