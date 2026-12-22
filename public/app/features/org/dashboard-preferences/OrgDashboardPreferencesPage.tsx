import { useState } from 'react';
import { Navigate } from 'react-router-dom-v5-compat';

import { t } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { Alert } from '@grafana/ui';
import { useGetDashboardPreferencesQuery } from 'app/api/clients/dashboard/v2beta1';
import { Page } from 'app/core/components/Page/Page';
import { contextSrv } from 'app/core/services/context_srv';
import { ORG_TIER_NAME } from 'app/features/dashboard-preferences/model';
import { AccessControlAction } from 'app/types/accessControl';

import { OrgDashboardPreferencesForm } from './OrgDashboardPreferencesForm';
import { ORG_SETTINGS_URL, useOrgDashboardPreferencesEnabled, useOrgSettingsPageNav } from './orgSettingsNav';

export default function OrgDashboardPreferencesPage() {
  const enabled = useOrgDashboardPreferencesEnabled();
  const pageNav = useOrgSettingsPageNav('dashboards');
  const { data, error, isLoading, refetch } = useGetDashboardPreferencesQuery(
    { name: ORG_TIER_NAME },
    { skip: !enabled }
  );
  // Remounting the form replaces its edits with the stored tier, which only a conflict calls for.
  const [formKey, setFormKey] = useState(0);
  const [saved, setSaved] = useState(false);

  if (!enabled) {
    return <Navigate replace to={ORG_SETTINGS_URL} />;
  }

  // The org tier doesn't exist until someone first saves it.
  const notFound = isFetchError(error) && error.status === 404;
  // A refetch keeps the last error until it settles, so only the first load blanks the page. After a save, the
  // form shows what was saved, and a refetch that fails doesn't replace it.
  const loading = isLoading && !error;
  const failed = Boolean(error) && !notFound && !data && !saved;

  const onConflict = async () => {
    await refetch();
    setFormKey((key) => key + 1);
  };

  return (
    <Page navId="org-settings" pageNav={pageNav}>
      <Page.Contents isLoading={loading}>
        {failed && (
          <Alert
            severity="error"
            title={t('org.dashboard-preferences.load-error', 'Failed to load dashboard preferences')}
          />
        )}
        {!loading && !failed && (
          <OrgDashboardPreferencesForm
            key={formKey}
            stored={notFound ? undefined : data}
            orgName={contextSrv.user.orgName}
            readOnly={!contextSrv.hasPermission(AccessControlAction.OrgsPreferencesWrite)}
            onSaved={() => setSaved(true)}
            onConflict={onConflict}
          />
        )}
      </Page.Contents>
    </Page>
  );
}
