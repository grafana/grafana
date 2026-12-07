import { compare, type Operation } from 'fast-json-patch';

import { type KeyValue, type PluginMeta } from '@grafana/data';

import { getFeatureFlagClient } from '../../internal/openFeature';
import { FlagKeys } from '../../internal/openFeature/openfeature.gen';
import { replaceCachedPromise } from '../../utils/getCachedPromise';
import { getBackendSrv, isFetchError } from '../backendSrv';
import { getPluginMetaFromCache } from '../pluginMeta/plugins';
import { assertPluginIdFormat, getApiVersion, getCacheKey, getNamespace } from '../pluginUtils';

import { logPluginSettingsDebug, logPluginSettingsError } from './logging';
import { refetchCachedAppSettings, refetchCachedLegacySettings } from './refetchPluginSettings';
import { type InlineSecureValues, type Settings as v0alpha1Settings } from './types';

/**
 * A plugin's stored settings as an object, with what `PluginMeta` leaves out: the metadata that carries
 * provenance and locks, and the version that guards concurrent edits.
 */
export interface PluginSettingsObject {
  pluginId: string;
  /** `app-platform`: read from the per-plugin settings API. `legacy`: read from `/api/plugins/:id/settings` */
  source: 'app-platform' | 'legacy';
  namespace: string;
  /** Undefined for the legacy source, which has no versions */
  resourceVersion?: string;
  /** `metadata.generation`, the version number in the history; undefined for the legacy source */
  generation?: number;
  /** `metadata.annotations`; always empty for the legacy source */
  annotations: Record<string, string>;
  enabled: boolean;
  pinned: boolean;
  jsonData: KeyValue;
  /** Names of the secure values that are stored. The values themselves are never readable. */
  secureKeys: string[];
}

export interface PluginSettingsObjectUpdate {
  enabled?: boolean;
  pinned?: boolean;
  /** Replaces the stored `jsonData` when set */
  jsonData?: KeyValue;
  /** A string stores that plaintext, `null` removes the stored value. Keys left out keep their value. */
  secure?: Record<string, string | null>;
}

export interface PluginSettingsObjectUpdateOptions {
  /** Ask the server to validate the write and answer with the result without storing it */
  dryRun?: boolean;
  /**
   * The version the caller's edits are based on. When the stored object moved on since, the server answers
   * 409 Conflict instead of overwriting someone else's change.
   */
  resourceVersion?: string;
  /** The change note of the new version; a write without one removes the stored note */
  message?: string;
}

export interface PluginSettingsObjectUpdateResult {
  /** What is stored after the write, or what would be for a dry run. Undefined when nothing ran. */
  settings?: PluginSettingsObject;
  dryRun: boolean;
  /** False when a dry run was asked for and the source cannot do one; then nothing was sent */
  dryRunSupported: boolean;
}

/**
 * JSON array of secret keys still stored in the legacy SQL row: the copy into secure values has not run yet.
 * They are configured all the same.
 */
export const LEGACY_SECRETS_ANNOTATION = 'settings.grafana.app/legacy-secrets';

const MESSAGE_ANNOTATION = 'grafana.app/message';
// A JSON pointer escapes `/` as `~1`
const MESSAGE_ANNOTATION_PATH = '/metadata/annotations/grafana.app~1message';

function legacySecretKeys(annotations: Record<string, string> | undefined): string[] {
  const raw = annotations?.[LEGACY_SECRETS_ANNOTATION];
  if (!raw) {
    return [];
  }
  try {
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((key): key is string => typeof key === 'string' && key !== '') : [];
  } catch {
    return [];
  }
}

function fromAppSettings(pluginId: string, settings: v0alpha1Settings): PluginSettingsObject {
  const annotations = settings.metadata?.annotations;
  const secureKeys = new Set(Object.keys(settings.secure ?? {}).filter((key) => Boolean(settings.secure?.[key])));
  for (const key of legacySecretKeys(annotations)) {
    secureKeys.add(key);
  }
  return {
    pluginId,
    source: 'app-platform',
    namespace: settings.metadata?.namespace || getNamespace(),
    resourceVersion: settings.metadata?.resourceVersion,
    generation: settings.metadata?.generation,
    annotations: { ...annotations },
    enabled: Boolean(settings.spec?.enabled),
    pinned: Boolean(settings.spec?.pinned),
    jsonData: { ...settings.spec?.jsonData },
    secureKeys: [...secureKeys],
  };
}

