import { css } from '@emotion/css';
import { useContext, useEffect, useMemo, useRef } from 'react';

import { dateTimeFormat, type GrafanaTheme2, locationUtil, LogLevel, PluginExtensionPoints } from '@grafana/data';
import { t } from '@grafana/i18n';
import { usePluginLinks } from '@grafana/runtime';
import { type TimeZone } from '@grafana/schema';
import { LinkButton, Stack, Text, useStyles2 } from '@grafana/ui';
import { LOGS_DRILLDOWN_APP_ID } from 'app/core/appPluginIds';
import { logLevelToDisplayLevel } from 'app/features/logs/components/panel/processing';

import { getRelatedLogsLabel, isErrorLogLevel, RelatedLogsContext } from '../../../relatedLogs';
import { type TraceSpan } from '../../types/trace';

type Props = {
  span: TraceSpan;
  timeZone: TimeZone;
  setRedrawListView: (redraw: {}) => void;
};

export function RelatedLogs({ span, timeZone, setRedrawListView }: Props) {
  const relatedLogs = useContext(RelatedLogsContext);
  const styles = useStyles2(getStyles);
  const entry = relatedLogs?.spans.get(span.spanID);
  const context = useMemo(() => {
    const query = entry && relatedLogs?.getSpanQuery(span, entry.refId);
    return query && relatedLogs ? { targets: [query], timeRange: relatedLogs.timeRange.raw, timeZone } : undefined;
  }, [entry, relatedLogs, span, timeZone]);
  const { links } = usePluginLinks({
    extensionPointId: PluginExtensionPoints.ExploreToolbarAction,
    context,
    limitPerPlugin: 1,
  });
  const drilldownPath = context ? links.find((link) => link.pluginId === LOGS_DRILLDOWN_APP_ID)?.path : undefined;
  const hadDrilldownPath = useRef(Boolean(drilldownPath));

  useEffect(() => {
    if (hadDrilldownPath.current !== Boolean(drilldownPath)) {
      hadDrilldownPath.current = Boolean(drilldownPath);
      setRedrawListView({});
    }
  }, [drilldownPath, setRedrawListView]);

  if (!relatedLogs) {
    return null;
  }

  let message: string | undefined;
  if (relatedLogs.status === 'loading') {
    message = t('explore.related-logs.loading', 'Loading related logs...');
  } else if (relatedLogs.status === 'error') {
    message = t('explore.related-logs.error', 'Could not load related logs.');
  } else if (!entry) {
    message = relatedLogs.incomplete.has(span.spanID)
      ? t(
          'explore.related-logs.incomplete',
          'No related logs found for this span, but some logs could not be loaded or linked to a span.'
        )
      : t('explore.related-logs.empty', 'No related logs found for this span.');
  } else if (entry.partial || entry.rows.length < entry.count) {
    message = t('explore.related-logs.preview', 'Showing {{shown}} of {{total}} related logs.', {
      shown: entry.rows.length,
      total: entry.partial ? `${entry.count}+` : entry.count,
    });
  }

  return (
    <Stack direction="column" alignItems="flex-start" gap={0.5}>
      <Stack gap={1}>
        <Text weight="bold">{t('explore.related-logs.title', 'Related logs')}</Text>
        {entry && <Text color={entry.errorCount > 0 ? 'error' : 'secondary'}>{getRelatedLogsLabel(entry)}</Text>}
      </Stack>
      {entry && (
        <ul className={styles.list} aria-label={t('explore.related-logs.title', 'Related logs')}>
          {entry.rows.map((row) => (
            <li key={row.key} className={styles.row}>
              <Text color="secondary">{dateTimeFormat(row.timeMs, { timeZone, format: 'HH:mm:ss.SSS' })}</Text>
              <Text
                weight="bold"
                color={isErrorLogLevel(row.level) ? 'error' : row.level === LogLevel.warning ? 'warning' : 'secondary'}
              >
                {logLevelToDisplayLevel(row.level).toUpperCase()}
              </Text>
              <span className={styles.message}>{row.message}</span>
            </li>
          ))}
        </ul>
      )}
      {message && <Text color="secondary">{message}</Text>}
      {drilldownPath && (
        <LinkButton
          size="sm"
          variant="secondary"
          fill="outline"
          icon="external-link-alt"
          href={locationUtil.assureBaseUrl(drilldownPath)}
          target="_blank"
        >
          {t('explore.related-logs.open-in-logs-drilldown', 'Open in Logs Drilldown')}
        </LinkButton>
      )}
    </Stack>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  list: css({
    listStyle: 'none',
    margin: 0,
    maxHeight: 240,
    overflowY: 'auto',
    padding: 0,
    width: '100%',
  }),
  row: css({
    borderBottom: `1px solid ${theme.colors.border.weak}`,
    display: 'grid',
    gap: theme.spacing(1),
    gridTemplateColumns: 'auto 3.5em minmax(0, 1fr)',
    padding: theme.spacing(0.25, 0),
  }),
  message: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    whiteSpace: 'pre-wrap',
    wordBreak: 'break-word',
  }),
});
