import { HttpResponse, http } from 'msw';

import {
  type DashboardPreferences,
  type DashboardPreferencesMergedSource,
  type DashboardPreferencesResetPath,
  type DashboardPreferencesSpec,
} from '@grafana/api-clients/rtkq/dashboard/v2beta1';
import { defaultSpec } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import {
  MOCK_DASHBOARD_PREFERENCES_USER_UID,
  mockDashboardPreferences,
} from '../../../../fixtures/dashboardPreferences';
import { wellFormedTree } from '../../../../fixtures/folders';
import { getErrorResponse } from '../../../helpers';

const [mockTree] = wellFormedTree();

const dashboardsTree = mockTree.filter(({ item }) => item.kind === 'dashboard');

const dashboardToAppPlatform = (dashboard: (typeof mockTree)[number]['item']) => {
  const parentUID = dashboard.kind === 'dashboard' ? dashboard.parentUID : undefined;

  return {
    kind: 'DashboardWithAccessInfo',
    apiVersion: 'dashboard.grafana.app/v2beta1',
    metadata: {
      name: dashboard.uid,
      namespace: 'default',
      uid: dashboard.uid,
      creationTimestamp: '2023-01-01T00:00:00Z',
      annotations: {
        'grafana.app/folder': parentUID,
      },
      labels: {},
    },
    spec: {
      ...defaultSpec(),
      title: dashboard.title,
    },
    status: {},
    access: {},
  };
};

const getDashboardDto = () =>
  http.get<{ namespace: string; uid: string }>(
    '/apis/dashboard.grafana.app/v2beta1/namespaces/:namespace/dashboards/:uid/dto',
    ({ params }) => {
      const { uid } = params;

      const matchingDashboard = dashboardsTree.find(({ item }) => {
        return item.uid === uid;
      });

      if (!matchingDashboard) {
        return HttpResponse.json(getErrorResponse(`dashboards.dashboard.grafana.app "${uid}" not found`, 404), {
          status: 404,
        });
      }

      return HttpResponse.json(dashboardToAppPlatform(matchingDashboard.item));
    }
  );

export const DASHBOARD_PREFERENCES_URL =
  '/apis/dashboard.grafana.app/v2beta1/namespaces/:namespace/dashboardpreferences';
export const DASHBOARD_PREFERENCES_MERGED_URL = `${DASHBOARD_PREFERENCES_URL}/merged`;
const DASHBOARD_PREFERENCES_ITEM_URL = `${DASHBOARD_PREFERENCES_URL}/:name`;

// The paths spec.reset accepts, which are also the keys of the merged response's sources.
const RESET_PATHS: DashboardPreferencesResetPath[] = [
  'dashboard.preload',
  'dashboard.autoRefresh',
  'dashboard.autoRefreshIntervals',
  'dashboard.timeRange',
  'dashboard.cursorSync',
  'panels.legend.showLegend',
  'panels.legend.placement',
  'panels.legend.displayMode',
  'panels.tooltip.mode',
  'panels.tooltip.sort',
  'panels.tooltip.hideZeros',
  'panels.field.decimals',
];

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const getPath = (source: unknown, path: string): unknown =>
  path.split('.').reduce<unknown>((value, key) => (isRecord(value) ? value[key] : undefined), source);

const setPath = (target: Record<string, unknown>, path: string, value: unknown) => {
  const keys = path.split('.');
  const leaf = keys.pop()!;
  let node = target;
  for (const key of keys) {
    const child = node[key];
    const next = isRecord(child) ? child : {};
    node[key] = next;
    node = next;
  }
  node[leaf] = value;
};

// RFC 7386: null removes a member, objects merge recursively, anything else replaces.
const applyMergePatch = (target: unknown, patch: unknown): unknown => {
  if (!isRecord(patch)) {
    return patch;
  }
  const result: Record<string, unknown> = isRecord(target) ? { ...target } : {};
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) {
      delete result[key];
    } else {
      result[key] = applyMergePatch(result[key], value);
    }
  }
  return result;
};

const toDashboardPreferences = (namespace: string, name: string): DashboardPreferences => ({
  apiVersion: 'dashboard.grafana.app/v2beta1',
  kind: 'DashboardPreferences',
  metadata: { name, namespace },
  spec: mockDashboardPreferences[name],
});

const notFound = (name: string) =>
  HttpResponse.json(getErrorResponse(`dashboardpreferences.dashboard.grafana.app "${name}" not found`, 404), {
    status: 404,
  });

// The folder followed by its parents, nearest first, or undefined for a folder the tree doesn't have.
const folderAndParents = (folderUID: string): string[] | undefined => {
  const folders = new Map(
    mockTree.flatMap(({ item }) => (item.kind === 'folder' ? [[item.uid, item.parentUID] as const] : []))
  );
  if (!folders.has(folderUID)) {
    return undefined;
  }
  const chain: string[] = [];
  for (let uid: string | undefined = folderUID; uid && folders.has(uid); uid = folders.get(uid)) {
    chain.push(uid);
  }
  return chain;
};

const listDashboardPreferencesHandler = () =>
  http.get<{ namespace: string }>(DASHBOARD_PREFERENCES_URL, ({ params }) =>
    HttpResponse.json({
      apiVersion: 'dashboard.grafana.app/v2beta1',
      kind: 'DashboardPreferencesList',
      metadata: {},
      items: Object.keys(mockDashboardPreferences)
        .sort()
        .map((name) => toDashboardPreferences(params.namespace, name)),
    })
  );

