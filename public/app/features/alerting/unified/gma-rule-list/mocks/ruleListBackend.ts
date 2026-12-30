import { HttpResponse, type JsonBodyType, http } from 'msw';

import { type Folder } from '@grafana/api-clients/rtkq/folder/v1beta1';
import { type AlertRule, type RecordingRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import server from '@grafana/test-utils/server';
import { DEFAULT_PER_PAGE_PAGINATION } from 'app/core/constants';
import { type GrafanaPromRuleGroupDTO } from 'app/types/unified-alerting-dto';

import { alertingFactory } from '../../mocks/server/db';
import { paginatedHandlerFor } from '../../mocks/server/utils';
import { K8sAnnotations, K8sLabels } from '../../utils/k8s/constants';
import { SEARCH_MAX_LIMIT } from '../rule-search/useRuleSearchApiArgs';
import { type RuleKind } from '../shared/ruleKind';

import { FOLDER_ANNOTATION, folderItem } from './factories';
import {
  FOLDERS_URL,
  FOLDER_ACCESS_URL,
  FOLDER_COUNTS_URL,
  FOLDER_PARENTS_URL,
  FOLDER_SEARCH_URL,
  ruleSearchUrl,
  ruleUrl,
} from './handlers';

type RuleResource = AlertRule | RecordingRule;

const {
  group: promGroup,
  alertingRule: promRule,
  recordingRule: promRecordingRule,
} = alertingFactory.prometheus.grafana;

type Endpoint = 'folderSearch' | 'ruleSearch' | 'folderParents' | 'folderCounts' | 'ruleUpdate' | 'promRules';

interface InterceptOptions {
  /** Only requests for a later page (`continue` set), or only first pages; any request when omitted. */
  continued?: boolean;
  /** Only rule searches scoped to this folder. */
  folderUid?: string;
  ruleName?: string;
}

interface Interceptor extends InterceptOptions {
  endpoint: Endpoint;
  respond: () => Promise<Response | undefined>;
}

interface SearchWhere {
  and?: SearchWhere[];
  text?: { value: string };
  filter?: { field: string; operator: 'In' | 'NotIn'; values: string[] };
}

interface SearchBody {
  labelSelector?: object;
  where?: SearchWhere;
  limit?: number;
  continue?: string;
}

export interface RuleListBackend {
  /** The stored rules; a test edits them to change what the server holds. */
  alertRules: AlertRule[];
  recordingRules: RecordingRule[];
  /** Every folder search body, in request order. */
  folderSearches: SearchBody[];
  /** Every rule search body, in request order. */
  ruleSearches: SearchBody[];
  /** Fails the next matching request with `status` and `body`; later requests are answered normally. */
  failNext: (endpoint: Endpoint, options?: InterceptOptions & { status?: number; body?: JsonBodyType }) => void;
  /** Holds the next matching request until the returned function is called. */
  holdNext: (endpoint: Endpoint, options?: InterceptOptions) => () => void;
}

/**
 * Serves the folder and rule search APIs of the GMA list pages from one set of folders and rules, so tests
 * describe data and let the page ask for it. The folder search of a list page lists folders holding rules, both
 * searches sort by title and page with continue tokens, and counts and parents are derived from the same data.
 *
 * With `writable`, it also serves what changing rules needs, from the same data: rule GET and PUT, folder create and
 * access, and the Grafana Prometheus groups, read from each rule's group label.
 */
export function setupRuleListBackend({
  folders: initialFolders,
  alertRules = [],
  recordingRules = [],
  pageSize,
  writable = false,
  readOnlyFolders = [],
}: {
  folders: Folder[];
  alertRules?: AlertRule[];
  recordingRules?: RecordingRule[];
  /** Overrides the page size the requests ask for, so a small data set still spans several pages. */
  pageSize?: { folders?: number; rules?: number };
  writable?: boolean;
  /** Folders where the user can't create rules. */
  readOnlyFolders?: string[];
}): RuleListBackend {
  const folderSearches: SearchBody[] = [];
  const ruleSearches: SearchBody[] = [];
  const interceptors: Interceptor[] = [];

  const folders = [...initialFolders];
  const stored = { alertRules: [...alertRules], recordingRules: [...recordingRules] };
  const rulesByKind: Record<RuleKind, RuleResource[]> = { alert: stored.alertRules, recording: stored.recordingRules };
  const allRules = () => [...rulesByKind.alert, ...rulesByKind.recording];
  const folderByUid = (uid: string) => folders.find((folder) => nameOf(folder) === uid);
  let createdFolders = 0;

  async function intercept(endpoint: Endpoint, body: SearchBody = {}, ruleName?: string) {
    const index = interceptors.findIndex(
      (candidate) =>
        candidate.endpoint === endpoint &&
        (candidate.continued === undefined || candidate.continued === Boolean(body.continue)) &&
        (candidate.folderUid === undefined || filterValues(body.where, 'folder')?.includes(candidate.folderUid)) &&
        (candidate.ruleName === undefined || candidate.ruleName === ruleName)
    );
    if (index === -1) {
      return undefined;
    }
    const [interceptor] = interceptors.splice(index, 1);
    return interceptor.respond();
  }

  function page<T>(items: T[], body: SearchBody, size = Math.min(body.limit ?? items.length, SEARCH_MAX_LIMIT)) {
    const start = body.continue ? Number(body.continue) : 0;
    const end = start + size;
    return { items: items.slice(start, end), metadata: end < items.length ? { continue: String(end) } : {} };
  }

  server.use(
    http.post(FOLDER_SEARCH_URL, async ({ request }) => {
      const body = (await request.json()) as SearchBody;
      folderSearches.push(body);
      const intercepted = await intercept('folderSearch', body);
      if (intercepted) {
        return intercepted;
      }

      const scope = filterValues(body.where, 'name');
      const parents = filterValues(body.where, 'folder');
      const titles = filterValues(body.where, 'title');
      const text = leaves(body.where).find((leaf) => leaf.text)?.text?.value;
      const words = text === undefined ? undefined : searchWords(text);
      const listed = folders
        // The list pages ask only for folders holding rules; a lookup by parent and title asks for any folder.
        .filter((folder) => !body.labelSelector || allRules().some((rule) => parentOf(rule) === nameOf(folder)))
        .filter((folder) => !scope || scope.includes(nameOf(folder)))
        .filter((folder) => !parents || parents.includes(parentOf(folder) ?? ''))
        .filter((folder) => !titles || titles.includes(folder.spec.title))
        // Like the index: every word in the title, ignoring case.
        .filter((folder) => !words || words.every((word) => folder.spec.title.toLowerCase().includes(word)))
        .sort(byTitle)
        .map((folder) => folderItem(nameOf(folder), folder.spec.title));
      // `pageSize` resizes the Folders list only, not the List mode lookup.
      const size = body.limit === DEFAULT_PER_PAGE_PAGINATION ? pageSize?.folders : undefined;
      return HttpResponse.json(page(listed, body, size));
    }),

    ...(['alert', 'recording'] as const).map((kind) =>
      http.post(ruleSearchUrl(kind), async ({ request }) => {
        const body = (await request.json()) as SearchBody;
        ruleSearches.push(body);
        const intercepted = await intercept('ruleSearch', body);
        if (intercepted) {
          return intercepted;
        }

        const matching = rulesByKind[kind]
          .filter((rule) => matches(rule, body.where))
          .sort(byTitle)
          .map((rule) => ruleHit(kind, rule));
        return HttpResponse.json(page(matching, body, pageSize?.rules));
      })
    ),

    http.get(FOLDER_PARENTS_URL, async ({ params }) => {
      const intercepted = await intercept('folderParents');
      if (intercepted) {
        return intercepted;
      }
      return HttpResponse.json({
        items: pathOf(String(params.name)).map((folder) => ({ name: nameOf(folder), title: folder.spec.title })),
      });
    }),

    http.get(FOLDER_COUNTS_URL, async ({ params }) => {
      const intercepted = await intercept('folderCounts');
      if (intercepted) {
        return intercepted;
      }
      // Like the real endpoint, the response omits kinds the folder holds none of.
      const counts = (['alert', 'recording'] as const)
        .map((kind) => ({
          group: 'rules.alerting.grafana.app',
          resource: kind === 'alert' ? 'alertrules' : 'recordingrules',
          count: rulesByKind[kind].filter((rule) => parentOf(rule) === params.name).length,
        }))
        .filter(({ count }) => count > 0);
      return HttpResponse.json({ counts });
    })
  );

  function pathOf(uid: string) {
    const path: Folder[] = [];
    for (let folder = folderByUid(uid); folder; folder = folderByUid(parentOf(folder) ?? '')) {
      path.unshift(folder);
    }
    return path;
  }

  function promGroups(): GrafanaPromRuleGroupDTO[] {
    const groups = new Map<string, GrafanaPromRuleGroupDTO>();
    for (const kind of ['alert', 'recording'] as const) {
      for (const rule of rulesByKind[kind]) {
        const folderUid = parentOf(rule) ?? '';
        const name = rule.metadata.labels?.[K8sLabels.Group] || `no_group_for_rule_${nameOf(rule)}`;
        const path = pathOf(folderUid)
          .map((folder) => folder.spec.title)
          .join('/');
        const key = `${folderUid}/${name}`;
        const group = groups.get(key) ?? promGroup.inFolder(path, folderUid).build({ name, rules: [] });
        const fields = {
          uid: nameOf(rule),
          name: rule.spec.title,
          folderUid,
          provenance: rule.metadata.annotations?.[K8sAnnotations.Provenance],
        };
        group.rules.push(kind === 'alert' ? promRule.build(fields) : promRecordingRule.build(fields));
        groups.set(key, group);
      }
    }
    return [...groups.values()].sort((a, b) => a.file.localeCompare(b.file));
  }

  if (writable) {
    server.use(
      http.get('/api/prometheus/grafana/api/v1/rules', async (info) => {
        return (await intercept('promRules')) ?? paginatedHandlerFor(promGroups())(info);
      }),
      ...(['alert', 'recording'] as const).flatMap((kind) => [
        http.get(ruleUrl(kind), ({ params }) => {
          const rule = rulesByKind[kind].find((candidate) => nameOf(candidate) === params.name);
          return rule ? HttpResponse.json(rule) : HttpResponse.json({ message: 'not found' }, { status: 404 });
        }),
        http.put(ruleUrl(kind), async ({ params, request }) => {
          const intercepted = await intercept('ruleUpdate', {}, String(params.name));
          if (intercepted) {
            return intercepted;
          }
          const index = rulesByKind[kind].findIndex((candidate) => nameOf(candidate) === params.name);
          if (index === -1) {
            return HttpResponse.json({ message: 'not found' }, { status: 404 });
          }
          const body = (await request.json()) as RuleResource;
          rulesByKind[kind][index] = body;
          return HttpResponse.json(body);
        }),
      ]),
      http.post(FOLDERS_URL, async ({ request }) => {
        const body = (await request.json()) as Folder;
        const folder = { ...body, metadata: { ...body.metadata, name: `new-folder-${++createdFolders}` } };
        folders.push(folder);
        return HttpResponse.json(folder);
      }),
      http.get(FOLDER_ACCESS_URL, ({ params }) =>
        folderByUid(String(params.name))
          ? HttpResponse.json({
              accessControl: {
                'folders:read': true,
                'folders:create': true,
                'alert.rules:read': true,
                'alert.rules:delete': true,
                'alert.rules:create': !readOnlyFolders.includes(String(params.name)),
              },
            })
          : HttpResponse.json({ message: 'not found' }, { status: 404 })
      )
    );
  }

  return {
    ...stored,
    folderSearches,
    ruleSearches,
    failNext: (endpoint, { status = 500, body = { message: 'request failed' }, ...options } = {}) => {
      interceptors.push({
        endpoint,
        ...options,
        respond: async () => HttpResponse.json(body, { status }),
      });
    },
    holdNext: (endpoint, options = {}) => {
      let release: () => void = () => {};
      const released = new Promise<void>((resolve) => {
        release = resolve;
      });
      interceptors.push({
        endpoint,
        ...options,
        respond: async () => {
          await released;
          return undefined;
        },
      });
      return release;
    },
  };
}

function nameOf(resource: Folder | RuleResource) {
  return resource.metadata.name ?? '';
}

function parentOf(resource: Folder | RuleResource) {
  return resource.metadata.annotations?.[FOLDER_ANNOTATION];
}

function byTitle(a: Folder | RuleResource, b: Folder | RuleResource) {
  return a.spec.title.localeCompare(b.spec.title);
}

function labelEntries(rule: RuleResource) {
  return Object.entries(rule.spec.labels ?? {}).map(([key, value]) => `${key}=${value}`);
}

function leaves(where?: SearchWhere): SearchWhere[] {
  if (!where) {
    return [];
  }
  return where.and ?? [where];
}

/** Like the index, drops words shorter than 3 characters, unless every word is that short. */
function searchWords(text: string) {
  const words = text.toLowerCase().split(/\s+/).filter(Boolean);
  const longWords = words.filter((word) => word.length >= 3);
  return longWords.length > 0 ? longWords : words;
}

function filterValues(where: SearchWhere | undefined, field: string) {
  return leaves(where).find((leaf) => leaf.filter?.field === field)?.filter?.values;
}

/** Supports the leaves the list pages send for folder, title text, labels and paused; any other leaf matches. */
function matches(rule: RuleResource, where?: SearchWhere): boolean {
  return leaves(where).every((leaf) => {
    if (leaf.text) {
      return rule.spec.title.toLowerCase().includes(leaf.text.value.toLowerCase());
    }
    if (!leaf.filter) {
      return true;
    }
    const { field, operator, values } = leaf.filter;
    const ruleValues = fieldValues(rule, field);
    if (ruleValues === undefined) {
      return true;
    }
    const found = values.some((value) => ruleValues.includes(value));
    return operator === 'In' ? found : !found;
  });
}

function fieldValues(rule: RuleResource, field: string): string[] | undefined {
  switch (field) {
    case 'folder':
      return [parentOf(rule) ?? ''];
    case 'labels':
      return labelEntries(rule);
    case 'paused':
      return [String(rule.spec.paused ?? false)];
    default:
      return undefined;
  }
}

function ruleHit(kind: RuleKind, rule: RuleResource) {
  return {
    resource: {
      group: 'rules.alerting.grafana.app',
      kind: rule.kind,
      name: nameOf(rule),
      resource: kind === 'alert' ? 'alertrules' : 'recordingrules',
    },
    fields: {
      title: rule.spec.title,
      folder: parentOf(rule),
      paused: rule.spec.paused ?? false,
      labels: labelEntries(rule),
    },
  };
}
