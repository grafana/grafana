import { createTabExtensionStore } from '../extensions/tabExtensionStore';

export const settingsSectionStore = createTabExtensionStore<`/alerting/admin/${string}`>('alerting-admin');

/**
 * Registers a new settings section that will appear as a tab in the alerting settings page.
 * @param pageNav - The navigation configuration for the settings section
 */
export const addSettingsSection = settingsSectionStore.addTab;