function fromLegacy(pluginId: string, meta: PluginMeta): PluginSettingsObject {
  const secureJsonFields = meta.secureJsonFields ?? {};
  return {
    pluginId,
    source: 'legacy',
    namespace: getNamespace(),
    annotations: {},
    enabled: Boolean(meta.enabled),
    pinned: Boolean(meta.pinned),
    jsonData: { ...meta.jsonData },
    secureKeys: Object.keys(secureJsonFields).filter((key) => secureJsonFields[key]),
  };
}

/** Only app plugins have a settings object; the others keep using the legacy endpoint */
async function usesAppPlatform(pluginId: string): Promise<boolean> {
  if (!getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPluginSettings, false)) {
    return false;
  }
  const meta = await getPluginMetaFromCache(pluginId);
  if (!meta) {
    logPluginSettingsDebug('PluginSettings: falling back to legacy plugin settings object', { pluginId });
    return false;
  }
  return meta.spec.pluginJson.type === 'app';
}

/**
 * Base URL of a plugin's resources (no trailing slash): the settings API subresource when the plugin's settings
 * live on App Platform, the legacy `/api/plugins/:id/resources` otherwise.
 * @param pluginId - The id of the plugin.
 */
export async function getPluginResourcesBaseUrl(pluginId: string): Promise<string> {
  assertPluginIdFormat(pluginId);
  if (!(await usesAppPlatform(pluginId))) {
    return `/api/plugins/${pluginId}/resources`;
  }
  return `/apis/${pluginId}/${await getApiVersion()}/namespaces/${getNamespace()}/app/instance/resources`;
}

/**
 * Get the stored settings of a plugin with their metadata, always fresh from the server: callers edit on top of
 * it, so a cached version would turn every save into a conflict. The shared settings cache is refreshed too.
 * @param pluginId - The id of the plugin.
 */
export async function getPluginSettingsObject(pluginId: string): Promise<PluginSettingsObject> {
  assertPluginIdFormat(pluginId);

  if (!(await usesAppPlatform(pluginId))) {
    return fromLegacy(pluginId, await refetchCachedLegacySettings(pluginId, false));
  }
  const settings = await refetchCachedAppSettings(pluginId, false, await getApiVersion());
  return fromAppSettings(pluginId, settings);
}

/**
 * The stored versions of a plugin's settings, newest first.
 * @param pluginId - The id of the plugin.
 */
export async function listPluginSettingsHistory(pluginId: string): Promise<PluginSettingsObject[]> {
  assertPluginIdFormat(pluginId);
  const { items } = await getBackendSrv().get<{ items: v0alpha1Settings[] }>(
    `/apis/${pluginId}/${await getApiVersion()}/namespaces/${getNamespace()}/app`,
    // The field selector takes the served name, not the stored one
    { labelSelector: 'grafana.app/get-history=true', fieldSelector: 'metadata.name=instance' },
    undefined,
    { showErrorAlert: false, validatePath: true }
  );
  return items.map((item) => fromAppSettings(pluginId, item));
}

function toInlineSecureValues(
  stored: InlineSecureValues | undefined,
  secure: PluginSettingsObjectUpdate['secure']
): InlineSecureValues | undefined {
  if (!secure) {
    return stored;
  }
  const result: InlineSecureValues = { ...stored };
  for (const [key, value] of Object.entries(secure)) {
    if (value === null) {
      if (stored?.[key]) {
        result[key] = { remove: true };
      } else {
        delete result[key];
      }
    } else {
      result[key] = { create: value };
    }
  }
  return result;
}

