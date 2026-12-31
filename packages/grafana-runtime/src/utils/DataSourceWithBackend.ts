import { defer, lastValueFrom, merge, type Observable, of } from 'rxjs';
import { catchError, switchMap } from 'rxjs/operators';

import {
  type DataFrame,
  dataFrameToJSON,
  type DataQuery,
  type DataQueryRequest,
  type DataQueryResponse,
  type TestDataSourceResponse,
  DataSourceApi,
  type DataSourceInstanceSettings,
  type DataSourceJsonData,
  type DataSourceRef,
  getDataSourceRef,
  LoadingState,
  makeClassES5Compatible,
  parseLiveChannelAddress,
  type ScopedVars,
  type AdHocVariableFilter,
} from '@grafana/data';

import { reportInteraction } from '../analytics/utils';
import { config } from '../config';
import { getFeatureFlagClient } from '../internal/openFeature';
import { FlagKeys } from '../internal/openFeature/openfeature.gen';
import {
  type BackendSrvRequest,
  type FetchResponse,
  getBackendSrv,
  getGrafanaLiveSrv,
  StreamingFrameAction,
  type StreamingFrameOptions,
} from '../services';
import { resolveDataSourceApiVersion } from '../services/dataSource/apiVersion';
import { getDataSourceInstanceSettings } from '../services/dataSource/settings';

import { toChunkedDataQueryResponse } from './chunkedQueryResponse';
import { ExpressionDatasourceRef, isExpressionReference } from './expressionRef';
import { publicDashboardQueryHandler } from './publicDashboardQueryHandler';
import { areChunkedTypesAllowed, isDatasourceAuthCompatible, isQueryServiceCompatible } from './qscheck';
import { type BackendDataSourceResponse, toDataQueryResponse } from './queryResponse';
import { toDataQueryError } from './toDataQueryError';
import { UserStorage } from './userStorage';

export class HealthCheckError extends Error {
  details: HealthCheckResultDetails;

  constructor(message: string, details: HealthCheckResultDetails) {
    super(message);
    this.details = details;
    this.name = 'HealthCheckError';
  }
}

/**
 * Describes the current health status of a data source plugin.
 *
 * @public
 */
export enum HealthStatus {
  Unknown = 'UNKNOWN',
  OK = 'OK',
  Error = 'ERROR',
}

// Internal for now
enum PluginRequestHeaders {
  PluginID = 'X-Plugin-Id', // can be used for routing
  DatasourceUID = 'X-Datasource-Uid', // can be used for routing/ load balancing
  DashboardUID = 'X-Dashboard-Uid', // mainly useful for debugging slow queries
  PanelID = 'X-Panel-Id', // mainly useful for debugging slow queries
  PanelPluginId = 'X-Panel-Plugin-Id',
  QueryGroupID = 'X-Query-Group-Id', // mainly useful to find related queries with query splitting
  FromExpression = 'X-Grafana-From-Expr', // used by datasources to identify expression queries
  SkipQueryCache = 'X-Cache-Skip', // used by datasources to skip the query cache
  DashboardTitle = 'X-Dashboard-Title', // used by datasources to identify the dashboard title
  PanelTitle = 'X-Panel-Title', // used by datasources to identify the panel title
}

/**
 * Describes the details in the payload returned when checking the health of a data source
 * plugin.
 *
 * If the 'message' key exists, this will be displayed in the error message in DataSourceSettingsPage
 * If the 'verboseMessage' key exists, this will be displayed in the expandable details in the error message in DataSourceSettingsPage
 *
 * @public
 */
export type HealthCheckResultDetails = Record<string, unknown> | undefined;

/**
 * Describes the payload returned when checking the health of a data source
 * plugin.
 *
 * @public
 */
export interface HealthCheckResult {
  status: HealthStatus;
  message: string;
  details: HealthCheckResultDetails;
}

/**
 * Response shape from the /apis/{group}/v0alpha1/.../datasources/{uid}/health endpoint.
 *
 * @internal
 */
interface DatasourcesV0HealthCheckResult {
  kind?: string;
  apiVersion?: string;
  status: string;
  code?: number;
  message: string;
  details?: HealthCheckResultDetails;
}

