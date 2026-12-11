import { css } from '@emotion/css';
import { useMemo } from 'react';
import { useMeasure } from 'react-use';

import {
  type FieldConfigSource,
  FieldMatcherID,
  FieldType,
  type GrafanaTheme2,
  type IconName,
  LoadingState,
  type PanelData,
  createDataFrame,
  dateTime,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { PanelRenderer } from '@grafana/runtime';
import { BarAlignment, GraphDrawStyle, LegendDisplayMode, StackingMode, TooltipDisplayMode } from '@grafana/schema';
import { Icon, LinkButton, PanelChrome, Text, useStyles2 } from '@grafana/ui';

import { RelaxedBadge } from './RelaxedBadge';
import { type PanelSeries } from './panelClient';
import { type PanelState } from './usePanelSeries';

const CHART_HEIGHT = 170;

export interface SeriesAppearance {
  /** A Grafana unit id such as `short` or `s`. */
  unit: string;
  /** Bars stack and count a missing point as zero. A line leaves a gap. */
  draw: 'bars' | 'line';
  /** Series names, bottom of the stack first. Series not named here follow in the order they came. */
  order?: string[];
  /** Series name to the label shown for it. */
  labels?: Record<string, string>;
  /** Series name to a theme color name such as `red`. */
  colors?: Record<string, string>;
}

export interface SeriesPanelProps {
  title: string;
  icon: IconName;
  subtitle: string;
  state: PanelState;
  appearance: SeriesAppearance;
  /** What the panel says when the datasource answered and holds nothing for the service. */
  emptyText: string;
  /** The header action, which opens the Drilldown app that shows the same signal. Without a URL there is none. */
  openLabel: string;
  openUrl?: string;
}

/**
 * One signal of a service: a titled panel with a time series, or the sentence that says why there is none. The
 * sentences keep the chart's height, so a card does not change size when its data arrives.
 */
export function SeriesPanel({
  title,
  icon,
  subtitle,
  state,
  appearance,
  emptyText,
  openLabel,
  openUrl,
}: SeriesPanelProps) {
  const styles = useStyles2(getStyles);

  return (
    <PanelChrome
      title={<PanelTitle icon={icon} title={title} state={state} />}
      subtitle={subtitle}
      loadingState={state.status === 'loading' ? LoadingState.Loading : undefined}
      statusMessage={state.status === 'error' || state.status === 'unknown' ? state.message : undefined}
      actions={
        openUrl ? (
          <LinkButton href={openUrl} size="sm" variant="secondary" fill="outline" icon={icon}>
            {openLabel}
          </LinkButton>
        ) : undefined
      }
    >
      {state.status === 'data' ? (
        <Chart series={state.series} appearance={appearance} />
      ) : (
        <div className={styles.message}>
          <Text color="secondary">{messageFor(state, emptyText)}</Text>
        </div>
      )}
    </PanelChrome>
  );
}

/** The panel title: its signal icon and name. */
export function PanelTitle({ icon, title, state }: { icon: IconName; title: string; state?: PanelState }) {
  const styles = useStyles2(getTitleStyles);

  return (
    <span className={styles.title}>
      <Icon name={icon} />
      {title}
      {state && <RelaxedBadge state={state} />}
    </span>
  );
}

/** The sentence a panel shows in place of a chart or a number. Empty for the states that show data or loading. */
export function messageFor(state: PanelState, emptyText: string): string {
  switch (state.status) {
    case 'empty':
      return emptyText;
    case 'not-configured':
      return t('drilldown.panel.not-configured', 'Not set up yet');
    case 'unknown':
    case 'error':
      return t('drilldown.panel.not-measured', 'Not measured');
    case 'loading':
    case 'data':
      return '';
  }
}

function Chart({ series, appearance }: { series: PanelSeries[]; appearance: SeriesAppearance }) {
  const [measureRef, { width }] = useMeasure<HTMLDivElement>();
  const data = useMemo(() => buildPanelData(series, appearance), [series, appearance]);
  const fieldConfig = useMemo(() => buildFieldConfig(series, appearance), [series, appearance]);
  // The panel reads its options by reference, so they keep one identity while the series stay the same.
  const options = useMemo(
    () => ({
      legend: { showLegend: true, displayMode: LegendDisplayMode.List, placement: 'bottom', calcs: [] },
      tooltip: { mode: TooltipDisplayMode.Multi },
    }),
    []
  );

  return (
    // The padding leaves room for the last time label, which the axis draws half beyond the plot.
    <div ref={measureRef} style={{ height: CHART_HEIGHT, paddingRight: 16 }}>
      {width > 0 && (
        <PanelRenderer
          title=""
          pluginId="timeseries"
          width={width}
          height={CHART_HEIGHT}
          data={data}
          options={options}
          fieldConfig={fieldConfig}
        />
      )}
    </div>
  );
}

function ordered(series: PanelSeries[], order: string[] = []): PanelSeries[] {
  const rank = (name: string) => (order.includes(name) ? order.indexOf(name) : order.length);
  return [...series].sort((a, b) => rank(a.name) - rank(b.name));
}

export function buildFieldConfig(
  series: PanelSeries[],
  { unit, draw, labels = {}, colors = {} }: SeriesAppearance
): FieldConfigSource {
  return {
    defaults: {
      unit,
      color: { mode: 'palette-classic' },
      custom:
        draw === 'bars'
          ? {
              drawStyle: GraphDrawStyle.Bars,
              barAlignment: BarAlignment.Center,
              barWidthFactor: 0.8,
              fillOpacity: 90,
              lineWidth: 0,
              stacking: { mode: StackingMode.Normal, group: 'A' },
            }
          : { drawStyle: GraphDrawStyle.Line, fillOpacity: 10, lineWidth: 2 },
    },
    overrides: series.flatMap(({ name }) =>
      colors[name]
        ? [
            {
              matcher: { id: FieldMatcherID.byName, options: labels[name] ?? name },
              properties: [{ id: 'color', value: { mode: 'fixed', fixedColor: colors[name] } }],
            },
          ]
        : []
    ),
  };
}

// The series share one time field. A bar count stacks, so a point a series lacks counts as zero there. A line has a
// gap at a point it lacks.
export function buildPanelData(series: PanelSeries[], { draw, order, labels = {} }: SeriesAppearance): PanelData {
  const sorted = ordered(series, order);
  const times = [...new Set(sorted.flatMap((one) => one.times).filter(Number.isFinite))].sort((a, b) => a - b);
  const missing = draw === 'bars' ? 0 : null;
  const frame = createDataFrame({
    fields: [
      { name: 'Time', type: FieldType.time, values: times },
      ...sorted.map((one) => {
        const byTime = new Map<number, number>(one.times.map((time, index) => [time, one.values[index]]));
        return {
          name: labels[one.name] ?? one.name,
          type: FieldType.number,
          values: times.map((time) => {
            const value = byTime.get(time);
            return value !== undefined && Number.isFinite(value) ? value : missing;
          }),
        };
      }),
    ],
  });
  const from = dateTime(times[0] ?? 0);
  const to = dateTime(times.at(-1) ?? 0);

  return { state: LoadingState.Done, series: [frame], timeRange: { from, to, raw: { from, to } } };
}

const getTitleStyles = (theme: GrafanaTheme2) => ({
  title: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(1),
  }),
});

const getStyles = () => ({
  message: css({
    height: CHART_HEIGHT,
  }),
});
