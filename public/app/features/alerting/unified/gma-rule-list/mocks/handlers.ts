import { HttpResponse, http } from 'msw';

import { getAPIBaseURL } from '@grafana/api-clients';
import {
  API_GROUP,
  API_VERSION,
  type AlertRule,
  type RecordingRule,
} from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import server from '@grafana/test-utils/server';

import { mockK8sAlertRule } from '../../mocks/server/handlers/k8s/alertRules.k8s';
import { type DeletedRule } from '../deleted-rules/deletedRulesPage';
import { type RuleKind } from '../shared/ruleKind';

const RULES_BASE = getAPIBaseURL('rules.alerting.grafana.app', 'v0alpha1');
const FOLDERS_BASE = getAPIBaseURL('folder.grafana.app', 'v1beta1');

export const FOLDER_SEARCH_URL = `${FOLDERS_BASE}/folders/search`;
export const FOLDER_PARENTS_URL = `${FOLDERS_BASE}/folders/:name/parents`;
export const FOLDER_COUNTS_URL = `${FOLDERS_BASE}/folders/:name/counts`;
export const FOLDERS_URL = `${FOLDERS_BASE}/folders`;
export const FOLDER_ACCESS_URL = `${FOLDERS_BASE}/folders/:name/access`;

export function ruleUrl(kind: RuleKind) {
  return `${RULES_BASE}/${kind === 'alert' ? 'alertrules' : 'recordingrules'}/:name`;
}

export function ruleSearchUrl(kind: RuleKind) {
  return `${RULES_BASE}/${kind === 'alert' ? 'searchAlertRules' : 'searchRecordingRules'}`;
}

interface SearchRequestBody {
  where?: unknown;
  continue?: string;
}

/** Answers every rule search of this kind; `respond` gets the request body and a 1-based call number. */
export function mockRuleSearch(kind: RuleKind, respond: (body: SearchRequestBody, call: number) => object) {
  let call = 0;
  server.use(
    http.post(ruleSearchUrl(kind), async ({ request }) => {
      call += 1;
      return HttpResponse.json(respond((await request.json()) as SearchRequestBody, call));
    })
  );
}

/** Fails the first POST to `url` with a 500, then answers with `ok`; returns a request counter. */
export function failFirstCall(url: string, ok: object) {
  let calls = 0;
  server.use(
    http.post(url, () => {
      calls += 1;
      return calls === 1 ? HttpResponse.json({ message: 'boom' }, { status: 500 }) : HttpResponse.json(ok);
    })
  );
  return () => calls;
}

export function mockFolderParents(titleByUid: Record<string, string>) {
  server.use(
    http.get(FOLDER_PARENTS_URL, ({ params }) => {
      const name = params.name as string;
      return HttpResponse.json({ items: [{ name, title: titleByUid[name] ?? name }] });
    })
  );
}

export { mockK8sAlertRule, getAlertRuleHandler } from '../../mocks/server/handlers/k8s/alertRules.k8s';
export { getRecordingRuleHandler } from '../../mocks/server/handlers/k8s/recordingrules.k8s';
export {
  getRuleSequenceHandler,
  getRuleSequenceSearchHandler,
} from '../../mocks/server/handlers/k8s/ruleSequences.k8s';

export const TRASH_RULES_URL = `/apis/${API_GROUP}/${API_VERSION}/namespaces/:namespace/alertrules`;

export function mockTrashRules(rules: AlertRule[], continueToken?: string) {
  server.use(
    http.get<{ namespace: string }>(TRASH_RULES_URL, ({ request }) => {
      const url = new URL(request.url);
      if (url.searchParams.get('labelSelector')?.includes('get-trash')) {
        return HttpResponse.json({
          kind: 'AlertRuleList',
          apiVersion: `${API_GROUP}/${API_VERSION}`,
          metadata: continueToken ? { continue: continueToken } : {},
          items: rules,
        });
      }
      return HttpResponse.json({
        kind: 'AlertRuleList',
        apiVersion: `${API_GROUP}/${API_VERSION}`,
        metadata: {},
        items: [],
      });
    })
  );
}

export function makeDeletedRule(overrides: Partial<AlertRule> = {}): AlertRule {
  return {
    ...mockK8sAlertRule({ uid: `deleted-${Math.random().toString(36).slice(2)}`, title: 'Deleted rule' }),
    metadata: {
      name: 'deleted-rule-uid',
      deletionTimestamp: '2026-11-10T10:00:00Z',
      resourceVersion: '42',
      generation: -999,
      annotations: {
        'grafana.app/folder': 'folder-uid',
        'grafana.app/updatedBy': 'user-uid-123',
      },
      ...overrides.metadata,
    },
    ...overrides,
  };
}

export const TRASH_RECORDING_RULES_URL = `/apis/${API_GROUP}/${API_VERSION}/namespaces/:namespace/recordingrules`;

export function mockTrashRecordingRules(rules: RecordingRule[], continueToken?: string) {
  server.use(
    http.get<{ namespace: string }>(TRASH_RECORDING_RULES_URL, ({ request }) => {
      const url = new URL(request.url);
      if (url.searchParams.get('labelSelector')?.includes('get-trash')) {
        return HttpResponse.json({
          kind: 'RecordingRuleList',
          apiVersion: `${API_GROUP}/${API_VERSION}`,
          metadata: continueToken ? { continue: continueToken } : {},
          items: rules,
        });
      }
      return HttpResponse.json({
        kind: 'RecordingRuleList',
        apiVersion: `${API_GROUP}/${API_VERSION}`,
        metadata: {},
        items: [],
      });
    })
  );
}

/** Acts like the API server's create: it refuses server-set metadata and a name that already exists. */
export function mockRuleCreate(kind: RuleKind, { existingNames = [] }: { existingNames?: string[] } = {}) {
  server.use(
    http.post<{ namespace: string }, DeletedRule>(
      kind === 'alert' ? TRASH_RULES_URL : TRASH_RECORDING_RULES_URL,
      async ({ request }) => {
        const rule = await request.json();
        const { name = '', resourceVersion, generation = 0 } = rule.metadata;
        if (resourceVersion || generation < 0) {
          return HttpResponse.json(
            { message: 'resourceVersion and generation must not be set on create' },
            { status: 400 }
          );
        }
        if (existingNames.includes(name)) {
          return HttpResponse.json({ message: `"${name}" already exists` }, { status: 409 });
        }
        return HttpResponse.json(rule, { status: 201 });
      }
    )
  );
}

export function makeDeletedRecordingRule(overrides: Partial<RecordingRule> = {}): RecordingRule {
  return {
    apiVersion: `${API_GROUP}/${API_VERSION}`,
    kind: 'RecordingRule',
    metadata: {
      name: 'deleted-recording-rule-uid',
      deletionTimestamp: '2026-11-10T10:00:00Z',
      resourceVersion: '42',
      generation: -999,
      annotations: {
        'grafana.app/folder': 'folder-uid',
        'grafana.app/updatedBy': 'user-uid-123',
      },
      ...overrides.metadata,
    },
    spec: {
      title: 'Deleted recording rule',
      metric: 'my_metric',
      expressions: {},
      targetDatasourceUID: 'ds-uid',
      trigger: { interval: '1m' },
      ...overrides.spec,
    },
    ...overrides,
  };
}
