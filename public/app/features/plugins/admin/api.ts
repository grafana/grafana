import { type PluginError, renderMarkdown } from '@grafana/data';
import { type Manifest } from '@grafana/plugin-docs-parser';
import { config, getBackendSrv, isFetchError } from '@grafana/runtime';
import {
  assertPluginIdFormat,
  FlagKeys,
  getFeatureFlagClient,
  installPluginMeta,
  logPluginMetaError,
  uninstallPluginMeta,
} from '@grafana/runtime/internal';
import { accessControlQueryParam } from 'app/core/utils/accessControl';
import { isVersionGtOrEq } from 'app/core/utils/version';

import { API_ROOT, GCOM_API_ROOT, INSTANCE_API_ROOT } from './constants';
import { isLocalPluginVisibleByConfig, isRemotePluginVisibleByConfig, resolveReadmeLinks } from './helpers';
import {
  type LocalPlugin,
  type RemotePlugin,
  type CatalogPluginDetails,
  type CatalogPluginInsights,
  type Version,
  type PluginVersion,
  type InstancePlugin,
  type ProvisionedPlugin,
} from './types';

export async function getPluginDetails(id: string): Promise<CatalogPluginDetails> {
  assertPluginIdFormat(id);

  const remote = await getRemotePlugin(id);
  const isPublished = Boolean(remote);
  const [localPlugins, versions, localReadme, localChangelog] = await Promise.all([
    getLocalPlugins(),
    getPluginVersions(id, isPublished),
    getLocalPluginReadme(id),
    getLocalPluginChangelog(id),
  ]);

  const local = localPlugins.find((p) => p.id === id);
  const dependencies = local?.dependencies || remote?.json?.dependencies;

  // Add installed version to the list if it's missing (could be deprecated/deleted)
  const installedVersion = local?.info.version;
  const installedVersionMissing = !versions.some((v) => v.version === installedVersion);
  if (installedVersion && installedVersionMissing) {
    const missingVersion = await getPluginVersion(id, installedVersion);
    if (missingVersion?.status === 'deprecated') {
      missingVersion.isCompatible = false;
      versions.push(missingVersion);
      versions.sort((a, b) => {
        return isVersionGtOrEq(a.version, b.version) ? -1 : 1;
      });
    }
  }

  const links = local?.info.links || remote?.json?.info.links || [];
  const readme = localReadme || remote?.readme;
  const changelog = remote?.changelog || localChangelog;

  return {
    grafanaDependency: dependencies?.grafanaDependency ?? dependencies?.grafanaVersion ?? '',
    pluginDependencies: dependencies?.plugins || [],
    links,
    readme: readme && resolveReadmeLinks(readme, { id, hasChangelog: Boolean(changelog), links }),
    versions,
    statusContext: remote?.statusContext ?? '',
    iam: remote?.json?.iam,
    changelog,
    licenseUrl: remote?.licenseUrl,
    documentationUrl: remote?.documentationUrl,
    sponsorshipUrl: remote?.sponsorshipUrl,
    repositoryUrl: remote?.repositoryUrl,
    raiseAnIssueUrl: remote?.raiseAnIssueUrl,
    signatureType: local?.signatureType || (remote?.signatureType !== '' ? remote?.signatureType : undefined),
    signature: local?.signature,
    screenshots: remote?.json?.info.screenshots || local?.info.screenshots,
  };
}

export interface DocsManifest {
  assetBaseUrl: string;
  manifest: Manifest;
}

export async function getDocsManifest(id: string, version: string): Promise<DocsManifest | null> {
  assertPluginIdFormat(id);

  try {
    const response: { cdnDocsBaseUrl: string; manifest: Manifest } = await getBackendSrv().get(
      `${GCOM_API_ROOT}/plugins/${id}/versions/${encodeURIComponent(version)}/docs/manifest`,
      undefined,
      undefined,
      { showErrorAlert: false }
    );

    return { assetBaseUrl: response.cdnDocsBaseUrl, manifest: response.manifest };
  } catch (error) {
    if (isFetchError(error) && error.status === 404) {
      return null;
    }
    throw error;
  }
}

