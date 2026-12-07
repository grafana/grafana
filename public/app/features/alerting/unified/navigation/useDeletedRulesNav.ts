import { useAlertRulesNav } from './useAlertRulesNav';

/**
 * Returns the navigation settings for the Deleted Rules page.
 * The deleted rules page appears as a tab under Alert rules, so we use the tabbed navigation from useAlertRulesNav.
 */
export function useDeletedRulesNav() {
  return useAlertRulesNav();
}
