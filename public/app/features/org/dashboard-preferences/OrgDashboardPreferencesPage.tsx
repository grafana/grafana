import { useState } from 'react';
import { Navigate } from 'react-router-dom-v5-compat';

import { t, Trans } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { Alert } from '@grafana/ui';
import { useGetDashboardPreferencesQuery } from 'app/api/clients/dashboard/v2beta1';
import { Page } from 'app/core/components/Page/Page';
import { contextSrv } from 'app/core/services/context_srv';
import { DashboardPreferencesForm } from 'app/features/dashboard-preferences/DashboardPreferencesForm';
import { ORG_TIER_NAME } from 'app/features/dashboard-preferences/model';
import { AccessControlAction } from 'app/types/accessControl';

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

  const orgName = contextSrv.user.orgName;

  const onConflict = async () => {
    const result = await refetch();
    // A failed refetch keeps the last tier, so remounting would drop the edits for the same stale tier.
    if (!result.error || (isFetchError(result.error) && result.error.status === 404)) {
      setFormKey((key) => key + 1);
    }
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
          <DashboardPreferencesForm
            key={formKey}
            tierName={ORG_TIER_NAME}
            tierLabel={orgName}
            title={t('org.dashboard-preferences.title', 'Dashboard preferences for {{orgName}}', { orgName })}
            intro={
              <Trans i18nKey="org.dashboard-preferences.intro">
                New dashboards in this organization start with these values. Folders and people can change them for the
                dashboards they create. Existing dashboards don&apos;t change.
              </Trans>
            }
            chain={[t('dashboard-preferences.row.default', 'Grafana default'), orgName]}
            inheritedLabel={() => orgName}
            stored={notFound ? undefined : data}
            readOnly={!contextSrv.hasPermission(AccessControlAction.OrgsPreferencesWrite)}
            onSaved={() => setSaved(true)}
            onConflict={onConflict}
          />
        )}
      </Page.Contents>
    </Page>
  );
}
