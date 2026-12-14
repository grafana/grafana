import { css } from '@emotion/css';
import { useAsync } from 'react-use';

import { formattedValueToString, type GrafanaTheme2, getValueFormat } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getDataSourceInstanceSettings } from '@grafana/runtime';
import { useStyles2 } from '@grafana/ui';

import { buildServiceLink, type LinkOptions, type SignalApp } from '../services/serviceLinks';
import { type ServiceTargets } from '../telemetry/useSignalTargets';

import { SeriesPanel } from './SeriesPanel';
import { StatPanel } from './StatPanel';
import { LOG_PANEL_LEVEL } from './panelQueries';
import { selectorText } from './selectorText';
import { type PanelState, type PanelStates } from './usePanelSeries';

export interface ServicePanelsProps {
  targets: ServiceTargets;
  states: PanelStates;
}

type Target = ServiceTargets['log'] | ServiceTargets['metric'];

// A value from a datasource can hold a slash or a quote. React escapes text when it draws it, so the sentence keeps
// the value as it is.
const RAW = { interpolation: { escapeValue: false } };

// A signal opens its drilldown app once the service has a target for it. A target that is not resolved has nothing
// to open the app on. The app opens on the selector that found the data, because the config's own selector can be
// the one that found nothing, such as a span.service_name that the spans do not carry, and the app would show none.
function linkTo(app: SignalApp, target: Target, state: PanelState, options?: LinkOptions): string | undefined {
  if (target.status !== 'resolved') {
    return undefined;
  }
  const alternatives = 'alternatives' in target ? (target.alternatives ?? []) : [];
  const matched =
    state.status === 'data' && state.selector !== undefined
      ? alternatives.find((filters) => selectorText(filters) === state.selector)
      : undefined;
  return buildServiceLink(app, matched ? { ...target, filters: matched } : target, options);
}

// What the panel asked its datasource for, so an empty panel says which selectors found nothing. A panel that tried
// several names all of them, and one that was not asked says the selector its target holds.
function selectorOf(target: Target, state: PanelState): string | undefined {
  if (state.status === 'empty' && state.tried && state.tried.length > 0) {
    return state.tried.join(' or ');
  }
  return target.status === 'resolved' && target.filters.length > 0 ? selectorText(target.filters) : undefined;
}

// A number tile needs about 190px for its title, figure and sparkline. Three columns of 2fr, 1fr and 1fr give a tile a
// quarter of the card, so the card needs about 800px, and two equal columns need about 420px.
const CARD_TWO_COLUMNS = 800;
const CARD_ONE_COLUMN = 420;

const NO_NAMES: ReadonlyMap<string, string> = new Map();

// The names the user knows the data sources by. Until they load, and for a uid the data source service does not
// know, the uid stands in for the name.
function useDataSourceNames(targets: ServiceTargets): ReadonlyMap<string, string> {
  const uids = [targets.trace, targets.metric, targets.log, targets.profile].flatMap((target) =>
    target.status === 'resolved' ? [target.datasourceUid] : []
  );
  const key = uids.join('\n');
  const names = useAsync(async () => {
    const loaded = await Promise.all(
      (key === '' ? [] : key.split('\n')).map(
        async (uid) => [uid, (await getDataSourceInstanceSettings(uid))?.name] as const
      )
    );
    return new Map(loaded.flatMap(([uid, name]) => (name === undefined ? [] : [[uid, name] as const])));
  }, [key]);
  return names.value ?? NO_NAMES;
}

function sourceOf(target: Target, names: ReadonlyMap<string, string>): string | undefined {
  return target.status === 'resolved' ? (names.get(target.datasourceUid) ?? target.datasourceUid) : undefined;
}

// An empty panel says where it looked, because a data source chosen on the page can hold none of the service.
function tracesEmptyText(selector: string | undefined, source: string | undefined): string {
  if (source === undefined) {
    return selector
      ? t('drilldown.panels.traces-empty-for', 'No spans match {{selector}} in this time range', { selector, ...RAW })
      : t('drilldown.panels.traces-empty', 'No spans in this time range');
  }
  return selector
    ? t(
        'drilldown.panels.traces-empty-for-source',
        'No spans match {{selector}} in the {{source}} data source in this time range',
        { selector, source, ...RAW }
      )
    : t('drilldown.panels.traces-empty-source', 'No spans in the {{source}} data source in this time range', {
        source,
        ...RAW,
      });
}

function metricsEmptyText(selector: string | undefined, source: string | undefined): string {
  if (source === undefined) {
    return selector
      ? t('drilldown.panels.metrics-empty-for', 'No latency series match {{selector}} in this time range', {
          selector,
          ...RAW,
        })
      : t('drilldown.panels.metrics-empty', 'No latency recorded in this time range');
  }
  return selector
    ? t(
        'drilldown.panels.metrics-empty-for-source',
        'No latency series match {{selector}} in the {{source}} data source in this time range',
        { selector, source, ...RAW }
      )
    : t(
        'drilldown.panels.metrics-empty-source',
        'No latency recorded in the {{source}} data source in this time range',
        { source, ...RAW }
      );
}

function logsEmptyText(selector: string | undefined, source: string | undefined): string {
  if (source === undefined) {
    return selector
      ? t('drilldown.panels.logs-empty-for', 'No log lines match {{selector}} in this time range', {
          selector,
          ...RAW,
        })
      : t('drilldown.panels.logs-empty', 'No log lines in this time range');
  }
  return selector
    ? t(
        'drilldown.panels.logs-empty-for-source',
        'No log lines match {{selector}} in the {{source}} data source in this time range',
        { selector, source, ...RAW }
      )
    : t('drilldown.panels.logs-empty-source', 'No log lines in the {{source}} data source in this time range', {
        source,
        ...RAW,
      });
}

