import { css } from '@emotion/css';
import { useMemo } from 'react';
import { useMeasure } from 'react-use';

import {
  type Field,
  type FieldConfig,
  FieldType,
  type GrafanaTheme2,
  type IconName,
  LoadingState,
} from '@grafana/data';
import { type GraphFieldConfig, LineInterpolation } from '@grafana/schema';
import { LinkButton, PanelChrome, Sparkline, Text, useStyles2, useTheme2 } from '@grafana/ui';

import { messageFor, PanelTitle } from './SeriesPanel';
import { type PanelState } from './usePanelSeries';

const SPARKLINE_HEIGHT = 40;

export type StatTone = 'neutral' | 'error';

export interface StatPanelProps {
  title: string;
  icon: IconName;
  /** What the number counts, under it. */
  caption: string;
  state: PanelState;
  /** Turns the latest value into the text of the number. */
  format: (value: number) => string;
  /** The color of the number and the line, chosen from the latest value. */
  tone?: (value: number) => StatTone;
  /** What the panel says when the datasource answered and holds nothing for the service. */
  emptyText: string;
  /** The accessible name of the arrow that opens the Drilldown app. Without a URL there is no arrow. */
  openLabel: string;
  openUrl?: string;
}

const neutral = (): StatTone => 'neutral';

/**
 * One signal of a service as a number and a trend: the latest value, what it counts, and a sparkline of the series.
 * When there is no number it says why, in the same space.
 */
export function StatPanel({
  title,
  icon,
  caption,
  state,
  format,
  tone = neutral,
  emptyText,
  openLabel,
  openUrl,
}: StatPanelProps) {
  const styles = useStyles2(getStyles);
  const series = state.status === 'data' ? state.series[0] : undefined;
  const latest = series?.values.at(-1);
  const error = latest !== undefined && tone(latest) === 'error';

  return (
    <PanelChrome
      title={<PanelTitle icon={icon} title={title} state={state} />}
      loadingState={state.status === 'loading' ? LoadingState.Loading : undefined}
      statusMessage={state.status === 'error' || state.status === 'unknown' ? state.message : undefined}
      actions={
        openUrl ? (
          <LinkButton
            href={openUrl}
            size="sm"
            variant="secondary"
            fill="text"
            icon="arrow-right"
            aria-label={openLabel}
          />
        ) : undefined
      }
    >
      <div className={styles.body}>
        {series && latest !== undefined ? (
          <>
            <div className={styles.figure}>
              <Text element="p" variant="h2" color={error ? 'error' : 'primary'}>
                {format(latest)}
              </Text>
              <Text variant="bodySmall" color="secondary">
                {caption}
              </Text>
            </div>
            <div className={styles.line}>
              <StatSparkline values={series.values} color={error ? 'red' : 'blue'} />
            </div>
          </>
        ) : (
          <Text color="secondary">{messageFor(state, emptyText)}</Text>
        )}
      </div>
    </PanelChrome>
  );
}

type SparkColor = 'blue' | 'red';

// Module-level so Sparkline, which is memoized, sees a stable config across renders.
const CONFIGS: Record<SparkColor, FieldConfig<GraphFieldConfig>> = {
  blue: sparkConfig('blue'),
  red: sparkConfig('red'),
};

function sparkConfig(color: SparkColor): FieldConfig<GraphFieldConfig> {
  return {
    color: { mode: 'fixed', fixedColor: color },
    custom: { lineWidth: 1.5, fillOpacity: 15, lineInterpolation: LineInterpolation.Linear },
  };
}

function StatSparkline({ values, color }: { values: number[]; color: SparkColor }) {
  const theme = useTheme2();
  // A bare flex child gives the sparkline a width of 0, and uPlot throws at that width.
  const [measureRef, { width }] = useMeasure<HTMLDivElement>();
  const sparkline = useMemo(() => toSparkline(values), [values]);

  return (
    <div ref={measureRef} style={{ height: SPARKLINE_HEIGHT }}>
      {width > 0 && (
        <Sparkline
          width={width}
          height={SPARKLINE_HEIGHT}
          sparkline={sparkline}
          config={CONFIGS[color]}
          theme={theme}
        />
      )}
    </div>
  );
}

// The line starts at zero, so a small change in a small number does not fill the height.
export function toSparkline(values: number[]) {
  const y: Field = { name: 'value', type: FieldType.number, values, config: {} };
  const max = Math.max(0, ...values) || 1;
  return { y: { ...y, state: { range: { min: 0, max, delta: max } } } };
}

const getStyles = (theme: GrafanaTheme2) => ({
  body: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: theme.spacing(2),
    minHeight: theme.spacing(8),
  }),
  figure: css({
    display: 'flex',
    flexDirection: 'column',
    minWidth: 0,
    '& p': { margin: 0 },
  }),
  line: css({
    flex: 1,
    minWidth: theme.spacing(8),
  }),
});
