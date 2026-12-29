import { css, cx } from '@emotion/css';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useMeasure } from 'react-use';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Button, Icon, Stack, useStyles2 } from '@grafana/ui';
import { InspectTab } from 'app/features/inspector/types';

import { PanelInspectDrawer } from '../../../../inspect/PanelInspectDrawer';
import { getDashboardSceneFor } from '../../../../utils/utils';
import { QUERY_OPTIONS_SIDEBAR_ID, TIME_OPTION_PLACEHOLDER } from '../../constants';
import { trackQueryMenuAction, trackQueryOptionsToggle } from '../../tracking';
import {
  useDatasourceContext,
  usePanelContext,
  useQueryEditorUIContext,
  useQueryRunnerContext,
} from '../QueryEditorContext';
import { QueryOptionField } from '../types';

import { getHeaderSeparatorStyle } from './styles';

interface QueryOptionItem {
  id: QueryOptionField;
  label: string;
  value: string;
  isActive?: boolean;
  /** Unset pills can display a placeholder, so the name spells out whether the value is real. */
  accessibleName: string;
}

// React escapes attribute values itself; i18next escaping would turn values like "now/d" into "now&#x2F;d".
const noEscape = { escapeValue: false };

function getSetName(label: string, value: string) {
  return t('query-editor-next.query-options-bar.option-name.set', '{{label}} {{value}}', {
    label,
    value,
    interpolation: noEscape,
  });
}

function getDefaultName(label: string, value: string) {
  return t('query-editor-next.query-options-bar.option-name.default', '{{label}} {{value}}, default', {
    label,
    value,
    interpolation: noEscape,
  });
}

function getNotSetName(label: string) {
  return t('query-editor-next.query-options-bar.option-name.not-set', '{{label}}, not set', {
    label,
    interpolation: noEscape,
  });
}