function profilesEmptyText(selector: string | undefined, source: string | undefined): string {
  if (source === undefined) {
    return selector
      ? t('drilldown.panels.profiles-empty-for', 'No CPU profiles match {{selector}} in this time range', {
          selector,
          ...RAW,
        })
      : t('drilldown.panels.profiles-empty', 'No CPU profiles in this time range');
  }
  return selector
    ? t(
        'drilldown.panels.profiles-empty-for-source',
        'No CPU profiles match {{selector}} in the {{source}} data source in this time range',
        { selector, source, ...RAW }
      )
    : t('drilldown.panels.profiles-empty-source', 'No CPU profiles in the {{source}} data source in this time range', {
        source,
        ...RAW,
      });
}

const format = (unit: string) => (value: number) => formattedValueToString(getValueFormat(unit)(value));

// CPU cores to two decimals, without a trailing zero.
const formatCores = (value: number) => String(Number(value.toFixed(2)));

/**
 * The four signals of a service. Traces is a chart that stands on the left over two rows. Metrics and logs are
 * number tiles beside it, and profiles is a number tile under them. Each links to its drilldown app.
 */
export function ServicePanels({ targets, states }: ServicePanelsProps) {
  const styles = useStyles2(getStyles);
  const names = useDataSourceNames(targets);
  const traces = selectorOf(targets.trace, states.traces);
  const metrics = selectorOf(targets.metric, states.metrics);
  const logs = selectorOf(targets.log, states.logs);
  const profiles = selectorOf(targets.profile, states.profiles);

  return (
    <div className={styles.container}>
      <div className={styles.grid}>
        <div className={styles.traces}>
          <SeriesPanel
            title={t('drilldown.panels.traces-title', 'Traces')}
            icon="gf-traces"
            subtitle={t('drilldown.panels.traces-subtitle', 'Spans per minute by status')}
            state={states.traces}
            appearance={{
              unit: 'short',
              draw: 'bars',
              order: ['ok', 'error'],
              labels: { ok: t('drilldown.panels.traces-ok', 'OK'), error: t('drilldown.panels.traces-error', 'Error') },
              colors: { ok: 'blue', error: 'red' },
            }}
            emptyText={tracesEmptyText(traces, sourceOf(targets.trace, names))}
            openLabel={t('drilldown.panels.traces-open', 'View traces')}
            openUrl={linkTo('traces', targets.trace, states.traces)}
          />
        </div>
        <StatPanel
          title={t('drilldown.panels.metrics-title', 'Metrics')}
          icon="chart-line"
          caption={t('drilldown.panels.metrics-caption', 'p95 latency')}
          state={states.metrics}
          format={format('s')}
          emptyText={metricsEmptyText(metrics, sourceOf(targets.metric, names))}
          openLabel={t('drilldown.panels.metrics-open', 'View metrics')}
          openUrl={linkTo('metrics', targets.metric, states.metrics)}
        />
        <StatPanel
          title={t('drilldown.panels.logs-title', 'Logs')}
          icon="gf-logs"
          caption={t('drilldown.panels.logs-caption', 'Error lines per minute')}
          state={states.logs}
          format={format('short')}
          tone={(value) => (value > 0 ? 'error' : 'neutral')}
          emptyText={logsEmptyText(logs, sourceOf(targets.log, names))}
          openLabel={t('drilldown.panels.logs-open', 'View logs')}
          openUrl={linkTo('logs', targets.log, states.logs, { level: LOG_PANEL_LEVEL })}
        />
        <div className={styles.profiles}>
          <StatPanel
            title={t('drilldown.panels.profiles-title', 'Profiles')}
            icon="fire"
            caption={t('drilldown.panels.profiles-caption', 'CPU cores')}
            state={states.profiles}
            format={formatCores}
            emptyText={profilesEmptyText(profiles, sourceOf(targets.profile, names))}
            openLabel={t('drilldown.panels.profiles-open', 'View profiles')}
            openUrl={linkTo('profiles', targets.profile, states.profiles)}
          />
        </div>
      </div>
    </div>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    // The grid follows the width of the card and not the window, because the card is narrower than the window
    // whenever the menu is docked or the page sits beside other content.
    container: css({ containerType: 'inline-size' }),
    grid: css({
      display: 'grid',
      gap: theme.spacing(2),
      gridTemplateColumns: 'minmax(0, 2fr) repeat(2, minmax(0, 1fr))',
      [theme.breakpoints.container.down(CARD_TWO_COLUMNS)]: {
        gridTemplateColumns: 'repeat(2, minmax(0, 1fr))',
      },
      [theme.breakpoints.container.down(CARD_ONE_COLUMN)]: {
        gridTemplateColumns: 'minmax(0, 1fr)',
      },
    }),
    // Traces stands over the two rows of number tiles. On a narrower page it takes a row of its own.
    traces: css({
      gridRow: 'span 2',
      minWidth: 0,
      [theme.breakpoints.container.down(CARD_TWO_COLUMNS)]: {
        gridColumn: '1 / -1',
        gridRow: 'auto',
      },
    }),
    // Profiles fills the second row beside traces, so the grid has no gap where a fourth tile would go.
    profiles: css({
      gridColumn: 'span 2',
      minWidth: 0,
      [theme.breakpoints.container.down(CARD_ONE_COLUMN)]: {
        gridColumn: 'auto',
      },
    }),
  };
}
