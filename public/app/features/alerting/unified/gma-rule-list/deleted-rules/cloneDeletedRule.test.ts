import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { GrafanaAlertStateDecision } from 'app/types/unified-alerting-dto';

import { RuleFormType } from '../../types/rule-form';

import { alertRuleToFormDefaults, navigateToClone, recordingRuleToFormDefaults } from './cloneDeletedRule';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  locationService: { push: jest.fn() },
  config: { appSubUrl: '' },
}));

function getLocationServiceMock() {
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
  return jest.requireMock('@grafana/runtime').locationService as { push: jest.Mock };
}

function makeAlertRule(overrides: Partial<AlertRule['spec']> = {}): AlertRule {
  return {
    apiVersion: 'rules.alerting.grafana.app/v0alpha1',
    kind: 'AlertRule',
    metadata: {
      name: 'rule-uid-1',
      annotations: { [AnnoKeyFolder]: 'folder-uid-abc' },
    },
    spec: {
      title: 'My Alert Rule',
      expressions: {
        A: {
          datasourceUID: 'ds-prom',
          queryType: '',
          relativeTimeRange: { from: '600s', to: '0s' },
          model: { refId: 'A', expr: 'up == 0' },
          source: false,
        },
        B: {
          datasourceUID: '__expr__',
          queryType: 'expression',
          relativeTimeRange: { from: '0s', to: '0s' },
          model: { refId: 'B', type: 'threshold' },
          source: true,
        },
      },
      for: '5m',
      keepFiringFor: '1m',
      noDataState: 'NoData',
      execErrState: 'Error',
      labels: { severity: 'critical', team: 'alerting' },
      annotations: { summary: 'Something is down' },
      paused: false,
      trigger: { interval: '1m' },
      ...overrides,
    },
  };
}

function makeRecordingRule(): RecordingRule {
  return {
    apiVersion: 'rules.alerting.grafana.app/v0alpha1',
    kind: 'RecordingRule',
    metadata: {
      name: 'rec-rule-uid-1',
      annotations: { [AnnoKeyFolder]: 'folder-uid-abc' },
    },
    spec: {
      title: 'My Recording Rule',
      metric: 'my_metric_total',
      targetDatasourceUID: 'ds-prom',
      expressions: {
        A: {
          datasourceUID: 'ds-prom',
          queryType: '',
          relativeTimeRange: { from: '300s', to: '0s' },
          model: { refId: 'A', expr: 'up' },
          source: true,
        },
      },
      labels: { env: 'prod' },
      trigger: { interval: '1m' },
    },
  };
}

describe('alertRuleToFormDefaults', () => {
  it('builds queries array from expressions map', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.queries).toHaveLength(2);
    const a = result.queries!.find((q) => q.refId === 'A')!;
    expect(a.datasourceUid).toBe('ds-prom');
    expect(a.model).toEqual({ refId: 'A', expr: 'up == 0' });
  });

  it('falls back to __expr__ when datasourceUID is absent (expression nodes in tombstones)', () => {
    // The form-to-k8s converter omits datasourceUID for expression nodes.
    // expressionsToQueries must restore '__expr__' so the form treats them as expressions.
    const rule = makeAlertRule();
    delete rule.spec.expressions.B.datasourceUID;
    const result = alertRuleToFormDefaults(rule);
    const b = result.queries!.find((q) => q.refId === 'B')!;
    expect(b.datasourceUid).toBe('__expr__');
  });

  it('parses relativeTimeRange from duration strings', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    const a = result.queries!.find((q) => q.refId === 'A')!;
    expect(a.relativeTimeRange).toEqual({ from: 600, to: 0 });
  });

  it('sets condition to the refId of the source expression', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.condition).toBe('B');
  });

  it('maps title to name', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.name).toBe('My Alert Rule');
  });

  it('maps trigger.interval to evaluateEvery', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.evaluateEvery).toBe('1m');
  });

  it('maps for and keepFiringFor', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.evaluateFor).toBe('5m');
    expect(result.keepFiringFor).toBe('1m');
  });

  it('maps missingSeriesEvalsToResolve when present', () => {
    const result = alertRuleToFormDefaults(makeAlertRule({ missingSeriesEvalsToResolve: 3 }));
    expect(result.missingSeriesEvalsToResolve).toBe(3);
  });

  it('maps simplified routing to manualRouting + contactPoints', () => {
    const result = alertRuleToFormDefaults(
      makeAlertRule({
        notificationSettings: {
          type: 'SimplifiedRouting',
          receiver: 'my-contact-point',
          muteTimeIntervals: ['business-hours'],
          activeTimeIntervals: [],
          groupBy: ['alertname'],
          groupWait: '30s',
          groupInterval: '5m',
          repeatInterval: '4h',
        },
      })
    );
    expect(result.manualRouting).toBe(true);
    expect(result.contactPoints?.grafana.selectedContactPoint).toBe('my-contact-point');
    expect(result.contactPoints?.grafana.overrideGrouping).toBe(true);
    expect(result.contactPoints?.grafana.groupBy).toEqual(['alertname']);
    expect(result.contactPoints?.grafana.overrideTimings).toBe(true);
    expect(result.contactPoints?.grafana.groupWaitValue).toBe('30s');
    expect(result.contactPoints?.grafana.groupIntervalValue).toBe('5m');
    expect(result.contactPoints?.grafana.repeatIntervalValue).toBe('4h');
    expect(result.contactPoints?.grafana.muteTimeIntervals).toEqual(['business-hours']);
  });

  it('maps named routing tree to selectedPolicy', () => {
    const result = alertRuleToFormDefaults(
      makeAlertRule({
        notificationSettings: { type: 'NamedRoutingTree', routingTree: 'my-policy' },
      })
    );
    expect(result.manualRouting).toBe(false);
    expect(result.selectedPolicy).toBe('my-policy');
  });

  it('sets manualRouting false when no notificationSettings', () => {
    const result = alertRuleToFormDefaults(makeAlertRule({ notificationSettings: undefined }));
    expect(result.manualRouting).toBe(false);
    expect(result.contactPoints).toBeUndefined();
    expect(result.selectedPolicy).toBeUndefined();
  });

  it('normalises Ok noDataState to OK', () => {
    const result = alertRuleToFormDefaults(makeAlertRule({ noDataState: 'Ok' }));
    expect(result.noDataState).toBe(GrafanaAlertStateDecision.OK);
  });

  it('normalises Ok execErrState to OK', () => {
    const result = alertRuleToFormDefaults(makeAlertRule({ execErrState: 'Ok' }));
    expect(result.execErrState).toBe(GrafanaAlertStateDecision.OK);
  });

  it('passes through Alerting/NoData/Error states unchanged', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.noDataState).toBe(GrafanaAlertStateDecision.NoData);
    expect(result.execErrState).toBe(GrafanaAlertStateDecision.Error);
  });

  it('converts labels record to array', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.labels).toEqual(
      expect.arrayContaining([
        { key: 'severity', value: 'critical' },
        { key: 'team', value: 'alerting' },
      ])
    );
  });

  it('converts annotations record to array', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.annotations).toEqual(expect.arrayContaining([{ key: 'summary', value: 'Something is down' }]));
  });

  it('extracts folder uid from metadata annotation', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.folder).toEqual({ uid: 'folder-uid-abc', title: '' });
  });

  it('sets folder to undefined when no folder annotation', () => {
    const rule = makeAlertRule();
    delete rule.metadata.annotations?.[AnnoKeyFolder];
    const result = alertRuleToFormDefaults(rule);
    expect(result.folder).toBeUndefined();
  });

  it('sets type to grafana', () => {
    const result = alertRuleToFormDefaults(makeAlertRule());
    expect(result.type).toBe(RuleFormType.grafana);
  });
});