function toHealthCheckResult(v: DatasourcesV0HealthCheckResult): HealthCheckResult {
  const status: HealthStatus =
    v.status === HealthStatus.OK || v.status === HealthStatus.Error || v.status === HealthStatus.Unknown
      ? v.status
      : HealthStatus.Unknown;
  return {
    status,
    message: v.message,
    details: v.details,
  };
}

// Callers with instance settings can select a route without loading the datasource plugin.
export function getDataSourceEndpoint(
  endpoint: 'resources' | 'health' | 'proxy',
  settings: DataSourceInstanceSettings,
  apiVersion = 'v0alpha1'
) {
  // @ts-expect-error featuremgmt/registry.go does not support object feature flags yet
  const allowedTypes = getFeatureFlagClient().getObjectValue('datasources.apiserver.fe-allowed-types', {
    resources: [],
    health: [],
    proxy: [],
  });
  const pluginIds =
    allowedTypes && typeof allowedTypes === 'object' && !Array.isArray(allowedTypes)
      ? allowedTypes[endpoint]
      : undefined;
  const pluginId = getPluginId(settings);
  const useNewApi =
    Array.isArray(pluginIds) &&
    (pluginIds.includes('*') || pluginIds.includes(pluginId)) &&
    isDatasourceAuthCompatible(settings);

  if (useNewApi) {
    return {
      url: `/apis/${pluginId}.datasource.grafana.app/${apiVersion}/namespaces/${config.namespace}/datasources/${settings.uid}/${endpoint}`,
      useNewApi,
    };
  }

  const url =
    endpoint === 'proxy'
      ? `/api/datasources/proxy/uid/${settings.uid}`
      : `/api/datasources/uid/${settings.uid}/${endpoint}`;
  return { url, useNewApi };
}

function getPluginId(settings: DataSourceInstanceSettings): string {
  return settings.meta?.id ?? settings.type;
}

function getDataSourceGroup(settings: DataSourceInstanceSettings): string {
  return `${getPluginId(settings)}.datasource.grafana.app`;
}

// Discovery asks again after an answer it couldn't give, so each group keeps its first answer for the page
// load: an outage then delays one call, not every call. The synchronous buildResourcesDatasourceUrl reads it too.
const endpointVersionRequests = new Map<string, Promise<string | undefined>>();
const endpointVersions = new Map<string, string | undefined>();

function resolveEndpointVersion(settings: DataSourceInstanceSettings): Promise<string | undefined> {
  const group = getDataSourceGroup(settings);
  let request = endpointVersionRequests.get(group);
  if (!request) {
    request = resolveDataSourceApiVersion(group).then((version) => {
      endpointVersions.set(group, version);
      return version;
    });
    endpointVersionRequests.set(group, request);
  }
  return request;
}

/**
 * @internal
 */
export function resetDataSourceEndpointVersionsForTesting(): void {
  if (process.env.NODE_ENV !== 'test') {
    throw new Error('resetDataSourceEndpointVersionsForTesting function can only be called from tests.');
  }
  endpointVersionRequests.clear();
  endpointVersions.clear();
}

// Like getDataSourceEndpoint, with the version of the data source API route taken from API discovery.
// When the group is not served or discovery cannot answer, getDataSourceEndpoint falls back to its default version.
async function resolveDataSourceEndpoint(
  endpoint: 'resources' | 'health' | 'proxy',
  settings: DataSourceInstanceSettings
) {
  return getDataSourceEndpoint(endpoint, settings, await resolveEndpointVersion(settings));
}

function toResourcesURL(endpointURL: string, rawPath: string): string {
  return `${endpointURL}/${rawPath.replace(/^\/+/, '')}`;
}

async function resolveResourcesURL(settings: DataSourceInstanceSettings, rawPath: string): Promise<string> {
  const { url } = await resolveDataSourceEndpoint('resources', settings);
  return toResourcesURL(url, rawPath);
}

interface PreparedQuery {
  query: DataQuery;
  /** Absent for expression queries, which are not backed by a data source instance. */
  resolved?: {
    settings: DataSourceInstanceSettings;
    ref: DataSourceRef;
  };
}

