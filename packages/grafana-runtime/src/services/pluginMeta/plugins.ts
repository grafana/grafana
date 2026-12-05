import { config } from '../../config';
import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { getCachedPromise } from '../../utils/getCachedPromise';
import { type FetchError, getBackendSrv, isFetchError } from '../backendSrv';
import { assertPluginIdFormat, getApiVersion, isAuthError } from '../pluginUtils';
import { isSignedInOrAnonymous, NoUserSessionError } from '../user';

import { logPluginMetaError } from './logging';
import type { PluginMetasResponse } from './types';
import { type Meta } from './types/meta/meta_object_gen';
import { type Plugin } from './types/plugin/plugin_object_gen';
import { defaultSpec } from './types/plugin/types.spec.gen';

export async function getPluginMetasUrl(): Promise<string> {
  return `apis/plugins.grafana.app/${await getApiVersion()}/namespaces/${config.namespace}/metas`;
}

/**
 * Carries the status of a failed metas request so `getCachedPromise` can report it, and is marked `isHandled`
 * for 401/403, which are expected for users that cannot read the metas and fall back to boot data.
 */
class PluginMetasRequestError extends Error {
  readonly isHandled: boolean;
  readonly status: number;
  readonly statusText?: string;
  readonly traceId?: string;

  constructor(cause: FetchError) {
    super(`Failed to load plugin metas ${cause.status}:${cause.statusText}`, { cause });
    this.name = 'PluginMetasRequestError';
    this.status = cause.status;
    this.statusText = cause.statusText;
    if (cause.traceId !== undefined) {
      this.traceId = cause.traceId;
    }
    this.isHandled = isAuthError(cause);
  }
}

async function loadPluginMetas(): Promise<PluginMetasResponse> {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPlugins, false)) {
    const result = { items: [] };
    return result;
  }

  if (!isSignedInOrAnonymous()) {
    throw new NoUserSessionError();
  }

  const requestUrl = await getPluginMetasUrl();
  let metas: unknown;
  try {
    metas = await getBackendSrv().get<unknown>(
      requestUrl,
      undefined, // params: no query string
      undefined, // requestId: no cancellation of an in-flight request with the same id
      { showErrorAlert: false }
    );
  } catch (error) {
    throw isFetchError(error) ? new PluginMetasRequestError(error) : error;
  }

  if (!isPluginMetasResponse(metas)) {
    throw new Error('Failed to load plugin metas: unexpected response body');
  }

  return metas;
}

function isPluginMetasResponse(value: unknown): value is PluginMetasResponse {
  return typeof value === 'object' && value !== null && 'items' in value && Array.isArray(value.items);
}

export async function installPluginMeta(
  pluginId: string,
  version: string,
  { updateExisting = false }: { updateExisting?: boolean } = {}
): Promise<void> {
  assertPluginIdFormat(pluginId);

  const apiVersion = await getApiVersion();
  const pluginsUrl = `apis/plugins.grafana.app/${apiVersion}/namespaces/${config.namespace}/plugins`;

  if (!updateExisting) {
    return createPluginMeta(pluginsUrl, apiVersion, pluginId, version);
  }

  const pluginUrl = `${pluginsUrl}/${pluginId}`;
  const existingResult = await fetch(pluginUrl);
  if (existingResult.status === 404) {
    return createPluginMeta(pluginsUrl, apiVersion, pluginId, version);
  }

  throwIfNotOk(existingResult, 'install', pluginId);
  const existing: Plugin = await existingResult.json();

  const updated = await fetch(pluginUrl, {
    method: 'PUT',
    body: JSON.stringify({ ...existing, spec: { ...existing.spec, version } }),
    headers: { 'content-type': 'application/json' },
  });
  throwIfNotOk(updated, 'install', pluginId);
}

async function createPluginMeta(
  pluginsUrl: string,
  apiVersion: string,
  pluginId: string,
  version: string
): Promise<void> {
  const data: Plugin = {
    apiVersion: `plugins.grafana.app/${apiVersion}`,
    kind: 'Plugin',
    metadata: { name: pluginId, namespace: config.namespace },
    spec: { ...defaultSpec(), id: pluginId, version },
    status: {},
  };
  const created = await fetch(pluginsUrl, {
    method: 'POST',
    body: JSON.stringify(data),
    headers: { 'content-type': 'application/json' },
  });
  throwIfNotOk(created, 'install', pluginId);
}

function throwIfNotOk(result: Response, action: 'install' | 'uninstall', pluginId: string): void {
  if (result.ok) {
    return;
  }

  const error = new Error(`Failed to ${action} plugin ${pluginId} ${result.status}:${result.statusText}`);
  logPluginMetaError(`PluginMeta: failed to ${action} plugin`, error, {
    pluginId,
    status: String(result.status),
    statusText: result.statusText,
  });
  throw error;
}

export async function uninstallPluginMeta(pluginId: string): Promise<void> {
  assertPluginIdFormat(pluginId);

  const result = await fetch(
    `apis/plugins.grafana.app/${await getApiVersion()}/namespaces/${config.namespace}/plugins/${pluginId}`,
    {
      method: 'DELETE',
    }
  );

  throwIfNotOk(result, 'uninstall', pluginId);
}

export function initPluginMetas(): Promise<PluginMetasResponse | null> {
  return getCachedPromise<PluginMetasResponse | null>(loadPluginMetas, { defaultValue: null });
}

export function refetchPluginMetas(): Promise<PluginMetasResponse | null> {
  return getCachedPromise<PluginMetasResponse | null>(loadPluginMetas, {
    defaultValue: null,
    invalidate: true,
  });
}

export async function getPluginMetaFromCache(pluginId: string): Promise<Meta | null> {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPlugins, false)) {
    return null;
  }

  const metas = await initPluginMetas();
  const meta = metas?.items.find((i) => i.spec.pluginJson.id === pluginId);
  return meta ? structuredClone(meta) : null;
}

export async function refetchPluginMeta(pluginId: string): Promise<Meta | null> {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPlugins, false)) {
    return null;
  }

  const metas = await refetchPluginMetas();
  const meta = metas?.items.find((i) => i.spec.pluginJson.id === pluginId);
  return meta ? structuredClone(meta) : null;
}
