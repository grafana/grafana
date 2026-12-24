import { type DefaultBodyType, HttpResponse, type HttpResponseResolver, type PathParams, http } from 'msw';

import { type PluginMeta } from '@grafana/data';
import { invalidatePluginSettingsCache, setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import server from '@grafana/test-utils/server';
import { type RulesAPIVersion } from 'app/features/alerting/unified/api/rulesApiVersion';
import { mockDataSource } from 'app/features/alerting/unified/mocks';
import {
  getAlertmanagerConfigHandler,
  grafanaAlertingConfigurationStatusHandler,
} from 'app/features/alerting/unified/mocks/server/handlers/alertmanagers';
import { getFolderAccessHandler, getFolderHandlers } from 'app/features/alerting/unified/mocks/server/handlers/folders';
import { listNamespacedTimeIntervalHandler } from 'app/features/alerting/unified/mocks/server/handlers/k8s/timeIntervals.k8s';
import {
  getDisabledPluginHandler,
  getPluginMissingHandler,
  getSpecificPluginHandler,
} from 'app/features/alerting/unified/mocks/server/handlers/plugins';
import {
  type SilenceDeleteResolver,
  silenceDeleteHandler,
} from 'app/features/alerting/unified/mocks/server/handlers/silences';
import {
  ALERTING_API_SERVER_BASE_URL,
  getK8sResponse,
  paginatedHandlerFor,
} from 'app/features/alerting/unified/mocks/server/utils';
import {
  installAppPluginMeta,
  pluginMeta as pluginMetas,
  uninstallAppPluginMeta,
} from 'app/features/alerting/unified/testSetup/plugins';
import { type SupportedPlugin } from 'app/features/alerting/unified/types/pluginBridges';
import {
  type AlertmanagerAlert,
  type AlertmanagerChoice,
  type Silence,
} from 'app/plugins/datasource/alertmanager/types';
import { type FolderDTO } from 'app/types/folders';
import { type RulerDataSourceConfig } from 'app/types/unified-alerting';
import {
  type GrafanaPromRuleGroupDTO,
  type PromRuleGroupDTO,
  type RulerRuleGroupDTO,
} from 'app/types/unified-alerting-dto';

import { setupDataSources } from '../../testSetup/datasources';
import { DataSourceType } from '../../utils/datasource';
import { type ApiMachineryError } from '../../utils/k8s/errors';

import { MIMIR_DATASOURCE_UID } from './constants';
import { rulerRuleGroupHandler, updateRulerRuleNamespaceHandler } from './handlers/grafanaRuler';

export type HandlerOptions = {
  delay?: number;
  response?: HttpResponse<DefaultBodyType>;
};

/**
 * Makes the mock server respond in a way that matches the different behaviour associated with
 * Alertmanager choices and the number of configured external alertmanagers
 */
export const setAlertmanagerChoices = (alertmanagersChoice: AlertmanagerChoice, numExternalAlertmanagers: number) => {
  const response = {
    alertmanagersChoice,
    numExternalAlertmanagers,
  };
  server.use(grafanaAlertingConfigurationStatusHandler(response));
};

/**
 * Makes the mock server report the given access control for every folder. Only access is overridden: a folder outside
 * `DEFAULT_FOLDERS` still has to be seeded with `setFolderResponse`, or `useGetCombinedFolderQuery` reports it as missing.
 */
export const setFolderAccessControl = (accessControl: FolderDTO['accessControl']) => {
  server.use(getFolderAccessHandler(accessControl));
};

/**
 * Makes the mock server respond with different folder response, for just the folder in question
 */
export const setFolderResponse = (response: Partial<FolderDTO>) => {
  server.use(...getFolderHandlers(response));
};

export const setUpdateGrafanaRulerRuleNamespaceResolver = (
  resolver: HttpResponseResolver<{ folderUid: string }, RulerRuleGroupDTO, undefined>
) => {
  server.use(
    http.post<{ folderUid: string }, RulerRuleGroupDTO, undefined>(
      `/api/ruler/grafana/api/v1/rules/:folderUid`,
      resolver
    )
  );
};

export const setCreateGrafanaRuleResolver = (
  resolver: HttpResponseResolver<{ namespace: string }, DefaultBodyType, undefined>,
  endpoint: 'alertrules' | 'recordingrules' = 'alertrules',
  version: RulesAPIVersion = 'v1beta1'
) => {
  server.use(
    http.post<{ namespace: string }, DefaultBodyType, undefined>(
      `/apis/rules.alerting.grafana.app/${version}/namespaces/:namespace/${endpoint}`,
      resolver
    )
  );
};

export const setReplaceGrafanaRuleResolver = (
  resolver: HttpResponseResolver<{ namespace: string; name: string }, DefaultBodyType, undefined>,
  endpoint: 'alertrules' | 'recordingrules' = 'alertrules',
  version: RulesAPIVersion = 'v1beta1'
) => {
  server.use(
    http.put<{ namespace: string; name: string }, DefaultBodyType, undefined>(
      `/apis/rules.alerting.grafana.app/${version}/namespaces/:namespace/${endpoint}/:name`,
      resolver
    )
  );
};

/**
 * Sets the versions API discovery reports for the rules API group, the first one preferred. Other groups
 * read as not served, which callers treat like the unknown answer tests get without a session.
 */
export const setRulesAPIGroupVersions = (versions: RulesAPIVersion[]) => {
  setAPIDiscoveryForTesting([{ group: 'rules.alerting.grafana.app', versions, preferredVersion: versions[0] }]);
};
export const setUpdateRulerRuleNamespaceResolver = (
  resolver: HttpResponseResolver<{ dataSourceUid: string; namespace: string }, RulerRuleGroupDTO, undefined>
) => {
  server.use(
    http.post<{ dataSourceUid: string; namespace: string }, RulerRuleGroupDTO, undefined>(
      `/api/ruler/:dataSourceUid/api/v1/rules/:namespace`,
      resolver
    )
  );
};

export const setDeleteRulerRuleNamespaceResolver = (
  resolver: HttpResponseResolver<{ dataSourceUid: string; namespace: string; groupName: string }, undefined, undefined>
) => {
  server.use(
    http.delete<{ dataSourceUid: string; namespace: string; groupName: string }, undefined, undefined>(
      `/api/ruler/:dataSourceUid/api/v1/rules/:namespace/:groupName`,
      resolver
    )
  );
};

/**
 * Makes the mock server respond with different responses for updating a ruler namespace
 */
export const setUpdateRulerRuleNamespaceHandler = (options?: HandlerOptions) => {
  const handler = updateRulerRuleNamespaceHandler(options);
  server.use(handler);

  return handler;
};

export const setGrafanaRulerRuleGroupResolver = (
  resolver: HttpResponseResolver<{ folderUid: string; groupName: string }, RulerRuleGroupDTO, undefined>
) => {
  server.use(
    http.get<{ folderUid: string; groupName: string }, RulerRuleGroupDTO, undefined>(
      `/api/ruler/grafana/api/v1/rules/:folderUid/:groupName`,
      resolver
    )
  );
};

/**
 * Override the GET /rule/:uid endpoint with a custom resolver. Useful when a test
 * needs to surface a specific rule shape that's not in the default ruler test DB
 * (e.g. an ungrouped rule, a recording rule).
 */
export const setGrafanaRulerRuleResolver = (
  resolver: HttpResponseResolver<{ uid: string }, DefaultBodyType, undefined>
) => {
  server.use(http.get<{ uid: string }, DefaultBodyType, undefined>(`/api/ruler/grafana/api/v1/rule/:uid`, resolver));
};

/**
 * Resolver that echoes the request body back to the caller, fabricating a `metadata.name`
 * for create requests where the server would normally generate one. Common shape for
 * app-platform create/replace responses in unit tests. Reads `params.name` when present
 * (replace path), falls back to a sentinel for create.
 */
export const echoBodyResolver = async ({
  request,
  params,
}: {
  request: Request;
  params: Record<string, string | readonly string[]>;
}) => {
  // Clone before reading: captureRequests reads the body too, and a Request body can only be consumed once.
  const body = (await request.clone().json()) as Record<string, unknown>;
  const rawName = params.name;
  const name = typeof rawName === 'string' ? rawName : 'new-uid';
  return HttpResponse.json({ ...body, metadata: { name } });
};
export const setRulerRuleGroupResolver = (
  resolver: HttpResponseResolver<
    { dataSourceUid: string; namespace: string; groupName: string },
    RulerRuleGroupDTO,
    undefined
  >
) => {
  server.use(
    http.get<{ dataSourceUid: string; namespace: string; groupName: string }, RulerRuleGroupDTO, undefined>(
      `/api/ruler/:dataSourceUid/api/v1/rules/:namespace/:groupName`,
      resolver
    )
  );
};

/**
 * Makes the mock server respond with different responses for a ruler rule group
 */
export const setRulerRuleGroupHandler = (options?: HandlerOptions) => {
  const handler = rulerRuleGroupHandler(options);
  server.use(handler);

  return handler;
};

export const setGrafanaRuleGroupExportResolver = (
  resolver: HttpResponseResolver<PathParams<never>, string, undefined>
) => {
  server.use(http.get('/api/ruler/grafana/api/v1/export/rules', resolver));
};
/**
 * Makes the mock server respond with an error when fetching list of mute timings
 */
export const setMuteTimingsListError = () => {
  const listMuteTimingsPath = listNamespacedTimeIntervalHandler().info.path;
  const handler = http.get(listMuteTimingsPath, () => {
    return HttpResponse.json({}, { status: 401 });
  });

  server.use(handler);
  return handler;
};

/**
 * Makes the mock server respond with an error when deleting a time interval,
 * mirroring the API server conflict returned when the interval is still in use.
 */
export const setDeleteTimeIntervalError = (
  message = 'Time interval is used',
  messageId = 'alerting.notifications.time-intervals.used',
  status = 409
) => {
  const handler = http.delete(`${ALERTING_API_SERVER_BASE_URL}/namespaces/:namespace/timeintervals/:name`, () => {
    const errorResponse: ApiMachineryError = {
      kind: 'Status',
      apiVersion: 'v1',
      metadata: {},
      status: 'Failure',
      message,
      reason: 'Conflict',
      details: {
        uid: messageId,
      },
      code: status,
    };
    return HttpResponse.json<ApiMachineryError>(errorResponse, { status });
  });

  server.use(handler);
  return handler;
};

/**
 * Makes the mock server respond with no time intervals
 */
export const setTimeIntervalsListEmpty = () => {
  const listMuteTimingsPath = listNamespacedTimeIntervalHandler().info.path;
  const handler = http.get(listMuteTimingsPath, () => {
    return HttpResponse.json(getK8sResponse('TimeIntervalList', []));
  });

  server.use(handler);
  return handler;
};

interface TimeIntervalConfig {
  name: string;
  provenance?: string;
  canUse?: boolean;
}

/**
 * Makes the mock server respond with custom time intervals
 */
export const setTimeIntervalsList = (intervals: TimeIntervalConfig[]) => {
  const listMuteTimingsPath = listNamespacedTimeIntervalHandler().info.path;
  const handler = http.get(listMuteTimingsPath, () => {
    const items = intervals.map((interval) => {
      // Compute canUse based on provenance if not provided
      const canUse = interval.canUse ?? interval.provenance !== 'converted_prometheus';
      return {
        metadata: {
          annotations: {
            'grafana.com/provenance': interval.provenance ?? 'none',
            'grafana.com/canUse': canUse ? 'true' : 'false',
          },
          name: interval.name,
          uid: `uid-${interval.name}`,
          namespace: 'default',
          resourceVersion: 'e0270bfced786660',
        },
        spec: { name: interval.name, time_intervals: [] },
      };
    });
    return HttpResponse.json(getK8sResponse('TimeIntervalList', items));
  });

  server.use(handler);
  return handler;
};

export function mimirDataSource() {
  const dataSource = mockDataSource(
    {
      type: DataSourceType.Prometheus,
      name: MIMIR_DATASOURCE_UID,
      uid: MIMIR_DATASOURCE_UID,
      jsonData: {
        manageAlerts: true,
        implementation: 'mimir',
      },
    },
    { alerting: true, module: 'core:plugin/prometheus' }
  );

  const rulerConfig: RulerDataSourceConfig = {
    apiVersion: 'config',
    dataSourceUid: dataSource.uid,
    dataSourceName: dataSource.name,
  };

  setupDataSources(dataSource);

  return { dataSource, rulerConfig };
}

interface DataSourceLike {
  uid: string;
}

export function setPrometheusRules(ds: DataSourceLike, groups: PromRuleGroupDTO[]) {
  server.use(http.get(`/api/prometheus/${ds.uid}/api/v1/rules`, paginatedHandlerFor(groups)));
}

/**
 * Serves the Grafana Prometheus rules API from `groups`, with the server's folder and group filters.
 * `groupsPerPage` overrides the page size the request asks for.
 */
export function setGrafanaPromRules(groups: GrafanaPromRuleGroupDTO[], options?: { groupsPerPage?: number }) {
  server.use(http.get(`/api/prometheus/grafana/api/v1/rules`, paginatedHandlerFor(groups, options)));
}

/**
 * Makes the mock server respond with a custom resolver for fetching a single silence by ID
 */
export const setSilenceGetResolver = (
  resolver: HttpResponseResolver<{ datasourceUid: string; uuid: string }, Silence, undefined>
) => {
  server.use(
    http.get<{ datasourceUid: string; uuid: string }, Silence, undefined>(
      '/api/alertmanager/:datasourceUid/api/v2/silence/:uuid',
      resolver
    )
  );
};

export const setSilenceDeleteResolver = (resolver: SilenceDeleteResolver) => {
  server.use(silenceDeleteHandler(resolver));
};

/**
 * Makes the mock server respond with a specific list of alertmanager alerts
 */
export const setAlertmanagerAlertsHandler = (alerts: AlertmanagerAlert[]) => {
  const handler = http.get('/api/alertmanager/:datasourceUid/api/v2/alerts', () => {
    return HttpResponse.json(alerts);
  });
  server.use(handler);
  return handler;
};

/** Make a plugin respond with `enabled: false`, as if its installed but disabled */
export const disablePlugin = (pluginId: SupportedPlugin) => {
  invalidatePluginSettingsCache(pluginId);
  installAppPluginMeta(pluginMetas[pluginId]);
  server.use(getDisabledPluginHandler(pluginId));
};

/** Make a plugin respond with a 404, as if it is not installed */
export const removePlugin = (pluginId: SupportedPlugin) => {
  invalidatePluginSettingsCache(pluginId);
  uninstallAppPluginMeta(pluginId);
  server.use(getPluginMissingHandler(pluginId));
};

/** Make an additional plugin respond as installed and enabled */
export const addPlugin = (pluginMeta: PluginMeta) => {
  installAppPluginMeta(pluginMeta);
  server.use(getSpecificPluginHandler(pluginMeta));
};

/** Make a plugin settings request fail with a given HTTP status code (default 500) */
export const failPlugin = (pluginId: SupportedPlugin, status = 500) => {
  invalidatePluginSettingsCache(pluginId);
  // the plugin must look installed, otherwise the settings request is never made
  installAppPluginMeta(pluginMetas[pluginId]);
  server.use(
    http.get(`/api/plugins/${pluginId}/settings`, () =>
      HttpResponse.json({ message: 'Internal server error' }, { status })
    )
  );
};

/** Get an error response for use in a API response, in the format:
 * ```
 * {
 *   message: string,
 * }
 * ```
 */
export const getErrorResponse = (message: string, status = 500) => HttpResponse.json({ message }, { status });

const defaultError = getErrorResponse('Unknown error');

/** Make fetching alertmanager config fail */
export const makeAllAlertmanagerConfigFetchFail = (
  responseOverride: ReturnType<typeof getErrorResponse> = defaultError
) => {
  server.use(getAlertmanagerConfigHandler(responseOverride));
};

export const makeAllK8sGetEndpointsFail = (
  uid: string,
  message = 'could not find an Alertmanager configuration',
  status = 500
) => {
  server.use(
    http.get(ALERTING_API_SERVER_BASE_URL + '/*', () => {
      const errorResponse: ApiMachineryError = {
        kind: 'Status',
        apiVersion: 'v1',
        metadata: {},
        status: 'Failure',
        details: {
          uid,
        },
        message,
        code: status,
        reason: '',
      };
      return HttpResponse.json<ApiMachineryError>(errorResponse, { status });
    })
  );
};

export const makeAllK8sEndpointsFail = (
  uid: string,
  message = 'could not find an Alertmanager configuration',
  status = 500
) => {
  server.use(
    http.all(ALERTING_API_SERVER_BASE_URL + '/*', () => {
      const errorResponse: ApiMachineryError = {
        kind: 'Status',
        apiVersion: 'v1',
        metadata: {},
        status: 'Failure',
        details: {
          uid,
        },
        message,
        code: status,
        reason: '',
      };
      return HttpResponse.json<ApiMachineryError>(errorResponse, { status });
    })
  );
};
