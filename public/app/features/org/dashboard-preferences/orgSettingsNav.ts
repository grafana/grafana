import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagGrafanaDashboardPreferences } from '@grafana/runtime/internal';
import { getNavModel } from 'app/core/selectors/navModel';
import { useSelector } from 'app/types/store';

export type OrgSettingsTab = 'general' | 'dashboards';

export const ORG_SETTINGS_URL = '/org';
const ORG_DASHBOARD_PREFERENCES_URL = '/org/dashboards';

/**
 * Whether the Dashboards tab exists: dashboard preferences are on, and the user has the default
 * preferences page, which the backend adds to the nav tree only for those who may manage it.
 */
export function useOrgDashboardPreferencesEnabled(): boolean {
  const enabled = useFlagGrafanaDashboardPreferences();
  const hasPage = useSelector((state) => Boolean(state.navIndex['org-settings']));
  return enabled && hasPage;
}

/**
 * The General and Dashboards tabs of the org's default preferences page, or undefined without the
 * Dashboards tab, so the page renders as it did before dashboard preferences.
 */
export function useOrgSettingsPageNav(active: OrgSettingsTab): NavModelItem | undefined {
  const enabled = useOrgDashboardPreferencesEnabled();
  const node = useSelector((state) => getNavModel(state.navIndex, 'org-settings').node);

  if (!enabled) {
    return undefined;
  }

  return {
    text: node.text,
    icon: node.icon,
    subTitle: node.subTitle,
    // The node's url carries the sub path, and breadcrumbs only drop this duplicate when the urls match.
    url: node.url ?? ORG_SETTINGS_URL,
    children: [
      {
        text: t('org.settings-tabs.general', 'General'),
        url: ORG_SETTINGS_URL,
        active: active === 'general',
      },
      {
        text: t('org.settings-tabs.dashboards', 'Dashboards'),
        url: ORG_DASHBOARD_PREFERENCES_URL,
        active: active === 'dashboards',
      },
    ],
  };
}
