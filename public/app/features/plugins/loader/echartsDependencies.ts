import { once } from 'lodash';

import { type PanelPluginMeta, PluginSignatureStatus } from '@grafana/data';

import { SystemJS } from './systemjs';
import { buildImportMap } from './utils';

const SHARED_ECHARTS_PANEL_IDS = ['grafana-relations-panel', 'piechart', 'shared-echarts-test-panel'];

export const echartsDependencies = {
  'echarts/core': () => import('./sharedECharts').then(({ sharedECharts }) => sharedECharts.core),
  'echarts/charts': () => import('./sharedECharts').then(({ sharedECharts }) => sharedECharts.charts),
  'echarts/components': () => import('./sharedECharts').then(({ sharedECharts }) => sharedECharts.components),
  'echarts/features': () => import('./sharedECharts').then(({ sharedECharts }) => sharedECharts.features),
  'echarts/renderers': () => import('./sharedECharts').then(({ sharedECharts }) => sharedECharts.renderers),
};

const registerECharts = once(() => {
  SystemJS.addImportMap({ imports: buildImportMap(echartsDependencies) });
});

export function registerEChartsForPanel({ id, signature }: Pick<PanelPluginMeta, 'id' | 'signature'>) {
  // External replacements keep the core panel ID.
  if (signature && signature !== PluginSignatureStatus.internal && SHARED_ECHARTS_PANEL_IDS.includes(id)) {
    registerECharts();
  }
}