export async function getPluginInsights(id: string, version: string | undefined): Promise<CatalogPluginInsights> {
  assertPluginIdFormat(id);

  if (!version) {
    throw new Error('Version is required');
  }
  try {
    const insights = await getBackendSrv().get(`${GCOM_API_ROOT}/plugins/${id}/versions/${version}/insights`);
    return insights;
  } catch (error) {
    if (isFetchError(error)) {
      error.isHandled = true;
    }
    throw error;
  }
}

export async function getRemotePlugins(): Promise<RemotePlugin[]> {
  try {
    const { items: remotePlugins }: { items: RemotePlugin[] } = await getBackendSrv().get(`${GCOM_API_ROOT}/plugins`, {
      // We are also fetching deprecated plugins, because we would like to be able to label plugins in the list that are both installed and deprecated.
      // (We won't show not installed deprecated plugins in the list)
      includeDeprecated: true,
    });

    return remotePlugins.filter(isRemotePluginVisibleByConfig);
  } catch (error) {
    if (isFetchError(error)) {
      // It can happen that GCOM is not available, in that case we show a limited set of information to the user.
      error.isHandled = true;
      console.error('Failed to fetch plugins from catalog (default https://grafana.com/api/plugins)');
      return [];
    }

    throw error;
  }
}

export async function getPluginErrors(): Promise<PluginError[]> {
  try {
    return await getBackendSrv().get(`${API_ROOT}/errors`);
  } catch (error) {
    return [];
  }
}

async function getRemotePlugin(id: string): Promise<RemotePlugin | undefined> {
  try {
    return await getBackendSrv().get(`${GCOM_API_ROOT}/plugins/${id}`, {});
  } catch (error) {
    if (isFetchError(error)) {
      // It can happen that GCOM is not available, in that case we show a limited set of information to the user.
      error.isHandled = true;
    }
    return;
  }
}

async function getPluginVersion(id: string, version: string): Promise<Version | null> {
  try {
    const v: PluginVersion = await getBackendSrv().get(`${GCOM_API_ROOT}/plugins/${id}/versions/${version}`);

    return {
      version: v.version,
      createdAt: v.createdAt,
      updatedAt: v.updatedAt,
      isCompatible: v.isCompatible,
      grafanaDependency: v.grafanaDependency,
      angularDetected: v.angularDetected,
      status: v.status,
      hasDocumentation: v.hasDocumentation,
    };
  } catch (error) {
    if (isFetchError(error)) {
      // It can happen that GCOM is not available, in that case we show a limited set of information to the user.
      error.isHandled = true;
    }
    return null;
  }
}

async function getPluginVersions(id: string, isPublished: boolean): Promise<Version[]> {
  try {
    if (!isPublished) {
      return [];
    }

    const versions: { items: PluginVersion[] } = await getBackendSrv().get(`${GCOM_API_ROOT}/plugins/${id}/versions`);

    return (versions.items || []).map((v) => ({
      version: v.version,
      createdAt: v.createdAt,
      updatedAt: v.updatedAt,
      isCompatible: v.isCompatible,
      grafanaDependency: v.grafanaDependency,
      angularDetected: v.angularDetected,
      status: v.status,
      hasDocumentation: v.hasDocumentation,
    }));
  } catch (error) {
    if (isFetchError(error)) {
      // It can happen that GCOM is not available, in that case we show a limited set of information to the user.
      error.isHandled = true;
    }
    return [];
  }
}

async function getLocalPluginReadme(id: string): Promise<string> {
  try {
    const markdown: string = await getBackendSrv().get(`${API_ROOT}/${id}/markdown/README`);
    const markdownAsHtml = markdown ? renderMarkdown(markdown) : '';

    return markdownAsHtml;
  } catch (error) {
    if (isFetchError(error)) {
      error.isHandled = true;
    }
    return '';
  }
}

