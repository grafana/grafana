import { GrafanaAlertStateDecision } from 'app/types/unified-alerting-dto';

import { alertRuleFactory, recordingRuleFactory } from '../../../gma-rule-list/mocks/factories';
import { RuleFormType } from '../../../types/rule-form';

import { alertRuleToFormDefaults, recordingRuleToFormDefaults } from './appPlatformToFormValues';

describe('alertRuleToFormDefaults', () => {
  it('builds queries array from expressions map', () => {
    const rule = alertRuleFactory
      .params({
        spec: {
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
        },
      })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.queries).toHaveLength(2);
    const a = result.queries!.find((q) => q.refId === 'A')!;
    expect(a.datasourceUid).toBe('ds-prom');
    expect(a.model).toEqual({ refId: 'A', expr: 'up == 0' });
  });

  it('falls back to __expr__ when datasourceUID is absent (expression nodes in tombstones)', () => {
    // The form-to-k8s converter omits datasourceUID for expression nodes.
    // expressionsToQueries must restore '__expr__' so the form treats them as expressions.
    const rule = alertRuleFactory
      .params({ spec: { expressions: { B: { model: { refId: 'B', type: 'threshold' }, source: true } } } })
      .build();
    delete rule.spec.expressions.B.datasourceUID;
    const result = alertRuleToFormDefaults(rule);
    const b = result.queries!.find((q) => q.refId === 'B')!;
    expect(b.datasourceUid).toBe('__expr__');
  });

  it('parses relativeTimeRange from duration strings', () => {
    const rule = alertRuleFactory
      .params({
        spec: {
          expressions: {
            A: { datasourceUID: 'ds', model: {}, relativeTimeRange: { from: '600s', to: '0s' }, source: true },
          },
        },
      })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.queries![0].relativeTimeRange).toEqual({ from: 600, to: 0 });
  });

  it('sets condition to the refId of the source expression', () => {
    const rule = alertRuleFactory
      .params({ spec: { expressions: { A: { model: {}, source: false }, B: { model: {}, source: true } } } })
      .build();
    expect(alertRuleToFormDefaults(rule).condition).toBe('B');
  });

  it('maps title, trigger.interval, for, keepFiringFor', () => {
    const rule = alertRuleFactory
      .params({ spec: { title: 'My Rule', trigger: { interval: '2m' }, for: '5m', keepFiringFor: '1m' } })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.name).toBe('My Rule');
    expect(result.evaluateEvery).toBe('2m');
    expect(result.evaluateFor).toBe('5m');
    expect(result.keepFiringFor).toBe('1m');
  });

  it('defaults keepFiringFor to 0s, since the API omits it when it is zero', () => {
    const rule = alertRuleFactory.build();
    delete rule.spec.keepFiringFor;
    expect(alertRuleToFormDefaults(rule).keepFiringFor).toBe('0s');
  });

  it('maps missingSeriesEvalsToResolve when present', () => {
    const rule = alertRuleFactory.params({ spec: { missingSeriesEvalsToResolve: 3 } }).build();
    expect(alertRuleToFormDefaults(rule).missingSeriesEvalsToResolve).toBe(3);
  });

  it('normalises Ok noDataState and execErrState to OK', () => {
    const rule = alertRuleFactory.params({ spec: { noDataState: 'Ok' as const, execErrState: 'Ok' as const } }).build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.noDataState).toBe(GrafanaAlertStateDecision.OK);
    expect(result.execErrState).toBe(GrafanaAlertStateDecision.OK);
  });

  it('passes through Alerting/NoData/Error states unchanged', () => {
    const rule = alertRuleFactory
      .params({ spec: { noDataState: 'NoData' as const, execErrState: 'Error' as const } })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.noDataState).toBe(GrafanaAlertStateDecision.NoData);
    expect(result.execErrState).toBe(GrafanaAlertStateDecision.Error);
  });

  it('converts labels and annotations records to arrays', () => {
    const rule = alertRuleFactory
      .params({ spec: { labels: { severity: 'critical' }, annotations: { summary: 'Down' } } })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.labels).toEqual(expect.arrayContaining([{ key: 'severity', value: 'critical' }]));
    expect(result.annotations).toEqual(expect.arrayContaining([{ key: 'summary', value: 'Down' }]));
  });

  it('extracts folder uid from metadata annotation', () => {
    const result = alertRuleToFormDefaults(alertRuleFactory.inFolder('folder-uid-abc').build());
    expect(result.folder).toEqual({ uid: 'folder-uid-abc', title: '' });
  });

  it('sets folder to undefined when no folder annotation', () => {
    // alertRuleFactory has no folder annotation by default.
    expect(alertRuleToFormDefaults(alertRuleFactory.build()).folder).toBeUndefined();
  });

  it('sets type to grafana', () => {
    expect(alertRuleToFormDefaults(alertRuleFactory.build()).type).toBe(RuleFormType.grafana);
  });

  it('maps simplified routing to manualRouting + contactPoints', () => {
    const rule = alertRuleFactory
      .params({
        spec: {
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
        },
      })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.manualRouting).toBe(true);
    expect(result.contactPoints?.grafana.selectedContactPoint).toBe('my-contact-point');
    expect(result.contactPoints?.grafana.overrideGrouping).toBe(true);
    expect(result.contactPoints?.grafana.groupBy).toEqual(['alertname']);
    expect(result.contactPoints?.grafana.overrideTimings).toBe(true);
    expect(result.contactPoints?.grafana.groupWaitValue).toBe('30s');
    expect(result.contactPoints?.grafana.muteTimeIntervals).toEqual(['business-hours']);
  });

  it('maps named routing tree to selectedPolicy', () => {
    const rule = alertRuleFactory
      .params({ spec: { notificationSettings: { type: 'NamedRoutingTree', routingTree: 'my-policy' } } })
      .build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.manualRouting).toBe(false);
    expect(result.selectedPolicy).toBe('my-policy');
  });

  it('sets manualRouting false when no notificationSettings', () => {
    const rule = alertRuleFactory.params({ spec: { notificationSettings: undefined } }).build();
    const result = alertRuleToFormDefaults(rule);
    expect(result.manualRouting).toBe(false);
    expect(result.contactPoints).toBeUndefined();
  });
});

