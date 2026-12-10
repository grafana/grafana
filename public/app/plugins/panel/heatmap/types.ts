import { AxisPlacement, HeatmapCellLayout } from '@grafana/schema';

import { defaultOptions as defaultOptionsGen, HeatmapColorMode, HeatmapColorScale, type Options } from './panelcfg.gen';

export const defaultOptions: Options = {
  ...defaultOptionsGen,
  exemplars: defaultOptionsGen.exemplars!,
  legend: defaultOptionsGen.legend!,
  showValue: defaultOptionsGen.showValue!,
  tooltip: defaultOptionsGen.tooltip!,
  color: { ...defaultOptionsGen.color!, mode: HeatmapColorMode.Scheme, scale: HeatmapColorScale.Exponential },
  yAxis: { ...defaultOptionsGen.yAxis, axisPlacement: AxisPlacement.Left },
  rowsFrame: { ...defaultOptionsGen.rowsFrame, layout: HeatmapCellLayout.auto },
};
