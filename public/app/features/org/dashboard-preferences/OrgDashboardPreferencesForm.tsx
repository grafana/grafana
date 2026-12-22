import { css } from '@emotion/css';
import { isEqual } from 'lodash';
import { useMemo, useState } from 'react';

import { type GrafanaTheme2, isDateTime, rangeUtil, type TimeRange } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { isFetchError } from '@grafana/runtime';
import {
  Button,
  RadioButtonGroup,
  Select,
  Stack,
  Switch,
  TagsInput,
  Text,
  TimeRangeInput,
  useStyles2,
} from '@grafana/ui';
import { type DashboardPreferences, useUpdateDashboardPreferencesMutation } from 'app/api/clients/dashboard/v2beta1';

import { PreferenceRow } from '../../dashboard-preferences/PreferenceRow';
import {
  buildPreferencesPatch,
  effectiveIntervals,
  fieldForErrorPath,
  getGrafanaDefaults,
  isAllowedRefresh,
  isAllowedRefreshInterval,
  type PreferenceField,
  type PreferenceValues,
  rebaseOnSave,
  toPreferenceValues,
} from '../../dashboard-preferences/model';

export const ORG_TIER_NAME = 'namespace';

export interface OrgDashboardPreferencesFormProps {
  stored?: DashboardPreferences;
  orgName: string;
  readOnly: boolean;
  onSaved: () => void;
  /** Called after a conflict or a deleted tier, so the page reloads the tier and remounts the form with it. */
  onConflict: () => Promise<void>;
}

type FieldErrors = Partial<Record<PreferenceField, string>>;

const toRawTime = (value: TimeRange['raw']['from']) => (isDateTime(value) ? value.toISOString() : value);

function readFieldErrors(error: unknown): FieldErrors | undefined {
  if (!isFetchError(error) || error.status !== 422) {
    return undefined;
  }
  const causes: unknown = error.data?.details?.causes;
  const errors: FieldErrors = {};
  if (Array.isArray(causes)) {
    for (const cause of causes) {
      const field = typeof cause?.field === 'string' ? fieldForErrorPath(cause.field) : undefined;
      if (field && typeof cause.message === 'string') {
        errors[field] = cause.message;
      }
    }
  }
  // A 422 that names no field here leaves the inline errors as they are; the toast still shows it.
  return Object.keys(errors).length > 0 ? errors : undefined;
}

