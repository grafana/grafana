import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagGrafanaDashboardPreferences } from '@grafana/runtime/internal';
import { getNavModel } from 'app/core/selectors/navModel';
import { useSelector } from 'app/types/store';

export type OrgSettingsTab = 'general' | 'dashboards';

export const ORG_SETTINGS_URL = '/org';
export const ORG_DASHBOARD_PREFERENCES_URL = '/org/dashboards';

/**
 * The General and Dashboards tabs of the org's default preferences page, or undefined while dashboard
 * preferences are off, so the page renders as it did before them.
 */
export function useOrgSettingsPageNav(active: OrgSettingsTab): NavModelItem | undefined {
  const enabled = useFlagGrafanaDashboardPreferences();
  const node = useSelector((state) => getNavModel(state.navIndex, 'org-settings').node);

  if (!enabled) {
    return undefined;
  }

  return {
    text: node.text,
    subTitle: node.subTitle,
    url: ORG_SETTINGS_URL,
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
