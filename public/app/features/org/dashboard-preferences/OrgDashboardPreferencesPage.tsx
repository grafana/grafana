import { Navigate } from 'react-router-dom-v5-compat';

import { useFlagGrafanaDashboardPreferences } from '@grafana/runtime/internal';
import { Page } from 'app/core/components/Page/Page';

import { ORG_SETTINGS_URL, useOrgSettingsPageNav } from './orgSettingsNav';

export default function OrgDashboardPreferencesPage() {
  const enabled = useFlagGrafanaDashboardPreferences();
  const pageNav = useOrgSettingsPageNav('dashboards');

  if (!enabled) {
    return <Navigate replace to={ORG_SETTINGS_URL} />;
  }

  return (
    <Page navId="org-settings" pageNav={pageNav}>
      <Page.Contents>{null}</Page.Contents>
    </Page>
  );
}
