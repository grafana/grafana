import { createTabExtensionRegistry } from '../extensions/tabExtensionRegistry';

import { alertRulesTabStore } from './alertRulesTabs';

const alertRulesTabs = createTabExtensionRegistry('alert-rules', alertRulesTabStore);

/**
 * Returns the navigation configuration for all registered alert rules tab extensions.
 */
export const useAlertRulesExtensionTabs = alertRulesTabs.useExtensionTabs;
