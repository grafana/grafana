import { PluginExtensionPoints } from '@grafana/data';

import { alertRuleFactory, recordingRuleFactory } from '../gma-rule-list/mocks/factories';

import { getK8sRuleExtensionPoint } from './useRulePluginLinkExtensions';

describe('getK8sRuleExtensionPoint', () => {
  it('builds the alerting rule action context from an alert rule resource, with an empty group', () => {
    const rule = alertRuleFactory.inFolder('folder-uid').build({
      spec: {
        title: 'Burn rate too high',
        labels: { grafana_slo_uuid: 'slo-1' },
        annotations: { summary: 'Error budget burning' },
        expressions: {
          A: { model: { expr: 'sum(rate(errors[5m]))' }, datasourceUID: 'prom' },
          B: { model: { expr: 'sum(rate(requests[5m]))' }, datasourceUID: 'prom' },
          C: { model: { type: 'math', expression: '$A / $B > 0.1' }, datasourceUID: '__expr__', source: true },
        },
      },
    });

    expect(getK8sRuleExtensionPoint(rule)).toEqual({
      extensionPointId: PluginExtensionPoints.AlertingAlertingRuleAction,
      context: {
        name: 'Burn rate too high',
        namespace: 'folder-uid',
        group: '',
        expression: 'sum(rate(errors[5m])) | sum(rate(requests[5m]))',
        labels: { grafana_slo_uuid: 'slo-1' },
        annotations: { summary: 'Error budget burning' },
      },
    });
  });

  it('builds the recording rule action context from a recording rule resource', () => {
    const rule = recordingRuleFactory.inFolder('folder-uid').build({
      spec: {
        title: 'slo:errors:rate5m',
        labels: { grafana_slo_uuid: 'slo-1' },
        expressions: { A: { model: { expr: 'sum(rate(errors[5m]))' }, source: true } },
      },
    });

    expect(getK8sRuleExtensionPoint(rule)).toEqual({
      extensionPointId: PluginExtensionPoints.AlertingRecordingRuleAction,
      context: {
        name: 'slo:errors:rate5m',
        namespace: 'folder-uid',
        group: '',
        expression: 'sum(rate(errors[5m]))',
        labels: { grafana_slo_uuid: 'slo-1' },
      },
    });
  });
});
