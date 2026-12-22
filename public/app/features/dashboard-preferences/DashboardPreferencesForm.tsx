import { css } from '@emotion/css';
import { isEqual, omit } from 'lodash';
import { type ReactNode, useMemo, useState } from 'react';

import { type GrafanaTheme2, isDateTime, rangeUtil, type TimeRange } from '@grafana/data';
import { t } from '@grafana/i18n';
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
import {
  type DashboardPreferences,
  type DashboardPreferencesMergedSource,
  useUpdateDashboardPreferencesMutation,
} from 'app/api/clients/dashboard/v2beta1';

import { PreferenceRow, type PreferenceSource } from './PreferenceRow';
import {
  buildPreferencesPatch,
  countPatchChanges,
  effectiveIntervals,
  fieldForErrorPath,
  getGrafanaDefaults,
  type Inherited,
  isAllowedRefresh,
  isAllowedRefreshInterval,
  type PreferenceField,
  type PreferenceValues,
  rebaseOnSave,
  resetFields,
  toPreferenceValues,
} from './model';

/** 'set-fields': inherited values were read for this tier itself, so fields this tier sets hide what's under them.
 *  'all': inherited values couldn't be read at all. */
export type InheritedUnknown = 'set-fields' | 'all';

export interface DashboardPreferencesFormProps {
  tierName: string;
  /** Shown in "Set for {tierLabel}". */
  tierLabel: string;
  title: string;
  intro: ReactNode;
  /** From Grafana default to this tier. */
  chain: string[];
  /** What the tier inherits from the tiers above it; undefined for the org tier. */
  inherited?: Inherited;
  inheritedLabel: (source: DashboardPreferencesMergedSource) => string;
  /** Set when some inherited values can't be known; see InheritedUnknown. */
  inheritedUnknown?: InheritedUnknown;
  stored?: DashboardPreferences;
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

export function DashboardPreferencesForm({
  tierName,
  tierLabel,
  title,
  intro,
  chain,
  inherited,
  inheritedLabel,
  inheritedUnknown,
  stored,
  readOnly,
  onSaved,
  onConflict,
}: DashboardPreferencesFormProps) {
  const styles = useStyles2(getStyles);
  const [updatePreferences, { isLoading: isSaving }] = useUpdateDashboardPreferencesMutation();
  const [baseline, setBaseline] = useState(stored);
  const [values, setValues] = useState<PreferenceValues>(() => toPreferenceValues(stored?.spec));
  // Reset fields whose reset the next save removes.
  const [clearResets, setClearResets] = useState<PreferenceField[]>([]);
  const [errors, setErrors] = useState<FieldErrors>({});
  // Until the reload remounts the form, a second save would be built on the stale tier.
  const [reloading, setReloading] = useState(false);

  const saved = useMemo(() => toPreferenceValues(baseline?.spec), [baseline]);
  const storedResets = useMemo(() => resetFields(baseline?.spec), [baseline]);
  const resets = storedResets.filter((field) => !clearResets.includes(field));
  const patch = buildPreferencesPatch(baseline, values, clearResets);
  const unsavedCount = countPatchChanges(baseline, patch);
  const defaults = getGrafanaDefaults();
  // With 'set-fields', `inherited` was read for this tier itself, so what this tier sets there is its own value.
  const selfSourced =
    inheritedUnknown === 'set-fields'
      ? Object.entries(inherited?.sources ?? {}).flatMap(([field, source]) =>
          source?.name === tierName ? [field] : []
        )
      : [];
  const known =
    inheritedUnknown === 'all' || !inherited
      ? undefined
      : { values: omit(inherited.values, selfSourced), sources: omit(inherited.sources, selfSourced) };
  // Fields this tier stores, or stored when `inherited` was read: what they would fall back to is unknown.
  const hidesInherited = new Set<string>([...Object.keys(saved), ...storedResets, ...selfSourced]);
  const inheritsUnknown = (field: PreferenceField) =>
    inheritedUnknown === 'all' || (inheritedUnknown === 'set-fields' && hidesInherited.has(field));
  // A reset field takes Grafana's default, whatever the tiers above set.
  const shown = { ...defaults, ...omit(known?.values, resets), ...values };

  const sourceOf = (field: PreferenceField): PreferenceSource => {
    if (values[field] !== undefined) {
      return { kind: 'set', tierLabel };
    }
    if (resets.includes(field)) {
      return { kind: 'reset' };
    }
    const source = known?.sources[field];
    if (source) {
      return { kind: 'inherited', fromLabel: inheritedLabel(source) };
    }
    if (!inheritsUnknown(field)) {
      return { kind: 'default' };
    }
    return { kind: 'inherited-unknown', reason: inheritedUnknown === 'all' ? 'unavailable' : 'unsaved' };
  };

  const setField = <F extends PreferenceField>(field: F, value: PreferenceValues[F]) => {
    setValues((current) => ({ ...current, [field]: value }));
    setErrors(({ [field]: _, ...rest }) => rest);
  };

  const clearField = (field: PreferenceField) => {
    setValues(({ [field]: _, ...rest }) => rest);
    setErrors(({ [field]: _, ...rest }) => rest);
  };

  const revertField = (field: PreferenceField) => {
    if (values[field] === undefined && resets.includes(field)) {
      setClearResets((current) => [...current, field]);
    } else {
      clearField(field);
    }
  };

  const rowProps = (field: PreferenceField) => {
    // Reverting a field set over this tier's reset goes back to the reset, not to what is inherited.
    const revertsToReset = values[field] !== undefined && resets.includes(field);
    const inheritedSource = revertsToReset ? undefined : known?.sources[field];
    const fallbackLabel =
      !revertsToReset && inheritsUnknown(field)
        ? t('dashboard-preferences.form.inherited-value', 'the inherited value')
        : t('dashboard-preferences.row.default', 'Grafana default');
    return {
      source: sourceOf(field),
      unsaved: !isEqual(values[field], saved[field]) || clearResets.includes(field),
      readOnly,
      onRevert: () => revertField(field),
      revertTargetLabel: inheritedSource ? inheritedLabel(inheritedSource) : fallbackLabel,
      error: errors[field],
    };
  };

  const intervals = effectiveIntervals(shown);
  const refreshOptions = [
    { label: t('dashboard-preferences.form.auto-refresh.off', 'Off'), value: '' },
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
          'dashboard-preferences.form.intervals.invalid',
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
      const result = await updatePreferences({ name: tierName, patch }).unwrap();
      setBaseline(result);
      // `values` and `clearResets` are what this save sent; the controls stay editable while it is in flight.
      setValues((current) => rebaseOnSave(values, current, toPreferenceValues(result.spec)));
      setClearResets((current) => current.filter((field) => !clearResets.includes(field)));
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
    setClearResets([]);
    setErrors({});
  };

  return (
    <Stack direction="column" gap={3}>
      <div className={styles.intro}>
        <Text element="h2" variant="h3">
          {title}
        </Text>
        <Text color="secondary">
          <>{intro}</>
        </Text>
        <Text color="secondary" variant="bodySmall">
          {chain.join(' › ')}
        </Text>
      </div>

      <section className={styles.group}>
        <Text element="h3" variant="h5">
          {t('dashboard-preferences.form.group.loading', 'Loading')}
        </Text>
        <PreferenceRow
          label={t('dashboard-preferences.form.preload.label', 'Preload panels')}
          description={t(
            'dashboard-preferences.form.preload.description',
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
          {t('dashboard-preferences.form.group.time', 'Time')}
        </Text>
        <PreferenceRow
          label={t('dashboard-preferences.form.time-range.label', 'Default time range')}
          description={t(
            'dashboard-preferences.form.time-range.description',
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
          {t('dashboard-preferences.form.group.refresh', 'Refresh')}
        </Text>
        <PreferenceRow
          label={t('dashboard-preferences.form.auto-refresh.label', 'Auto refresh')}
          description={t(
            'dashboard-preferences.form.auto-refresh.description',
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
          label={t('dashboard-preferences.form.intervals.label', 'Refresh intervals')}
          description={t('dashboard-preferences.form.intervals.description', 'The choices in the refresh picker.')}
          htmlFor="dashboard-preferences-intervals"
          {...rowProps('autoRefreshIntervals')}
        >
          <TagsInput
            id="dashboard-preferences-intervals"
            tags={shown.autoRefreshIntervals}
            disabled={readOnly}
            // The API has no empty list: removing the last interval clears the field.
            onChange={(tags) =>
              tags.length ? setField('autoRefreshIntervals', tags) : clearField('autoRefreshIntervals')
            }
          />
        </PreferenceRow>
      </section>

      <section className={styles.group}>
        <Text element="h3" variant="h5">
          {t('dashboard-preferences.form.group.panels', 'Panels')}
        </Text>
        <PreferenceRow
          label={t('dashboard-preferences.form.cursor-sync.label', 'Cursor sync')}
          description={t(
            'dashboard-preferences.form.cursor-sync.description',
            'Share the cursor position across panels.'
          )}
          {...rowProps('cursorSync')}
        >
          <RadioButtonGroup
            options={[
              { label: t('dashboard-preferences.form.cursor-sync.off', 'Off'), value: 'Off' },
              { label: t('dashboard-preferences.form.cursor-sync.crosshair', 'Crosshair'), value: 'Crosshair' },
              { label: t('dashboard-preferences.form.cursor-sync.tooltip', 'Tooltip'), value: 'Tooltip' },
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
            {t('dashboard-preferences.form.unsaved', '', {
              count: unsavedCount,
              defaultValue_one: '{{count}} unsaved change',
              defaultValue_other: '{{count}} unsaved changes',
            })}
          </Text>
          <Button variant="secondary" fill="outline" onClick={onDiscard} disabled={isSaving || reloading}>
            {t('dashboard-preferences.form.discard', 'Discard')}
          </Button>
          <Button onClick={onSave} disabled={isSaving || reloading}>
            {t('dashboard-preferences.form.save', 'Save preferences')}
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