describe('recordingRuleToFormDefaults', () => {
  it('sets type to grafanaRecording', () => {
    const result = recordingRuleToFormDefaults(makeRecordingRule());
    expect(result.type).toBe(RuleFormType.grafanaRecording);
  });

  it('maps metric and targetDatasourceUid', () => {
    const result = recordingRuleToFormDefaults(makeRecordingRule());
    expect(result.metric).toBe('my_metric_total');
    expect(result.targetDatasourceUid).toBe('ds-prom');
  });

  it('builds queries from expressions', () => {
    const result = recordingRuleToFormDefaults(makeRecordingRule());
    expect(result.queries).toHaveLength(1);
    expect(result.queries![0].refId).toBe('A');
    expect(result.queries![0].relativeTimeRange).toEqual({ from: 300, to: 0 });
  });

  it('maps trigger.interval to evaluateEvery', () => {
    const result = recordingRuleToFormDefaults(makeRecordingRule());
    expect(result.evaluateEvery).toBe('1m');
  });

  it('maps paused to isPaused', () => {
    const rule = makeRecordingRule();
    rule.spec.paused = true;
    expect(recordingRuleToFormDefaults(rule).isPaused).toBe(true);
  });

  it('extracts folder uid from metadata annotation', () => {
    const result = recordingRuleToFormDefaults(makeRecordingRule());
    expect(result.folder).toEqual({ uid: 'folder-uid-abc', title: '' });
  });
});

describe('navigateToClone', () => {
  beforeEach(() => getLocationServiceMock().push.mockClear());

  it('alert rule: pushes to /alerting/new with defaults and returnTo', () => {
    navigateToClone(makeAlertRule(), 'alert');
    const { push } = getLocationServiceMock();
    expect(push).toHaveBeenCalledTimes(1);
    const url: string = push.mock.calls[0][0];
    // Must start with the bare path — no appSubUrl prefix (locationService adds it).
    expect(url).toMatch(/^\/alerting\/new\?/);
    const params = new URLSearchParams(url.split('?')[1]);
    expect(params.get('returnTo')).toBe('/alerting/rules/alert/deleted');
    const defaults = JSON.parse(params.get('defaults')!);
    expect(defaults.type).toBe(RuleFormType.grafana);
    expect(defaults.name).toBe('My Alert Rule');
  });

  it('recording rule: pushes to /alerting/new/grafana-recording with defaults and returnTo', () => {
    navigateToClone(makeRecordingRule(), 'recording');
    const { push } = getLocationServiceMock();
    expect(push).toHaveBeenCalledTimes(1);
    const url: string = push.mock.calls[0][0];
    expect(url).toMatch(/^\/alerting\/new\/grafana-recording\?/);
    const params = new URLSearchParams(url.split('?')[1]);
    expect(params.get('returnTo')).toBe('/alerting/rules/recording/deleted');
    const defaults = JSON.parse(params.get('defaults')!);
    expect(defaults.type).toBe(RuleFormType.grafanaRecording);
    expect(defaults.metric).toBe('my_metric_total');
  });

  it('does not prepend appSubUrl — locationService handles subpath prefix', () => {
    // createRelativeUrl would double the prefix on subpath installs; we pass a bare path.
    navigateToClone(makeAlertRule(), 'alert');
    const { push } = getLocationServiceMock();
    const url: string = push.mock.calls[0][0];
    // The URL must not start with appSubUrl (empty in tests, but the pattern must hold).
    expect(url.startsWith('/alerting/new')).toBe(true);
  });
});
