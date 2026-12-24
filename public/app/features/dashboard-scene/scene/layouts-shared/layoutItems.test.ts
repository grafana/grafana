import { SceneGridLayout, SceneGridRow, VizPanel } from '@grafana/scenes';

import { DashboardGridItem } from '../layout-default/DashboardGridItem';

import { captureLayout, moveLayoutItem } from './layoutItems';

describe('captureLayout', () => {
  it('restores the items still in the layout and leaves the one that moved to another grid', () => {
    const [moved, neighbour] = ['moved', 'neighbour'].map(
      (key) => new DashboardGridItem({ key, body: new VizPanel({ pluginId: 'table' }), x: 0, y: 0 })
    );
    const source = new SceneGridLayout({ children: [moved, neighbour] });
    const destination = new SceneGridLayout({ children: [] });
    const restoreLayout = captureLayout(source);

    moveLayoutItem(moved, destination);
    moved.setState({ x: 12 });
    neighbour.setState({ x: 12 });
    restoreLayout();

    expect(getPositions(source)).toEqual([['neighbour', 0]]);
    expect(getPositions(destination)).toEqual([['moved', 12]]);
  });

  it('closes a legacy row again that was opened in the meantime, so that nothing overlaps', () => {
    const [inRow, below] = [1, 1].map(
      (y) => new DashboardGridItem({ body: new VizPanel({ pluginId: 'table' }), y, height: 8 })
    );
    const row = new SceneGridRow({ y: 0, isCollapsed: true, children: [inRow] });
    const grid = new SceneGridLayout({ children: [row, below] });
    const restoreLayout = captureLayout(grid);
    grid.toggleRow(row);
    expect([row.state.isCollapsed, below.state.y]).toEqual([false, 9]);

    restoreLayout();

    expect([row.state.isCollapsed, below.state.y]).toEqual([true, 1]);
  });
});

function getPositions(grid: SceneGridLayout) {
  return grid.state.children.map(({ state }) => [state.key, state.x]);
}
