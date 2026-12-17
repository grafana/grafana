import { CustomVariable, SceneGridLayout, SceneVariableSet, VizPanel } from '@grafana/scenes';

import { DashboardScene } from '../scene/DashboardScene';
import { DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';

import { getViewPanelTitle } from './getViewPanelTitle';

function buildScene(viewPanel?: string) {
  return new DashboardScene({
    title: 'Ops',
    uid: 'dash-1',
    viewPanel,
    $variables: new SceneVariableSet({
      variables: [new CustomVariable({ name: 'host', query: 'web-1', value: 'web-1', text: 'web-1' })],
    }),
    body: new DefaultGridLayoutManager({
      grid: new SceneGridLayout({
        children: [
          new DashboardGridItem({
            body: new VizPanel({ title: 'CPU on $host', key: 'panel-1', pluginId: 'table' }),
          }),
          new DashboardGridItem({
            body: new VizPanel({ title: '', key: 'panel-2', pluginId: 'table' }),
          }),
        ],
      }),
    }),
  });
}

afterEach(() => {
  window.__grafanaSceneContext = undefined;
});

describe('getViewPanelTitle', () => {
  it('returns the interpolated title of the panel the dashboard on screen views', () => {
    window.__grafanaSceneContext = buildScene('panel-1');

    expect(getViewPanelTitle('dash-1')).toBe('CPU on web-1');
  });

  it('returns nothing for another dashboard, no viewed panel, an untitled panel or no scene', () => {
    expect(getViewPanelTitle('dash-1')).toBeUndefined();

    window.__grafanaSceneContext = buildScene('panel-1');
    expect(getViewPanelTitle('other')).toBeUndefined();

    window.__grafanaSceneContext = buildScene();
    expect(getViewPanelTitle('dash-1')).toBeUndefined();

    window.__grafanaSceneContext = buildScene('panel-2');
    expect(getViewPanelTitle('dash-1')).toBeUndefined();
  });
});
