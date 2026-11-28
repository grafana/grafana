import { type AppPluginConfig, PluginLoadingStrategy } from '@grafana/data';

/**
 * An installed app as the app plugin metas carry it. `settings` is plugin.json text the author wrote by hand, so
 * tests pass malformed values through it on purpose.
 */
export function settingsApp(settings: unknown, id = 'grafana-llm-app', name = 'LLM plugin'): AppPluginConfig {
  return {
    id,
    name,
    path: `/public/plugins/${id}/module.js`,
    version: '1.0.0',
    preload: false,
    angular: { detected: false, hideDeprecation: false },
    loadingStrategy: PluginLoadingStrategy.fetch,
    dependencies: { grafanaVersion: '*', plugins: [], extensions: { exposedComponents: [] } },
    extensions: { addedComponents: [], addedLinks: [], addedFunctions: [], exposedComponents: [], extensionPoints: [] },
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    settings: settings as AppPluginConfig['settings'],
  };
}
