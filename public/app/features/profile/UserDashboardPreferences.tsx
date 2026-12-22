import { useMemo, useState } from 'react';

import { t, Trans } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import { useFlagGrafanaDashboardPreferences } from '@grafana/runtime/internal';
import { Alert, LoadingPlaceholder, Stack } from '@grafana/ui';
import {
  useGetDashboardPreferencesQuery,
  useGetMergedDashboardPreferencesQuery,
} from 'app/api/clients/dashboard/v2beta1';
import { contextSrv } from 'app/core/services/context_srv';
import { DashboardPreferencesForm } from 'app/features/dashboard-preferences/DashboardPreferencesForm';
import { toInherited, userTierName } from 'app/features/dashboard-preferences/model';

export function UserDashboardPreferences() {
  const userUID = contextSrv.user.uid;
  // Without a uid there is no valid tier name to read or write.
  const enabled = useFlagGrafanaDashboardPreferences() && Boolean(userUID);
  const tierName = userTierName(userUID);
  const {
    data,
    error,
    isLoading,
    refetch: refetchTier,
  } = useGetDashboardPreferencesQuery({ name: tierName }, { skip: !enabled });
  // The user's own tier is what the form edits, so it stays out of what the form shows as inherited.
  const {
    data: merged,
    error: mergedError,
    isLoading: mergedLoading,
  } = useGetMergedDashboardPreferencesQuery({ includeUser: false }, { skip: !enabled });
  // Remounting the form replaces its edits with the stored tier, which only a conflict calls for.
  const [formKey, setFormKey] = useState(0);
  const [saved, setSaved] = useState(false);
  const inherited = useMemo(() => (merged ? toInherited(merged) : undefined), [merged]);

  if (!enabled) {
    return null;
  }

  // The user's tier doesn't exist until they first save it.
  const notFound = isFetchError(error) && error.status === 404;
  // A refetch keeps the last error until it settles, so only the first load blanks the section. After a save, the
  // form shows what was saved, and a refetch that fails doesn't replace it.
  const loading = (isLoading && !error) || mergedLoading;
  const failed = Boolean(error) && !notFound && !data && !saved;
  const orgName = contextSrv.user.orgName;

  const onConflict = async () => {
    const result = await refetchTier();
    // A failed refetch keeps the last tier, so remounting would drop the edits for the same stale tier.
    if (!result.error || (isFetchError(result.error) && result.error.status === 404)) {
      setFormKey((key) => key + 1);
    }
  };

  if (loading) {
    return <LoadingPlaceholder text={t('profile.dashboard-preferences.loading', 'Loading dashboard preferences...')} />;
  }

  if (failed) {
    return (
      <Alert
        severity="error"
        title={t('profile.dashboard-preferences.load-error', 'Failed to load dashboard preferences')}
      />
    );
  }

  return (
    <Stack direction="column" gap={2}>
      {Boolean(mergedError) && (
        <Alert
          severity="warning"
          title={t('profile.dashboard-preferences.inherited-error', "Couldn't load inherited values")}
        />
      )}
      <DashboardPreferencesForm
        key={formKey}
        tierName={tierName}
        tierLabel={t('profile.dashboard-preferences.tier-label', 'you')}
        title={t('profile.dashboard-preferences.title', 'Dashboard preferences')}
        titleVariant="h2"
        intro={
          <Trans i18nKey="profile.dashboard-preferences.intro" values={{ orgName }}>
            New dashboards you create in {{ orgName }} start with these values, even in folders that set their own.
            Existing dashboards don&apos;t change.
          </Trans>
        }
        chain={[
          t('dashboard-preferences.row.default', 'Grafana default'),
          orgName,
          t('profile.dashboard-preferences.chain-you', 'You'),
        ]}
        inherited={inherited}
        inheritedLabel={() => orgName}
        stored={notFound ? undefined : data}
        readOnly={false}
        onSaved={() => setSaved(true)}
        onConflict={onConflict}
      />
    </Stack>
  );
}