async function getLocalPluginChangelog(id: string): Promise<string> {
  try {
    const markdown: string = await getBackendSrv().get(`${API_ROOT}/${id}/markdown/CHANGELOG`);
    const markdownAsHtml = markdown ? renderMarkdown(markdown) : '';
    return markdownAsHtml;
  } catch (error) {
    if (isFetchError(error)) {
      error.isHandled = true;
    }
    return '';
  }
}

export async function getLocalPlugins(): Promise<LocalPlugin[]> {
  const localPlugins: LocalPlugin[] = await getBackendSrv().get(
    `${API_ROOT}`,
    accessControlQueryParam({ embedded: 'include-datasource' })
  );

  return localPlugins.filter(isLocalPluginVisibleByConfig);
}

export async function getInstancePlugins(): Promise<InstancePlugin[]> {
  const { items: instancePlugins }: { items: InstancePlugin[] } = await getBackendSrv().get(
    `${INSTANCE_API_ROOT}/plugins`
  );

  return instancePlugins;
}

export async function getProvisionedPlugins(): Promise<ProvisionedPlugin[]> {
  const { items: provisionedPlugins }: { items: Array<{ type: string }> } = await getBackendSrv().get(
    `${INSTANCE_API_ROOT}/provisioned-plugins`
  );

  return provisionedPlugins.map((plugin) => ({ slug: plugin.type }));
}

export async function installPlugin(id: string, version?: string) {
  assertPluginIdFormat(id);

  if (isMTPluginInstallEnabled()) {
    try {
      return await installPluginMeta(id, version ?? '', { updateExisting: true });
    } catch (error: unknown) {
      logPluginMetaError(`installPluginMeta: Failed to install plugin, falling back to the legacy API`, error, {
        pluginId: id,
        pluginVersion: version ?? '',
      });
    }
  } else if (isMTPluginsEnabled()) {
    try {
      await installPluginMeta(id, version ?? '');
    } catch (error: unknown) {
      logPluginMetaError(`installPluginMeta: Failed to install plugin`, error, {
        pluginId: id,
        pluginVersion: version ?? '',
      });
    }
  }

  return await getBackendSrv().post(
    `${API_ROOT}/${id}/install`,
    { version },
    {
      // Error is displayed in the page
      showErrorAlert: false,
    }
  );
}

export async function uninstallPlugin(id: string) {
  assertPluginIdFormat(id);

  if (isMTPluginInstallEnabled()) {
    try {
      return await uninstallPluginMeta(id);
    } catch (error: unknown) {
      logPluginMetaError(`uninstallPluginMeta: Failed to uninstall plugin, falling back to the legacy API`, error, {
        pluginId: id,
      });
    }
  } else if (isMTPluginsEnabled()) {
    try {
      await uninstallPluginMeta(id);
    } catch (error: unknown) {
      logPluginMetaError(`uninstallPluginMeta: Failed to uninstall plugin`, error, {
        pluginId: id,
      });
    }
  }

  return await getBackendSrv().post(`${API_ROOT}/${id}/uninstall`);
}

// Only externally managed instances record installs in grafana.com from the plugins API write, through a
// background hook that can still fail after the call succeeds.
function isMTPluginInstallEnabled(): boolean {
  return (
    config.pluginAdminExternalManageEnabled &&
    getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPluginInstall, false)
  );
}

function isMTPluginsEnabled(): boolean {
  return getFeatureFlagClient().getBooleanValue(FlagKeys.PluginsUseMTPlugins, false);
}

export async function getPluginEntitlement(id: string): Promise<boolean> {
  assertPluginIdFormat(id);

  try {
    await getBackendSrv().get(`${GCOM_API_ROOT}/plugins/${id}/entitlement`);
    return true;
  } catch (error) {
    if (isFetchError(error)) {
      error.isHandled = true;
      if (error.status === 401 || error.status === 403 || error.status === 404) {
        return false;
      }
      console.warn(`Failed to fetch entitlement for plugin "${id}" (status ${error.status})`);
    } else {
      console.warn(`Failed to fetch entitlement for plugin "${id}": unexpected error`);
    }
    return false;
  }
}
