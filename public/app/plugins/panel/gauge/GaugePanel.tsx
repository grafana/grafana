import { css } from '@emotion/css';
import { useMemo, type JSX } from 'react';

import {
  type DisplayValueAlignmentFactors,
  type FieldDisplay,
  getDisplayProcessor,
  getDisplayValueAlignmentFactors,
  getFieldDisplayValues,
  type PanelNotice,
  type PanelProps,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { PanelDataErrorView } from '@grafana/runtime';
import {
  DataLinksContextMenu,
  useStyles2,
  useTheme2,
  VizRepeater,
  type VizRepeaterRenderValueProps,
} from '@grafana/ui';
import { type DataLinksContextMenuApi } from '@grafana/ui/internal';
import { usePanelNotices } from '@grafana/ui/unstable';

import { RadialGauge } from './RadialGauge/RadialGauge';
import { type Options } from './panelcfg.gen';

export function GaugePanel({
  id,
  height,
  width,
  data,
  renderCounter,
  options,
  replaceVariables,
  fieldConfig,
  timeZone,
}: PanelProps<Options>) {
  const theme = useTheme2();
  const values: FieldDisplay[] = useMemo(() => {
    // TODO: this is carried over from v1, but it really ought to live somewhere inside of the data processing pipeline.
    // Without this, gauges which have percentage units and percentage thresholds will not automatically select a 0-100% min max
    // and their colors will potentially be wrong.
    const series = data.series.map((frame) => ({
      ...frame,
      fields: frame.fields.map((field) => {
        const { unit } = field.config;
        if (unit !== 'percent' && unit !== 'percentunit') {
          return field;
        }

        const min = field.config.min ?? 0;
        const max = field.config.max ?? (unit === 'percent' ? 100 : 1);
        // Keep the gauge's percentage bounds when the display code recalculates reducer ranges.
        const gaugeField = {
          ...field,
          config: { ...field.config, min, max },
          state: { ...field.state, range: { min, max, delta: max - min } },
        };
        gaugeField.display = getDisplayProcessor({ field: gaugeField, theme });

        return gaugeField;
      }),
    }));

    return getFieldDisplayValues({
      fieldConfig,
      reduceOptions: options.reduceOptions,
      replaceVariables,
      theme,
      data: series,
      sparkline: options.sparkline,
      timeZone,
    });
  }, [data, fieldConfig, options.reduceOptions, options.sparkline, replaceVariables, timeZone, theme]);

  const rawNeutral = typeof options.neutral === 'string' ? replaceVariables(options.neutral).trim() : options.neutral;
  const numeric = rawNeutral == null || rawNeutral === '' ? undefined : Number(rawNeutral);
  const neutral = Number.isFinite(numeric) ? numeric : undefined;
  const invalidNeutral = numeric !== undefined && neutral === undefined;
  const notices = useMemo<PanelNotice[]>(() => {
    if (!invalidNeutral) {
      return [];
    }

    return [
      {
        id: 'invalid-neutral',
        severity: 'warning',
        text: t('gauge.invalid-neutral', 'Neutral value must be a single finite number. Using the gauge minimum.'),
      },
    ];
  }, [invalidNeutral]);
  const panelNotices = usePanelNotices(notices);
  const renderValue = useMemo(() => renderValueFactory({ ...options, neutral }), [options, neutral]);

  if (values[0]?.display?.text === 'No data') {
    return <PanelDataErrorView panelId={id} fieldConfig={fieldConfig} data={data} needsNumberField />;
  }

  const inlineNotice = !panelNotices && notices[0];
  const warningHeight = inlineNotice ? Math.min(24, height) : 0;
  const chartHeight = height - warningHeight;

  return (
    <div style={{ width, height, overflow: 'hidden' }}>
      {inlineNotice && (
        <div
          role="alert"
          title={inlineNotice.text}
          style={{
            height: warningHeight,
            lineHeight: `${warningHeight}px`,
            whiteSpace: 'nowrap',
            overflow: 'hidden',
            textOverflow: 'ellipsis',
          }}
        >
          {inlineNotice.text}
        </div>
      )}
      {chartHeight > 0 && (
        <div style={{ height: chartHeight }}>
          <VizRepeater
            getValues={() => values}
            renderValue={renderValue}
            width={width}
            height={chartHeight}
            source={data}
            autoGrid={true}
            itemSpacing={16}
            renderCounter={renderCounter}
            orientation={options.orientation}
            minVizHeight={options.sizing === 'auto' ? 0 : options.minVizHeight}
            minVizWidth={options.sizing === 'auto' ? 0 : options.minVizWidth}
            getAlignmentFactors={getDisplayValueAlignmentFactors}
          />
        </div>
      )}
    </div>
  );
}

const renderValueFactory = (options: Omit<Options, 'neutral'> & { neutral?: number }) => {
  const renderRadialGauge = (
    {
      width,
      height,
      value,
      alignmentFactors,
      count,
    }: VizRepeaterRenderValueProps<FieldDisplay, DisplayValueAlignmentFactors>,
    menuProps?: DataLinksContextMenuApi
  ): JSX.Element => {
    let el = (
      <RadialGauge
        alignmentFactors={alignmentFactors}
        barWidthFactor={options.barWidthFactor}
        endpointMarker={options.endpointMarker !== 'none' ? options.endpointMarker : undefined}
        glowBar={options.effects?.barGlow}
        glowCenter={options.effects?.centerGlow}
        gradient={options.effects?.gradient}
        height={height}
        nameManualFontSize={options.text?.titleSize}
        neutral={options.neutral}
        roundedBars={options.barShape === 'rounded'}
        segmentCount={options.segmentCount}
        segmentSpacing={options.segmentSpacing}
        shape={options.shape}
        showScaleLabels={options.showThresholdLabels}
        textMode={options.textMode}
        thresholdsBar={options.showThresholdMarkers}
        valueManualFontSize={options.text?.valueSize}
        values={[value]}
        vizCount={count}
        width={width}
      />
    );
    if (menuProps?.openMenu) {
      el = <DataLinkMenuWrapper openMenu={menuProps.openMenu}>{el}</DataLinkMenuWrapper>;
    }
    return el;
  };

  const renderValue = (
    valueProps: VizRepeaterRenderValueProps<FieldDisplay, DisplayValueAlignmentFactors>
  ): JSX.Element => {
    const { value } = valueProps;
    const { getLinks, hasLinks } = value;

    if (hasLinks && getLinks) {
      return (
        <DataLinksContextMenu links={getLinks} style={{ flexGrow: 1 }}>
          {(api) => renderRadialGauge(valueProps, api)}
        </DataLinksContextMenu>
      );
    }

    return renderRadialGauge(valueProps);
  };

  return renderValue;
};

function DataLinkMenuWrapper({
  children,
  openMenu,
}: {
  children: React.ReactNode;
  openMenu: DataLinksContextMenuApi['openMenu'];
}) {
  const styles = useStyles2(getDataLinkMenuWrapperStyles);
  return (
    <button
      className={styles}
      onClick={openMenu}
      aria-label={t('gauge.data-links-actions-menu', 'Open data links and actions menu')}
    >
      {children}
    </button>
  );
}

const getDataLinkMenuWrapperStyles = () =>
  css({
    cursor: 'context-menu',
    background: 'none',
    border: 'none',
  });
