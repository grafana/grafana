import { HttpResponse, http } from 'msw';

import { API_GROUP, API_VERSION, type AlertRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { API_VERSION as API_VERSION_V1BETA1 } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { grafanaRulerRule } from 'app/features/alerting/unified/mocks/grafanaRulerApi';

interface DryRunResponse {
  status: number;
  body?: unknown;
}

export function mockK8sAlertRule({ uid, title }: { uid: string; title: string }): AlertRule {
  return {
    apiVersion: `${API_GROUP}/${API_VERSION}`,
    kind: 'AlertRule',
    metadata: { name: uid },
    spec: {
      title,
      expressions: {},
      execErrState: 'Error',
      noDataState: 'NoData',
      trigger: { interval: '1m' },
    },
  };
}

function alertRuleGetHandler(version: string, rules: AlertRule[]) {
  return http.get<{ namespace: string; name: string }>(
    `/apis/${API_GROUP}/${version}/namespaces/:namespace/alertrules/:name`,
    ({ params: { name } }) => {
      const rule = rules.find((r) => r.metadata.name === name);
      if (!rule) {
        return HttpResponse.json({ kind: 'Status', status: 'Failure', reason: 'NotFound', code: 404 }, { status: 404 });
      }
      return HttpResponse.json({ ...rule, apiVersion: `${API_GROUP}/${version}` });
    }
  );
}

const defaultAlertRules = () => [
  mockK8sAlertRule({ uid: grafanaRulerRule.grafana_alert.uid, title: grafanaRulerRule.grafana_alert.title }),
];

export const getAlertRuleHandler = (rules: AlertRule[] = defaultAlertRules()) =>
  alertRuleGetHandler(API_VERSION, rules);

// v1beta1 GET is served by the same backend; the mock mirrors the version in the response envelope
// so a client that reads through v1beta1 (the k8s manifest export) sees the right apiVersion.
export const getAlertRuleHandlerV1Beta1 = (rules: AlertRule[] = defaultAlertRules()) =>
  alertRuleGetHandler(API_VERSION_V1BETA1, rules);

export const createAlertRuleHandlerV1Beta1 = (
  responder: (body: AlertRule) => DryRunResponse = (body) => ({ status: 201, body })
) =>
  http.post(`/apis/${API_GROUP}/${API_VERSION_V1BETA1}/namespaces/:namespace/alertrules`, async ({ request }) => {
    const body = (await request.json()) as AlertRule;
    const { status, body: responseBody } = responder(body);
    return HttpResponse.json(responseBody ?? {}, { status });
  });

const handlers = [getAlertRuleHandler(), getAlertRuleHandlerV1Beta1(), createAlertRuleHandlerV1Beta1()];
export default handlers;