/**
 * Extend this class to implement a data source plugin that is depending on the Grafana
 * backend API.
 *
 * @public
 */
class DataSourceWithBackend<
  TQuery extends DataQuery = DataQuery,
  TOptions extends DataSourceJsonData = DataSourceJsonData,
> extends DataSourceApi<TQuery, TOptions> {
  userStorage: UserStorage;
  datasourceInstanceSettings: DataSourceInstanceSettings<TOptions>;

  constructor(instanceSettings: DataSourceInstanceSettings<TOptions>) {
    super(instanceSettings);
    this.userStorage = new UserStorage(instanceSettings.type);
    this.datasourceInstanceSettings = instanceSettings;
  }

  private async createBackendRequest(
    request: DataQueryRequest<TQuery>
  ): Promise<[BackendSrvRequest, DataQuery[], boolean]> {
    const { intervalMs, maxDataPoints, queryCachingTTL, range, requestId, hideFromInspector = false } = request;
    let targets = request.targets;

    let hasExpr = false;
    const prepared: PreparedQuery[] = await Promise.all(
      targets.map(async (q) => {
        let datasource = this.getRef();
        let datasourceId = this.id;
        let shouldApplyTemplateVariables = true;

        if (isExpressionReference(q.datasource)) {
          hasExpr = true;
          return {
            query: {
              ...q,
              datasource: ExpressionDatasourceRef,
            },
          };
        }

        // if there is no per-query datasource, we use the implicit datasource
        let settings: DataSourceInstanceSettings = this.datasourceInstanceSettings;

        if (q.datasource) {
          const ds = await getDataSourceInstanceSettings(q.datasource, request.scopedVars);

          if (!ds) {
            throw new Error(`Unknown Datasource: ${JSON.stringify(q.datasource)}`);
          }

          settings = ds;

          const dsRef = ds.rawRef ?? getDataSourceRef(ds);
          const dsId = ds.id;
          if (dsRef.uid !== datasource.uid || datasourceId !== dsId) {
            datasource = dsRef;
            datasourceId = dsId;
            // If the query is using a different datasource, we would need to retrieve the datasource
            // instance (async) and apply the template variables but it seems it's not necessary for now.
            shouldApplyTemplateVariables = false;
          }
        }

        return {
          query: {
            ...(shouldApplyTemplateVariables ? this.applyTemplateVariables(q, request.scopedVars, request.filters) : q),
            datasource,
            datasourceId, // deprecated!
            intervalMs,
            maxDataPoints,
            queryCachingTTL,
          },
          resolved: { settings, ref: datasource },
        };
      })
    );

    // Collected after the fan-out rather than inside it: the settings lookups resolve in an
    // arbitrary order, so accumulating from within the callbacks would make the routing header
    // values and the query-service decision depend on resolution order instead of query order.
    const pluginIDs = new Set<string>();
    const dsUIDs = new Set<string>();
    const datasources: DataSourceInstanceSettings[] = [];
    const queries: DataQuery[] = [];

    for (const { query, resolved } of prepared) {
      queries.push(query);
      if (!resolved) {
        // an expression query is not backed by a datasource instance
        continue;
      }
      datasources.push(resolved.settings);
      if (resolved.ref.type?.length) {
        pluginIDs.add(resolved.ref.type);
      }
      if (resolved.ref.uid?.length) {
        dsUIDs.add(resolved.ref.uid);
      }
    }

    const body = {
      queries,
      from: range?.from.valueOf().toString(),
      to: range?.to.valueOf().toString(),
    };

    // Copy the headers: the caller owns request.headers and may reuse it for a request that is not chunked.
    const headers: Record<string, string> = { ...request.headers };
    headers[PluginRequestHeaders.PluginID] = Array.from(pluginIDs).join(', ');
    headers[PluginRequestHeaders.DatasourceUID] = Array.from(dsUIDs).join(', ');

    let url = '/api/ds/query?ds_type=' + this.type;
    let useChunkedResponse = false;

    // Use the new query service
    // @ts-expect-error featuremgmt/registry.go does not support object feature flags yet
    const allowedTypes = getFeatureFlagClient().getObjectValue('datasources.querier.fe-allowed-types', {
      types: [],
    });
    if (isQueryServiceCompatible(datasources, allowedTypes)) {
      let apiGroup = 'query.grafana.app';
      if (getFeatureFlagClient().getBooleanValue(FlagKeys.DatasourcesQuerierNewName, false)) {
        apiGroup = 'datasource.grafana.app';
      }
      url = `/apis/${apiGroup}/v0alpha1/namespaces/${config.namespace}/query?ds_type=${this.type}`;

      // Stream the response only for datasource types that are explicitly enabled, and not when the
      // request has an expression, which needs the complete result of the other queries.
      if (!hasExpr) {
        // @ts-expect-error featuremgmt/registry.go does not support object feature flags yet
        const chunkedTypes = getFeatureFlagClient().getObjectValue('datasources.querier.fe-chunked-types', {
          types: [],
        });
        if (areChunkedTypesAllowed(datasources, chunkedTypes)) {
          headers.Accept = 'text/jsonl';
          useChunkedResponse = true;
        }
      }
    }

    if (hasExpr) {
      headers[PluginRequestHeaders.FromExpression] = 'true';
      url += '&expression=true';
    }

    // Appending request ID to url to facilitate client-side performance metrics. See #65244 for more context.
    if (requestId) {
      url += `&requestId=${requestId}`;
    }

    if (request.dashboardUID) {
      headers[PluginRequestHeaders.DashboardUID] = request.dashboardUID;
      if (request.dashboardTitle) {
        headers[PluginRequestHeaders.DashboardTitle] = request.dashboardTitle;
      }
      if (request.panelId) {
        headers[PluginRequestHeaders.PanelID] = `${request.panelId}`;
      }
      if (request.panelName) {
        headers[PluginRequestHeaders.PanelTitle] = request.panelName;
      }
    }
    if (request.panelPluginId) {
      headers[PluginRequestHeaders.PanelPluginId] = `${request.panelPluginId}`;
    }
    if (request.queryGroupId) {
      headers[PluginRequestHeaders.QueryGroupID] = `${request.queryGroupId}`;
    }
    if (request.skipQueryCache) {
      headers[PluginRequestHeaders.SkipQueryCache] = 'true';
    }

    return [
      {
        url,
        method: 'POST',
        data: body,
        requestId,
        hideFromInspector,
        headers,
      },
      queries,
      useChunkedResponse,
    ];
  }

  /**
   * Ideally final -- any other implementation may not work as expected
   */
  query(request: DataQueryRequest<TQuery>): Observable<DataQueryResponse> {
    if (config.publicDashboardAccessToken) {
      return publicDashboardQueryHandler(request);
    }

    if (request.targets.length === 0) {
      return of({ data: [] });
    }

    // defer keeps the observable cold: without it the request preparation would start when
    // query() is called rather than when it is subscribed to, and a rejection (e.g. an unknown
    // datasource) on a never-subscribed observable would surface as an unhandled rejection.
    return defer(() => this.createBackendRequest(request)).pipe(
      switchMap(([req, queries, useChunkedResponse]) => {
        const unary = (unaryRequest: BackendSrvRequest) =>
          getBackendSrv()
            .fetch<BackendDataSourceResponse>(unaryRequest)
            .pipe(
              switchMap((raw) => {
                const rsp = toDataQueryResponse(raw, queries);
                // Check if any response should subscribe to a live stream
                if (rsp.data?.length && rsp.data.find((f: DataFrame) => f.meta?.channel)) {
                  return toStreamingDataResponse(rsp, request, this.streamOptionsProvider);
                }
                return of(rsp);
              }),
              // Scoped to the fetch chain on purpose: toDataQueryResponse can only map fetch-shaped
              // errors, and would turn a plain thrown Error (e.g. the unknown-datasource throw in
              // createBackendRequest) into a silent empty success. Those errors are left to reach the
              // subscriber, where runRequest turns them into a query error.
              catchError((err) => {
                return of(toDataQueryResponse(err));
              })
            );

        if (useChunkedResponse) {
          // If the chunked request fails before any response arrived, or answers 401, the regular query
          // answers instead (fetch() refreshes the session on a 401). Once the server answered, the query
          // is not sent again: the error is shown with the frames received so far.
          const { Accept: _accept, ...headers } = req.headers ?? {};
          return toChunkedDataQueryResponse(getBackendSrv().chunked(req), queries, () =>
            unary({ ...req, headers })
          ).pipe(
            catchError((err) => {
              const error = toDataQueryError(err);
              return of<DataQueryResponse>({ data: [], error, errors: [error], state: LoadingState.Error });
            })
          );
        }

        return unary(req);
      })
    );
  }

  /** Get request headers with plugin ID+UID set */
  protected getRequestHeaders(): Record<string, string> {
    const headers: Record<string, string> = {};
    headers[PluginRequestHeaders.PluginID] = this.type;
    headers[PluginRequestHeaders.DatasourceUID] = this.uid;
    return headers;
  }

  /**
   * Apply template variables for explore
   */
  interpolateVariablesInQueries(queries: TQuery[], scopedVars: ScopedVars, filters?: AdHocVariableFilter[]): TQuery[] {
    return queries.map((q) => this.applyTemplateVariables(q, scopedVars, filters));
  }

  /**
   * Override to apply template variables and adhoc filters.  The result is usually also `TQuery`, but sometimes this can
   * be used to modify the query structure before sending to the backend.
   *
   * NOTE: if you do modify the structure or use template variables, alerting queries may not work
   * as expected
   *
   * @virtual
   */
  applyTemplateVariables(query: TQuery, scopedVars: ScopedVars, filters?: AdHocVariableFilter[]) {
    return query;
  }

  /**
   * Optionally override the streaming behavior
   */
  streamOptionsProvider: StreamOptionsProvider<TQuery> = standardStreamOptionsProvider;

  /**
   * Make a GET request to the datasource resource path
   */
  async getResource<T = any>(
    path: string,
    params?: BackendSrvRequest['params'],
    options?: Partial<BackendSrvRequest>
  ): Promise<T> {
    const headers = this.getRequestHeaders();
    const settings = this.datasourceInstanceSettings;
    // Only the data source API route is versioned, so the legacy route doesn't wait for discovery.
    const url = getDataSourceEndpoint('resources', settings).useNewApi
      ? await resolveResourcesURL(settings, path)
      : this.buildResourcesDatasourceUrl(path);
    const result = await lastValueFrom(
      getBackendSrv().fetch<T>({
        ...options,
        method: 'GET',
        headers: options?.headers ? { ...options.headers, ...headers } : headers,
        params: params ?? options?.params,
        url,
      })
    );
    return result.data;
  }

  /**
   * Send a POST request to the datasource resource path
   */
  async postResource<T = unknown>(
    path: string,
    data?: BackendSrvRequest['data'],
    options?: Partial<BackendSrvRequest>
  ): Promise<T> {
    const headers = this.getRequestHeaders();
    const settings = this.datasourceInstanceSettings;
    // Only the data source API route is versioned, so the legacy route doesn't wait for discovery.
    const url = getDataSourceEndpoint('resources', settings).useNewApi
      ? await resolveResourcesURL(settings, path)
      : this.buildResourcesDatasourceUrl(path);
    const result = await lastValueFrom(
      getBackendSrv().fetch<T>({
        ...options,
        method: 'POST',
        headers: options?.headers ? { ...options.headers, ...headers } : headers,
        data: data ?? { ...data },
        url,
      })
    );
    return result.data;
  }

  /**
   * Internal function to build the datasource URL based on the feature toggle
   */
  buildResourcesDatasourceUrl(rawPath: string): string {
    const settings = this.datasourceInstanceSettings;
    const { url, useNewApi } = getDataSourceEndpoint(
      'resources',
      settings,
      endpointVersions.get(getDataSourceGroup(settings))
    );
    if (useNewApi) {
      // Plugins call this directly, so start resolving the version: later calls then match getResource.
      void resolveEndpointVersion(settings);
    }
    return toResourcesURL(url, rawPath);
  }

  /**
   * Run the datasource healthcheck
   */
  async callHealthCheck(): Promise<HealthCheckResult> {
    const settings = this.datasourceInstanceSettings;
    const { url: healthCheckURL, useNewApi } = getDataSourceEndpoint('health', settings);

    if (useNewApi) {
      // Only the data source API route is versioned, so the legacy route doesn't wait for discovery.
      const { url } = await resolveDataSourceEndpoint('health', settings);
      return lastValueFrom(
        getBackendSrv().fetch<DatasourcesV0HealthCheckResult>({
          method: 'GET',
          url,
          showErrorAlert: false,
          headers: this.getRequestHeaders(),
        })
      )
        .then((v: FetchResponse<DatasourcesV0HealthCheckResult>) => toHealthCheckResult(v.data))
        .catch((err) => {
          const properties: Record<string, string> = {
            plugin_id: this.meta?.id || '',
            plugin_version: this.meta?.info?.version || '',
            datasource_healthcheck_status: err?.data?.status || 'error',
            datasource_healthcheck_message: err?.data?.message || '',
          };
          reportInteraction('datasource_health_check_completed', properties);
          return err?.data;
        });
    }

    return lastValueFrom(
      getBackendSrv().fetch<HealthCheckResult>({
        method: 'GET',
        url: healthCheckURL,
        showErrorAlert: false,
        headers: this.getRequestHeaders(),
      })
    )
      .then((v: FetchResponse<HealthCheckResult>) => v.data)
      .catch((err) => {
        const properties: Record<string, string> = {
          plugin_id: this.meta?.id || '',
          plugin_version: this.meta?.info?.version || '',
          datasource_healthcheck_status: err?.data?.status || 'error',
          datasource_healthcheck_message: err?.data?.message || '',
        };
        reportInteraction('datasource_health_check_completed', properties);
        return err?.data;
      });
  }

  /**
   * Checks the plugin health
   * see public/app/features/datasources/state/actions.ts for what needs to be returned here
   */
  async testDatasource(): Promise<TestDataSourceResponse> {
    return this.callHealthCheck().then((res) => {
      if (res.status === HealthStatus.OK) {
        return {
          status: 'success',
          message: res.message,
        };
      }

      return Promise.reject({
        status: 'error',
        message: res.message,
        error: new HealthCheckError(res.message, res.details),
      });
    });
  }
}

