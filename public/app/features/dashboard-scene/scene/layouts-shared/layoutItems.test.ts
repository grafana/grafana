import { CustomVariable, SceneGridLayout, SceneGridRow, SceneVariableSet, VizPanel } from '@grafana/scenes';

import { DashboardGridItem } from '../layout-default/DashboardGridItem';
import { RowRepeaterBehavior } from '../layout-default/RowRepeaterBehavior';

import { captureLayout, moveLayoutItem, removeLayoutItem } from './layoutItems';

describe('captureLayout', () => {
  it('restores the items still in the layout and leaves the one that moved to another grid', () => {
    const [moved, neighbour] = [buildItem('moved'), buildItem('neighbour')];
    const source = new SceneGridLayout({ children: [moved, neighbour] });
    const destination = new SceneGridLayout({ children: [] });
    const restoreLayout = captureLayout(source, moved);

    moveLayoutItem(moved, destination);
    moved.setState({ y: 4 });
    neighbour.setState({ y: 4 });
    restoreLayout();

    expect(getPositions(source)).toEqual(['neighbour: 0,0 8x8']);
    expect(getPositions(destination)).toEqual(['moved: 0,4 8x8']);
  });

  it('does not touch the items that are already in their place', () => {
    const [changed, neighbour] = [buildItem('changed'), buildItem('neighbour')];
    const grid = new SceneGridLayout({ children: [changed, neighbour] });
    const restoreLayout = captureLayout(grid, changed);
    const updatedItems: string[] = [];
    [changed, neighbour].forEach((item) => item.subscribeToState(({ key }) => updatedItems.push(key!)));

    changed.setState({ y: 4 });
    restoreLayout();

    expect(updatedItems).toEqual(['changed', 'changed']);
    expect(getPositions(grid)).toEqual(['changed: 0,0 8x8', 'neighbour: 0,0 8x8']);
  });

  it('puts back the changed item and the neighbours that it shifted, but not one that was resized since', () => {
    const [changed, shifted, resized] = [buildItem('changed'), buildItem('shifted'), buildItem('resized')];
    const grid = new SceneGridLayout({ children: [changed, shifted, resized] });
    const restoreLayout = captureLayout(grid, changed);

    shifted.setState({ y: 4 });
    [changed, resized].forEach((item) => item.setState({ x: 12, y: 4, width: 12, height: 6 }));
    restoreLayout();

    expect(getPositions(grid)).toEqual(['changed: 0,0 8x8', 'shifted: 0,0 8x8', 'resized: 12,4 12x6']);
  });

  it('closes a legacy row again that was opened in the meantime, so that nothing overlaps', () => {
    const [inRow, below] = [buildItem('in-row', 1), buildItem('below', 1)];
    const row = new SceneGridRow({ y: 0, isCollapsed: true, children: [inRow] });
    const grid = new SceneGridLayout({ children: [row, below] });
    const restoreLayout = captureLayout(grid, below);
    grid.toggleRow(row);
    expect([row.state.isCollapsed, below.state.y]).toEqual([false, 9]);

    restoreLayout();

    expect([row.state.isCollapsed, below.state.y]).toEqual([true, 1]);
  });

  describe('when a legacy row repeats', () => {
    it.each([
      { values: ['a', 'b'], expected: ['row@8', 'row-clone-1@17', 'below@26', 'below-clone-1@35'] },
      {
        values: ['a', 'b', 'c'],
        expected: ['row@8', 'row-clone-1@17', 'row-clone-2@26', 'below@35', 'below-clone-1@44'],
      },
    ])('puts the copies in their place that were made again for $values', ({ values, expected }) => {
      const { grid, above, server, repeater } = buildRepeatedRows();
      const restoreLayout = captureLayout(grid, above);

      removeLayoutItem(above);
      grid.adjustYPositions(0, -8);
      server.changeValueTo(values);
      repeater.performRepeat(true);
      restoreLayout();

      expect(grid.state.children.map(({ state }) => `${state.key}@${state.y}`)).toEqual(expected);
    });

    it('keeps the copies of another row that are still the same', () => {
      const { grid, above, repeater } = buildRepeatedRows();
      const copy = grid.state.children[4] as SceneGridRow;
      copy.setState({ isCollapsed: true });
      const restoreLayout = captureLayout(grid, above);

      grid.adjustYPositions(0, -8);
      repeater.performRepeat(true);
      restoreLayout();

      expect(grid.state.children[4] === copy).toBe(true);
      expect([copy.state.isCollapsed, copy.state.y]).toEqual([true, 35]);
    });
  });
});

function buildRepeatedRows() {
  const server = new CustomVariable({
    name: 'server',
    query: 'a,b,c',
    isMulti: true,
    value: ['a', 'b'],
    text: ['a', 'b'],
  });
  const repeaters = [0, 1].map(() => new RowRepeaterBehavior({ variableName: 'server' }));
  const [row, below] = ['row', 'below'].map((key, index) => {
    const y = 8 + index * 9;
    return new SceneGridRow({ key, y, children: [buildItem(`in-${key}`, y + 1)], $behaviors: [repeaters[index]] });
  });
  const above = buildItem('above');
  const grid = new SceneGridLayout({
    $variables: new SceneVariableSet({ variables: [server] }),
    children: [above, row, below],
  });
  repeaters.forEach((repeater) => repeater.performRepeat());

  return { grid, above, server, repeater: repeaters[0] };
}

function buildItem(key: string, y = 0) {
  return new DashboardGridItem({ key, body: new VizPanel({ pluginId: 'table' }), x: 0, y, width: 8, height: 8 });
}

function getPositions(grid: SceneGridLayout) {
  return grid.state.children.map(({ state }) => `${state.key}: ${state.x},${state.y} ${state.width}x${state.height}`);
}
