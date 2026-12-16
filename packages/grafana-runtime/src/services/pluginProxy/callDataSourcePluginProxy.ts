import { lastValueFrom } from 'rxjs';

import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { getDataSourceEndpoint } from '../../utils/DataSourceWithBackend';
import { getBackendSrv, type BackendSrvRequest, type FetchResponse } from '../backendSrv';
import { getDataSourceInstanceSettings } from '../dataSource/settings';
import { getPluginMetaFromCache } from '../pluginMeta/plugins';
import { logPluginSettingsDebug, logPluginSettingsError } from '../pluginSettings/logging';
import { getApiVersion, isAuthError, assertPluginIdFormat, assertApiVersion, assertUIDFormat } from '../pluginUtils';

interface RequestOptions extends Pick<
  BackendSrvRequest,
  'method' | 'headers' | 'data' | 'params' | 'abortSignal' | 'credentials' | 'responseType'
> {}

interface ProxyArgs {
  uid: string;
  routePath: string;
  showErrorAlert: boolean;
  request?: RequestOptions;
}

function callPluginProxy<T>(
  { routePath, uid, showErrorAlert, request }: ProxyArgs,
  endpoint: ReturnType<typeof getDataSourceEndpoint>
): Promise<FetchResponse<T>> {
  const { method = 'GET', headers, data, params, abortSignal, credentials, responseType } = request ?? {};

  return lastValueFrom(
    getBackendSrv().fetch<T>({
      url: `${endpoint.url}/${routePath.replace(/^\/+/, '')}`,
      method,
      headers,
      data,
      params,
      abortSignal,
      credentials,
      responseType,
      showErrorAlert,
      validatePath: true,
    })
  ).catch((err) => {
    // User does not have access to plugin
    if (isAuthError(err)) {
      err.isHandled = true;
      return Promise.reject(err);
    }

    const proxy = endpoint.useNewApi ? 'datasource API proxy' : 'legacy datasource plugin proxy';
    logPluginSettingsError(`PluginProxy: calling ${proxy} failed`, err, { uid, routePath });
    return Promise.reject(err);
  });
}

interface CallArgs extends Pick<ProxyArgs, 'uid' | 'routePath' | 'request'> {
  pluginId: string;
  showErrorAlert?: boolean;
  apiVersion?: string;
}

/**
 * Send a request to a datasource plugin's configured proxy route. Defaults to GET.
 * @param options - The proxy request options.
 * @param options.pluginId - The ID of the datasource plugin.
 * @param options.uid - The uid of the datasource plugin instance. This is used to identify the specific instance of the plugin to proxy the request to.
 * @param options.routePath - The route path relative to the plugin's proxy endpoint, without a leading slash.
 * @param options.apiVersion - Which api version to use for the request. Defaults to the current api version.
 * @param options.showErrorAlert - Whether to show a UI error alert if the request fails. Defaults to `false`.
 * @param options.request - Optional method, headers, body, query parameters, cancellation, credentials, and response decoding options.
 * @param options.request.params - Raw query values. When provided, keep the query string and fragment out of `routePath`.
 * @returns The full FetchResponse, or `undefined` if the available metadata identifies a non-datasource plugin.
 * @throws If the plugin ID, UID, or API version is invalid.
 */
export async function callDataSourcePluginProxy<T = unknown>({
  pluginId,
  routePath,
  uid,
  apiVersion,
  showErrorAlert = false,
  request,
}: CallArgs): Promise<FetchResponse<T> | undefined> {
  assertPluginIdFormat(pluginId);
  assertUIDFormat(uid);

  const useMTPluginSettings = getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPluginSettings, false);
  const meta = useMTPluginSettings ? await getPluginMetaFromCache(pluginId) : null;
  if (meta && meta.spec.pluginJson.type !== 'datasource') {
    return undefined;
  }

  const version = apiVersion ?? (await getApiVersion());
  const settings = await getDataSourceInstanceSettings({ uid }).catch(() => undefined);
  const endpoint =
    settings?.uid === uid && !settings.rawRef && (settings.meta?.id ?? settings.type) === pluginId
      ? getDataSourceEndpoint('proxy', settings, version)
      : { url: `/api/datasources/proxy/uid/${uid}`, useNewApi: false };

  if (meta || endpoint.useNewApi) {
    assertApiVersion(version);
  } else if (useMTPluginSettings) {
    logPluginSettingsDebug('PluginProxy: falling back to calling legacy datasource plugin proxy', { pluginId });
  }

  return callPluginProxy<T>({ uid, routePath, showErrorAlert, request }, endpoint);
}