export function OrgDashboardPreferencesForm({
  stored,
  orgName,
  readOnly,
  onSaved,
  onConflict,
}: OrgDashboardPreferencesFormProps) {
  const styles = useStyles2(getStyles);
  const [updatePreferences, { isLoading: isSaving }] = useUpdateDashboardPreferencesMutation();
  const [baseline, setBaseline] = useState(stored);
  const [values, setValues] = useState<PreferenceValues>(() => toPreferenceValues(stored?.spec));
  const [errors, setErrors] = useState<FieldErrors>({});
  // Until the reload remounts the form, a second save would be built on the stale tier.
  const [reloading, setReloading] = useState(false);

  const saved = useMemo(() => toPreferenceValues(baseline?.spec), [baseline]);
  const patch = buildPreferencesPatch(baseline, values);
  const unsavedCount = Object.keys(patch?.spec.dashboard ?? {}).length;
  const defaults = getGrafanaDefaults();
  const shown = { ...defaults, ...values };

  const setField = <F extends PreferenceField>(field: F, value: PreferenceValues[F]) => {
    setValues((current) => ({ ...current, [field]: value }));
    setErrors(({ [field]: _, ...rest }) => rest);
  };

  const revertField = (field: PreferenceField) => {
    setValues(({ [field]: _, ...rest }) => rest);
    setErrors(({ [field]: _, ...rest }) => rest);
  };

  const rowProps = (field: PreferenceField) => ({
    source: values[field] === undefined ? { kind: 'default' as const } : { kind: 'set' as const, tierLabel: orgName },
    unsaved: !isEqual(values[field], saved[field]),
    readOnly,
    onRevert: () => revertField(field),
    revertTargetLabel: t('dashboard-preferences.row.grafana-default', 'Grafana default'),
    error: errors[field],
  });

  const intervals = effectiveIntervals(values);
  const refreshOptions = [
    { label: t('org.dashboard-preferences.auto-refresh.off', 'Off'), value: '' },
    // Intervals below the minimum aren't offered, but the current value always is.
    ...[...new Set([...intervals.filter(isAllowedRefresh), ...(shown.autoRefresh ? [shown.autoRefresh] : [])])].map(
      (interval) => ({
        label: interval,
        value: interval,
      })
    ),
  ];

  const onSave = async () => {
    // Like the API, judge only intervals this edit adds, so a raised minimum doesn't block other fields.
    const storedIntervals = saved.autoRefreshIntervals ?? [];
    const invalid = (values.autoRefreshIntervals ?? []).find(
      (interval) => !storedIntervals.includes(interval) && !isAllowedRefreshInterval(interval)
    );
    if (invalid) {
      setErrors((current) => ({
        ...current,
        autoRefreshIntervals: t(
          'org.dashboard-preferences.intervals.invalid',
          '{{interval}} is not a valid refresh interval, or is below the minimum refresh interval',
          { interval: invalid }
        ),
      }));
      return;
    }
    if (!patch) {
      return;
    }
    try {
      const result = await updatePreferences({ name: ORG_TIER_NAME, patch }).unwrap();
      setBaseline(result);
      // `values` is what this save sent; the controls stay editable while it is in flight.
      setValues((current) => rebaseOnSave(values, current, toPreferenceValues(result.spec)));
      setErrors({});
      onSaved();
    } catch (error) {
      // The client already shows an error notification for every failed save.
      const fieldErrors = readFieldErrors(error);
      if (fieldErrors) {
        setErrors(fieldErrors);
      } else if (isFetchError(error) && (error.status === 409 || (error.status === 404 && patch.metadata))) {
        // A patch pinned to a resourceVersion gets a 404 once the tier is deleted, rather than creating it.
        setReloading(true);
        try {
          await onConflict();
        } finally {
          setReloading(false);
        }
      }
    }
  };

  const onDiscard = () => {
    setValues(saved);
    setErrors({});
  };

  return (
    <Stack direction="column" gap={3}>
      <div className={styles.intro}>
        <Text element="h2" variant="h3">
          {t('org.dashboard-preferences.title', 'Dashboard preferences for {{orgName}}', { orgName })}
        </Text>
        <Text color="secondary">
          <Trans i18nKey="org.dashboard-preferences.intro">
            New dashboards in this organization start with these values. Folders and people can change them for the
            dashboards they create. Existing dashboards don&apos;t change.
          </Trans>
        </Text>
        <Text color="secondary" variant="bodySmall">
          {t('org.dashboard-preferences.chain', 'Grafana default › {{orgName}}', { orgName })}
        </Text>
      </div>

      <section className={styles.group}>
        <Text element="h3" variant="h5">
          {t('org.dashboard-preferences.group.loading', 'Loading')}
        </Text>
        <PreferenceRow
          label={t('org.dashboard-preferences.preload.label', 'Preload panels')}
          description={t(
            'org.dashboard-preferences.preload.description',
            'Load every panel when the dashboard opens, not when it scrolls into view.'
          )}
          htmlFor="dashboard-preferences-preload"
          {...rowProps('preload')}
        >
          <Switch
            id="dashboard-preferences-preload"
            value={shown.preload}
            disabled={readOnly}
            onChange={(event) => setField('preload', event.currentTarget.checked)}
          />
        </PreferenceRow>
      </section>

      <section className={styles.group}>
        <Text element="h3" variant="h5">
          {t('org.dashboard-preferences.group.time', 'Time')}
        </Text>
        <PreferenceRow
          label={t('org.dashboard-preferences.time-range.label', 'Default time range')}
          description={t(
            'org.dashboard-preferences.time-range.description',
            'The time range a new dashboard opens with.'
          )}
          {...rowProps('timeRange')}
        >
          <TimeRangeInput
            value={rangeUtil.convertRawToRange(shown.timeRange)}
            disabled={readOnly}
            hideTimeZone
            onChange={(range) =>
              setField('timeRange', { from: toRawTime(range.raw.from), to: toRawTime(range.raw.to) })
            }
          />
        </PreferenceRow>
      </section>

      <section className={styles.group}>
        <Text element="h3" variant="h5">
          {t('org.dashboard-preferences.group.refresh', 'Refresh')}
        </Text>
        <PreferenceRow
          label={t('org.dashboard-preferences.auto-refresh.label', 'Auto refresh')}
          description={t(
            'org.dashboard-preferences.auto-refresh.description',
            'How often a new dashboard refreshes its data.'
          )}
          htmlFor="dashboard-preferences-auto-refresh"
          {...rowProps('autoRefresh')}
        >
          <Select
            inputId="dashboard-preferences-auto-refresh"
            options={refreshOptions}
            value={shown.autoRefresh}
            disabled={readOnly}
            width={20}
            onChange={(option) => setField('autoRefresh', option.value ?? '')}
          />
        </PreferenceRow>
        <PreferenceRow
          label={t('org.dashboard-preferences.intervals.label', 'Refresh intervals')}
          description={t('org.dashboard-preferences.intervals.description', 'The choices in the refresh picker.')}
          htmlFor="dashboard-preferences-intervals"
          {...rowProps('autoRefreshIntervals')}
        >
          <TagsInput
            id="dashboard-preferences-intervals"
            tags={shown.autoRefreshIntervals}
            disabled={readOnly}
            // The API has no empty list: removing the last interval goes back to the default ones.
            onChange={(tags) =>
              tags.length ? setField('autoRefreshIntervals', tags) : revertField('autoRefreshIntervals')
            }
          />
        </PreferenceRow>
      </section>

      <section className={styles.group}>
        <Text element="h3" variant="h5">
          {t('org.dashboard-preferences.group.panels', 'Panels')}
        </Text>
        <PreferenceRow
          label={t('org.dashboard-preferences.cursor-sync.label', 'Cursor sync')}
          description={t(
            'org.dashboard-preferences.cursor-sync.description',
            'Share the cursor position across panels.'
          )}
          {...rowProps('cursorSync')}
        >
          <RadioButtonGroup
            options={[
              { label: t('org.dashboard-preferences.cursor-sync.off', 'Off'), value: 'Off' },
              { label: t('org.dashboard-preferences.cursor-sync.crosshair', 'Crosshair'), value: 'Crosshair' },
              { label: t('org.dashboard-preferences.cursor-sync.tooltip', 'Tooltip'), value: 'Tooltip' },
            ]}
            value={shown.cursorSync}
            disabled={readOnly}
            onChange={(value) => setField('cursorSync', value)}
          />
        </PreferenceRow>
      </section>

      {!readOnly && unsavedCount > 0 && (
        <div className={styles.saveBar}>
          <Text color="secondary">
            {t('org.dashboard-preferences.unsaved', '', {
              count: unsavedCount,
              defaultValue_one: '{{count}} unsaved change',
              defaultValue_other: '{{count}} unsaved changes',
            })}
          </Text>
          <Button variant="secondary" fill="outline" onClick={onDiscard} disabled={isSaving || reloading}>
            {t('org.dashboard-preferences.discard', 'Discard')}
          </Button>
          <Button onClick={onSave} disabled={isSaving || reloading}>
            {t('org.dashboard-preferences.save', 'Save preferences')}
          </Button>
        </div>
      )}
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  intro: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1),
    maxWidth: theme.breakpoints.values.lg,
  }),
  group: css({
    display: 'flex',
    flexDirection: 'column',
    maxWidth: theme.breakpoints.values.lg,
  }),
  saveBar: css({
    position: 'sticky',
    bottom: 0,
    display: 'flex',
    justifyContent: 'flex-end',
    alignItems: 'center',
    gap: theme.spacing(1),
    padding: theme.spacing(1.5, 2),
    background: theme.colors.background.primary,
    borderTop: `1px solid ${theme.colors.border.weak}`,
  }),
});