async function updateAppPlatform(
  pluginId: string,
  update: PluginSettingsObjectUpdate,
  options: PluginSettingsObjectUpdateOptions
): Promise<v0alpha1Settings> {
  const apiVersion = await getApiVersion();
  const { metadata, ...stored } = await refetchCachedAppSettings(pluginId, false, apiVersion);
  const desired = {
    ...stored,
    spec: {
      ...stored.spec,
      ...(update.enabled !== undefined && { enabled: update.enabled }),
      ...(update.pinned !== undefined && { pinned: update.pinned }),
      ...(update.jsonData !== undefined && { jsonData: update.jsonData }),
    },
    secure: toInlineSecureValues(stored.secure, update.secure),
  };

  // The test guards the diff against the object it was computed from. Writing the caller's version on top makes
  // the server's own precondition answer 409 when the caller edited an older object.
  const patch: Operation[] = [{ op: 'test', path: '/metadata/resourceVersion', value: metadata.resourceVersion }];
  if (options.resourceVersion !== undefined && options.resourceVersion !== metadata.resourceVersion) {
    patch.push({ op: 'replace', path: '/metadata/resourceVersion', value: options.resourceVersion });
  }
  patch.push(...compare(stored, desired));
  if (options.message) {
    // An add needs its parent to exist, and an object that was never written has no annotations
    patch.push(
      metadata.annotations
        ? { op: 'add', path: MESSAGE_ANNOTATION_PATH, value: options.message }
        : { op: 'add', path: '/metadata/annotations', value: { [MESSAGE_ANNOTATION]: options.message } }
    );
  } else if (metadata.annotations?.[MESSAGE_ANNOTATION] !== undefined) {
    patch.push({ op: 'remove', path: MESSAGE_ANNOTATION_PATH });
  }

  logPluginSettingsDebug('PluginSettings: updating plugin settings object', {
    pluginId,
    dryRun: String(Boolean(options.dryRun)),
  });
  return getBackendSrv()
    .patch<v0alpha1Settings>(`/apis/${pluginId}/${apiVersion}/namespaces/${getNamespace()}/app/instance`, patch, {
      validatePath: true,
      showErrorAlert: false,
      params: options.dryRun ? { dryRun: 'All' } : undefined,
      headers: { 'Content-Type': 'application/json-patch+json' },
    })
    .catch((err) => {
      logPluginSettingsError('PluginSettings: updating plugin settings object failed', withoutRequest(err), {
        pluginId,
      });
      return Promise.reject(err);
    });
}

// A failed write's request holds the secrets it sent, and the error is logged to the console
function withoutRequest(err: unknown): unknown {
  return isFetchError(err) ? { ...err, config: undefined } : err;
}

async function updateLegacy(pluginId: string, update: PluginSettingsObjectUpdate): Promise<PluginSettingsObject> {
  const stored = fromLegacy(pluginId, await refetchCachedLegacySettings(pluginId, false));
  const secureJsonData: Record<string, string> = {};
  for (const [key, value] of Object.entries(update.secure ?? {})) {
    // The legacy endpoint has no removal; an empty value is how it is cleared
    secureJsonData[key] = value ?? '';
  }
  // The legacy POST replaces the whole row, so unchanged parts are sent as stored
  const body = {
    enabled: update.enabled ?? stored.enabled,
    pinned: update.pinned ?? stored.pinned,
    jsonData: update.jsonData ?? stored.jsonData,
    secureJsonData,
  };
  logPluginSettingsDebug('PluginSettings: updating legacy plugin settings object', { pluginId });
  await getBackendSrv()
    .post<void>(`/api/plugins/${pluginId}/settings`, body, { validatePath: true, showErrorAlert: false })
    .catch((err) => {
      logPluginSettingsError('PluginSettings: updating legacy plugin settings object failed', withoutRequest(err), {
        pluginId,
      });
      return Promise.reject(err);
    });
  return fromLegacy(pluginId, await refetchCachedLegacySettings(pluginId, false));
}

/**
 * Update the stored settings of a plugin. Errors are the server's, unchanged: the settings API answers 422 with
 * `details.causes[]`, the legacy endpoint with `{message, errors: [{path, message}]}`.
 * @param pluginId - The id of the plugin.
 * @param update - The parts to change.
 * @param options - `dryRun` validates without storing (settings API only); `resourceVersion` guards the write;
 * `message` is the change note of the new version.
 */
export async function updatePluginSettingsObject(
  pluginId: string,
  update: PluginSettingsObjectUpdate,
  options: PluginSettingsObjectUpdateOptions = {}
): Promise<PluginSettingsObjectUpdateResult> {
  assertPluginIdFormat(pluginId);
  const dryRun = Boolean(options.dryRun);

  if (!(await usesAppPlatform(pluginId))) {
    if (dryRun) {
      return { dryRun, dryRunSupported: false };
    }
    return { settings: await updateLegacy(pluginId, update), dryRun, dryRunSupported: true };
  }

  const updated = await updateAppPlatform(pluginId, update, options);
  if (!dryRun) {
    replaceCachedPromise(getCacheKey(pluginId), updated);
  }
  return { settings: fromAppSettings(pluginId, updated), dryRun, dryRunSupported: true };
}
