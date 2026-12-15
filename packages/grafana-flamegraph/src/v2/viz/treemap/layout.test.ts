import { type LevelItem } from '../../../FlameGraph/dataTransform';

import { type Rect, layoutTreemap, squarify } from './layout';

function node(value: number, children: LevelItem[] = []): LevelItem {
  return { start: 0, value, itemIndexes: [0], children, level: 0 };
}

const RECT: Rect = { x: 0, y: 0, width: 600, height: 400 };
const options = { minSubdivideSize: 50 };

function within(rect: Rect, outer: Rect): boolean {
  return (
    rect.x >= outer.x - 0.01 &&
    rect.y >= outer.y - 0.01 &&
    rect.x + rect.width <= outer.x + outer.width + 0.01 &&
    rect.y + rect.height <= outer.y + outer.height + 0.01
  );
}

describe('squarify', () => {
  it('fills the rectangle with areas proportional to value', () => {
    const cells = squarify([node(50), node(30), node(20)], RECT);

    expect(cells).toHaveLength(3);

    const totalCellArea = cells.reduce((s, c) => s + c.rect.width * c.rect.height, 0);
    expect(totalCellArea).toBeCloseTo(RECT.width * RECT.height, 0);

    for (const c of cells) {
      expect(within(c.rect, RECT)).toBe(true);
    }

    const area = (v: number) => {
      const c = cells.find((cell) => cell.item.value === v)!;
      return c.rect.width * c.rect.height;
    };
    expect(area(50) / area(20)).toBeCloseTo(2.5, 1);
  });

  it('returns nothing for empty or zero-value input', () => {
    expect(squarify([], RECT)).toHaveLength(0);
    expect(squarify([node(0), node(0)], RECT)).toHaveLength(0);
  });
});

describe('layoutTreemap', () => {
  it('emits the drill root first and subdivides its children to the leaves', () => {
    const root = node(100, [node(70, [node(40), node(30)]), node(30)]);
    const cells = layoutTreemap(root, RECT, options);

    expect(cells[0].item).toBe(root);
    expect(cells[0].subdivided).toBe(true);
    expect(cells.some((c) => c.item.value === 40 && !c.subdivided)).toBe(true);

    for (const c of cells) {
      expect(within(c.rect, RECT)).toBe(true);
    }
  });

  it('collapses single-child pass-through chains to the first branch', () => {
    const a = node(50);
    const b = node(40);
    const branch = node(100, [a, b]);
    const root = node(100, [node(100, [branch])]); // root -> pass-through -> branch

    const cells = layoutTreemap(root, RECT, options);

    expect(cells[0].item).toBe(branch);
    expect(cells.some((c) => c.item === a)).toBe(true);
    expect(cells.some((c) => c.item === b)).toBe(true);
    // The pass-through frames are never emitted.
    expect(cells.some((c) => c.item === root)).toBe(false);
  });

  it('renders identically when re-rooted anywhere within a pass-through chain', () => {
    const branch = node(100, [node(50), node(40)]);
    const mid = node(100, [branch]);
    const root = node(100, [mid]);

    expect(layoutTreemap(root, RECT, options)).toEqual(layoutTreemap(mid, RECT, options));
    expect(layoutTreemap(mid, RECT, options)).toEqual(layoutTreemap(branch, RECT, options));
  });

  it('stops subdividing once cells fall below the minimum size', () => {
    const root = node(100, [node(50, [node(25), node(25)]), node(50, [node(25), node(25)])]);
    const cells = layoutTreemap(root, { x: 0, y: 0, width: 80, height: 80 }, { minSubdivideSize: 50 });

    const level1 = cells.filter((c) => c.depth === 1);
    expect(level1).toHaveLength(2);
    expect(level1.every((c) => !c.subdivided)).toBe(true);
  });
});
