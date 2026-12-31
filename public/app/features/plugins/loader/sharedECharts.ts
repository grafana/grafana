import * as charts from 'echarts/charts';
import * as components from 'echarts/components';
import * as core from 'echarts/core';
import * as features from 'echarts/features';
import * as renderers from 'echarts/renderers';

import { defaultExtensions, defaultModules } from '@grafana/viz-renderer/echarts/defaults';
import { initializeECharts } from '@grafana/viz-renderer/runtime';

initializeECharts(core, defaultModules, defaultExtensions);

export const sharedECharts = { core, charts, components, features, renderers };
