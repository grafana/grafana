/**
 * This file is used to share internal grafana/runtime code with Grafana core.
 * Note that these exports are also used within Enterprise.
 *
 * Through the exports declared in package.json we can import this code in core Grafana and the grafana/runtime
 * package will continue to be able to access all code when it's published to npm as it's private to the package.
 *
 * During the pnpm pack lifecycle the exports[./internal] property is deleted from the package.json
 * preventing the code from being importable by plugins or other npm packages making it truly "internal".
 *
 */

export { setDataSourcePicker } from '../components/DataSourcePicker';
export { setPanelDataErrorView } from '../components/PanelDataErrorView';
export { setPanelRenderer } from '../components/PanelRenderer';
export { type PageInfoItem, setPluginPage } from '../components/PluginPage';

export { type LegacyFeatureToggleMode } from '../utils/legacyFeatureToggles';
export { setSettingsAccessReporter, type SettingsAccessSource } from '../utils/trackSettingsAccess';
export { ExpressionDatasourceRef } from '../utils/expressionRef';
export { standardStreamOptionsProvider, toStreamingDataResponse } from '../utils/DataSourceWithBackend';

export {
  setGetObservablePluginComponents,
  type GetObservablePluginComponents,
} from '../services/pluginExtensions/getObservablePluginComponents';
export {
  setGetObservablePluginLinks,
  type GetObservablePluginLinks,
} from '../services/pluginExtensions/getObservablePluginLinks';
export {
  setGetObservablePluginFunctions,
  type GetObservablePluginFunctions,
  type GetObservablePluginFunctionsOptions,
} from '../services/pluginExtensions/getObservablePluginFunctions';

export { UserStorage, useUserStorage } from '../utils/userStorage';

export {
  initOpenFeature,
  getFeatureFlagClient,
  getLocalStorageProvider,
  getOFREPWebProvider,
} from '../internal/openFeature';
export * from '../internal/openFeature/openfeature.gen';

export {
  clearAppPluginMetas,
  getAppPluginMeta,
  getAppPluginMetas,
  getAppPluginMetasSync,
  setAppPluginMetas,
} from '../services/pluginMeta/apps';
export {
  getDatasourcePluginMeta,
  getDatasourcePluginMetas,
  setDatasourcePluginMetas,
  refetchDatasourcePluginMetas,
  syncDatasourcePluginMetas,
  getPluginIdFromDatasourceInstanceType,
} from '../services/pluginMeta/datasources';
export {
  useAppPluginMeta,
  useAppPluginMetas,
  useDatasourcePluginMeta,
  useDatasourcePluginMetas,
  useListedPanelPluginMetas,
  usePanelPluginMeta,
  usePanelPluginMetas,
  usePanelPluginMetasMap,
} from '../services/pluginMeta/hooks';
export type { AppPluginMetas, DatasourcePluginMetas, PanelPluginMetas } from '../services/pluginMeta/types';
export {
  getCachedPromise,
  getCachedPromiseWithArgs,
  invalidateCachedPromisesCache,
  invalidateCachedPromise,
  replaceCachedPromise,
  getCacheKeyFromPromise,
} from '../utils/getCachedPromise';
export { type JourneyStartOptions, setJourneyTracker, setJourneyRegistry } from '../services/JourneyTracker';
export { setKindRegistry } from '../services/KindRegistry';
export { setStarsSrv } from '../services/StarsSrv';
export {
  getListedPanelPluginMetas,
  getPanelPluginMeta,
  getPanelPluginMetaSync,
  getPanelPluginMetas,
  getPanelPluginMetasMap,
  getPanelPluginMetasMapSync,
  setPanelPluginMetas,
  refetchPanelPluginMetas,
} from '../services/pluginMeta/panels';
export { installPluginMeta, uninstallPluginMeta } from '../services/pluginMeta/plugins';
export { refetchPluginMetasAfterPluginChange } from '../services/pluginMeta/pluginChange';
export { logPluginMetaError, logPluginMetaWarning } from '../services/pluginMeta/logging';
export {
  loadSettingsSchema,
  loadAllSettingsSchemas,
  resetSettingsSchemasCacheForTests,
  type SettingsSchema,
  type SettingsSchemaSpec,
  type SettingsSchemaSettings,
  type SettingsSchemaSecureValue,
  type SettingsSchemasResult,
} from '../services/pluginMeta/settingsSchemas';
export { refetchPluginSettings } from '../services/pluginSettings/refetchPluginSettings';
export { invalidatePluginSettingsCache } from '../services/pluginSettings/invalidatePluginSettingsCache';
export {
  getPluginResourcesBaseUrl,
  getPluginSettingsObject,
  listPluginSettingsHistory,
  updatePluginSettingsObject,
  type PluginSettingsObject,
  type PluginSettingsObjectUpdate,
  type PluginSettingsObjectUpdateOptions,
  type PluginSettingsObjectUpdateResult,
} from '../services/pluginSettings/settingsObject';

export {
  initDataSourceInstanceSettings,
  setDataSourceInstanceSettings,
  syncDataSourceInstanceSettings,
} from '../services/dataSource/settings';
export { loadDataSourceInstanceFromSettings, setDataSourcePluginImporter } from '../services/dataSource/dataSource';
export { DataSourcePluginImportError } from '../services/dataSource/errors';
export { clearPluginCache, getCachedPlugin, getRuntimePlugin } from '../services/dataSource/pluginCache';
// Exported so test helpers can assert a suite never resolved through the legacy fallback.
// Delete along with the fallbacks themselves once `DataSourceSrv` is gone.
export {
  FALLBACK_TO_LEGACY_INSTANCE_WARNING,
  FALLBACK_TO_LEGACY_LIST_WARNING,
  FALLBACK_TO_LEGACY_SETTINGS_WARNING,
} from '../services/dataSource/constants';
export { setExpressionDataSourceInstance } from '../services/dataSource/expressionDs';
export { isSignedInOrAnonymous } from '../services/user';
export { assertPluginIdFormat } from '../services/pluginUtils';
export { registerSettingsHost } from '../services/settingsHost';