/**
 * @internal exported for tests
 */
export function toStreamingDataResponse<TQuery extends DataQuery = DataQuery>(
  rsp: DataQueryResponse,
  req: DataQueryRequest<TQuery>,
  getter: (req: DataQueryRequest<TQuery>, frame: DataFrame) => Partial<StreamingFrameOptions>
): Observable<DataQueryResponse> {
  const live = getGrafanaLiveSrv();
  if (!live) {
    return of(rsp); // add warning?
  }

  const staticdata: DataFrame[] = [];
  const streams: Array<Observable<DataQueryResponse>> = [];
  for (const f of rsp.data) {
    const addr = parseLiveChannelAddress(f.meta?.channel);
    if (addr) {
      const frame: DataFrame = f;
      streams.push(
        live.getDataStream({
          addr,
          buffer: getter(req, frame),
          frame: dataFrameToJSON(f),
        })
      );
    } else {
      staticdata.push(f);
    }
  }
  if (staticdata.length) {
    streams.push(of({ ...rsp, data: staticdata }));
  }
  if (streams.length === 1) {
    return streams[0]; // avoid merge wrapper
  }
  return merge(...streams);
}

/**
 * This allows data sources to customize the streaming connection query
 *
 * @public
 */
export type StreamOptionsProvider<TQuery extends DataQuery = DataQuery> = (
  request: DataQueryRequest<TQuery>,
  frame: DataFrame
) => Partial<StreamingFrameOptions>;

/**
 * @public
 */
export const standardStreamOptionsProvider: StreamOptionsProvider = (request: DataQueryRequest, frame: DataFrame) => {
  const opts: Partial<StreamingFrameOptions> = {
    maxLength: request.maxDataPoints ?? 500,
    action: StreamingFrameAction.Append,
  };

  // For recent queries, clamp to the current time range
  if (request.rangeRaw?.to === 'now') {
    opts.maxDelta = request.range.to.valueOf() - request.range.from.valueOf();
  }
  return opts;
};

//@ts-ignore
DataSourceWithBackend = makeClassES5Compatible(DataSourceWithBackend);

export { DataSourceWithBackend };
