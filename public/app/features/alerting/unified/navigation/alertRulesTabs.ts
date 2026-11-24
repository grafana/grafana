import { createTabExtensionStore } from '../extensions/tabExtensionStore';

export const alertRulesTabStore = createTabExtensionStore<`/alerting/${string}`>('alert-rules');

/**
 * Registers a new tab on the Alert rules page, next to the rule list.
 * Shown with the alertingNavigationV2 tabs or the GMA-only list view.
 * @param tabNav - The navigation configuration for the tab
 */
export const addAlertRulesTab = alertRulesTabStore.addTab;