export function QueryOptionsBar() {
  const styles = useStyles2(getStyles);

  const { queryOptions, cardType } = useQueryEditorUIContext();
  const { options, openSidebar, closeSidebar, isQueryOptionsOpen } = queryOptions;
  const { data } = useQueryRunnerContext();
  const { datasource } = useDatasourceContext();
  const { panel } = usePanelContext();

  const onOpenInspector = useCallback(() => {
    const dashboard = getDashboardSceneFor(panel);
    dashboard.showModal(new PanelInspectDrawer({ panelRef: panel.getRef(), currentTab: InspectTab.Query }));
    trackQueryMenuAction('open_inspector', cardType);
  }, [panel, cardType]);

  // Compute option items from actual query options
  // Items with isActive=true have non-default (user-set) values and are highlighted
  const items: QueryOptionItem[] = useMemo(() => {
    const realMaxDataPoints = data?.request?.maxDataPoints;
    const realInterval = data?.request?.interval;
    const minIntervalOnDs =
      datasource?.interval ?? t('query-editor-next.query-options-bar.placeholder.no-limit', 'No limit');

    const maxDataPointsLabel = t('query-editor-next.query-options-bar.label.max-data-points', 'Max data points');
    const minIntervalLabel = t('query-editor-next.query-options-bar.label.min-interval', 'Min interval');
    const intervalLabel = t('query-editor-next.query-options-bar.label.interval', 'Interval');
    const relativeTimeLabel = t('query-editor-next.query-options-bar.label.relative-time', 'Relative time');
    const timeShiftLabel = t('query-editor-next.query-options-bar.label.time-shift', 'Time shift');

    const intervalName = t(
      'query-editor-next.query-options-bar.option-name.interval-computed',
      '{{label}} {{value}}, computed',
      {
        label: intervalLabel,
        value: realInterval ?? t('query-editor-next.query-options-bar.interval-not-available', 'not available'),
        interpolation: noEscape,
      }
    );

    const maxDataPointsName =
      options.maxDataPoints != null
        ? getSetName(maxDataPointsLabel, String(options.maxDataPoints))
        : realMaxDataPoints != null
          ? getDefaultName(maxDataPointsLabel, String(realMaxDataPoints))
          : getNotSetName(maxDataPointsLabel);

    return [
      {
        id: QueryOptionField.maxDataPoints,
        label: maxDataPointsLabel,
        value: options.maxDataPoints != null ? String(options.maxDataPoints) : String(realMaxDataPoints ?? '-'),
        isActive: options.maxDataPoints != null,
        accessibleName: maxDataPointsName,
      },
      {
        id: QueryOptionField.minInterval,
        label: minIntervalLabel,
        value: options.minInterval ?? minIntervalOnDs,
        isActive: options.minInterval != null,
        accessibleName:
          options.minInterval != null
            ? getSetName(minIntervalLabel, options.minInterval)
            : getDefaultName(minIntervalLabel, minIntervalOnDs),
      },
      {
        id: QueryOptionField.interval,
        label: intervalLabel,
        value: realInterval ?? '-',
        isActive: false, // Interval is always computed, never user-set
        accessibleName: intervalName,
      },
      {
        id: QueryOptionField.relativeTime,
        label: relativeTimeLabel,
        value: options.timeRange?.from ?? TIME_OPTION_PLACEHOLDER,
        isActive: options.timeRange?.from != null,
        accessibleName:
          options.timeRange?.from != null
            ? getSetName(relativeTimeLabel, options.timeRange.from)
            : getNotSetName(relativeTimeLabel),
      },
      {
        id: QueryOptionField.timeShift,
        label: timeShiftLabel,
        value: options.timeRange?.shift ?? TIME_OPTION_PLACEHOLDER,
        isActive: options.timeRange?.shift != null,
        accessibleName:
          options.timeRange?.shift != null
            ? getSetName(timeShiftLabel, options.timeRange.shift)
            : getNotSetName(timeShiftLabel),
      },
    ];
  }, [options, data, datasource]);

  // The fade marks options clipped off the end, so it has to go once the list is scrolled to them.
  const listRef = useRef<HTMLUListElement | null>(null);
  const [measureRef, { width: listWidth }] = useMeasure<HTMLUListElement>();
  const setListRef = useCallback(
    (el: HTMLUListElement | null) => {
      listRef.current = el;
      if (el) {
        measureRef(el);
      }
    },
    [measureRef]
  );
  const [isClippedAtEnd, setIsClippedAtEnd] = useState(false);
  const updateClippedAtEnd = useCallback(() => {
    const list = listRef.current;
    setIsClippedAtEnd(list !== null && list.scrollLeft + list.clientWidth < list.scrollWidth - 1);
  }, []);
  useEffect(updateClippedAtEnd, [updateClippedAtEnd, listWidth, items]);

  const lastTriggerRef = useRef<HTMLElement | null>(null);
  const wasOpenRef = useRef(isQueryOptionsOpen);
  useEffect(() => {
    const wasOpen = wasOpenRef.current;
    wasOpenRef.current = isQueryOptionsOpen;
    if (!wasOpen || isQueryOptionsOpen) {
      return;
    }
    // Closing from inside the sidebar (e.g. Escape) leaves focus on the body, or on a sidebar element
    // that unmounts once the exit transition ends; either way focus would be lost.
    const active = document.activeElement;
    const sidebar = document.getElementById(QUERY_OPTIONS_SIDEBAR_ID);
    if (!active || active === document.body || sidebar?.contains(active)) {
      lastTriggerRef.current?.focus();
    }
  }, [isQueryOptionsOpen]);

  const handleItemClick = (event: React.MouseEvent<HTMLElement>, fieldId?: QueryOptionField) => {
    // Stop propagation to prevent ClickOutsideWrapper from immediately closing
    event.stopPropagation();
    lastTriggerRef.current = event.currentTarget;

    if (fieldId === QueryOptionField.interval) {
      // Interval is read-only, so there is no field to focus; the sidebar takes focus itself.
      trackQueryOptionsToggle(true);
      openSidebar();
    } else if (fieldId) {
      trackQueryOptionsToggle(true);
      openSidebar(fieldId);
    } else if (!isQueryOptionsOpen) {
      trackQueryOptionsToggle(true);
      // The sidebar is several Tab stops away from this button, so start keyboard users in its first field.
      openSidebar(QueryOptionField.maxDataPoints);
    } else {
      trackQueryOptionsToggle(false);
      closeSidebar();
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape' && isQueryOptionsOpen) {
      // Focus is still on a trigger here, so the global Escape binding would exit panel edit instead.
      event.stopPropagation();
      closeSidebar();
    }
  };

  return (
    // eslint-disable-next-line jsx-a11y/no-static-element-interactions -- only catches Escape bubbling up from the triggers
    <div className={styles.container} onKeyDown={handleKeyDown}>
      <div className={styles.queryOptionsWrapper}>
        <Button
          fill="text"
          size="sm"
          onClick={(e) => handleItemClick(e)}
          aria-label={t('query-editor-next.query-options-bar.query-options', 'Query options')}
          aria-expanded={isQueryOptionsOpen}
          aria-controls={isQueryOptionsOpen ? QUERY_OPTIONS_SIDEBAR_ID : undefined}
        >
          <Stack direction="row" alignItems="center" gap={0.5}>
            <Trans i18nKey="query-editor-next.query-options-bar.query-options">Query options</Trans>
            <Icon name="angle-down" className={cx(styles.chevron, { [styles.chevronOpen]: isQueryOptionsOpen })} />
          </Stack>
        </Button>
      </div>

      <ul
        ref={setListRef}
        className={cx(styles.itemsList, { [styles.itemsListClipped]: isClippedAtEnd })}
        onScroll={updateClippedAtEnd}
      >
        {items.map((item) => (
          <li key={item.id}>
            <Button
              fill="text"
              size="sm"
              className={styles.itemButton}
              onClick={(e) => handleItemClick(e, item.id)}
              aria-label={item.accessibleName}
            >
              {item.isActive && <span className={styles.activeIndicator} />}
              <span className={styles.label}>{item.label}</span>
              <span className={cx(styles.value, item.isActive && styles.valueActive)}>{item.value}</span>
            </Button>
          </li>
        ))}
      </ul>

      <div className={styles.actions}>
        <span className={styles.separator} />
        <Button
          fill="text"
          size="sm"
          icon="crosshair"
          variant="secondary"
          onClick={onOpenInspector}
          aria-label={t('query-editor-next.query-options-bar.query-inspector', 'Query inspector')}
        >
          <Trans i18nKey="query-editor-next.query-options-bar.inspect-queries">Inspect queries</Trans>
        </Button>
      </div>
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'flex-end',
      gap: theme.spacing(1),
      flex: 1,
      minWidth: 0,
    }),
    itemsList: css({
      display: 'flex',
      alignItems: 'center',
      position: 'relative',
      gap: theme.spacing(1),
      listStyle: 'none',
      margin: 0,
      // The fade sits over this padding, so it only covers pills once they overflow.
      padding: theme.spacing(0, 3, 0, 0),
      flex: '0 1 auto',
      minWidth: 0,
      // This list is the part of the options bar that gives way, so it absorbs every shortfall and
      // can reach zero width. Scrolling keeps the options it holds reachable — clipping them left no
      // way to get at them at all, which the fade already implied there was.
      overflowX: 'auto',
      overflowY: 'hidden',
      whiteSpace: 'nowrap',
      // A scrollbar inside the compact options bar would crowd it out. The list still scrolls by trackpad,
      // Shift+wheel and Tab, and every option it holds is also under "Query options".
      scrollbarWidth: 'none',
      '&::-webkit-scrollbar': {
        display: 'none',
      },
    }),
    // Fades the clipped edge. A mask tracks the scroll port, where an absolutely positioned overlay
    // would scroll away with the content it is meant to be fading.
    itemsListClipped: css({
      maskImage: `linear-gradient(to right, black calc(100% - ${theme.spacing(4)}), transparent)`,
    }),
    itemButton: css({
      // Override Button's default padding and add gap for children
      padding: theme.spacing(0, 0.5),

      '& > span': {
        display: 'flex',
        alignItems: 'center',
        gap: theme.spacing(0.5),
      },
    }),
    label: css({
      color: theme.colors.text.primary,
    }),
    value: css({
      color: theme.colors.text.secondary,
      fontSize: theme.typography.bodySmall.fontSize,
    }),
    valueActive: css({
      color: theme.colors.success.text,
    }),
    activeIndicator: css({
      width: 6,
      height: 6,
      borderRadius: theme.shape.radius.circle,
      backgroundColor: theme.colors.success.text,
      flexShrink: 0,
    }),
    chevron: css({
      [theme.transitions.handleMotion('no-preference')]: {
        transition: theme.transitions.create('transform', {
          duration: theme.transitions.duration.shorter,
          easing: theme.transitions.easing.easeInOut,
        }),
      },
    }),
    chevronOpen: css({
      transform: 'rotate(180deg)',
    }),
    queryOptionsWrapper: css({
      flexShrink: 0,
      display: 'flex',
      alignItems: 'center',
    }),
    actions: css({
      flexShrink: 0,
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
    }),
    separator: getHeaderSeparatorStyle(theme),
  };
}
