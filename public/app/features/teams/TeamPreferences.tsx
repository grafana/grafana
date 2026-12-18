import { useMemo, useState } from 'react';
import useAsync from 'react-use/lib/useAsync';

import {
  type PreferencesSpec,
  useListPreferencesQuery,
  useUpdatePreferencesMutation,
} from '@grafana/api-clients/rtkq/preferences/v1';
import { getTimeZoneInfo } from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  Combobox,
  type ComboboxOption,
  isWeekStart,
  Stack,
  TimeZonePicker,
  type WeekStart,
  WeekStartPicker,
} from '@grafana/ui';
import { ActionError } from 'app/core/components/DetailRows/ActionError';
import { CustomRow, DetailTable } from 'app/core/components/DetailRows/DetailRows';
import { LoadState } from 'app/core/components/DetailRows/LoadState';
import { useAction } from 'app/core/components/DetailRows/useAction';
import { DashboardPicker } from 'app/core/components/Select/DashboardPicker';
import {
  getGlobalHomeOption,
  getLanguageOptions,
  getTranslatedThemeName,
  GLOBAL_HOME_DASHBOARD_UID,
} from 'app/core/components/SharedPreferences/utils';
import { getSelectableThemes } from 'app/core/components/ThemeSelector/getSelectableThemes';
import { contextSrv } from 'app/core/services/context_srv';
import { getGrafanaSearcher } from 'app/features/search/service/searcher';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

interface Props {
  team: Team;
}

export const TeamPreferences = ({ team }: Props) => {
  const name = `team-${team.uid}`;
  const canWrite = contextSrv.hasPermissionInMetadata(AccessControlAction.ActionTeamsWrite, team);
  const preferences = useListPreferencesQuery({ fieldSelector: `metadata.name=${name}` });
  const [updatePreferences, update] = useUpdatePreferencesMutation();
  const { run, error } = useAction();
  const [now] = useState(Date.now);

  const themeOptions = useMemo<ComboboxOption[]>(
    () => [
      { value: '', label: t('shared-preferences.theme.default-label', 'Default') },
      ...getSelectableThemes().map((theme) => ({ value: theme.id, label: getTranslatedThemeName(theme) })),
    ],
    []
  );
  const languageOptions = useMemo(() => getLanguageOptions(), []);
  const homeDashboardOptions = useMemo(() => [getGlobalHomeOption()], []);
  const prefs: PreferencesSpec | undefined = preferences.currentData?.items[0]?.spec;
  const homeDashboard = useHomeDashboardTitle(prefs?.homeDashboardUID);

  if (!preferences.currentData) {
    return <LoadState error={preferences.error} />;
  }

  const values: PreferencesSpec = prefs ?? {};
  const defaultLabel = t('teams.team-preferences.default', 'Default');
  const weekStartLabels: Record<WeekStart, string> = {
    saturday: t('teams.team-preferences.week-start-saturday', 'Saturday'),
    sunday: t('teams.team-preferences.week-start-sunday', 'Sunday'),
    monday: t('teams.team-preferences.week-start-monday', 'Monday'),
  };
  // A second save waits for the first and the preferences it stored.
  const saving = update.isLoading || preferences.isFetching;
  const save = (field: 'theme' | 'homeDashboardUID' | 'timezone' | 'weekStart' | 'language') =>
    canWrite
      ? (value: string) =>
          // A row closes once the preferences are read again, so that it shows what the server stored.
          run(
            updatePreferences({ name, patch: { spec: { [field]: value } } })
              .unwrap()
              // The save already succeeded, so a failed read leaves the row to show the cached value.
              .then(() =>
                preferences
                  .refetch()
                  .unwrap()
                  .catch(() => undefined)
              )
          )
      : undefined;
  const themeLabel = t('shared-preferences.fields.theme-label', 'Interface theme');
  const homeDashboardLabel = t('shared-preferences.fields.home-dashboard-label', 'Home Dashboard');
  const languageLabel = t('shared-preferences.fields.language-preference-label', 'Language');

  return (
    <Stack direction="column" gap={3}>
      {Boolean(error) && <ActionError error={error} />}
      <DetailTable>
        <CustomRow
          label={themeLabel}
          value={values.theme ?? ''}
          display={themeOptions.find((option) => option.value === (values.theme ?? ''))?.label ?? values.theme}
          onSave={save('theme')}
          busy={saving}
          renderEditor={({ value, onChange, disabled }) => (
            <Combobox
              aria-label={themeLabel}
              options={themeOptions}
              value={value}
              onChange={(option) => onChange(option.value)}
              disabled={disabled}
              width={30}
            />
          )}
        />
        <CustomRow
          label={homeDashboardLabel}
          value={values.homeDashboardUID ?? ''}
          // The UID stands in while the title loads, or when it cannot be found.
          display={values.homeDashboardUID ? (homeDashboard ?? values.homeDashboardUID) : defaultLabel}
          onSave={save('homeDashboardUID')}
          busy={saving}
          renderEditor={({ value, onChange, disabled }) => (
            <DashboardPicker
              aria-label={homeDashboardLabel}
              value={value}
              onChange={(dashboard) => onChange(dashboard?.uid ?? '')}
              defaultOptions={true}
              staticOptions={homeDashboardOptions}
              isClearable={true}
              showUnknown={true}
              placeholder={t('shared-preferences.fields.home-dashboard-placeholder', 'Default dashboard')}
              disabled={disabled}
              width={30}
            />
          )}
        />
        <CustomRow
          label={t('shared-dashboard.fields.timezone-label', 'Timezone')}
          value={values.timezone ?? ''}
          display={values.timezone ? (getTimeZoneInfo(values.timezone, now)?.name ?? values.timezone) : defaultLabel}
          onSave={save('timezone')}
          busy={saving}
          renderEditor={({ value, onChange, disabled }) => (
            <TimeZonePicker
              includeInternal={true}
              value={value}
              onChange={(timezone) => typeof timezone === 'string' && onChange(timezone)}
              disabled={disabled}
              width={30}
            />
          )}
        />
        <CustomRow
          label={t('shared-preferences.fields.week-start-label', 'Week start')}
          value={values.weekStart ?? ''}
          display={values.weekStart && isWeekStart(values.weekStart) ? weekStartLabels[values.weekStart] : defaultLabel}
          onSave={save('weekStart')}
          busy={saving}
          renderEditor={({ value, onChange, disabled }) => (
            <WeekStartPicker
              value={isWeekStart(value) ? value : undefined}
              onChange={(weekStart) => onChange(weekStart ?? '')}
              disabled={disabled}
              width={30}
            />
          )}
        />
        <CustomRow
          label={languageLabel}
          value={values.language ?? ''}
          display={languageOptions.find((option) => option.value === (values.language ?? ''))?.label ?? values.language}
          onSave={save('language')}
          busy={saving}
          renderEditor={({ value, onChange, disabled }) => (
            <Combobox
              aria-label={languageLabel}
              options={languageOptions}
              value={value}
              onChange={(option) => onChange(option?.value ?? '')}
              disabled={disabled}
              width={30}
            />
          )}
        />
      </DetailTable>
    </Stack>
  );
};

function useHomeDashboardTitle(uid?: string) {
  const { value } = useAsync(async () => {
    if (!uid) {
      return undefined;
    }
    if (uid === GLOBAL_HOME_DASHBOARD_UID) {
      return getGlobalHomeOption().label;
    }
    const result = await getGrafanaSearcher().search({ uid: [uid], kind: ['dashboard'], limit: 1 });
    return result.view.toArray()[0]?.name ?? uid;
  }, [uid]);
  return value;
}
