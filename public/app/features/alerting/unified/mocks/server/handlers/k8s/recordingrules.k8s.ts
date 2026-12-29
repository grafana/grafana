import { HttpResponse, http } from 'msw';

import { API_GROUP, API_VERSION, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { API_VERSION as API_VERSION_V1BETA1 } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

interface DryRunResponse {
  status: number;
  body?: unknown;
}

export function mockK8sRecordingRule({ uid, title }: { uid: string; title: string }): RecordingRule {
  return {
    apiVersion: `${API_GROUP}/${API_VERSION}`,
    kind: 'RecordingRule',
    metadata: { name: uid },
    spec: {
      title,
      metric: title,
      targetDatasourceUID: 'prometheus',
      trigger: { interval: '1m' },
      expressions: {},
    },
  };
}

function recordingRuleGetHandler(version: string, rules: RecordingRule[]) {
  return http.get<{ namespace: string; name: string }>(
    `/apis/${API_GROUP}/${version}/namespaces/:namespace/recordingrules/:name`,
    ({ params: { name } }) => {
      const rule = rules.find((r) => r.metadata.name === name);
      if (!rule) {
        return HttpResponse.json({ kind: 'Status', status: 'Failure', reason: 'NotFound', code: 404 }, { status: 404 });
      }
      return HttpResponse.json({ ...rule, apiVersion: `${API_GROUP}/${version}` });
    }
  );
}

export const getRecordingRuleHandler = (rules: RecordingRule[] = []) => recordingRuleGetHandler(API_VERSION, rules);

// v1beta1 GET is served by the same backend; the mock mirrors the version so the k8s manifest export
// (which reads through v1beta1) sees the right apiVersion.
export const getRecordingRuleHandlerV1Beta1 = (rules: RecordingRule[] = []) =>
  recordingRuleGetHandler(API_VERSION_V1BETA1, rules);

export const createRecordingRuleHandlerV1Beta1 = (
  responder: (body: RecordingRule) => DryRunResponse = (body) => ({ status: 201, body })
) =>
  http.post(`/apis/${API_GROUP}/${API_VERSION_V1BETA1}/namespaces/:namespace/recordingrules`, async ({ request }) => {
    const body = (await request.json()) as RecordingRule;
    const { status, body: responseBody } = responder(body);
    return HttpResponse.json(responseBody ?? {}, { status });
  });

const handlers = [getRecordingRuleHandler(), getRecordingRuleHandlerV1Beta1(), createRecordingRuleHandlerV1Beta1()];
export default handlers;
