import { DEFAULT_LANGUAGE } from '@grafana/i18n';
import { getResolvedLanguage } from '@grafana/i18n/internal';
import { getBackendSrv } from '@grafana/runtime';
import { getLogger } from '@grafana/runtime/unstable';

import builtInPlugins, { isBuiltinPluginPath } from '../built_in_plugins';
import { redactCDNToken } from '../cdn/utils';
import { registerPluginInfoInCache } from '../loader/pluginInfoCache';
import { SystemJS } from '../loader/systemjs';
import { resolveModulePath } from '../loader/utils';
import { shouldLoadPluginInFrontendSandbox } from '../sandbox/sandboxPluginLoaderRegistry';

import { addTranslationsToI18n } from './addTranslationsToI18n';
import { type PluginImportInfo } from './types';

export async function importPluginModule({
  path,
  pluginId,
  loadingStrategy,
  version,
  moduleHash,
  translations,
  pluginName,
}: PluginImportInfo): Promise<System.Module> {
  if (version) {
    registerPluginInfoInCache({ path, version, loadingStrategy });
  }

  // Add locales to i18n for a plugin if the feature toggle is enabled and the plugin has locales
  if (translations) {
    await addTranslationsToI18n({
      resolvedLanguage: getResolvedLanguage(),
      fallbackLanguage: DEFAULT_LANGUAGE,
      pluginId,
      translations,
    });
  }

  if (isBuiltinPluginPath(path)) {
    const builtIn = builtInPlugins[path];
    // for handling dynamic imports
    if (typeof builtIn === 'function') {
      return await builtIn();
    } else {
      return builtIn;
    }
  }

  const modulePath = resolveModulePath(path);

  // inject integrity hash into SystemJS import map
  const resolvedModule = System.resolve(modulePath);
  const integrityMap = System.getImportMap().integrity;

  if (moduleHash && integrityMap && !integrityMap[resolvedModule]) {
    SystemJS.addImportMap({
      integrity: {
        [resolvedModule]: moduleHash,
      },
    });
  }

  // the sandboxing environment code cannot work in nodejs and requires a real browser
  if (await shouldLoadPluginInFrontendSandbox({ pluginId })) {
    // Loaded on demand: the near-membrane runtime behind this is large and most installs
    // never sandbox a plugin, so it should not be in the initial bundle.
    const { importPluginModuleInSandbox } = await import(
      /* webpackChunkName: "pluginSandbox" */ '../sandbox/sandboxPluginLoader'
    );
    return importPluginModuleInSandbox({ pluginId });
  }

  return SystemJS.import(modulePath).catch(async (e) => {
    let errorMessage = 'Could not load plugin';
    if (await hasPluginUpdate(pluginId)) {
      errorMessage = `Could not load plugin. Updating the "${pluginName}" plugin to the latest version may fix the problem.`;
    }
    const error = new Error(errorMessage, { cause: e });
    console.error(error);
    // Private CDN plugin URLs carry an access token, which must not end up in the collected logs.
    getLogger('features.plugins').logError(error, {
      path: redactCDNToken(path),
      pluginId,
      pluginVersion: version ?? '',
      expectedHash: moduleHash ?? '',
      loadingStrategy: loadingStrategy.toString(),
      originalErrorMessage: redactCDNToken(e.originalErr?.message || ''),
      originalErrorStack: redactCDNToken(e.originalErr?.stack || ''),
      systemJSOriginalErr: redactCDNToken(e.originalErr?.message || ''),
    });
    throw error;
  });
}

// Plugin settings and metadata no longer carry hasUpdate, so ask the plugin list, where the
// backend update checker still reports it. Only a failed load pays for this request.
async function hasPluginUpdate(pluginId: string): Promise<boolean> {
  try {
    const plugins = await getBackendSrv().get<Array<{ id: string; hasUpdate?: boolean }>>(
      '/api/plugins',
      undefined,
      undefined,
      { showErrorAlert: false }
    );
    return plugins.some((plugin) => plugin.id === pluginId && plugin.hasUpdate);
  } catch {
    return false;
  }
}
