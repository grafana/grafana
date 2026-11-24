import { createTabExtensionRegistry } from '../extensions/tabExtensionRegistry';

import { settingsSectionStore } from './settingsSections';

const settingsSections = createTabExtensionRegistry('alerting-admin', settingsSectionStore);

/**
 * Returns the navigation configuration for all settings extensions.
 */
export const useSettingsExtensionsNav = settingsSections.useExtensionTabs;
