import { css } from '@emotion/css';
import { type FocusEvent, type KeyboardEvent, useCallback, useEffect, useRef, useState } from 'react';

import { type GrafanaTheme2, rangeUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { ClickOutsideWrapper, Stack, Switch, useStyles2 } from '@grafana/ui';

import { QUERY_OPTIONS_SIDEBAR_ID } from '../../constants';
import {
  useActionsContext,
  useDatasourceContext,
  useQueryEditorUIContext,
  useQueryRunnerContext,
} from '../QueryEditorContext';
import { QueryOptionField } from '../types';

import { OptionField } from './OptionField';

function timeRangeValidation(value: string | null) {
  return !value || rangeUtil.isValidTimeSpan(value);
}

function emptyToNull(value: string) {
  return value === '' ? null : value;
}

export function QueryEditorDetailsSidebar() {
  const styles = useStyles2(getStyles);

  const { datasource, dsSettings } = useDatasourceContext();
  const { data } = useQueryRunnerContext();
  const { queryOptions } = useQueryEditorUIContext();
  const { onQueryOptionsChange } = useActionsContext();
  const { options, closeSidebar, focusedField, isQueryOptionsOpen } = queryOptions;

  const sidebarRef = useRef<HTMLDivElement>(null);
  // Invalid values are left in the input and flagged rather than reverted, matching the legacy query options editor.
  const [invalidFields, setInvalidFields] = useState<Partial<Record<QueryOptionField, boolean>>>({});

  useEffect(() => {
    // Without a field to focus (the read-only Interval option), focus would stay behind in the header.
    // Closing also clears the field, so skip it then: the sidebar stays mounted for its exit transition.
    if (isQueryOptionsOpen && !focusedField) {
      sidebarRef.current?.focus();
    }
  }, [isQueryOptionsOpen, focusedField]);

  const realMaxDataPoints = data?.request?.maxDataPoints;
  const realInterval = data?.request?.interval;
  const minIntervalOnDs = datasource?.interval ?? t('query-editor-next.details-sidebar.no-limit', 'No limit');
  const showCacheTimeout = dsSettings?.meta.queryOptions?.cacheTimeout;
  const showCacheTTL = dsSettings?.cachingConfig?.enabled;
  const showHideTimeOverride = options.timeRange?.from != null || options.timeRange?.shift != null;

  const handleCloseSidebar = useCallback(() => {
    // Blur any focused input to trigger its blur handler before closing
    if (document.activeElement instanceof HTMLElement && sidebarRef.current?.contains(document.activeElement)) {
      document.activeElement.blur();
    }
    closeSidebar();
  }, [closeSidebar]);

  const handleKeyDown = useCallback(
    (event: KeyboardEvent<HTMLDivElement>) => {
      if (event.key === 'Escape') {
        // The global Escape binding would otherwise blur the field or exit panel edit instead.
        event.stopPropagation();
        handleCloseSidebar();
      }
    },
    [handleCloseSidebar]
  );

  const handleBlur = useCallback(
    (event: FocusEvent<HTMLInputElement>, field: QueryOptionField) => {
      const value = event.currentTarget.value;

      // Handle number fields
      if (field === QueryOptionField.maxDataPoints || field === QueryOptionField.queryCachingTTL) {
        let numValue: number | null = parseInt(value, 10);
        if (isNaN(numValue) || numValue === 0) {
          numValue = null;
        }
        if (numValue !== options[field]) {
          onQueryOptionsChange({ ...options, [field]: numValue });
        }
        return;
      }

      const stringValue = emptyToNull(value);

      // Handle time range fields
      if (field === QueryOptionField.relativeTime || field === QueryOptionField.timeShift) {
        const isValid = timeRangeValidation(stringValue);
        setInvalidFields((prev) => ({ ...prev, [field]: !isValid }));
        const timeRangeField = field === QueryOptionField.relativeTime ? 'from' : 'shift';
        if (isValid && stringValue !== options.timeRange?.[timeRangeField]) {
          onQueryOptionsChange({
            ...options,
            timeRange: { ...(options.timeRange ?? {}), [timeRangeField]: stringValue },
          });
        }
        return;
      }

      // Handle min interval (time span validation)
      if (field === QueryOptionField.minInterval) {
        const isValid = timeRangeValidation(stringValue);
        setInvalidFields((prev) => ({ ...prev, [field]: !isValid }));
        if (isValid && stringValue !== options.minInterval) {
          onQueryOptionsChange({ ...options, minInterval: stringValue });
        }
        return;
      }

      // Handle string fields (cacheTimeout)
      if (field === QueryOptionField.cacheTimeout && stringValue !== options.cacheTimeout) {
        onQueryOptionsChange({ ...options, cacheTimeout: stringValue });
      }
    },
    [options, onQueryOptionsChange]
  );

  const handleHideTimeOverrideChange = useCallback(
    (event: React.ChangeEvent<HTMLInputElement>) => {
      onQueryOptionsChange({
        ...options,
        timeRange: { ...(options.timeRange ?? {}), hide: event.currentTarget.checked },
      });
    },
    [options, onQueryOptionsChange]
  );

  // Shared props for all input-based OptionFields
  const inputProps = { onBlur: handleBlur, focusedField };
  const timeSpanError = t(
    'query-editor-next.details-sidebar.invalid-time-span',
    'Not a valid time span. Use a value such as 5m or 1h.'
  );
  const getTimeSpanError = (field: QueryOptionField) => (invalidFields[field] ? timeSpanError : undefined);

  return (
    // Keyboard events don't count as outside: Enter on a header trigger opens the sidebar on keydown,
    // and its keyup would then close it straight away. Escape closes it instead.
    <ClickOutsideWrapper onClick={handleCloseSidebar} includeButtonPress={false}>
      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- only catches Escape bubbling up from the fields */}
      <div
        ref={sidebarRef}
        id={QUERY_OPTIONS_SIDEBAR_ID}
        role="region"
        tabIndex={-1}
        aria-label={t('query-editor-next.details-sidebar.region-label', 'Query options')}
        className={styles.container}
        onKeyDown={handleKeyDown}
      >
        <div className={styles.content}>
          <Stack direction="column" gap={0.5}>
            <OptionField
              field={QueryOptionField.maxDataPoints}
              {...inputProps}
              defaultValue={options.maxDataPoints ?? ''}
              placeholder={realMaxDataPoints ? String(realMaxDataPoints) : undefined}
              hint={
                options.maxDataPoints == null
                  ? t('query-editor-next.details-sidebar.width-of-panel', 'Width of panel')
                  : undefined
              }
            />

            <OptionField
              field={QueryOptionField.minInterval}
              {...inputProps}
              defaultValue={options.minInterval ?? ''}
              placeholder={String(minIntervalOnDs)}
              error={getTimeSpanError(QueryOptionField.minInterval)}
            />

            <OptionField
              field={QueryOptionField.interval}
              defaultValue={realInterval ?? '-'}
              hint={t('query-editor-next.details-sidebar.time-range-max-data-points', 'Time range / max data points')}
              disabled
            />

            <OptionField
              field={QueryOptionField.relativeTime}
              {...inputProps}
              defaultValue={options.timeRange?.from ?? ''}
              error={getTimeSpanError(QueryOptionField.relativeTime)}
            />

            <OptionField
              field={QueryOptionField.timeShift}
              {...inputProps}
              defaultValue={options.timeRange?.shift ?? ''}
              error={getTimeSpanError(QueryOptionField.timeShift)}
            />

            {showHideTimeOverride && (
              <OptionField field={QueryOptionField.hideTimeOverride}>
                <Switch
                  value={options.timeRange?.hide ?? false}
                  onChange={handleHideTimeOverrideChange}
                  aria-label={t('query-editor-next.details-sidebar.hide-time-override', 'Hide time info')}
                />
              </OptionField>
            )}

            {showCacheTimeout && (
              <OptionField
                field={QueryOptionField.cacheTimeout}
                {...inputProps}
                defaultValue={options.cacheTimeout ?? ''}
              />
            )}

            {showCacheTTL && (
              <OptionField
                field={QueryOptionField.queryCachingTTL}
                {...inputProps}
                defaultValue={options.queryCachingTTL ?? ''}
                placeholder={dsSettings?.cachingConfig?.TTLMs ? String(dsSettings.cachingConfig.TTLMs) : undefined}
              />
            )}
          </Stack>
        </div>
      </div>
    </ClickOutsideWrapper>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      position: 'absolute',
      top: 0,
      left: 0,
      right: 0,
      bottom: 0,
      display: 'flex',
      flexDirection: 'column',
      backgroundColor: theme.colors.background.elevated,
      borderRight: `1px solid ${theme.colors.border.weak}`,
    }),
    content: css({
      flex: 1,
      padding: theme.spacing(1.5),
      overflow: 'auto',
    }),
  };
}
