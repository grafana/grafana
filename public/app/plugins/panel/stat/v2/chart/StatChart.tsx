import { css } from '@emotion/css';
import { memo, useCallback, useMemo, useRef, useState } from 'react';

import { type FieldSparkline, type GrafanaTheme2, type TimeZone } from '@grafana/data';
import { Portal, UPlotChart, useStyles2, useTheme2, VizTooltipContainer } from '@grafana/ui';
import { getStackingGroups, preparePlotData2 } from '@grafana/ui/internal';

import { type ChartHover, getXLabels, prepareChartConfig } from './chartConfig';
import { prepareChartSource } from './prepareChart';

const LABEL_HEIGHT = 20;
// Two time labels need this much room side by side, or they overlap.
const MIN_LABELS_WIDTH = 120;

export interface StatChartProps {
  sparkline: FieldSparkline;
  width: number;
  height: number;
  /** Color of the line and the end dot. */
  color: string;
  areaColor: string;
  areaOpacity: number;
  showArea: boolean;
  showAxes: boolean;
  bleed?: boolean;
  timeZone?: TimeZone;
}

// A line or area with no box, background or border. It is a fixed size, so it never takes room from the
// label, stat or comparison.
export const StatChart = memo(
  ({
    sparkline,
    width,
    height,
    color,
    areaColor,
    areaOpacity,
    showArea,
    showAxes,
    bleed,
    timeZone,
  }: StatChartProps) => {
    const theme = useTheme2();
    const styles = useStyles2(getStyles);
    const [hover, setHover] = useState<ChartHover | null>(null);

    const source = useMemo(
      () => prepareChartSource(sparkline, { line: color, area: areaColor, areaOpacity }),
      [sparkline, color, areaColor, areaOpacity]
    );
    const data = useMemo(() => source && preparePlotData2(source.frame, getStackingGroups(source.frame)), [source]);

    const sourceRef = useRef(source);
    const publishSource = useCallback(() => {
      sourceRef.current = source;
    }, [source]);

    const unit = sparkline.y.config.unit;
    const config = useMemo(
      () =>
        prepareChartConfig({
          getSource: () => sourceRef.current!,
          unit,
          theme,
          showArea,
          showAxes,
          bleed,
          timeZone,
          onHover: setHover,
        }),
      [unit, theme, showArea, showAxes, bleed, timeZone]
    );

    const labels = useMemo(
      () => (showAxes && width >= MIN_LABELS_WIDTH ? getXLabels(sparkline, timeZone) : undefined),
      [showAxes, width, sparkline, timeZone]
    );
    const plotHeight = labels ? height - LABEL_HEIGHT : height;

    if (!data || width <= 0 || plotHeight <= 0) {
      return null;
    }

    return (
      <div className={styles.chart} data-testid="stat-chart">
        <UPlotChart data={data} config={config} width={width} height={plotHeight} beforeUpdate={publishSource} />
        {labels && (
          <div className={styles.labels} style={{ width, height: LABEL_HEIGHT }}>
            <span>{labels[0]}</span>
            <span>{labels[1]}</span>
          </div>
        )}
        {hover && (
          <Portal>
            <VizTooltipContainer position={{ x: hover.left, y: hover.top }} offset={{ x: 10, y: 10 }}>
              <div className={styles.tooltipValue}>{hover.display}</div>
              {hover.time && <div className={styles.tooltipTime}>{hover.time}</div>}
            </VizTooltipContainer>
          </Portal>
        )}
      </div>
    );
  }
);
StatChart.displayName = 'StatChart';

const getStyles = (theme: GrafanaTheme2) => ({
  chart: css({
    // The chart never has a box, background or border.
    background: 'none',
    border: 'none',
    boxShadow: 'none',
    lineHeight: 0,
  }),
  labels: css({
    display: 'flex',
    justifyContent: 'space-between',
    alignItems: 'flex-end',
    lineHeight: 1,
    fontSize: theme.typography.bodySmall.fontSize,
    color: theme.colors.text.secondary,
    whiteSpace: 'nowrap',
  }),
  tooltipValue: css({
    fontWeight: theme.typography.fontWeightMedium,
    padding: theme.spacing(0.5, 1, 0, 1),
  }),
  tooltipTime: css({
    color: theme.colors.text.secondary,
    fontSize: theme.typography.bodySmall.fontSize,
    padding: theme.spacing(0, 1, 0.5, 1),
  }),
});
