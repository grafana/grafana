import { Navigate } from 'react-router-dom-v5-compat';

import { t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { useFlagGrafanaDashboardPreferences } from '@grafana/runtime/internal';
import { Alert } from '@grafana/ui';
import { useGetDashboardPreferencesQuery } from 'app/api/clients/dashboard/v2beta1';
import { Page } from 'app/core/components/Page/Page';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { ORG_TIER_NAME, OrgDashboardPreferencesForm } from './OrgDashboardPreferencesForm';
import { ORG_SETTINGS_URL, useOrgSettingsPageNav } from './orgSettingsNav';

export default function OrgDashboardPreferencesPage() {
  const enabled = useFlagGrafanaDashboardPreferences();
  const pageNav = useOrgSettingsPageNav('dashboards');
  const { data, error, isLoading, refetch } = useGetDashboardPreferencesQuery(
    { name: ORG_TIER_NAME },
    { skip: !enabled }
  );

  if (!enabled) {
    return <Navigate replace to={ORG_SETTINGS_URL} />;
  }

  // The org tier doesn't exist until someone first saves it.
  const notFound = isFetchError(error) && error.status === 404;
  const failed = Boolean(error) && !notFound;

  return (
    <Page navId="org-settings" pageNav={pageNav}>
      <Page.Contents isLoading={isLoading}>
        {failed && (
          <Alert
            severity="error"
            title={t('org.dashboard-preferences.load-error', 'Failed to load dashboard preferences')}
          />
        )}
        {!isLoading && !failed && (
          <OrgDashboardPreferencesForm
            key={data?.metadata.resourceVersion ?? 'new'}
            stored={notFound ? undefined : data}
            orgName={contextSrv.user.orgName}
            readOnly={!contextSrv.hasPermission(AccessControlAction.OrgsPreferencesWrite)}
            onConflict={refetch}
          />
        )}
      </Page.Contents>
    </Page>
  );
}
