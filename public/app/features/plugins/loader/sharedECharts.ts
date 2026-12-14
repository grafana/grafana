import * as charts from 'echarts/charts';
import * as components from 'echarts/components';
import * as core from 'echarts/core';
import * as features from 'echarts/features';
import * as renderers from 'echarts/renderers';

import { initializeECharts } from '@grafana/viz-ui';

initializeECharts(core);

export const sharedECharts = { core, charts, components, features, renderers };