/**
 * Resolves the cascade from the fixture tiers: the mock user's tier, then the folder and its parents
 * from the folder fixtures, then the org tier. Unlike the real API, it names every folder in sources.
 */
const getMergedDashboardPreferencesHandler = () =>
  http.get(DASHBOARD_PREFERENCES_MERGED_URL, ({ request }) => {
    const params = new URL(request.url).searchParams;
    const folder = params.get('folder');
    const tiers: Array<Pick<DashboardPreferencesMergedSource, 'tier'> & { name: string }> = [];

    if (params.get('includeUser') !== 'false') {
      tiers.push({ tier: 'user', name: `user-${MOCK_DASHBOARD_PREFERENCES_USER_UID}` });
    }
    if (folder && folder !== 'general') {
      const chain = folderAndParents(folder);
      if (!chain) {
        return HttpResponse.json(getErrorResponse(`folders.folder.grafana.app "${folder}" not found`, 404), {
          status: 404,
        });
      }
      tiers.push(...chain.map((uid) => ({ tier: 'folder' as const, name: `folder-${uid}` })));
    }
    tiers.push({ tier: 'org', name: 'namespace' });

    const spec: Record<string, unknown> = {};
    const sources: Record<string, DashboardPreferencesMergedSource> = {};
    for (const path of RESET_PATHS) {
      for (const { tier, name } of tiers) {
        const tierSpec = mockDashboardPreferences[name];
        if (tierSpec?.reset?.includes(path)) {
          sources[path] = { tier, name, reset: true };
          break;
        }
        const value = getPath(tierSpec, path);
        if (value !== undefined) {
          setPath(spec, path, value);
          sources[path] = { tier, name };
          break;
        }
      }
    }

    return HttpResponse.json({
      apiVersion: 'dashboard.grafana.app/v2beta1',
      kind: 'DashboardPreferencesMerged',
      spec,
      sources,
    });
  });

const getDashboardPreferencesHandler = () =>
  http.get<{ namespace: string; name: string }>(DASHBOARD_PREFERENCES_ITEM_URL, ({ params }) => {
    if (!mockDashboardPreferences[params.name]) {
      return notFound(params.name);
    }
    return HttpResponse.json(toDashboardPreferences(params.namespace, params.name));
  });

const createDashboardPreferencesHandler = () =>
  http.post<{ namespace: string }, DashboardPreferences>(DASHBOARD_PREFERENCES_URL, async ({ params, request }) => {
    const body = await request.json();
    // A nameless create is the org tier.
    const name = body.metadata?.name || 'namespace';
    if (mockDashboardPreferences[name]) {
      return HttpResponse.json(
        getErrorResponse(`dashboardpreferences.dashboard.grafana.app "${name}" already exists`, 409),
        { status: 409 }
      );
    }
    mockDashboardPreferences[name] = body.spec;
    return HttpResponse.json(toDashboardPreferences(params.namespace, name), { status: 201 });
  });

// PUT and PATCH create a missing tier, as the real API does.
const replaceDashboardPreferencesHandler = () =>
  http.put<{ namespace: string; name: string }, DashboardPreferences>(
    DASHBOARD_PREFERENCES_ITEM_URL,
    async ({ params, request }) => {
      const created = !mockDashboardPreferences[params.name];
      mockDashboardPreferences[params.name] = (await request.json()).spec;
      return HttpResponse.json(toDashboardPreferences(params.namespace, params.name), {
        status: created ? 201 : 200,
      });
    }
  );

const updateDashboardPreferencesHandler = () =>
  http.patch<{ namespace: string; name: string }>(DASHBOARD_PREFERENCES_ITEM_URL, async ({ params, request }) => {
    // The real API answers strategic merge patches with a 500, so only merge patch is accepted here.
    if (request.headers.get('Content-Type') !== 'application/merge-patch+json') {
      return HttpResponse.json(getErrorResponse('the mock only accepts application/merge-patch+json', 415), {
        status: 415,
      });
    }
    const current = mockDashboardPreferences[params.name];
    const patched = applyMergePatch({ spec: current ?? {} }, await request.json());
    const spec = getPath(patched, 'spec');
    mockDashboardPreferences[params.name] = isRecord(spec) ? (spec as DashboardPreferencesSpec) : {};
    return HttpResponse.json(toDashboardPreferences(params.namespace, params.name), {
      status: current ? 200 : 201,
    });
  });

const deleteDashboardPreferencesHandler = () =>
  http.delete<{ namespace: string; name: string }>(DASHBOARD_PREFERENCES_ITEM_URL, ({ params }) => {
    if (!mockDashboardPreferences[params.name]) {
      return notFound(params.name);
    }
    delete mockDashboardPreferences[params.name];
    return HttpResponse.json({ kind: 'Status', apiVersion: 'v1', metadata: {}, status: 'Success' });
  });

export default [
  getDashboardDto(),
  listDashboardPreferencesHandler(),
  // Before the item handler, whose :name would otherwise match "merged".
  getMergedDashboardPreferencesHandler(),
  getDashboardPreferencesHandler(),
  createDashboardPreferencesHandler(),
  replaceDashboardPreferencesHandler(),
  updateDashboardPreferencesHandler(),
  deleteDashboardPreferencesHandler(),
];
