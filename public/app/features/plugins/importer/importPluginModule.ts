import { DEFAULT_LANGUAGE } from '@grafana/i18n';
import { getResolvedLanguage } from '@grafana/i18n/internal';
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
  hasUpdate,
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

  return SystemJS.import(modulePath).catch((e) => {
    let errorMessage = 'Could not load plugin';
    if (hasUpdate) {
      errorMessage = `Could not load plugin. Updating the "${pluginName}" plugin to the latest version may fix the problem.`;
    }
    let error = new Error(errorMessage, { cause: e });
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