describe('recordingRuleToFormDefaults', () => {
  it('sets type to grafanaRecording', () => {
    expect(recordingRuleToFormDefaults(recordingRuleFactory.build()).type).toBe(RuleFormType.grafanaRecording);
  });

  it('maps title, metric, targetDatasourceUid, trigger.interval', () => {
    const rule = recordingRuleFactory
      .params({
        spec: {
          title: 'My Metric',
          metric: 'my_metric_total',
          targetDatasourceUID: 'ds-prom',
          trigger: { interval: '2m' },
        },
      })
      .build();
    const result = recordingRuleToFormDefaults(rule);
    expect(result.name).toBe('My Metric');
    expect(result.metric).toBe('my_metric_total');
    expect(result.targetDatasourceUid).toBe('ds-prom');
    expect(result.evaluateEvery).toBe('2m');
  });

  it('maps paused to isPaused', () => {
    const rule = recordingRuleFactory.params({ spec: { paused: true } }).build();
    expect(recordingRuleToFormDefaults(rule).isPaused).toBe(true);
  });

  it('builds queries from expressions and parses relativeTimeRange', () => {
    const rule = recordingRuleFactory
      .params({
        spec: {
          expressions: {
            A: { datasourceUID: 'ds-prom', model: {}, relativeTimeRange: { from: '300s', to: '0s' }, source: true },
          },
        },
      })
      .build();
    const result = recordingRuleToFormDefaults(rule);
    expect(result.queries).toHaveLength(1);
    expect(result.queries![0].refId).toBe('A');
    expect(result.queries![0].relativeTimeRange).toEqual({ from: 300, to: 0 });
  });

  it('extracts folder uid from metadata annotation', () => {
    const result = recordingRuleToFormDefaults(recordingRuleFactory.inFolder('folder-uid-abc').build());
    expect(result.folder).toEqual({ uid: 'folder-uid-abc', title: '' });
  });
});
